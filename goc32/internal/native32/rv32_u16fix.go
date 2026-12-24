package native32

import (
	"os"
	"strconv"
	"strings"
)

// Two shapes the u16 (C `short`) handling leaves in the final assembly.  Both are
// local rewrites of one to three adjacent instructions and neither changes the
// value any later instruction reads.
//
//  1. `srai z,y,K` + `andi z,z,1` + `beqz z,L` is a bit test.  Arithmetic and
//     logical shifts disagree only above the bit being tested, so the shift and
//     the `&1` collapse into `andi z,y,1<<K`: the branch only looks at zero versus
//     non-zero, which `255` and `1` answer the same.  CoreMark's calc_func pays
//     this on `if ((data >> 7) & 1)`.
//  2. `li m,65535` + `and d,s,m` in front of `sh d,off(base)` is a truncation
//     that the store performs anyway; the store writes 16 bits, so the mask and
//     the constant are both dropped.  This needs `d` to be dead after the store,
//     which is checked by scanning to its next definition.
//
// Both are gated by TOSCC_NO_U16FIX.

func rv32FixU16Shapes(lines []string) []string {
	if os.Getenv("TOSCC_NO_U16FIX") != "" {
		return lines
	}
	lines = rv32CollapseBitTests(lines)
	lines = rv32DropMaskBeforeHalfStore(lines)
	lines = rv32FoldSextLoadPair(lines)
	return lines
}

// rv32FoldSextLoadPair turns
//
//	lhu y, off(r)          # the zero-extending load
//	sw  y, k(sp)           # 16-bit local spilled into its 32-bit slot
//	slli z, y, 16
//	srai z, z, 16          # sign extension for the use
//
// into
//
//	lh  z, off(r)
//	sw  z, k(sp)
//
// A signed halfword load produces the sign-extended value in one instruction
// instead of a load plus a two-instruction shift pair, and the slot keeps the
// same low 16 bits - every reader of a `short` local truncates, and
// truncating a sign-extended word gives back exactly the zero-extended word.
// The rewrite needs `y` to be dead after the pair, which is checked.
func rv32FoldSextLoadPair(lines []string) []string {
	if os.Getenv("TOSCC_NO_SEXTSTORE") != "" {
		return lines
	}
	live := rv32LiveAfter(lines)
	out := make([]string, 0, len(lines))
	for i := 0; i < len(lines); i++ {
		if i+3 < len(lines) {
			if y, load, store, ok := rv32SextLoadShape(lines[i : i+4]); ok {
				if y != "" && rv32RegDeadAt(live, i+3, y) {
					out = append(out, "\t"+load, "\t"+store)
					i += 3
					continue
				}
			}
		}
		out = append(out, lines[i])
	}
	return out
}

// rv32SextLoadShape matches the four-line pattern above and returns the load
// and store lines rewritten to use the sign-extended destination.
func rv32SextLoadShape(w []string) (y, load, store string, ok bool) {
	op, ops, okLoad := rv32LoadOperands(w[0])
	if !okLoad || (op != "lhu" && op != "lbu") || len(ops) != 2 {
		return "", "", "", false
	}
	y = ops[0]
	off := ops[1]
	sop, sops := rv32LoadOperands2(w[1])
	if sop != "sw" || len(sops) != 2 || sops[0] != y {
		return "", "", "", false
	}
	sd, src, k, okSh := rv32ShiftOperands(w[2], "slli")
	if !okSh || k != "16" || len(src) != 1 || src[0] != y {
		return "", "", "", false
	}
	// The rewritten store writes sd and the load before it defines sd.  If the
	// store address mentioned y or sd it would see a different value.
	if rv32HasReg(sops[1], y) || rv32HasReg(sops[1], sd) {
		return "", "", "", false
	}
	body, _, okB := rv32Body(w[3])
	if !okB {
		return "", "", "", false
	}
	op4, ops4 := rv32Operands(body)
	if op4 != "srai" || len(ops4) != 3 || ops4[0] != sd || ops4[1] != sd || ops4[2] != "16" {
		return "", "", "", false
	}
	signed := "lh"
	if op == "lbu" {
		signed = "lb"
	}
	return y, signed + " " + sd + ", " + off, sop + " " + sd + ", " + sops[1], true
}

// rv32LoadDst returns the destination register of a load line.
func rv32LoadDst(line string) string {
	op, ops, ok := rv32LoadOperands(line)
	if !ok || len(ops) == 0 {
		return ""
	}
	switch op {
	case "lw", "lh", "lhu", "lb", "lbu":
		return ops[0]
	}
	return ""
}

// rv32LoadOperands parses `op d, off(base)`.
func rv32LoadOperands(line string) (op string, ops []string, ok bool) {
	body, _, ok := rv32Body(line)
	if !ok {
		return "", nil, false
	}
	op, ops = rv32Operands(body)
	return op, ops, true
}

func rv32LoadOperands2(line string) (string, []string) {
	op, ops, _ := rv32LoadOperands(line)
	return op, ops
}

func rv32CollapseBitTests(lines []string) []string {
	live := rv32LiveAfter(lines)
	out := make([]string, 0, len(lines))
	for i := 0; i < len(lines); i++ {
		if i+2 < len(lines) {
			if z, y, k, ok := rv32BitTestShape(lines[i], lines[i+1], lines[i+2]); ok {
				// The replacement changes z's value on both branch arms; it may
				// only go if z is dead after the branch.
				if rv32RegDeadAt(live, i+2, z) {
					out = append(out, "\tandi "+z+", "+y+", "+strconv.Itoa(k))
					out = append(out, lines[i+2])
					i += 2
					continue
				}
			}
		}
		out = append(out, lines[i])
	}
	return out
}

// rv32BitTestShape matches `srai z,y,K` / `andi z,z,1` / `beqz|bnez z`.
func rv32BitTestShape(a, b, c string) (z, y string, bit int, ok bool) {
	za, oa, ka, oka := rv32ShiftOperands(a, "srai")
	zb, ob, mb, okb := rv32MaskOperands(b)
	if !oka || !okb || za != zb {
		return "", "", 0, false
	}
	if len(oa) != 1 || len(ob) != 1 || ob[0] != za || mb != "1" {
		return "", "", 0, false
	}
	body, _, okc := rv32Body(c)
	if !okc {
		return "", "", 0, false
	}
	op, ops := rv32Operands(body)
	if op != "beqz" && op != "bnez" {
		return "", "", 0, false
	}
	if len(ops) == 0 || ops[0] != za {
		return "", "", 0, false
	}
	k, err := strconv.Atoi(ka)
	if err != nil || k < 0 || k > 10 {
		// andi takes a 12-bit signed immediate; 1<<10 is the largest power of
		// two that fits without materialising it first.
		return "", "", 0, false
	}
	return za, oa[0], 1 << k, true
}

// rv32ShiftOperands parses `op d,s,K` and returns d, [s], K.
func rv32ShiftOperands(line, want string) (d string, src []string, k string, ok bool) {
	body, _, ok := rv32Body(line)
	if !ok {
		return "", nil, "", false
	}
	op, ops := rv32Operands(body)
	if op != want || len(ops) != 3 {
		return "", nil, "", false
	}
	return ops[0], []string{ops[1]}, ops[2], true
}

// rv32MaskOperands parses `andi d,s,M` and returns d, [s], M.
func rv32MaskOperands(line string) (d string, src []string, m string, ok bool) {
	return rv32ShiftOperands(line, "andi")
}

func rv32DropMaskBeforeHalfStore(lines []string) []string {
	live := rv32LiveAfter(lines)
	drop := map[int]bool{}
	for i := 0; i+2 < len(lines); i++ {
		body, _, ok := rv32Body(lines[i])
		if !ok {
			continue
		}
		op, ops := rv32Operands(body)
		if op != "li" || len(ops) != 2 || ops[1] != "65535" {
			continue
		}
		m := ops[0]
		body2, _, ok2 := rv32Body(lines[i+1])
		if !ok2 {
			continue
		}
		op2, ops2 := rv32Operands(body2)
		if op2 != "and" || len(ops2) != 3 || !sameReg(ops2[2], m) {
			continue
		}
		d, s := ops2[0], ops2[1]
		// Dropping the mask leaves d unchanged, so the store is only the same
		// when the mask was applied to d in place.  Otherwise the store would
		// write the old d instead of s's low half.
		if !sameReg(d, s) {
			continue
		}
		// The constant register may not be read on any path after the mask.
		if !rv32RegDeadAt(live, i+1, m) {
			continue
		}
		// The store has to be in the straight-line fall-through, with nothing
		// reading or writing d (and no control flow) in between.
		found := false
		j := i + 2
		for ; j < len(lines) && j <= i+4; j++ {
			body3, _, ok3 := rv32Body(lines[j])
			if !ok3 {
				break
			}
			op3, ops3 := rv32Operands(body3)
			if op3 == "sh" && len(ops3) >= 2 && sameReg(ops3[0], d) {
				if rv32HasReg(ops3[1], d) {
					break
				}
				found = true
				break
			}
			if rv32CondBranchOp(op3) || op3 == "j" || op3 == "jr" || op3 == "ret" ||
				op3 == "call" || op3 == "tail" || op3 == "jal" || op3 == "jalr" ||
				!rv32KnownPlainOp(op3) {
				break
			}
			if rv32HasReg(body3, d) {
				break
			}
		}
		if !found || j > i+4 || j >= len(lines) {
			continue
		}
		// After the store d is the unmasked value; it has to be dead on every
		// path out of the store.
		if !rv32RegDeadAt(live, j, d) {
			continue
		}
		drop[i] = true
		drop[i+1] = true
	}
	if len(drop) == 0 {
		return lines
	}
	out := make([]string, 0, len(lines)-len(drop))
	for i, line := range lines {
		if !drop[i] {
			out = append(out, line)
		}
	}
	return out
}

// keep strings import used when the shape helpers grow; removed otherwise.
var _ = strings.TrimSpace
