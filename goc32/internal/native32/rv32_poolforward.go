package native32

import (
	"os"
	"strings"
)

// Two more leftovers of the spill pool that the hot loops pay per iteration.
//
// 1. A store followed straight away by a load of the same slot, with nothing in
//    between: the value is still in the register, so the pair is one `mv`.
//
//	sw a5, 0(sp) # goc32pool
//	lw a5, 4(s0)
//	lw a0, 0(sp)          ->  mv a0, a5
//
//    Only when the slot is written once and read once in the whole body, so
//    dropping the store cannot starve a later read.
//
// 2. `li r, 0` followed by a compare or branch that reads r: `zero` is that
//    register already, and it never needs loading.
//
//	li a5, 0
//	blt a5, a0, .L__  ->  blt zero, a0, .L__

func rv32ForwardPoolLoads(lines []string) []string {
	if os.Getenv("TOSCC_NO_POOLFWD") != "" {
		return lines
	}
	out := make([]string, 0, len(lines))
	for i := 0; i < len(lines); i++ {
		// The spilled value is loaded again, but into a different register,
		// because the register that produced it was reused in between.  Load it
		// straight into the register that wants it instead.
		if i+2 < len(lines) {
			if n, body, ok := rv32ForwardLoadIntoDest(lines, i); ok {
				out = append(out, body...)
				i += n - 1
				continue
			}
		}
		if i+2 < len(lines) {
			storeOp, storeOps, ok := rv32Instr(lines, i)
			if ok && storeOp == "sw" && len(storeOps) == 2 && strings.Contains(lines[i], "goc32pool") {
				slot := storeOps[1]
				if j, ok := rv32ForwardTarget(lines, i, storeOps[0], slot); ok {
					out = append(out, lines[i+1:j]...)
					out = append(out, "\tmv "+rv32LoadDest(lines[j])+", "+storeOps[0])
					i = j
					continue
				}
			}
		}
		out = append(out, lines[i])
	}
	return out
}

// rv32ForwardLoadIntoDest matches
//
//	lw  R, MEM
//	sw  R, N(sp) # goc32pool
//	...            (R is only rewritten, never read; R2 untouched)
//	lw  R2, N(sp)
//
// and returns `lw R2, MEM` followed by the untouched middle, with the spill and
// the second load gone.
func rv32ForwardLoadIntoDest(lines []string, i int) (int, []string, bool) {
	loadOp, loadOps, ok := rv32Instr(lines, i)
	if !ok || len(loadOps) != 2 {
		return 0, nil, false
	}
	switch loadOp {
	case "lw", "lh", "lhu", "lb", "lbu":
	default:
		return 0, nil, false
	}
	src := loadOps[0]
	spillOp, spillOps, ok := rv32Instr(lines, i+1)
	if !ok || spillOp != "sw" || len(spillOps) != 2 || !sameReg(spillOps[0], src) ||
		!strings.Contains(lines[i+1], "goc32pool") {
		return 0, nil, false
	}
	slot := spillOps[1]
	for j := i + 2; j < len(lines); j++ {
		body, _, ok := rv32Body(lines[j])
		if !ok {
			return 0, nil, false
		}
		op, ops := rv32Operands(body)
		if op == "lw" && len(ops) == 2 && ops[1] == slot {
			dst := ops[0]
			if sameReg(dst, src) || rv32BlockSlotOtherUses(lines, i+1, j, slot) {
				return 0, nil, false
			}
			// The source register must not be read on the way and the
			// destination must not be touched at all.
			if rv32ReadsBetween(lines, i+2, j, src) || rv32TouchesBetween(lines, i+1, j, dst) {
				return 0, nil, false
			}
			body := append([]string{}, "\t"+loadOp+" "+dst+", "+loadOps[1])
			body = append(body, lines[i+2:j]...)
			return j - i + 1, body, true
		}
		if op == "call" || op == "jalr" || op == "jal" {
			return 0, nil, false
		}
	}
	return 0, nil, false
}

// rv32ReadsBetween reports whether reg is read anywhere in [from, to).
func rv32ReadsBetween(lines []string, from, to int, reg string) bool {
	for k := from; k < to; k++ {
		body, _, ok := rv32Body(lines[k])
		if !ok {
			continue
		}
		if rv32HasReg(body, reg) && !sameReg(rv32DestReg(body), reg) {
			return true
		}
	}
	return false
}

// rv32TouchesBetween reports whether reg appears at all in [from, to).
func rv32TouchesBetween(lines []string, from, to int, reg string) bool {
	for k := from; k < to; k++ {
		body, _, ok := rv32Body(lines[k])
		if ok && rv32HasReg(body, reg) {
			return true
		}
	}
	return false
}

// rv32ForwardTarget finds the single load of slot that follows the store at i
// without the stored register being rewritten or a call intervening, and only
// when the slot has no other reference in the same block.
func rv32ForwardTarget(lines []string, i int, reg, slot string) (int, bool) {
	for j := i + 1; j < len(lines); j++ {
		body, _, ok := rv32Body(lines[j])
		if !ok {
			return 0, false // label or directive: end of block
		}
		op, ops := rv32Operands(body)
		if op == "lw" && len(ops) == 2 && ops[1] == slot {
			if rv32BlockSlotOtherUses(lines, i, j, slot) {
				return 0, false
			}
			return j, true
		}
		if op == "call" || op == "jalr" || op == "jal" {
			return 0, false
		}
		if rv32OperandsMem(body) == slot {
			return 0, false
		}
		if rv32DestReg(body) != "" && sameReg(rv32DestReg(body), reg) {
			return 0, false
		}
	}
	return 0, false
}

// rv32BlockSlotOtherUses reports whether slot is touched anywhere else in the
// block that holds the store at i and the load at j.
func rv32BlockSlotOtherUses(lines []string, i, j int, slot string) bool {
	for k := i - 1; k >= 0; k-- {
		if _, _, ok := rv32Body(lines[k]); !ok {
			break
		}
		if rv32OperandsMem(rv32AsmBodyOf(lines[k])) == slot {
			return true
		}
	}
	for k := j + 1; k < len(lines); k++ {
		if _, _, ok := rv32Body(lines[k]); !ok {
			break
		}
		if rv32OperandsMem(rv32AsmBodyOf(lines[k])) == slot {
			return true
		}
	}
	return false
}

func rv32AsmBodyOf(line string) string {
	body, _, _ := rv32Body(line)
	return body
}

// rv32OperandsMem returns the memory operand of a load or store body.
func rv32OperandsMem(body string) string {
	op, ops := rv32Operands(body)
	switch op {
	case "lw", "lh", "lhu", "lb", "lbu", "sw", "sh", "sb":
		if len(ops) == 2 {
			return ops[1]
		}
	}
	return ""
}

func rv32LoadDest(line string) string {
	op, ops := rv32Operands(rv32AsmBodyOf(line))
	if op == "" || len(ops) == 0 {
		return ""
	}
	return ops[0]
}

func rv32UseZeroReg(lines []string) []string {
	if os.Getenv("TOSCC_NO_ZEROREG") != "" {
		return lines
	}
	out := make([]string, 0, len(lines))
	for i := 0; i < len(lines); i++ {
		if op, ops, ok := rv32Instr(lines, i); ok && op == "li" && len(ops) == 2 && ops[1] == "0" && i+1 < len(lines) {
			if next, ok := rv32ZeroBranch(lines[i+1], ops[0]); ok {
				out = append(out, next)
				i++
				continue
			}
		}
		out = append(out, lines[i])
	}
	return out
}

// rv32ZeroBranch rewrites a branch that compares the freshly zeroed register,
// either into a `beqz`/`bnez` or with `zero` as the operand.
func rv32ZeroBranch(line, reg string) (string, bool) {
	op, ops, ok := rv32Instr([]string{line}, 0)
	if !ok || len(ops) != 3 {
		return "", false
	}
	switch op {
	case "beq", "bne":
		if sameReg(ops[0], reg) && !rv32HasReg(ops[1], reg) {
			cond := "beqz "
			if op == "bne" {
				cond = "bnez "
			}
			return "\t" + cond + ops[1] + ", " + ops[2], true
		}
		if sameReg(ops[1], reg) && !rv32HasReg(ops[0], reg) {
			cond := "beqz "
			if op == "bne" {
				cond = "bnez "
			}
			return "\t" + cond + ops[0] + ", " + ops[2], true
		}
	case "blt", "bge", "bltu", "bgeu":
		if sameReg(ops[0], reg) && !rv32HasReg(ops[1], reg) {
			return "\t" + op + " zero, " + ops[1] + ", " + ops[2], true
		}
		if sameReg(ops[1], reg) && !rv32HasReg(ops[0], reg) {
			return "\t" + op + " " + ops[0] + ", zero, " + ops[2], true
		}
	}
	return "", false
}
