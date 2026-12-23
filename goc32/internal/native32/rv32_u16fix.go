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
	return lines
}

// rv32DeadUntilRedef reports whether reg is neither read nor written between
// index from and the next definition of reg (or the end of the function).
func rv32DeadUntilRedef(lines []string, from int, reg string) bool {
	for i := from; i < len(lines); i++ {
		body, _, ok := rv32Body(lines[i])
		if !ok {
			continue
		}
		if !rv32HasReg(body, reg) {
			continue
		}
		if rv32Writes(lines[i]) == reg {
			return true
		}
		return false
	}
	return true
}

func rv32CollapseBitTests(lines []string) []string {
	out := make([]string, 0, len(lines))
	for i := 0; i < len(lines); i++ {
		if i+2 < len(lines) {
			if z, y, k, ok := rv32BitTestShape(lines[i], lines[i+1], lines[i+2]); ok {
				if rv32DeadUntilRedef(lines, i+3, z) {
					out = append(out, "\tandi "+z+", "+y+", "+strconv.Itoa(k)+"\n")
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
		if op2 != "and" || len(ops2) != 3 || ops2[2] != m {
			continue
		}
		d := ops2[0]
		// The next few lines must not touch d until the halfword store, and the
		// constant register must be redefined before it is read again.
		if !rv32DeadUntilRedef(lines, i+2, m) {
			continue
		}
		j := i + 2
		for ; j < len(lines) && j <= i+4; j++ {
			body3, _, ok3 := rv32Body(lines[j])
			if !ok3 {
				break
			}
			op3, ops3 := rv32Operands(body3)
			if op3 == "sh" && len(ops3) > 0 && ops3[0] == d {
				break
			}
			if rv32HasReg(body3, d) {
				j = -1
				break
			}
		}
		if j < 0 || j > i+4 || j >= len(lines) {
			continue
		}
		if !rv32DeadUntilRedef(lines, j+1, d) {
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

