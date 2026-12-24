package native32

import (
	"os"
	"regexp"
	"strings"
)

// A linked-list merge step compares the remaining left (P/pptr) and right
// (Q/qptr, with Q>0 and qptr!=0) runs, takes one node, appends it after tail,
// and recomputes the loop condition after every node.  The emitter renders
// that condition with a chain of tests both before and after the body:
//
//	cmp P,#0; bgt body; cmp Q,#0; bgt qnz; b exit; qnz: cbnz qptr,body; b exit
//	body: cbnz P,cmp; ...take q...; b append
//	cmp: cmp Q,#0; beq take_p; cbnz qptr,call; take_p: ...; b append
//	call: ... blx; cmp; bgt take_q; ...take p...; b append; take_q: ...
//	append: cmp tail,#0; ite eq; streq E,[sp,#list]; strne E,[tail]; mov tail,E
//	cmp P,#0; bgt body; b next_cond
//
// That puts several predictable branches and repeated zero tests on the hot
// path of every merged node.  Rewrite the loop around three simpler shapes:
//
//   - a compare loop entered only while P>0, Q>0 and qptr!=0; after taking p
//     it jumps straight back (the right run is still valid) or directly to
//     take q when P reaches zero; after taking q it checks whether the right
//     run still has nodes and otherwise falls into the p drain;
//   - a p drain that emits the remaining P nodes without further condition
//     tests;
//   - a q-only path for P==0 that checks Q/qptr before each q node.
//
// Only the exact emitter skeleton is rewritten, with distinct callee-saved
// data registers, consistent frame slots, no references from outside the
// loop into its labels, and the original exit followed by `mov pptr, qptr;
// b ...` (so exit flags are dead).
//
// Kill switch: TOSCC_NO_ARMMERGELOOP.

var (
	armMergeCmpZeroRe = regexp.MustCompile(`^cmp (r(?:[0-9]|1[0-2])), #0$`)
	armMergeBgtRe     = regexp.MustCompile(`^bgt (\.L\S+)$`)
	armMergeBleRe     = regexp.MustCompile(`^ble (\.L\S+)$`)
	armMergeBeqRe     = regexp.MustCompile(`^beq (\.L\S+)$`)
	armMergeBRe       = regexp.MustCompile(`^b (\.L\S+)$`)
	armMergeCbnzRe    = regexp.MustCompile(`^cbnz (r(?:[0-9]|1[0-2])), (\.L\S+)$`)
	armMergeMovRe     = regexp.MustCompile(`^mov (r(?:[0-9]|1[0-2])), (r(?:[0-9]|1[0-2]))$`)
	armMergeLdrRe     = regexp.MustCompile(`^ldr (r(?:[0-9]|1[0-2])), \[(r(?:[0-9]|1[0-2]))\]$`)
	armMergeLdrOffRe  = regexp.MustCompile(`^ldr (r(?:[0-9]|1[0-2])), \[(r(?:[0-9]|1[0-2])), #([0-9]+)\]$`)
	armMergeSubsRe    = regexp.MustCompile(`^subs (r(?:[0-9]|1[0-2])), (r(?:[0-9]|1[0-2])), #1$`)
	armMergeSpLoadRe  = regexp.MustCompile(`^ldr (r(?:[0-9]|1[0-2])), \[sp, #([0-9]+)\]$`)
	armMergeBlxRe     = regexp.MustCompile(`^blx (r(?:[0-9]|1[0-2]))$`)
	armMergeIteEqRe   = regexp.MustCompile(`^ite eq$`)
	armMergeStrEqSpRe = regexp.MustCompile(`^streq (r(?:[0-9]|1[0-2])), \[sp, #([0-9]+)\]$`)
	armMergeStrNeRe   = regexp.MustCompile(`^strne (r(?:[0-9]|1[0-2])), \[(r(?:[0-9]|1[0-2]))\]$`)
)

func armCalleeSavedReg(reg string) bool {
	switch reg {
	case "r4", "r5", "r6", "r7", "r8", "r9", "r10", "r11":
		return true
	}
	return false
}

func armOptimizeMergeLoops(src string, wide bool) string {
	if !wide || os.Getenv("TOSCC_NO_ARMMERGELOOP") != "" {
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
		out = append(out, armOptimizeMergeFunc(lines[start:end])...)
		i = end
	}
	return strings.Join(out, "\n")
}

func armOptimizeMergeFunc(body []string) []string {
	for i := 0; i+56 < len(body); {
		rep, tailInit, tailInitLine, ok := armRewriteMergeAt(body, i)
		if !ok {
			i++
			continue
		}
		out := make([]string, 0, len(body))
		out = append(out, body[:i]...)
		out = append(out, rep...)
		out = append(out, body[i+54:]...)
		body = out
		if tailInit >= 0 && tailInit < len(body) {
			body[tailInit] = tailInitLine
		}
		i += len(rep)
	}
	return body
}

func armRewriteMergeAt(body []string, i int) ([]string, int, string, bool) {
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
		m := re.FindStringSubmatch(t)
		if m == nil {
			return nil, false
		}
		return m, true
	}

	lTop, ok := labelAt(0)
	if !ok {
		return nil, 0, "", false
	}
	lNext, ok3 := labelAt(3)
	lQNZ, ok7 := labelAt(7)
	lBody, ok10 := labelAt(10)
	_, ok12 := labelAt(12)
	lCmp, ok17 := labelAt(17)
	_, ok20 := labelAt(20)
	lPTake, ok22 := labelAt(22)
	lCall, ok27 := labelAt(27)
	_, ok35 := labelAt(35)
	lQTake, ok40 := labelAt(40)
	lAppend, ok44 := labelAt(44)
	_, ok49 := labelAt(49)
	lExit, ok54 := labelAt(54)
	if !(ok3 && ok7 && ok10 && ok12 && ok17 && ok20 && ok22 && ok27 &&
		ok35 && ok40 && ok44 && ok49 && ok54) {
		return nil, 0, "", false
	}

	m, ok := match(armMergeCmpZeroRe, 1)
	if !ok {
		return nil, 0, "", false
	}
	P := m[1]
	m, ok = match(armMergeCmpZeroRe, 4)
	if !ok {
		return nil, 0, "", false
	}
	Q := m[1]
	m, ok = match(armMergeBgtRe, 2)
	if !ok || m[1] != lBody {
		return nil, 0, "", false
	}
	m, ok = match(armMergeBgtRe, 5)
	if !ok || m[1] != lQNZ {
		return nil, 0, "", false
	}
	m, ok = match(armMergeBRe, 6)
	if !ok || m[1] != lExit {
		return nil, 0, "", false
	}
	m, ok = match(armMergeCbnzRe, 8)
	if !ok || m[2] != lBody {
		return nil, 0, "", false
	}
	qptr := m[1]
	m, ok = match(armMergeBRe, 9)
	if !ok || m[1] != lExit {
		return nil, 0, "", false
	}
	m, ok = match(armMergeCbnzRe, 11)
	if !ok || m[1] != P || m[2] != lCmp {
		return nil, 0, "", false
	}
	m, ok = match(armMergeMovRe, 13)
	if !ok || m[2] != qptr {
		return nil, 0, "", false
	}
	E := m[1]
	m, ok = match(armMergeLdrRe, 14)
	if !ok || m[1] != qptr || m[2] != qptr {
		return nil, 0, "", false
	}
	m, ok = match(armMergeSubsRe, 15)
	if !ok || m[1] != Q || m[2] != Q {
		return nil, 0, "", false
	}
	m, ok = match(armMergeBRe, 16)
	if !ok || m[1] != lAppend {
		return nil, 0, "", false
	}
	m, ok = match(armMergeCmpZeroRe, 18)
	if !ok || m[1] != Q {
		return nil, 0, "", false
	}
	m, ok = match(armMergeBeqRe, 19)
	if !ok || m[1] != lPTake {
		return nil, 0, "", false
	}
	m, ok = match(armMergeCbnzRe, 21)
	if !ok || m[1] != qptr || m[2] != lCall {
		return nil, 0, "", false
	}
	m, ok = match(armMergeMovRe, 23)
	if !ok || m[1] != E {
		return nil, 0, "", false
	}
	pptr := m[2]
	m, ok = match(armMergeLdrRe, 24)
	if !ok || m[1] != pptr || m[2] != pptr {
		return nil, 0, "", false
	}
	m, ok = match(armMergeSubsRe, 25)
	if !ok || m[1] != P || m[2] != P {
		return nil, 0, "", false
	}
	m, ok = match(armMergeBRe, 26)
	if !ok || m[1] != lAppend {
		return nil, 0, "", false
	}
	m, ok = match(armMergeLdrOffRe, 28)
	if !ok || m[1] != "r0" || m[2] != pptr {
		return nil, 0, "", false
	}
	infoOff := m[3]
	m, ok = match(armMergeLdrOffRe, 29)
	if !ok || m[1] != "r1" || m[2] != qptr || m[3] != infoOff {
		return nil, 0, "", false
	}
	m, ok = match(armMergeSpLoadRe, 30)
	if !ok || m[1] != "r2" {
		return nil, 0, "", false
	}
	resOff := m[2]
	m, ok = match(armMergeSpLoadRe, 31)
	if !ok || m[1] != "r12" {
		return nil, 0, "", false
	}
	cmpOff := m[2]
	m, ok = match(armMergeBlxRe, 32)
	if !ok || m[1] != "r12" {
		return nil, 0, "", false
	}
	m, ok = match(armMergeCmpZeroRe, 33)
	if !ok || m[1] != "r0" {
		return nil, 0, "", false
	}
	m, ok = match(armMergeBgtRe, 34)
	if !ok || m[1] != lQTake {
		return nil, 0, "", false
	}
	m, ok = match(armMergeMovRe, 36)
	if !ok || m[1] != E || m[2] != pptr {
		return nil, 0, "", false
	}
	m, ok = match(armMergeLdrRe, 37)
	if !ok || m[1] != pptr || m[2] != pptr {
		return nil, 0, "", false
	}
	m, ok = match(armMergeSubsRe, 38)
	if !ok || m[1] != P || m[2] != P {
		return nil, 0, "", false
	}
	m, ok = match(armMergeBRe, 39)
	if !ok || m[1] != lAppend {
		return nil, 0, "", false
	}
	m, ok = match(armMergeMovRe, 41)
	if !ok || m[1] != E || m[2] != qptr {
		return nil, 0, "", false
	}
	m, ok = match(armMergeLdrRe, 42)
	if !ok || m[1] != qptr || m[2] != qptr {
		return nil, 0, "", false
	}
	m, ok = match(armMergeSubsRe, 43)
	if !ok || m[1] != Q || m[2] != Q {
		return nil, 0, "", false
	}
	m, ok = match(armMergeCmpZeroRe, 45)
	if !ok {
		return nil, 0, "", false
	}
	tail := m[1]
	if _, ok = match(armMergeIteEqRe, 46); !ok {
		return nil, 0, "", false
	}
	m, ok = match(armMergeStrEqSpRe, 47)
	if !ok || m[1] != E {
		return nil, 0, "", false
	}
	listOff := m[2]
	m, ok = match(armMergeStrNeRe, 48)
	if !ok || m[1] != E || m[2] != tail {
		return nil, 0, "", false
	}
	m, ok = match(armMergeMovRe, 50)
	if !ok || m[1] != tail || m[2] != E {
		return nil, 0, "", false
	}
	m, ok = match(armMergeCmpZeroRe, 51)
	if !ok || m[1] != P {
		return nil, 0, "", false
	}
	m, ok = match(armMergeBleRe, 52)
	if !ok || m[1] != lNext {
		return nil, 0, "", false
	}
	m, ok = match(armMergeBRe, 53)
	if !ok || m[1] != lBody {
		return nil, 0, "", false
	}

	// The exit follows the loop skeleton.  It must be the real merge exit
	// (`p = q;`), not another consumer of the condition flags.
	t55, ok := insnAt(55)
	if !ok || t55 != "mov "+pptr+", "+qptr {
		return nil, 0, "", false
	}
	if _, ok = match(armMergeBRe, 56); !ok {
		return nil, 0, "", false
	}

	// The data registers must stay live across the indirect comparator call
	// and must not alias each other.
	regs := []string{P, Q, pptr, qptr, tail, E}
	seen := map[string]bool{}
	for _, r := range regs {
		if !armCalleeSavedReg(r) || seen[r] {
			return nil, 0, "", false
		}
		seen[r] = true
	}

	// No branch outside the loop may enter any of the replaced labels or the
	// exit (flags at the exit differ, so the exit is internal-only).
	sliceLabels := map[string]bool{lExit: true}
	for _, off := range []int{0, 3, 7, 10, 12, 17, 20, 22, 27, 35, 40, 44, 49} {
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
		if sliceLabels[target] && (j < i || j >= i+54) {
			return nil, 0, "", false
		}
	}

	used := map[string]bool{}
	for _, line := range body {
		if n, ok := armIsLabelName(line); ok {
			used[n] = true
		}
	}
	fresh := func(tag string) string {
		name := lTop + "_" + tag
		for used[name] {
			name += "x"
		}
		used[name] = true
		return name
	}
	lCmpNew := fresh("cmp")
	lTakeQ := fresh("takeq")
	lDrainP := fresh("drainp")
	lPZero := fresh("pzero")

	sp := func(off string) string { return "[sp, #" + off + "]" }
	appendLines := func() []string {
		return []string{
			"\tstr " + E + ", [" + tail + "]",
			"\tmov " + tail + ", " + E,
		}
	}
	rep := []string{
		lTop + ":",
		"\tcmp " + P + ", #0",
		"\tbeq " + lPZero,
		"\tcmp " + Q + ", #0",
		"\tbeq " + lDrainP,
		"\tcmp " + qptr + ", #0",
		"\tbeq " + lDrainP,
		lCmpNew + ":",
		"\tldr r0, [" + pptr + ", #" + infoOff + "]",
		"\tldr r1, [" + qptr + ", #" + infoOff + "]",
		"\tldr r2, " + sp(resOff),
		"\tldr r12, " + sp(cmpOff),
		"\tblx r12",
		"\tcmp r0, #0",
		"\tbgt " + lTakeQ,
	}
	rep = append(rep, "\tmov "+E+", "+pptr, "\tldr "+pptr+", ["+pptr+"]", "\tsubs "+P+", "+P+", #1")
	rep = append(rep, appendLines()...)
	rep = append(rep,
		"\tcmp "+P+", #0",
		"\tbeq "+lTakeQ,
		"\tb "+lCmpNew,
		lTakeQ+":",
		"\tmov "+E+", "+qptr,
		"\tldr "+qptr+", ["+qptr+"]",
		"\tsubs "+Q+", "+Q+", #1",
	)
	rep = append(rep, appendLines()...)
	rep = append(rep,
		"\tcmp "+P+", #0",
		"\tbeq "+lPZero,
		"\tcmp "+Q+", #0",
		"\tbeq "+lDrainP,
		"\tcmp "+qptr+", #0",
		"\tbeq "+lDrainP,
		"\tb "+lCmpNew,
		lPZero+":",
		"\tcmp "+Q+", #0",
		"\tbeq "+lExit,
		"\tcmp "+qptr+", #0",
		"\tbeq "+lExit,
		"\tb "+lTakeQ,
		lDrainP+":",
		"\tmov "+E+", "+pptr,
		"\tldr "+pptr+", ["+pptr+"]",
		"\tsubs "+P+", "+P+", #1",
	)
	rep = append(rep, appendLines()...)
	rep = append(rep,
		"\tcmp "+P+", #0",
		"\tbne "+lDrainP,
		"\tb "+lExit,
	)
	tailInitIdx := -1
	initWant := "\tmovw " + tail + ", #0"
	for j, line := range body {
		if line == initWant {
			if tailInitIdx >= 0 || j >= i {
				return nil, 0, "", false
			}
			tailInitIdx = j
		}
	}
	if tailInitIdx < 0 {
		return nil, 0, "", false
	}
	return rep, tailInitIdx, "\tadd " + tail + ", sp, #" + listOff, true
}
