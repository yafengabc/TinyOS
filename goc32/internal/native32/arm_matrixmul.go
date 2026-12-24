package native32

import (
	"os"
	"strings"
)

// matrix_mul_matrix's inner k loop recomputes both row indices and the C cell
// address on every term:
//
//	mul idx, i, N
//	adds cell, idx, j; adds cellptr, C, cell, lsl #2
//	ldr acc, [cellptr]
//	adds arow, idx, k; ldrsh a, [A, arow, lsl #1]
//	mla brow, k, N, j; ldrsh b, [B, brow, lsl #1]
//	mla acc, a, b, old; str acc, [cellptr]
//
// The emitter also duplicates this body to unroll by two and re-tests k after
// each copy.  Rewrite the loops to walk the existing pointers:
//
//   - C is visited in flat order, so advance its pointer by 4 per j;
//   - A's row pointer advances by 2*N per i and is copied to a scan pointer
//     per j, which is post-incremented by 2 per k;
//   - B's scan pointer starts at B + 2*j and advances by 2*N per k;
//   - k counts down from N (the enclosing loops guarantee N>0), so the inner
//     loop is one bottom-tested branch.
//
// The C load/store stays inside the k loop, preserving the original aliasing
// behaviour and load/store order relative to the single C store.
//
// Only the exact emitter skeleton is rewritten, and no branch outside the
// loop may enter a replaced label.
//
// Kill switch: TOSCC_NO_ARMMATRIXMUL.

func armOptimizeMatrixMul(src string, wide bool) string {
	if !wide || os.Getenv("TOSCC_NO_ARMMATRIXMUL") != "" {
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
		out = append(out, armOptimizeMatrixMulFunc(lines[start:end])...)
		i = end
	}
	return strings.Join(out, "\n")
}

func armOptimizeMatrixMulFunc(body []string) []string {
	for i := 0; i+52 < len(body); {
		rep, ok := armRewriteMatrixMulAt(body, i)
		if !ok {
			i++
			continue
		}
		out := make([]string, 0, len(body))
		out = append(out, body[:i]...)
		out = append(out, rep...)
		out = append(out, body[i+51:]...)
		body = out
		i += len(rep)
	}
	return body
}

func armRewriteMatrixMulAt(body []string, i int) ([]string, bool) {
	labelAt := func(off int) (string, bool) {
		if i+off >= len(body) {
			return "", false
		}
		return armIsLabelName(body[i+off])
	}
	insnAt := func(off int) (string, bool) {
		if i+off >= len(body) {
			return "", false
		}
		t, ok := armInsnText(body[i+off])
		if !ok {
			return "", false
		}
		return armStripComment(t), true
	}
	want := map[int]string{
		1:  "cmp r7, r6",
		4:  "movs r5, #0",
		6:  "cmp r5, r6",
		9:  "mla r12, r7, r6, r5",
		10: "movs r0, #0",
		11: "str r0, [r9, r12, lsl #2]",
		12: "movw r8, #0",
		14: "cmp r8, r6",
		17: "mul r2, r7, r6",
		18: "adds r12, r2, r5",
		19: "adds r3, r9, r12, lsl #2",
		20: "ldr r12, [r3]",
		21: "adds r4, r2, r8",
		22: "ldrsh r2, [r10, r4, lsl #1]",
		23: "mla r4, r8, r6, r5",
		24: "ldrsh r1, [r11, r4, lsl #1]",
		25: "mla r0, r2, r1, r12",
		26: "str r0, [r3]",
		27: "adds r8, r8, #1",
		28: "cmp r8, r6",
		30: "mul r2, r7, r6",
		31: "adds r12, r2, r5",
		32: "adds r3, r9, r12, lsl #2",
		33: "ldr r12, [r3]",
		34: "adds r4, r2, r8",
		35: "ldrsh r2, [r10, r4, lsl #1]",
		36: "mla r4, r8, r6, r5",
		37: "ldrsh r1, [r11, r4, lsl #1]",
		38: "mla r0, r2, r1, r12",
		39: "str r0, [r3]",
		40: "adds r8, r8, #1",
		41: "cmp r8, r6",
		44: "adds r5, r5, #1",
		45: "cmp r5, r6",
		48: "adds r7, r7, #1",
		49: "cmp r7, r6",
	}
	for off, w := range want {
		t, ok := insnAt(off)
		if !ok || t != w {
			return nil, false
		}
	}
	// Labels at the fixed skeleton positions.
	lOuter, ok := labelAt(0)
	if !ok {
		return nil, false
	}
	lIBody, ok3 := labelAt(3)
	lJBodyOld, ok8 := labelAt(8)
	_, ok13 := labelAt(13)
	lKBodyOld, ok16 := labelAt(16)
	lKExit, ok43 := labelAt(43)
	lRowDone, ok47 := labelAt(47)
	lExit, ok51 := labelAt(51)
	if !(ok3 && ok8 && ok13 && ok16 && ok43 && ok47 && ok51) {
		return nil, false
	}
	// Branch targets must connect the skeleton exactly.
	checkTarget := func(off int, target string) bool {
		t, ok := insnAt(off)
		if !ok {
			return false
		}
		f := strings.Fields(t)
		return len(f) == 2 && f[1] == target
	}
	if !checkTarget(2, lExit) || !checkTarget(7, lRowDone) ||
		!checkTarget(15, lKExit) || !checkTarget(29, lKExit) ||
		!checkTarget(42, lKBodyOld) || !checkTarget(46, lJBodyOld) ||
		!checkTarget(50, lIBody) {
		return nil, false
	}
	t2, _ := insnAt(2)
	t7, _ := insnAt(7)
	t15, _ := insnAt(15)
	t29, _ := insnAt(29)
	t42, _ := insnAt(42)
	t46, _ := insnAt(46)
	t50, _ := insnAt(50)
	if !strings.HasPrefix(t2, "bhs ") || !strings.HasPrefix(t7, "bhs ") ||
		!strings.HasPrefix(t15, "bhs ") || !strings.HasPrefix(t29, "bhs ") ||
		!strings.HasPrefix(t42, "blo ") || !strings.HasPrefix(t46, "blo ") ||
		!strings.HasPrefix(t50, "blo ") {
		return nil, false
	}
	// The loop must not be entered from outside any replaced label.
	sliceLabels := map[string]bool{lExit: true}
	for _, off := range []int{0, 3, 8, 13, 16, 43, 47} {
		n, _ := labelAt(off)
		sliceLabels[n] = true
	}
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
		if sliceLabels[target] && (j < i || j >= i+51) {
			return nil, false
		}
	}

	used := map[string]bool{}
	for _, line := range body {
		if n, ok := armIsLabelName(line); ok {
			used[n] = true
		}
	}
	fresh := func(tag string) string {
		name := lOuter + "_" + tag
		for used[name] {
			name += "x"
		}
		used[name] = true
		return name
	}
	lJBodyNew := fresh("j")
	lKBodyNew := fresh("k")

	rep := []string{
		lOuter + ":",
		"\tcmp r7, r6",
		"\tbhs " + lExit,
		"\tmovs r5, #0",
		lJBodyNew + ":",
		"\tmovs r0, #0",
		"\tstr r0, [r9]",
		"\tmov r4, r10",
		"\tadds r2, r11, r5, lsl #1",
		"\tmov r8, r6",
		lKBodyNew + ":",
		"\tldrsh r1, [r4], #2",
		"\tldrsh r3, [r2]",
		"\tadds r2, r2, r6, lsl #1",
		"\tldr r12, [r9]",
		"\tmla r0, r1, r3, r12",
		"\tstr r0, [r9]",
		"\tsubs r8, r8, #1",
		"\tbne " + lKBodyNew,
		"\tadds r9, r9, #4",
		"\tadds r5, r5, #1",
		"\tcmp r5, r6",
		"\tblo " + lJBodyNew,
		"\tadds r10, r10, r6, lsl #1",
		"\tadds r7, r7, #1",
		"\tb " + lOuter,
	}
	return rep, true
}
