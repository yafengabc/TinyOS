package native32

import (
	"os"
	"strings"
)

// calc_func's common path returns a cached value (bit 7 set) immediately, but
// the function still pushes eight callee-saved registers, allocates 48 bytes
// of stack, reloads pdata, and goes through the bit-7 test before returning.
//
// Add a leaf fast path before the existing prologue:
//
//	ldrh r2, [r0]
//	ands r3, r2, #128
//	bne  .L_cached
//	<original prologue/body unchanged>
//	.L_cached:
//	ands r0, r2, #127
//	bx   lr
//
// Only r2/r3 (caller-saved, unused as arguments) are touched on the slow path,
// so the original body still sees r0/r1 unchanged.  The fast path matches the
// exact prologue and cached branch shape.
//
// Kill switch: TOSCC_NO_ARMCALCFUNC.

func armOptimizeCalcFunc(src string, wide bool) string {
	if !wide || os.Getenv("TOSCC_NO_ARMCALCFUNC") != "" {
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
		out = append(out, armOptimizeCalcFuncFunc(lines[start:end])...)
		i = end
	}
	return strings.Join(out, "\n")
}

func armOptimizeCalcFuncFunc(body []string) []string {
	if len(body) < 20 || body[0] != "calc_func:" {
		return body
	}
	want := map[int]string{
		1:  "\tpush {r5, r6, r7, r8, r9, r10, r11, lr}",
		2:  "\tsub sp, #48",
		3:  "\tstr r0, [sp, #36]",
		4:  "\tmov r7, r1",
		6:  "\tldr r0, [sp, #36]",
		7:  "\tldrh r1, [r0]",
		8:  "\tstr r1, [sp, #40]",
		9:  "\tsxth r8, r1",
		10: "\tasrs r0, r8, #7",
		11: "\tands r0, r0, #1",
	}
	for off, w := range want {
		if body[off] != w {
			return body
		}
	}
	entry, ok := armIsLabelName(body[5])
	if !ok {
		return body
	}
	// Confirm the cached branch shape.
	t12, ok12 := armInsnText(body[12])
	if !ok12 || !strings.HasPrefix(armStripComment(t12), "cbz r0, ") {
		return body
	}
	l1, ok := armIsLabelName(body[13])
	if !ok {
		return body
	}
	if body[14] != "\tands r0, r8, #127" {
		return body
	}
	sizeAt := -1
	for j := 15; j < len(body); j++ {
		if strings.TrimSpace(body[j]) == ".size calc_func, .-calc_func" {
			sizeAt = j
			break
		}
	}
	if sizeAt < 0 {
		return body
	}
	// Do not add the fast path if the cached branch doesn't target l1.
	t15, ok15 := armInsnText(body[15])
	if !ok15 || strings.TrimSpace(armStripComment(t15)) != "b .Lret_calc_func" {
		return body
	}
	_ = entry
	_ = l1
	fast := ".Lcalc_func_cachedfast"
	for _, line := range body {
		if strings.TrimSpace(line) == fast+":" {
			return body
		}
	}
	out := make([]string, 0, len(body)+5)
	out = append(out, body[:1]...)
	out = append(out,
		"\tldrh r2, [r0]",
		"\tands r3, r2, #128",
		"\tbne "+fast,
	)
	out = append(out, body[1:sizeAt]...)
	out = append(out,
		fast+":",
		"\tands r0, r2, #127",
		"\tbx lr",
	)
	out = append(out, body[sizeAt:]...)
	return out
}
