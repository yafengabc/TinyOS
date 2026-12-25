package native32

import (
	"strconv"
	"strings"
)

// rv32FoldPostInc rewrites the post-increment shape the stack emitter leaves
// for expressions such as `a[i++]`:
//
//	addi tmp, src, imm
//	mv   old, src
//	mv   src, tmp
//
// into
//
//	mv   old, src
//	addi src, src, imm
//
// when tmp is dead after the sequence.  The old value in old and the new value
// in src are unchanged, and one instruction disappears.
func rv32FoldPostInc(lines []string) []string {
	live := rv32LiveAfter(lines)
	out := make([]string, 0, len(lines))
	for i := 0; i < len(lines); {
		if i+2 < len(lines) && rv32TryPostInc(lines, i, live, &out) {
			i += 3
			continue
		}
		out = append(out, lines[i])
		i++
	}
	return out
}

func rv32TryPostInc(lines []string, i int, live []uint32, out *[]string) bool {
	op1, ops1, ok := rv32Instr(lines, i)
	if !ok || op1 != "addi" || len(ops1) != 3 {
		return false
	}
	op2, ops2, ok := rv32Instr(lines, i+1)
	if !ok || op2 != "mv" || len(ops2) != 2 {
		return false
	}
	op3, ops3, ok := rv32Instr(lines, i+2)
	if !ok || op3 != "mv" || len(ops3) != 2 {
		return false
	}
	tmp, src, imm := ops1[0], ops1[1], ops1[2]
	old := ops2[0]
	if !sameReg(ops2[1], src) || !sameReg(ops3[0], src) || !sameReg(ops3[1], tmp) {
		return false
	}
	if sameReg(tmp, src) || sameReg(old, src) || sameReg(old, tmp) {
		return false
	}
	for _, r := range []string{tmp, src, old} {
		if sameReg(r, "sp") || sameReg(r, "ra") || sameReg(r, "zero") {
			return false
		}
	}
	if !rv32RegDeadAt(live, i+2, tmp) {
		return false
	}
	if _, err := strconv.ParseInt(strings.TrimSpace(imm), 0, 64); err != nil {
		return false
	}
	*out = append(*out, "\tmv "+old+", "+src, "\taddi "+src+", "+src+", "+imm)
	return true
}
