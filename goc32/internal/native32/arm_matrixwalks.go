package native32

import (
	"os"
	"regexp"
	"strings"
)

// The remaining matrix loops still recompute i*N+j with `mla` and test the
// column counter twice per element.  Rewrite them to pointer walks:
//
//   - matrix_mul_const: A advances by 2 and C by 4 per element; value sign
//     extension is hoisted once before the outer loop;
//   - matrix_add_const: A advances via post-index `strh [A], #2`, and the
//     signed val is hoisted into the already saved r9;
//   - matrix_mul_vect: C row pointer advances by 4 per row, A advances by 2
//     per term, B is rescanned from its base with a post-increment pointer,
//     and the inner loop is one bottom-tested countdown.
//
// C/A/B load-store order is unchanged per element, and the rewrite rejects any
// branch from outside the matched loop.
//
// Kill switch: TOSCC_NO_ARMMATRIXWALK.

var (
	armMWBhsRe = regexp.MustCompile(`^bhs (\.L\S+)$`)
	armMWBloRe = regexp.MustCompile(`^blo (\.L\S+)$`)
	armMWBRe   = regexp.MustCompile(`^b (\.L\S+)$`)
)

func armOptimizeMatrixWalks(src string, wide bool) string {
	if !wide || os.Getenv("TOSCC_NO_ARMMATRIXWALK") != "" {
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
		out = append(out, armOptimizeMatrixWalkFunc(lines[start:end])...)
		i = end
	}
	return strings.Join(out, "\n")
}

func armMWInsn(body []string, off int) (string, bool) {
	if off < 0 || off >= len(body) {
		return "", false
	}
	t, ok := armInsnText(body[off])
	if !ok {
		return "", false
	}
	return armStripComment(t), true
}

func armMWCheck(body []string, i int, want map[int]string) bool {
	for off, w := range want {
		t, ok := armMWInsn(body, i+off)
		if !ok || t != w {
			return false
		}
	}
	return true
}

func armMWTarget(body []string, i, off int, re *regexp.Regexp) (string, bool) {
	t, ok := armMWInsn(body, i+off)
	if !ok {
		return "", false
	}
	m := re.FindStringSubmatch(t)
	if m == nil {
		return "", false
	}
	return m[1], true
}

func armMWLabel(body []string, i, off int) (string, bool) {
	if i+off >= len(body) {
		return "", false
	}
	return armIsLabelName(body[i+off])
}

func armMWNoExternal(body []string, i, n int, labels map[string]bool) bool {
	for j, line := range body {
		t, ok := armInsnText(line)
		if !ok {
			continue
		}
		f := strings.Fields(armStripComment(t))
		if len(f) < 2 {
			continue
		}
		if f[0] != "b" && !armCondMnemonics[f[0]] && f[0] != "cbz" && f[0] != "cbnz" {
			continue
		}
		target := f[len(f)-1]
		if labels[target] && (j < i || j >= i+n) {
			return false
		}
	}
	return true
}

func armOptimizeMatrixWalkFunc(body []string) []string {
	for i := 0; i < len(body); {
		rep, consume, ok := armRewriteMulConst(body, i)
		if !ok {
			rep, consume, ok = armRewriteAddConst(body, i)
		}
		if !ok {
			rep, consume, ok = armRewriteMulVect(body, i)
		}
		if !ok {
			i++
			continue
		}
		out := make([]string, 0, len(body)-consume+len(rep))
		out = append(out, body[:i]...)
		out = append(out, rep...)
		out = append(out, body[i+consume:]...)
		body = out
		i += len(rep)
	}
	return body
}

func armRewriteMulConst(body []string, i int) ([]string, int, bool) {
	const n = 45
	if i+n >= len(body) {
		return nil, 0, false
	}
	lOuter, ok := armMWLabel(body, i, 0)
	if !ok {
		return nil, 0, false
	}
	lL2, ok3 := armMWLabel(body, i, 3)
	lL5, ok5 := armMWLabel(body, i, 5)
	lL6, ok6 := armMWLabel(body, i, 8)
	lL3, ok41 := armMWLabel(body, i, 41)
	lExit, okE := armMWLabel(body, i, 45)
	if !(ok3 && ok5 && ok6 && ok41 && okE) {
		return nil, 0, false
	}
	want := map[int]string{
		1: "cmp r6, r7", 4: "movs r5, #0", 6: "cmp r5, r7",
		42: "adds r6, r6, #1", 43: "cmp r6, r7",
	}
	for base := 9; base <= 33; base += 8 {
		if armMWCheck(body, i, map[int]string{
			base + 0: "mla r12, r6, r7, r5",
			base + 1: "ldrsh r3, [r9, r12, lsl #1]",
			base + 2: "sxth r11, r10",
			base + 3: "mul r0, r3, r11",
			base + 4: "str r0, [r8, r12, lsl #2]",
			base + 5: "adds r5, r5, #1",
			base + 6: "cmp r5, r7",
		}) == false {
			return nil, 0, false
		}
	}
	if !armMWCheck(body, i, want) {
		return nil, 0, false
	}
	t2, ok2 := armMWTarget(body, i, 2, armMWBhsRe)
	t7, ok7 := armMWTarget(body, i, 7, armMWBhsRe)
	t16, ok16 := armMWTarget(body, i, 16, armMWBhsRe)
	t24, ok24 := armMWTarget(body, i, 24, armMWBhsRe)
	t32, ok32 := armMWTarget(body, i, 32, armMWBhsRe)
	t40, ok40 := armMWTarget(body, i, 40, armMWBloRe)
	t44, ok44 := armMWTarget(body, i, 44, armMWBloRe)
	if !(ok2 && ok7 && ok16 && ok24 && ok32 && ok40 && ok44) ||
		t2 != lExit || t7 != lL3 || t16 != lL3 || t24 != lL3 || t32 != lL3 ||
		t40 != lL6 || t44 != lL2 {
		return nil, 0, false
	}
	labels := map[string]bool{lOuter: true, lL2: true, lL5: true, lL6: true, lL3: true}
	if !armMWNoExternal(body, i, n, labels) {
		return nil, 0, false
	}
	rep := []string{
		"\tsxth r11, r10",
		lOuter + ":",
		"\tcmp r6, r7",
		"\tbhs " + lExit,
		"\tmov r5, r7",
		lL6 + ":",
		"\tldrsh r3, [r9], #2",
		"\tmul r0, r3, r11",
		"\tstr r0, [r8], #4",
		"\tsubs r5, r5, #1",
		"\tbne " + lL6,
		"\tadds r6, r6, #1",
		"\tb " + lOuter,
	}
	return rep, n, true
}

func armRewriteAddConst(body []string, i int) ([]string, int, bool) {
	const n = 33
	if i+n >= len(body) {
		return nil, 0, false
	}
	lOuter, ok := armMWLabel(body, i, 0)
	if !ok {
		return nil, 0, false
	}
	lL2, ok3 := armMWLabel(body, i, 3)
	lL5, ok5 := armMWLabel(body, i, 5)
	lL6, ok6 := armMWLabel(body, i, 8)
	lL3, ok29 := armMWLabel(body, i, 29)
	lExit, okE := armMWLabel(body, i, 33)
	if !(ok3 && ok5 && ok6 && ok29 && okE) {
		return nil, 0, false
	}
	if !armMWCheck(body, i, map[int]string{
		1: "cmp r6, r7", 4: "movs r5, #0", 6: "cmp r5, r7",
		30: "adds r6, r6, #1", 31: "cmp r6, r7",
	}) {
		return nil, 0, false
	}
	for base := 9; base <= 19; base += 10 {
		if !armMWCheck(body, i, map[int]string{
			base + 0: "mla r12, r6, r7, r5",
			base + 1: "adds r2, r8, r12, lsl #1",
			base + 2: "ldrsh r12, [r2]",
			base + 3: "sxth r0, r9",
			base + 4: "adds r0, r12, r0",
			base + 5: "uxth r0, r0",
			base + 6: "strh r0, [r2]",
			base + 7: "adds r5, r5, #1",
			base + 8: "cmp r5, r7",
		}) {
			return nil, 0, false
		}
	}
	t2, ok2 := armMWTarget(body, i, 2, armMWBhsRe)
	t7, ok7 := armMWTarget(body, i, 7, armMWBhsRe)
	t18, ok18 := armMWTarget(body, i, 18, armMWBhsRe)
	t28, ok28 := armMWTarget(body, i, 28, armMWBloRe)
	t32, ok32 := armMWTarget(body, i, 32, armMWBloRe)
	if !(ok2 && ok7 && ok18 && ok28 && ok32) ||
		t2 != lExit || t7 != lL3 || t18 != lL3 || t28 != lL6 || t32 != lL2 {
		return nil, 0, false
	}
	labels := map[string]bool{lOuter: true, lL2: true, lL5: true, lL6: true, lL3: true}
	if !armMWNoExternal(body, i, n, labels) {
		return nil, 0, false
	}
	rep := []string{
		"\tsxth r9, r9",
		lOuter + ":",
		"\tcmp r6, r7",
		"\tbhs " + lExit,
		"\tmov r5, r7",
		lL6 + ":",
		"\tldrsh r3, [r8]",
		"\tadds r0, r3, r9",
		"\tstrh r0, [r8], #2",
		"\tsubs r5, r5, #1",
		"\tbne " + lL6,
		"\tadds r6, r6, #1",
		"\tb " + lOuter,
	}
	return rep, n, true
}

func armRewriteMulVect(body []string, i int) ([]string, int, bool) {
	const n = 34
	if i+n >= len(body) {
		return nil, 0, false
	}
	lOuter, ok := armMWLabel(body, i, 0)
	if !ok {
		return nil, 0, false
	}
	lL2, ok3 := armMWLabel(body, i, 3)
	lL5, ok5 := armMWLabel(body, i, 7)
	lL6, ok6 := armMWLabel(body, i, 11)
	lL3, ok30 := armMWLabel(body, i, 30)
	lExit, okE := armMWLabel(body, i, 34)
	if !(ok3 && ok5 && ok6 && ok30 && okE) {
		return nil, 0, false
	}
	if !armMWCheck(body, i, map[int]string{
		1: "cmp r5, r7", 4: "movs r0, #0", 5: "str r0, [r8, r5, lsl #2]",
		6: "movs r6, #0", 8: "cmp r6, r7", 10: "adds r2, r8, r5, lsl #2",
		31: "adds r5, r5, #1", 32: "cmp r5, r7",
	}) {
		return nil, 0, false
	}
	for base := 12; base <= 21; base += 9 {
		if !armMWCheck(body, i, map[int]string{
			base + 0: "ldr r12, [r2]",
			base + 1: "mla r11, r5, r7, r6",
			base + 2: "ldrsh r3, [r9, r11, lsl #1]",
			base + 3: "ldrsh r11, [r10, r6, lsl #1]",
			base + 4: "mla r0, r3, r11, r12",
			base + 5: "str r0, [r2]",
			base + 6: "adds r6, r6, #1",
			base + 7: "cmp r6, r7",
		}) {
			return nil, 0, false
		}
	}
	t2, ok2 := armMWTarget(body, i, 2, armMWBhsRe)
	t9, ok9 := armMWTarget(body, i, 9, armMWBhsRe)
	t20, ok20 := armMWTarget(body, i, 20, armMWBhsRe)
	t29, ok29 := armMWTarget(body, i, 29, armMWBloRe)
	t33, ok33 := armMWTarget(body, i, 33, armMWBloRe)
	if !(ok2 && ok9 && ok20 && ok29 && ok33) ||
		t2 != lExit || t9 != lL3 || t20 != lL3 || t29 != lL6 || t33 != lL2 {
		return nil, 0, false
	}
	labels := map[string]bool{lOuter: true, lL2: true, lL5: true, lL6: true, lL3: true}
	if !armMWNoExternal(body, i, n, labels) {
		return nil, 0, false
	}
	rep := []string{
		lOuter + ":",
		"\tcmp r5, r7",
		"\tbhs " + lExit,
		"\tmovs r0, #0",
		"\tstr r0, [r8]",
		"\tmov r2, r10",
		"\tmov r6, r7",
		lL6 + ":",
		"\tldr r12, [r8]",
		"\tldrsh r3, [r9], #2",
		"\tldrsh r11, [r2], #2",
		"\tmla r0, r3, r11, r12",
		"\tstr r0, [r8]",
		"\tsubs r6, r6, #1",
		"\tbne " + lL6,
		"\tadds r8, r8, #4",
		"\tadds r5, r5, #1",
		"\tb " + lOuter,
	}
	return rep, n, true
}
