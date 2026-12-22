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

func rv32LiIsDead(lines []string, i int, reg string) bool {
	seen := map[int]bool{}
	at := i + 1
	for steps := 0; steps < 64; steps++ {
		if at >= len(lines) || seen[at] {
			return false
		}
		seen[at] = true
		body, _, ok := rv32Body(lines[at])
		if !ok {
			return false
		}
		op, ops := rv32Operands(body)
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
		switch op {
		case "ret":
			// The return registers are read by the caller.
			return !rv32ReturnReg(reg)
		case "j":
			next, ok := rv32LabelAt(lines, ops[0])
			if !ok {
				return false
			}
			at = next + 1
			continue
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
		"bgt", "ble", "bgtu", "bleu", "j", "ret", "nop":
		return true
	}
	return false
}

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
