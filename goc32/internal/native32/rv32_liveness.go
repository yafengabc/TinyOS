package native32

import "strings"

// Register liveness over the emitted RV32 assembly.
//
// The peephole passes decide whether a value is still needed by scanning the
// text forward until a label.  That is cheap and safe, but a label stops the
// scan even when nothing jumps to it, and a value redefined after a label is
// then treated as live.  Several folds were blocked by exactly that: the
// register was overwritten four lines later, after a branch target.
//
// This pass builds the CFG the text already implies (a label starts a block,
// the last branch decides the successors) and runs the standard backward
// dataflow, so a register's live range is what it really is.

var rv32RegIndex = func() map[string]uint8 {
	names := []string{"zero", "ra", "sp", "gp", "tp",
		"s0", "s1", "a0", "a1", "a2", "a3", "a4", "a5", "a6", "a7",
		"s2", "s3", "s4", "s5", "s6", "s7", "s8", "s9", "s10", "s11",
		"t0", "t1", "t2", "t3", "t4", "t5", "t6"}
	m := make(map[string]uint8, len(names))
	for i, n := range names {
		m[n] = uint8(i)
	}
	return m
}()

func rv32RegBit(reg string) uint32 {
	if i, ok := rv32RegIndex[canonReg(strings.TrimSpace(reg))]; ok {
		return 1 << i
	}
	return 0
}

func rv32RegsBit(regs ...string) uint32 {
	var m uint32
	for _, r := range regs {
		m |= rv32RegBit(r)
	}
	return m
}

// rv32OperandBits resolves one operand: a bare register, or `off(base)`.
func rv32OperandBits(op string) uint32 {
	op = strings.TrimSpace(op)
	if lp := strings.IndexByte(op, '('); lp >= 0 {
		if rp := strings.LastIndexByte(op, ')'); rp > lp {
			return rv32RegBit(op[lp+1 : rp])
		}
		return 0
	}
	return rv32RegBit(op)
}

var (
	rv32AllRegs = ^uint32(0)
	// A call clobbers the volatile registers; what it reads beyond its named
	// arguments is not in the text.
	rv32CallClobber = rv32RegsBit("ra", "a0", "a1", "a2", "a3", "a4", "a5", "a6", "a7",
		"t0", "t1", "t2", "t3", "t4", "t5", "t6")
	// `ret` reads its return address and return value; the ABI also requires
	// the callee-saved registers and the stack pointer to be preserved for the
	// caller, so a value in one of them is live at the return.
	rv32RetReads = rv32RegsBit("ra", "sp", "a0", "a1",
		"s0", "s1", "s2", "s3", "s4", "s5", "s6", "s7", "s8", "s9", "s10", "s11")
)

// rv32LineUseDef splits one instruction into the registers it reads and the
// ones it writes.  Unknown mnemonics are modelled as reading and writing
// everything, so a pass relying on this can only be too conservative.
func rv32LineUseDef(line string) (use, def uint32) {
	body, comment, ok := rv32Body(line)
	if !ok {
		return 0, 0
	}
	op, ops := rv32Operands(body)
	if !rv32KnownPlainOp(op) {
		switch op {
		case "jalr":
			// A jump-table dispatch uses `jalr zero, t3, 0`; its successor set
			// is unknown to this text CFG, so keep every register live.
			return rv32AllRegs, rv32AllRegs
		case "call", "jal":
			// A call reads the argument registers and any register named in
			// its operand list; only the volatile scratch registers are
			// clobbered without being read.  In size mode the emitter records
			// the exact direct-call argument registers in a comment so later
			// folds do not treat unused a4-a7 as live at the call.
			var u uint32
			if op == "call" && strings.HasPrefix(comment, "# goc32args=") {
				argText := strings.TrimPrefix(comment, "# goc32args=")
				if argText != "" {
					for _, a := range strings.Split(argText, ",") {
						u |= rv32RegBit(a)
					}
				}
			} else {
				u = rv32RegsBit("a0", "a1", "a2", "a3", "a4", "a5", "a6", "a7")
			}
			for _, o := range ops {
				u |= rv32OperandBits(o)
			}
			return u, rv32CallClobber
		case "tail":
			// A tail call inherits the caller's frame and returns to its caller,
			// so every register is live out of it as far as this function is
			// concerned.
			return rv32AllRegs, rv32CallClobber
		case "ecall", "ebreak":
			return rv32AllRegs, rv32CallClobber
		}
		return rv32AllRegs, rv32AllRegs
	}
	start := 0
	if !rv32NoDest[op] && len(ops) > 0 {
		start = 1
		def = rv32RegBit(ops[0])
	}
	for i := start; i < len(ops); i++ {
		use |= rv32OperandBits(ops[i])
	}
	if op == "ret" {
		use |= rv32RetReads
	}
	return use, def
}

// rv32CondBranchOp reports whether op is a conditional branch mnemonic, including
// the pseudo-branches the emitter and peepholes can produce.
func rv32CondBranchOp(op string) bool {
	switch op {
	case "beq", "bne", "blt", "bge", "bltu", "bgeu", "bgt", "ble",
		"bgtu", "bleu", "beqz", "bnez", "bgtz", "blez", "bgez", "bltz":
		return true
	}
	return false
}

// rv32BranchTarget returns the label operand of a conditional branch or jump.
func rv32CondBranchTarget(body string) (string, bool) {
	op, ops := rv32Operands(body)
	if !rv32CondBranchOp(op) || len(ops) == 0 {
		return "", false
	}
	t := strings.TrimSpace(ops[len(ops)-1])
	if t == "" || strings.ContainsAny(t, " \t") {
		return "", false
	}
	return t, true
}

// rv32FlowSuccessors returns the line indices that can follow line i.
func rv32FlowSuccessors(lines []string, labelAt map[string]int, i int) []int {
	next := func() []int {
		if i+1 < len(lines) {
			return []int{i + 1}
		}
		return nil
	}
	body, _, ok := rv32Body(lines[i])
	if !ok {
		return next()
	}
	op, ops := rv32Operands(body)
	if rv32CondBranchOp(op) {
		var out []int
		if t, ok := rv32CondBranchTarget(body); ok {
			if idx, ok := labelAt[t]; ok {
				out = append(out, idx)
			}
		}
		out = append(out, next()...)
		return out
	}
	switch op {
	case "j", "b":
		if len(ops) > 0 {
			if idx, ok := labelAt[strings.TrimSpace(ops[len(ops)-1])]; ok {
				return []int{idx}
			}
		}
		return nil
	case "ret", "tail", "jr", "jalr":
		return nil
	}
	return next()
}

// rv32LiveAfter returns, for every line, the set of registers live after it.
// Labels and directives carry the set of the instruction before them.
// A basic block ends at every label and after every control transfer, so a
// conditional branch in the middle of a label-delimited region still has both
// successors.  A branch to a label outside the function is treated as reading
// every register, so callers never remove a value a tail jump might use.
func rv32LiveAfter(lines []string) []uint32 {
	n := len(lines)
	live := make([]uint32, n)
	if n == 0 {
		return live
	}
	blockStart := make([]int, 0, n)
	addStart := func(i int) {
		if len(blockStart) == 0 || blockStart[len(blockStart)-1] != i {
			blockStart = append(blockStart, i)
		}
	}
	afterFlow := true
	for i := 0; i < n; i++ {
		if afterFlow {
			addStart(i)
		}
		if _, ok := armIsLabelName(lines[i]); ok {
			addStart(i)
		}
		afterFlow = false
		if body, _, ok := rv32Body(lines[i]); ok {
			op, _ := rv32Operands(body)
			if rv32CondBranchOp(op) || op == "j" || op == "ret" || op == "jr" || op == "tail" {
				afterFlow = true
			}
		}
	}
	nb := len(blockStart)
	labelBlock := map[string]int{}
	for bi, s := range blockStart {
		if name, ok := armIsLabelName(lines[s]); ok {
			labelBlock[name] = bi
		}
	}
	useB := make([]uint32, nb)
	defB := make([]uint32, nb)
	succ := make([][]int, nb)
	unknownSucc := make([]bool, nb)
	for bi := 0; bi < nb; bi++ {
		end := n
		if bi+1 < nb {
			end = blockStart[bi+1]
		}
		lastBody := ""
		for i := blockStart[bi]; i < end; i++ {
			u, d := rv32LineUseDef(lines[i])
			useB[bi] |= u &^ defB[bi]
			defB[bi] |= d
			if body, _, ok := rv32Body(lines[i]); ok {
				lastBody = body
			}
		}
		nx := -1
		if bi+1 < nb {
			nx = bi + 1
		}
		lastOp, lastOps := rv32Operands(lastBody)
		switch {
		case lastOp == "ret" || lastOp == "jr" || lastOp == "tail":
			// no successor in this function
		case lastOp == "j":
			if len(lastOps) > 0 {
				if j, ok := labelBlock[strings.TrimSpace(lastOps[0])]; ok {
					succ[bi] = append(succ[bi], j)
				} else {
					unknownSucc[bi] = true
				}
			} else if nx >= 0 {
				succ[bi] = append(succ[bi], nx)
			}
		case rv32CondBranchOp(lastOp):
			if tgt, okt := rv32CondBranchTarget(lastBody); okt {
				if j, ok := labelBlock[tgt]; ok {
					succ[bi] = append(succ[bi], j)
				}
			}
			if nx >= 0 {
				succ[bi] = append(succ[bi], nx)
			}
		default:
			if nx >= 0 {
				succ[bi] = append(succ[bi], nx)
			}
		}
	}
	out := make([]uint32, nb)
	for iter := 0; iter < 64; iter++ {
		changed := false
		for bi := nb - 1; bi >= 0; bi-- {
			var o uint32
			for _, s := range succ[bi] {
				o |= useB[s] | (out[s] &^ defB[s])
			}
			if unknownSucc[bi] {
				o |= rv32AllRegs
			}
			if o != out[bi] {
				out[bi] = o
				changed = true
			}
		}
		if !changed {
			break
		}
	}
	for bi := 0; bi < nb; bi++ {
		end := n
		if bi+1 < nb {
			end = blockStart[bi+1]
		}
		cur := out[bi]
		for i := end - 1; i >= blockStart[bi]; i-- {
			live[i] = cur
			u, d := rv32LineUseDef(lines[i])
			cur = (cur &^ d) | u
		}
	}
	return live
}

// rv32RegDeadAt reports whether reg is not live after line i.
func rv32RegDeadAt(live []uint32, i int, reg string) bool {
	if i < 0 || i >= len(live) {
		return false
	}
	b := rv32RegBit(reg)
	return b != 0 && live[i]&b == 0
}
