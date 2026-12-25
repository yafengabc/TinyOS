package native32

import (
	"os"
)

// A call through a scratch copy leaves the copy behind:
//
//	mv   t2, s10          ; the callee address
//	jalr ra, t2, 0
//
// coremark's mergesort pays this once per comparison.  The copy can go as long
// as nothing reads the register afterwards, which is checked by scanning
// forward to its first write.
//
// The neighbouring shape - `lw a5, MEM` + `mv a1, a5` collapsed into
// `lw a1, MEM` - removes one instruction and costs about 26 ticks on the ATK
// board (5970 vs 5944): the shorter compare block moves the mergesort loop
// across a fetch boundary.  It is deliberately not implemented.

func rv32FoldCallArgs(lines []string) []string {
	return rv32FoldCallArgsMode(lines, false)
}

func rv32FoldCallArgsMode(lines []string, size bool) []string {
	if os.Getenv("TOSCC_NO_CALLARG") != "" {
		return lines
	}
	out := make([]string, 0, len(lines))
	for i := 0; i < len(lines); i++ {
		if nd, ok := rv32CallThroughSourceMode(lines, i, size); ok {
			out = append(out, nd)
			i++ // drop the copy
			continue
		}
		out = append(out, lines[i])
	}
	return out
}

// rv32CallThroughSource folds `mv d, s` + `jalr x, d, 0` into `jalr x, s, 0`.
func rv32CallThroughSource(lines []string, i int) (string, bool) {
	return rv32CallThroughSourceMode(lines, i, false)
}

func rv32CallThroughSourceMode(lines []string, i int, size bool) (string, bool) {
	if i+1 >= len(lines) {
		return "", false
	}
	d, s, ok := rv32Move(lines[i])
	if !ok || !rv32VolatileReg(d) || !rv32IsReg(s) || sameReg(d, s) {
		return "", false
	}
	op, ops, ok := rv32Instr(lines, i+1)
	if !ok || op != "jalr" || len(ops) != 3 || !sameReg(ops[1], d) || ops[2] != "0" {
		return "", false
	}
	if rv32ReadsAheadMode(lines[i+2:], d, size) {
		return "", false
	}
	return "\tjalr " + ops[0] + ", " + s + ", 0", true
}
