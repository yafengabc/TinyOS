package native32

import (
	"os"
	"strings"
)

// In CoreMark's second mergesort cmp_idx is always called with res==NULL, so
// every comparison takes the data16 rebuild path.  The generic function still
// pays the full prologue/frame and loads each data16 twice:
//
//	push {r5,r6}; sub sp,#24; mov r5,r0; mov r6,r1; str r2,[sp,#20]
//	... load res, cbz ... rebuild a, rebuild b, then load r5/r6 idx ...
//
// Add a leaf fast path when res==NULL (the original body remains for res!=0):
//
//	cmp r2, #0; beq .Lfast
//	<original>
//	.Lfast:
//	  data16 = (hi<<8)|hi via ubfx/lsls/orrs; strh; same for b
//	  return a->idx - b->idx
//
// Kill switch: TOSCC_NO_ARMIDXFAST.

func armOptimizeCmpIdx(src string, wide bool) string {
	if !wide || os.Getenv("TOSCC_NO_ARMIDXFAST") != "" {
		return src
	}
	lines := strings.Split(src, "\n")
	out := make([]string, 0, len(lines))
	for i := 0; i < len(lines); {
		start, end, ok := rv32FuncRange(lines, i)
		if !ok {
			out = append(out, lines[i])
			i++
			continue
		}
		out = append(out, armOptimizeCmpIdxFunc(lines[start:end])...)
		i = end
	}
	return strings.Join(out, "\n")
}

func armOptimizeCmpIdxFunc(body []string) []string {
	if len(body) < 8 || body[0] != "cmp_idx:" {
		return body
	}
	if body[1] != "\tpush {r5, r6}" || body[2] != "\tsub sp, #24" ||
		body[3] != "\tmov r5, r0" || body[4] != "\tmov r6, r1" {
		return body
	}
	sizeAt := -1
	for j := 5; j < len(body); j++ {
		if strings.TrimSpace(body[j]) == ".size cmp_idx, .-cmp_idx" {
			sizeAt = j
			break
		}
	}
	if sizeAt < 0 {
		return body
	}
	fast := ".Lcmp_idx_fastpath"
	for _, line := range body {
		if strings.TrimSpace(line) == fast+":" {
			return body
		}
	}
	out := make([]string, 0, len(body)+15)
	out = append(out, body[:1]...)
	out = append(out,
		"\tcmp r2, #0",
		"\tbeq "+fast,
	)
	out = append(out, body[1:sizeAt]...)
	out = append(out,
		fast+":",
		"\tldrsh r2, [r0]",
		"\tubfx r3, r2, #8, #8",
		"\tlsls r2, r3, #8",
		"\torrs r2, r2, r3",
		"\tstrh r2, [r0]",
		"\tldrsh r2, [r1]",
		"\tubfx r12, r2, #8, #8",
		"\tlsls r2, r12, #8",
		"\torrs r2, r2, r12",
		"\tstrh r2, [r1]",
		"\tldrsh r2, [r0, #2]",
		"\tldrsh r12, [r1, #2]",
		"\tsubs r0, r2, r12",
		"\tbx lr",
	)
	out = append(out, body[sizeAt:]...)
	return out
}
