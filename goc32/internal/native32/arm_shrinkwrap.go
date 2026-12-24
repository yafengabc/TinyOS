package native32

import (
	"fmt"
	"strings"
)

// armShrinkWrapEarlyReturn moves a function's small early-return comparison
// ahead of its prologue.  The recursive fib shape currently pays push/sub/mov
// on every call, including the base case that only returns its argument.  When
// the first block is exactly "if arg >= K goto slow; return arg", the check is
// rewritten to run on r0 before the prologue, so the base case is cmp/bcc/bx lr
// and the slow path keeps the same instructions and frame layout.
//
// Only the narrow shape emitted for a push-prologue function is rewritten:
// push {..., lr}; sub sp, #N; mov rX, r0; Lentry: cmp rX, #K; bcc Lslow;
// Lfast: mov r0, rX; b Lret; Lslow: ... and a matching add sp/pop epilogue.
func armShrinkWrapEarlyReturn(src string) string {
	lines := strings.Split(src, "\n")
	out := make([]string, 0, len(lines)+8)
	for i := 0; i < len(lines); i++ {
		if name, ok := armIsLabelName(lines[i]); ok && !strings.HasPrefix(name, ".") {
			if rep, end, ok := armShrinkWrapAt(lines, i); ok {
				out = append(out, lines[i])
				out = append(out, rep...)
				i = end
				continue
			}
		}
		out = append(out, lines[i])
	}
	return strings.Join(out, "\n")
}

func armShrinkWrapAt(lines []string, fnIdx int) ([]string, int, bool) {
	next := func(idx int) int {
		for idx++; idx < len(lines); idx++ {
			if strings.TrimSpace(lines[idx]) != "" {
				return idx
			}
		}
		return -1
	}
	pushIdx := next(fnIdx)
	if pushIdx < 0 {
		return nil, 0, false
	}
	pushText, ok := armInsnText(lines[pushIdx])
	if !ok || !strings.HasPrefix(pushText, "push {") {
		return nil, 0, false
	}
	pushRegs, ok := armRegList(pushText, "push ")
	if !ok || len(pushRegs) == 0 || pushRegs[len(pushRegs)-1] != "lr" {
		return nil, 0, false
	}

	subIdx := next(pushIdx)
	if subIdx < 0 {
		return nil, 0, false
	}
	subText, ok := armInsnText(lines[subIdx])
	if !ok || !strings.HasPrefix(subText, "sub sp, #") {
		return nil, 0, false
	}
	frame := strings.TrimPrefix(subText, "sub sp, #")

	movIdx := next(subIdx)
	if movIdx < 0 {
		return nil, 0, false
	}
	movText, ok := armInsnText(lines[movIdx])
	if !ok {
		return nil, 0, false
	}
	mf := strings.Fields(movText)
	if len(mf) != 3 || mf[0] != "mov" || mf[2] != "r0" {
		return nil, 0, false
	}
	argReg := strings.TrimSuffix(mf[1], ",")
	if argReg == "" || argReg == "r0" || mf[1] != argReg+"," {
		return nil, 0, false
	}

	entryIdx := next(movIdx)
	if entryIdx < 0 {
		return nil, 0, false
	}
	entryLabel, ok := armIsLabelName(lines[entryIdx])
	if !ok {
		return nil, 0, false
	}
	// Had to be consecutive instructions; blank lines are tolerated by next()
	// but the emitted shape has none, and flags/state require no interleaving.

	cmpIdx := next(entryIdx)
	if cmpIdx < 0 {
		return nil, 0, false
	}
	cmpText, ok := armInsnText(lines[cmpIdx])
	if !ok {
		return nil, 0, false
	}
	cf := strings.Fields(cmpText)
	if len(cf) != 3 || cf[0] != "cmp" || strings.TrimSuffix(cf[1], ",") != argReg || !strings.HasPrefix(cf[2], "#") {
		return nil, 0, false
	}
	bound := cf[2]

	brIdx := next(cmpIdx)
	if brIdx < 0 {
		return nil, 0, false
	}
	brText, ok := armInsnText(lines[brIdx])
	if !ok {
		return nil, 0, false
	}
	cc, slowLabel, ok := armSplitCondBranch(brText)
	if !ok {
		return nil, 0, false
	}

	fastIdx := next(brIdx)
	if fastIdx < 0 {
		return nil, 0, false
	}
	fastLabel, ok := armIsLabelName(lines[fastIdx])
	if !ok {
		return nil, 0, false
	}
	retMovIdx := next(fastIdx)
	if retMovIdx < 0 {
		return nil, 0, false
	}
	retMovText, ok := armInsnText(lines[retMovIdx])
	if !ok || retMovText != "mov r0, "+argReg {
		return nil, 0, false
	}
	retBrIdx := next(retMovIdx)
	if retBrIdx < 0 {
		return nil, 0, false
	}
	retBrText, ok := armInsnText(lines[retBrIdx])
	if !ok {
		return nil, 0, false
	}
	bf := strings.Fields(retBrText)
	if len(bf) != 2 || bf[0] != "b" {
		return nil, 0, false
	}
	retLabel := bf[1]

	slowIdx := next(retBrIdx)
	if slowIdx < 0 {
		return nil, 0, false
	}
	slowAt, ok := armIsLabelName(lines[slowIdx])
	if !ok || slowAt != slowLabel {
		return nil, 0, false
	}
	if armBranchTargets(lines, entryLabel) != 0 || armBranchTargets(lines, fastLabel) != 0 {
		return nil, 0, false
	}

	// Find the matching epilogue for retLabel.
	retIdx := -1
	for j := slowIdx + 1; j < len(lines); j++ {
		if name, ok := armIsLabelName(lines[j]); ok && name == retLabel {
			retIdx = j
			break
		}
	}
	if retIdx < 0 {
		return nil, 0, false
	}
	epAddIdx := next(retIdx)
	if epAddIdx < 0 {
		return nil, 0, false
	}
	epAdd, ok := armInsnText(lines[epAddIdx])
	if !ok || epAdd != "add sp, #"+frame {
		return nil, 0, false
	}
	epPopIdx := next(epAddIdx)
	if epPopIdx < 0 {
		return nil, 0, false
	}
	epPop, ok := armInsnText(lines[epPopIdx])
	if !ok || !strings.HasPrefix(epPop, "pop {") {
		return nil, 0, false
	}
	popRegs, ok := armRegList(epPop, "pop ")
	if !ok || len(popRegs) != len(pushRegs) {
		return nil, 0, false
	}
	for k := range pushRegs {
		want := pushRegs[k]
		if want == "lr" {
			want = "pc"
		}
		if popRegs[k] != want {
			return nil, 0, false
		}
	}

	// Ensure the new slow-entry label is unique.
	labels := map[string]bool{}
	for _, l := range lines {
		if n, ok := armIsLabelName(l); ok {
			labels[n] = true
		}
	}
	newLabel := ".Lshr_" + strings.TrimPrefix(entryLabel, ".")
	for n := 1; labels[newLabel]; n++ {
		newLabel = fmt.Sprintf(".Lshr_%s_%d", strings.TrimPrefix(entryLabel, "."), n)
	}

	rep := []string{
		"\tcmp r0, " + bound,
		"\t" + cc + " " + newLabel,
		"\tbx lr",
		newLabel + ":",
		"\t" + pushText,
		"\t" + subText,
		"\t" + movText,
	}
	return rep, retBrIdx, true
}

func armRegList(text, prefix string) ([]string, bool) {
	if !strings.HasPrefix(text, prefix+"{") || !strings.HasSuffix(text, "}") {
		return nil, false
	}
	body := strings.TrimSuffix(strings.TrimPrefix(text, prefix+"{"), "}")
	parts := strings.Split(body, ",")
	for i := range parts {
		parts[i] = strings.TrimSpace(parts[i])
		if parts[i] == "" {
			return nil, false
		}
	}
	return parts, true
}
