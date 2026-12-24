package native32

import (
	"os"
	"strings"
)

// rv32DupJumpTail removes the jump that a hot path takes to reach the next test.
// The merge tail of core_list_mergesort ends in
//
//	bge zero, s1, .L16
//	j   .L24           # hot path, one taken jump
//
// .L24:
//
//	beqz s3, .L28
//
// .L25:
//
//	bnez s0, .L30
//
// .L28:
//
// Copying the two-instruction test into the jump site lets the hot path reach
// .L30 without the redirect, at the cost of one extra static `j` on the rare
// fallthrough:
//
//	bge zero, s1, .L16
//	beqz s3, .L28
//	bnez s0, .L30
//	j   .L28
//
// Only the jump target's straight-line prefix of up to two conditional branches
// is copied, and only when that prefix is followed by a label (so the rare path
// has somewhere to jump).  Nothing else moves.
func rv32DupJumpTail(lines []string) []string {
	if os.Getenv("TOSCC_NO_JDUP") != "" {
		return lines
	}
	labels := map[string]int{}
	for i, ln := range lines {
		if name, ok := rv32AsmLabel(strings.TrimSpace(ln)); ok {
			labels[name] = i
		}
	}
	out := make([]string, 0, len(lines)+16)
	for i := 0; i < len(lines); i++ {
		body, c, ok := rv32Body(lines[i])
		if !ok || c != "" {
			out = append(out, lines[i])
			continue
		}
		op, o := rv32Operands(body)
		if op != "j" || len(o) != 1 {
			out = append(out, lines[i])
			continue
		}
		at, ok := labels[o[0]]
		if !ok {
			out = append(out, lines[i])
			continue
		}
		var copies []string
		k := at
		for ; k < len(lines) && len(copies) < 2; k++ {
			t := strings.TrimSpace(lines[k])
			if t == "" || strings.HasPrefix(t, "#") || strings.HasPrefix(t, ".balign") {
				continue
			}
			if _, isLab := rv32AsmLabel(t); isLab {
				continue
			}
			b, cc, bok := rv32Body(lines[k])
			if !bok || cc != "" {
				break
			}
			bop, bo := rv32Operands(b)
			if !rv32IsBranch(bop) || (len(bo) != 2 && len(bo) != 3) {
				break
			}
			copies = append(copies, "\t"+b)
		}
		if len(copies) == 0 {
			out = append(out, lines[i])
			continue
		}
		fall := ""
		for ; k < len(lines); k++ {
			t := strings.TrimSpace(lines[k])
			if t == "" || strings.HasPrefix(t, "#") || strings.HasPrefix(t, ".balign") {
				continue
			}
			if name, isLab := rv32AsmLabel(t); isLab {
				fall = name
			}
			break
		}
		if fall == "" {
			out = append(out, lines[i])
			continue
		}
		out = append(out, copies...)
		out = append(out, "\tj "+fall)
	}
	return out
}
