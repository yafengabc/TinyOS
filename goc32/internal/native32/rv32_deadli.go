package native32

import (
	"os"
	"strings"
)

// A constant an earlier fold orphaned: the `and` that used it was folded into a
// narrower store, and the `li` stayed behind.
//
//	andi a0, s3, 127
//	li   a5, 65535      -> gone
//	j    .Lret_calc_func
//
// Only here, in front of the function's own epilogue, is that safe to say
// without a liveness model.  Everywhere else the register may still be an
// argument of a call or a tail jump, and those read registers the text never
// spells out -- an earlier version of this pass dropped the syscall numbers out
// of `li a0, 57` in front of `j tos_sys1` and hung the board.

// rv32DropDeadLi removes a `li` whose value nothing reads before the next write
// to the same register, following an unconditional jump to the label it names.
// A label that is not the target of a jump ends the search: a branch can land
// there from anywhere, and the constant it lands on is then someone else's.
func rv32DropDeadLi(lines []string) []string {
	if os.Getenv("TOSCC_NO_DEADLI") != "" {
		return lines
	}
	out := make([]string, 0, len(lines))
	for i := 0; i < len(lines); i++ {
		if op, ops, ok := rv32Instr(lines, i); ok && op == "li" && len(ops) == 2 && rv32LiIsDead(lines, i, ops[0]) {
			if os.Getenv("TOSCC_DBG_DEADLI") != "" {
				println("deadli: drop [" + strings.TrimSpace(lines[i]) + "]")
			}
			continue
		}
		out = append(out, lines[i])
	}
	return out
}

// A pure instruction whose result nothing reads is the same kind of leftover as
// the orphaned constant above: the masks and shifts the emitter wraps around a
// narrow value get rewritten by the fold passes, and one of them is left writing
// a register that is overwritten before anybody looks at it.  `calc_func` had
// `andi a4, s3, 7` immediately followed by `srli a4, s3, 3`.
//
// The same liveness rule as the constant case applies, and it is what makes this
// safe: the search stops at any instruction whose register use the pass does not
// model, at any label, and at the function's own `ret` unless the register is
// not a return value.
func rv32DropDeadAlu(lines []string) []string {
	if os.Getenv("TOSCC_NO_DEADALU") != "" {
		return lines
	}
	out := make([]string, 0, len(lines))
	for i := 0; i < len(lines); i++ {
		body, comment, ok := rv32Body(lines[i])
		if ok && comment == "" {
			op, ops := rv32Operands(body)
			// sp and ra are live out of `ret` whatever the text says: the caller
			// gets its frame pointer and its return address from them.  Every
			// other register is judged by the text alone, so an op that reads its
			// own destination (`addi a4, a4, 4`) can still go when the result is
			// never looked at.
			if rv32DeadAluOp(op) && len(ops) > 0 && !sameReg(ops[0], "sp") && !sameReg(ops[0], "ra") &&
				rv32LiIsDead(lines, i, ops[0]) {
				if os.Getenv("TOSCC_DBG_DEADALU") != "" {
					println("deadalu: drop [" + strings.TrimSpace(lines[i]) + "]")
				}
				continue
			}
		}
		out = append(out, lines[i])
	}
	return out
}

// rv32DeadAluOp lists the instructions this pass is willing to delete: the ones
// that only compute into their destination, with every register they read named
// in the text.  `li` has its own pass above.
func rv32DeadAluOp(op string) bool {
	switch op {
	case "add", "addi", "sub", "and", "andi", "or", "ori", "xor", "xori",
		"sll", "slli", "srl", "srli", "sra", "srai", "slt", "slti", "sltu", "sltiu",
		"mul", "mulh", "mulhu", "mulhsu", "div", "divu", "rem", "remu",
		"lui", "mv", "neg", "not", "seqz", "snez":
		return true
	}
	return false
}

func rv32LiIsDead(lines []string, i int, reg string) bool {
	seen := map[int]bool{}
	at := i + 1
	expectLabel := ""
	for steps := 0; steps < 64; steps++ {
		if at >= len(lines) || seen[at] {
			return false
		}
		seen[at] = true
		if name, ok := rv32LabelName(lines[at]); ok {
			// Only the label an unconditional jump above named may be crossed;
			// any other label can be entered from somewhere else, possibly with
			// a path that reads the register.
			if expectLabel == "" || name != expectLabel {
				return false
			}
			expectLabel = ""
			at++
			continue
		}
		body, _, ok := rv32Body(lines[at])
		if !ok {
			return false
		}
		op, ops := rv32Operands(body)
		switch {
		case rv32CondBranchOp(op):
			// The taken path is not the fall-through path; the register can be
			// read at the branch target.
			return false
		case op == "ret":
			// The return value and the return address are read by the caller, and
			// `ret` reads ra itself.
			return !rv32ReturnReg(reg) && !sameReg(reg, "ra")
		case op == "j":
			if len(ops) != 1 {
				return false
			}
			target := strings.TrimSpace(ops[0])
			next, ok := rv32LabelAt(lines, target)
			if !ok || next <= at {
				return false
			}
			expectLabel = target
			at = next
			continue
		case op == "call", op == "tail", op == "jal", op == "jalr", op == "jr",
			op == "ecall", op == "ebreak", op == "fence":
			// Implicit register reads and writes are not visible in the text.
			return false
		}
		// Anything whose register use this pass does not model exactly is a
		// barrier: `ecall`, an unknown mnemonic and a call all read registers the
		// text does not name.
		if !rv32KnownPlainOp(op) {
			return false
		}
		if rv32ReadsReg(body, reg) {
			return false
		}
		if sameReg(rv32DestReg(body), reg) {
			return true
		}
		at++
	}
	return false
}

// rv32KnownPlainOp reports whether every register the opcode reads is spelled
// out in its operands.  Calls, traps, fences and anything unrecognised are left
// out on purpose: they read registers the text does not mention.
func rv32KnownPlainOp(op string) bool {
	switch op {
	case "add", "addi", "sub", "and", "andi", "or", "ori", "xor", "xori",
		"sll", "slli", "srl", "srli", "sra", "srai", "slt", "slti", "sltu", "sltiu",
		"mul", "mulh", "div", "divu", "rem", "remu", "lui", "auipc",
		"mv", "li", "neg", "not", "seqz", "snez":
		return true
	case "lw", "lh", "lhu", "lb", "lbu", "sw", "sh", "sb":
		return true
	case "beq", "bne", "beqz", "bnez", "blt", "bge", "bltu", "bgeu",
		"bgt", "ble", "bgtu", "bleu", "bgtz", "blez", "bgez", "bltz",
		"j", "ret", "nop":
		return true
	case "la":
		return rv32SizePlainLA
	}
	return false
}

// rv32SizePlainLA is set while the size-mode RV32 peephole pipeline runs so
// liveness and dead-pure scans can see through `la`; the default -O2 pipeline
// keeps its previous behaviour exactly.
var rv32SizePlainLA bool

// rv32ReturnReg reports whether reg carries a return value, which the caller
// reads on the other side of a `ret`.
func rv32ReturnReg(reg string) bool {
	return sameReg(reg, "a0") || sameReg(reg, "a1")
}

// rv32LabelAt finds the line that defines label.
func rv32LabelAt(lines []string, label string) (int, bool) {
	for i, line := range lines {
		if strings.HasSuffix(strings.TrimSpace(line), ":") &&
			strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(line), ":")) == label {
			return i, true
		}
	}
	return 0, false
}
