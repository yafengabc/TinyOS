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
	// `ret` reads its return address and the return value; the 32-bit ABI
	// returns in a0, and a1 is kept for the wide case.
	rv32RetReads = rv32RegsBit("ra", "a0", "a1")
)

// rv32LineUseDef splits one instruction into the registers it reads and the
// ones it writes.  Unknown mnemonics are modelled as reading and writing
// everything, so a pass relying on this can only be too conservative.
func rv32LineUseDef(line string) (use, def uint32) {
	body, _, ok := rv32Body(line)
	if !ok {
		return 0, 0
	}
	op, ops := rv32Operands(body)
	if !rv32KnownPlainOp(op) {
		switch op {
		case "call", "jal", "jalr", "tail":
			u := rv32CallClobber
			for _, o := range ops {
				u |= rv32OperandBits(o)
			}
			return u, rv32CallClobber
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

// rv32LiveAfter returns, for every line, the set of registers live after it.
// Labels and directives carry the set of the instruction before them.
func rv32LiveAfter(lines []string) []uint32 {
	n := len(lines)
	live := make([]uint32, n)
	if n == 0 {
		return live
	}
	blockStart := make([]int, 0, n)
	for i := 0; i < n; i++ {
		if _, ok := armIsLabelName(lines[i]); ok || len(blockStart) == 0 {
			blockStart = append(blockStart, i)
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
		case lastOp == "ret":
		case lastOp == "j":
			if len(lastOps) > 0 {
				if j, ok := labelBlock[strings.TrimSpace(lastOps[0])]; ok {
					succ[bi] = append(succ[bi], j)
				}
			} else if nx >= 0 {
				succ[bi] = append(succ[bi], nx)
			}
		default:
			if _, _, tgt, okc := rv32SplitCondBranch(lastBody); okc {
				if j, ok := labelBlock[tgt]; ok {
					succ[bi] = append(succ[bi], j)
				}
			}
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
