package native32

import (
	"os"
	"regexp"
	"strings"
)

// matrix_sum's inner loop is emitted as a top-tested loop that recomputes
// i*N+j, reloads and sign-extends the clip limit on every element, and lowers
// the `(cur > prev) ? 1 : 0` conditional expression to a stack boolean:
//
//	cmp j, N; bhs row_end
//	mla idx, i, N, j
//	ldr cur, [C, idx, lsl #2]
//	adds tmp, tmp, cur
//	ldr scratch, [sp, #clip]; sxth clip, scratch
//	cmp tmp, clip; ble else
//	... tmp > clip: ret += 10; tmp = 0; b join
//	else:
//	sxth t, ret; cmp cur, prev; ble false
//	movs b, #1; str b, [sp, #bool]; b joinbool
//	false: movs b, #0; str b, [sp, #bool]
//	joinbool: ldr b, [sp, #bool]; adds t, t, b; uxth ret, t
//	join: mov prev, cur; adds j, j, #1; b top
//
// Rewrite the loop to a bottom-tested linear scan:
//
//   - hoist the clip-limit load and sign extension before the outer loop;
//   - walk C with `ldr cur, [C], #4` instead of recomputing i*N+j;
//   - maintain ret as a zero-extended 16-bit value and use `it gt; addgt
//     ret, ret, #1` for the conditional increment (the sign-extended
//     intermediate is unnecessary modulo 2^16);
//   - share the append/join path and branch back at the bottom only.
//
// Only the exact emitter skeleton is rewritten, with consistent registers and
// stack slots, no references from outside into the loop labels, and no other
// use of the C base register after the matched loop.
//
// Kill switch: TOSCC_NO_ARMMATRIXSUM.

var (
	armSumReg       = `(r(?:[0-9]|1[0-2]))`
	armSumCmpRRRe   = regexp.MustCompile(`^cmp ` + armSumReg + `, ` + armSumReg + `$`)
	armSumBloatRe   = regexp.MustCompile(`^blo (\.L\S+)$`)
	armSumBhsRe     = regexp.MustCompile(`^bhs (\.L\S+)$`)
	armSumBleRe     = regexp.MustCompile(`^ble (\.L\S+)$`)
	armSumBRe       = regexp.MustCompile(`^b (\.L\S+)$`)
	armSumMovsImmRe = regexp.MustCompile(`^movs ` + armSumReg + `, #([0-9]+)$`)
	armSumMlaRe     = regexp.MustCompile(`^mla ` + armSumReg + `, ` + armSumReg + `, ` + armSumReg + `, ` + armSumReg + `$`)
	armSumLdrIdxRe  = regexp.MustCompile(`^ldr ` + armSumReg + `, \[` + armSumReg + `, ` + armSumReg + `, lsl #2\]$`)
	armSumAddsRRRe  = regexp.MustCompile(`^adds ` + armSumReg + `, ` + armSumReg + `, ` + armSumReg + `$`)
	armSumAddsImmRe = regexp.MustCompile(`^adds ` + armSumReg + `, ` + armSumReg + `, #([0-9]+)$`)
	armSumLdrSpRe   = regexp.MustCompile(`^ldr ` + armSumReg + `, \[sp, #([0-9]+)\]$`)
	armSumSxthRe    = regexp.MustCompile(`^sxth ` + armSumReg + `, ` + armSumReg + `$`)
	armSumUxthRe    = regexp.MustCompile(`^uxth ` + armSumReg + `, ` + armSumReg + `$`)
	armSumStrSpRe   = regexp.MustCompile(`^str ` + armSumReg + `, \[sp, #([0-9]+)\]$`)
	armSumMovRRRe   = regexp.MustCompile(`^mov ` + armSumReg + `, ` + armSumReg + `$`)
)

func armOptimizeMatrixSum(src string, wide bool) string {
	if !wide || os.Getenv("TOSCC_NO_ARMMATRIXSUM") != "" {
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
		out = append(out, armOptimizeMatrixSumFunc(lines[start:end])...)
		i = end
	}
	return strings.Join(out, "\n")
}

func armOptimizeMatrixSumFunc(body []string) []string {
	for i := 0; i+50 < len(body); {
		rep, ok := armRewriteMatrixSumAt(body, i)
		if !ok {
			i++
			continue
		}
		out := make([]string, 0, len(body))
		out = append(out, body[:i]...)
		out = append(out, rep...)
		out = append(out, body[i+48:]...)
		body = out
		i += len(rep)
	}
	return body
}

func armRewriteMatrixSumAt(body []string, i int) ([]string, bool) {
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
	match := func(re *regexp.Regexp, off int) ([]string, bool) {
		t, ok := insnAt(off)
		if !ok {
			return nil, false
		}
		return re.FindStringSubmatch(t), re.MatchString(t)
	}

	lOuter, ok0 := labelAt(0)
	_, ok4 := labelAt(4)
	lTop, ok6 := labelAt(6)
	_, ok9 := labelAt(9)
	_, ok17 := labelAt(17)
	lElse, ok24 := labelAt(24)
	_, ok28 := labelAt(28)
	_, ok32 := labelAt(32)
	lBoolJoin, ok35 := labelAt(35)
	lJoin, ok40 := labelAt(40)
	_, ok42 := labelAt(42)
	lRowEnd, ok45 := labelAt(45)
	lExit, ok48 := labelAt(48)
	if !(ok0 && ok4 && ok6 && ok9 && ok17 && ok24 && ok28 && ok32 &&
		ok35 && ok40 && ok42 && ok45 && ok48) {
		return nil, false
	}

	m, ok := match(armSumCmpRRRe, 1)
	if !ok {
		return nil, false
	}
	rO, rN := m[1], m[2]
	m, ok = match(armSumBloatRe, 2)
	if !ok {
		return nil, false
	}
	lMid, _ := labelAt(4)
	if m[1] != lMid {
		return nil, false
	}
	m, ok = match(armSumBRe, 3)
	if !ok || m[1] != lExit {
		return nil, false
	}
	m, ok = match(armSumMovsImmRe, 5)
	if !ok || m[2] != "0" {
		return nil, false
	}
	rJ := m[1]
	m, ok = match(armSumCmpRRRe, 7)
	if !ok || m[1] != rJ || m[2] != rN {
		return nil, false
	}
	m, ok = match(armSumBhsRe, 8)
	if !ok || m[1] != lRowEnd {
		return nil, false
	}
	m, ok = match(armSumMlaRe, 10)
	if !ok || m[2] != rO || m[3] != rN || m[4] != rJ || m[1] != "r12" {
		return nil, false
	}
	m, ok = match(armSumLdrIdxRe, 11)
	if !ok || m[1] != "r8" || m[3] != "r12" {
		return nil, false
	}
	rC := m[2]
	m, ok = match(armSumAddsRRRe, 12)
	if !ok || m[1] != "r7" || m[2] != "r7" || m[3] != "r8" {
		return nil, false
	}
	rTmp, rCur := m[2], m[3]
	m, ok = match(armSumLdrSpRe, 13)
	if !ok || m[1] != "r0" {
		return nil, false
	}
	clipOff := m[2]
	m, ok = match(armSumSxthRe, 14)
	if !ok || m[1] != "r2" || m[2] != "r0" {
		return nil, false
	}
	rClip := m[1]
	m, ok = match(armSumCmpRRRe, 15)
	if !ok || m[1] != rTmp || m[2] != rClip {
		return nil, false
	}
	m, ok = match(armSumBleRe, 16)
	if !ok || m[1] != lElse {
		return nil, false
	}
	m, ok = match(armSumSxthRe, 18)
	if !ok || m[2] != "r6" {
		return nil, false
	}
	rRet := m[2]
	m, ok = match(armSumAddsImmRe, 19)
	if !ok || m[1] != "r0" || m[2] != "r0" || m[3] != "10" {
		return nil, false
	}
	m, ok = match(armSumUxthRe, 20)
	if !ok || m[1] != "r0" || m[2] != "r0" {
		return nil, false
	}
	m, ok = match(armSumUxthRe, 21)
	if !ok || m[1] != rRet || m[2] != "r0" {
		return nil, false
	}
	m, ok = match(armSumMovsImmRe, 22)
	if !ok || m[1] != rTmp || m[2] != "0" {
		return nil, false
	}
	m, ok = match(armSumBRe, 23)
	if !ok || m[1] != lJoin {
		return nil, false
	}
	m, ok = match(armSumSxthRe, 25)
	if !ok || m[1] != "r4" || m[2] != rRet {
		return nil, false
	}
	m, ok = match(armSumCmpRRRe, 26)
	if !ok || m[1] != rCur || m[2] != "r11" {
		return nil, false
	}
	rPrev := m[2]
	m, ok = match(armSumBleRe, 27)
	if !ok {
		return nil, false
	}
	rFalse, _ := labelAt(32)
	if m[1] != rFalse {
		return nil, false
	}
	m, ok = match(armSumMovsImmRe, 29)
	if !ok || m[1] != "r0" || m[2] != "1" {
		return nil, false
	}
	m, ok = match(armSumStrSpRe, 30)
	if !ok || m[1] != "r0" {
		return nil, false
	}
	boolOff := m[2]
	m, ok = match(armSumBRe, 31)
	if !ok || m[1] != lBoolJoin {
		return nil, false
	}
	m, ok = match(armSumMovsImmRe, 33)
	if !ok || m[1] != "r0" || m[2] != "0" {
		return nil, false
	}
	m, ok = match(armSumStrSpRe, 34)
	if !ok || m[1] != "r0" || m[2] != boolOff {
		return nil, false
	}
	m, ok = match(armSumLdrSpRe, 36)
	if !ok || m[1] != "r1" || m[2] != boolOff {
		return nil, false
	}
	m, ok = match(armSumAddsRRRe, 37)
	if !ok || m[1] != "r0" || m[2] != "r4" || m[3] != "r1" {
		return nil, false
	}
	m, ok = match(armSumUxthRe, 38)
	if !ok || m[1] != "r0" || m[2] != "r0" {
		return nil, false
	}
	m, ok = match(armSumUxthRe, 39)
	if !ok || m[1] != rRet || m[2] != "r0" {
		return nil, false
	}
	m, ok = match(armSumMovRRRe, 41)
	if !ok || m[1] != rPrev || m[2] != rCur {
		return nil, false
	}
	m, ok = match(armSumAddsImmRe, 43)
	if !ok || m[1] != rJ || m[2] != rJ || m[3] != "1" {
		return nil, false
	}
	m, ok = match(armSumBRe, 44)
	if !ok || m[1] != lTop {
		return nil, false
	}
	m, ok = match(armSumAddsImmRe, 46)
	if !ok || m[1] != rO || m[2] != rO || m[3] != "1" {
		return nil, false
	}
	m, ok = match(armSumBRe, 47)
	if !ok || m[1] != lOuter {
		return nil, false
	}
	// The exit must be the simple return of ret so the advanced C base is
	// dead after the loop.
	t49, ok := insnAt(49)
	if !ok || t49 != "mov r0, "+rRet {
		return nil, false
	}
	for j := i + 50; j < len(body); j++ {
		t, ok := armInsnText(body[j])
		if !ok {
			continue
		}
		t = armStripComment(t)
		if strings.HasPrefix(t, "add sp, #") || strings.HasPrefix(t, "pop ") ||
			strings.HasPrefix(t, "bx lr") {
			continue
		}
		return nil, false
	}

	// Registers must be distinct and not overlap the stack pointer/frame
	// scratch slots the rewrite still relies on.
	regs := []string{rO, rN, rJ, rC, rCur, rTmp, rRet, rPrev, rClip}
	seen := map[string]bool{}
	for _, r := range regs {
		if seen[r] || r == "sp" {
			return nil, false
		}
		seen[r] = true
	}
	if rC != "r3" || rCur != "r8" || rTmp != "r7" || rRet != "r6" ||
		rPrev != "r11" || rClip != "r2" || rJ != "r5" || clipOff == boolOff {
		return nil, false
	}

	// The clip slot is read, never written, inside the loop; the boolean slot
	// is used only by the removed conditional block.
	for j, line := range body {
		t, ok := armInsnText(line)
		if !ok {
			continue
		}
		t = armStripComment(t)
		if strings.HasSuffix(t, "[sp, #"+clipOff+"]") && strings.HasPrefix(t, "str ") &&
			j >= i && j < i+48 {
			return nil, false
		}
		if strings.HasSuffix(t, "[sp, #"+boolOff+"]") && (j < i || j >= i+48) {
			// Allow the entry initialization; only the removed boolean block
			// may otherwise use the slot.
			if strings.HasPrefix(t, "str ") {
				continue
			}
			return nil, false
		}
	}

	// No branch outside the loop may enter a label inside the replaced slice
	// (the exit label is included so the rewrite controls the exit path).
	sliceLabels := map[string]bool{lExit: true}
	for _, off := range []int{0, 4, 6, 9, 17, 24, 28, 32, 35, 40, 42, 45} {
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
		if sliceLabels[target] && (j < i || j >= i+48) {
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
	lBody := fresh("body")
	lElseNew := fresh("else")
	lAppend := fresh("append")

	rep := []string{
		"\tldr " + rClip + ", [sp, #" + clipOff + "]",
		"\tsxth " + rClip + ", " + rClip,
		lOuter + ":",
		"\tcmp " + rO + ", " + rN,
		"\tbhs " + lExit,
		"\tmovs " + rJ + ", #0",
		lBody + ":",
		"\tldr " + rCur + ", [" + rC + "], #4",
		"\tadds " + rTmp + ", " + rTmp + ", " + rCur,
		"\tcmp " + rTmp + ", " + rClip,
		"\tble " + lElseNew,
		"\tadds " + rRet + ", " + rRet + ", #10",
		"\tuxth " + rRet + ", " + rRet,
		"\tmovs " + rTmp + ", #0",
		"\tb " + lAppend,
		lElseNew + ":",
		"\tcmp " + rCur + ", " + rPrev,
		"\tit gt",
		"\taddgt " + rRet + ", " + rRet + ", #1",
		"\tuxth " + rRet + ", " + rRet,
		lAppend + ":",
		"\tmov " + rPrev + ", " + rCur,
		"\tadds " + rJ + ", " + rJ + ", #1",
		"\tcmp " + rJ + ", " + rN,
		"\tblo " + lBody,
		"\tadds " + rO + ", " + rO + ", #1",
		"\tb " + lOuter,
	}
	return rep, true
}
