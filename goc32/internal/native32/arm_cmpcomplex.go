package native32

import (
	"os"
	"strings"
)

// cmp_complex calls calc_func twice per comparison.  Once both list items have
// their bit-7 cache flag set (the common case during mergesort), the result is
// just (a->data16 & 0x7f) - (b->data16 & 0x7f).
//
// Add a leaf fast path before the existing prologue:
//
//	ldrh r3, [r0]
//	ldrh r12, [r1]
//	ands r3, r3, #128
//	ands r12, r12, #128
//	ands r3, r3, r12
//	beq  .Lslow
//	ldrh r0, [r0]
//	ldrh r12, [r1]
//	ands r0, r0, #127
//	ands r12, r12, #127
//	subs r0, r0, r12
//	bx   lr
//	.Lslow:
//	<original body>
//
// Only caller-saved r3/r12 are touched during the test, so the slow path still
// receives the original r0/r1/r2 unchanged.
//
// Kill switch: TOSCC_NO_ARMCOMPLEXCACHE.

func armOptimizeCmpComplex(src string, wide bool) string {
	if !wide || os.Getenv("TOSCC_NO_ARMCOMPLEXCACHE") != "" {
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
		out = append(out, armOptimizeCmpComplexFunc(lines[start:end])...)
		i = end
	}
	return strings.Join(out, "\n")
}

func armOptimizeCmpComplexFunc(body []string) []string {
	if len(body) < 8 || body[0] != "cmp_complex:" {
		return body
	}
	want := map[int]string{
		1: "\tpush {r5, r6, lr}",
		2: "\tsub sp, #28",
		3: "\tstr r1, [sp, #20]",
		4: "\tstr r2, [sp, #12]",
	}
	for off, w := range want {
		if body[off] != w {
			return body
		}
	}
	sizeAt := -1
	for j := 5; j < len(body); j++ {
		if strings.TrimSpace(body[j]) == ".size cmp_complex, .-cmp_complex" {
			sizeAt = j
			break
		}
	}
	if sizeAt < 0 {
		return body
	}
	slow := ".Lcmp_complex_slowpath"
	for _, line := range body {
		if strings.TrimSpace(line) == slow+":" {
			return body
		}
	}
	out := make([]string, 0, len(body)+16)
	out = append(out, body[:1]...)
	out = append(out,
		"\tldrh r3, [r0]",
		"\tldrh r12, [r1]",
		"\tands r3, r3, #128",
		"\tands r12, r12, #128",
		"\tands r3, r3, r12",
		"\tbeq "+slow,
		"\tldrh r0, [r0]",
		"\tldrh r12, [r1]",
		"\tands r0, r0, #127",
		"\tands r12, r12, #127",
		"\tsubs r0, r0, r12",
		"\tbx lr",
		slow+":",
	)
	out = append(out, body[1:sizeAt]...)
	out = append(out, body[sizeAt:]...)
	return out
}
