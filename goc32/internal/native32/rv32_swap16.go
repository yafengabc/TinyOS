package native32

import (
	"os"
	"strconv"
)

// coremark's cmp_idx swaps the two halves of a 16-bit field the long way:
//
//	lhu  a4, 0(a3)              lbu  a4, 1(a3)
//	srli a1, a4, 8              sb   a4, 0(a3)
//	andi a4, a4, -256
//	or   a4, a4, a1
//	sh   a4, 0(a3)
//
// `(v & 0xff00) | (v >> 8)` keeps the high byte where it is and copies it into
// the low byte, so the whole sequence is one byte load and one byte store.
// clang emits exactly that; this backend used to build the value in a register
// first.  cmp_idx is the comparison the list benchmark spends most of its time
// in (`core_list_mergesort` with a NULL result), so five instructions were paid
// per comparison.
//
// The rewrite is only taken when every register the old sequence defined is
// dead afterwards, judged on real liveness: the value the `or` leaves differs
// from the byte the new load leaves, so a later reader would see another
// number.  A textual "scan until the next label" check is not enough here —
// the register is redefined four lines later, after a branch target.

func rv32FoldHalfwordSwap(lines []string) []string {
	if os.Getenv("TOSCC_NO_SWAP16") != "" {
		return lines
	}
	for i := 0; i < len(lines); i++ {
		rep, regs, ok := rv32Swap16At(lines, i)
		if !ok {
			continue
		}
		cand := make([]string, 0, len(lines))
		cand = append(cand, lines[:i]...)
		cand = append(cand, rep...)
		cand = append(cand, lines[i+5:]...)
		live := rv32LiveAfter(cand)
		good := true
		for _, r := range regs {
			if !rv32RegDeadAt(live, i+1, r) {
				good = false
				break
			}
		}
		if !good {
			continue
		}
		lines = cand
		i++ // the byte pair cannot hold another merge
	}
	return lines
}

// rv32Swap16At matches the five-instruction halfword merge at line i and
// returns the two-instruction replacement plus the registers the old sequence
// defined.
func rv32Swap16At(lines []string, i int) ([]string, []string, bool) {
	if i+4 >= len(lines) {
		return nil, nil, false
	}
	body := make([]string, 5)
	for k := 0; k < 5; k++ {
		b, c, ok := rv32Body(lines[i+k])
		if !ok || c != "" {
			return nil, nil, false
		}
		body[k] = b
	}
	lop, lval, lbase, loff, ok := rv32SplitMem(body[0])
	if !ok || lop != "lhu" {
		return nil, nil, false
	}
	op1, o1 := rv32Operands(body[1])
	if op1 != "srli" || len(o1) != 3 || o1[2] != "8" || !sameReg(o1[1], lval) {
		return nil, nil, false
	}
	shift := o1[0]
	op2, o2 := rv32Operands(body[2])
	if op2 != "andi" || len(o2) != 3 || !sameReg(o2[1], lval) {
		return nil, nil, false
	}
	if v, err := strconv.Atoi(o2[2]); err != nil || v != -256 {
		return nil, nil, false
	}
	mask := o2[0]
	op3, o3 := rv32Operands(body[3])
	if op3 != "or" || len(o3) != 3 {
		return nil, nil, false
	}
	merged := o3[0]
	if !(sameReg(o3[1], mask) && sameReg(o3[2], shift)) &&
		!(sameReg(o3[1], shift) && sameReg(o3[2], mask)) {
		return nil, nil, false
	}
	sop, sval, sbase, soff, ok := rv32SplitMem(body[4])
	if !ok || sop != "sh" || !sameReg(sval, merged) || !sameReg(sbase, lbase) || soff != loff {
		return nil, nil, false
	}
	rep := []string{
		"\tlbu " + merged + ", " + strconv.Itoa(loff+1) + "(" + lbase + ")",
		"\tsb " + merged + ", " + strconv.Itoa(loff) + "(" + lbase + ")",
	}
	regs := []string{lval, shift, mask, merged}
	return rep, regs, true
}
