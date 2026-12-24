package native32

import (
	"os"
	"sort"
	"strings"
)

// A leaf function pays for callee-saved registers it could not possibly need.
// The ARM emitter keeps locals in r5-r11 (plus r4 when the frame is small), so
// a function that never calls anything still wraps its body in
//
//	f:
//		push {r5, r6, r7, lr}
//		mov r5, r0
//		...
//		pop {r5, r6, r7, pc}
//
// while clang keeps those values in r12/r3/r2 and needs no frame at all.  A
// function that never calls anything cannot have its callee-saved registers
// observed by anyone, so each one can move to a caller-saved register the body
// never touches; the save and restore then disappear, and when nothing else is
// left in the frame the frame goes too.
//
// The pass runs on the finished text, like its RV32 twin (rv32_leafreg.go):
// register choices are already baked in, and the rewrite is local — same
// function, same instructions, different register numbers.
// armLeafPromotePool is the promotion order: caller-saved, and low enough that
// the narrow Thumb forms the body already uses (`movs rX, #imm`, `adds rX`,
// `cbz rX`) still encode after the rename.  r12 is deliberately absent: it
// cannot be the operand of `movs`/`cbz`.
var armLeafPromotePool = []string{"r3", "r2", "r1"}

func armPromoteLeafRegs(src string) string {
	if os.Getenv("TOSCC_NO_ARMLEAFREG") != "" {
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
		out = append(out, armPromoteLeafBody(lines[start:end])...)
		i = end
	}
	return strings.Join(out, "\n")
}

// armPrologueList parses `push {a, b, c}` / `push.w {...}` / `pop {...}` and
// returns the register list in written order.
func armPrologueList(body, mn1, mn2 string) ([]string, bool) {
	f := strings.Fields(body)
	if len(f) < 2 || (f[0] != mn1 && f[0] != mn2) {
		return nil, false
	}
	joined := strings.Join(f[1:], " ")
	if !strings.HasPrefix(joined, "{") || !strings.HasSuffix(joined, "}") {
		return nil, false
	}
	inner := strings.TrimSuffix(strings.TrimPrefix(joined, "{"), "}")
	var regs []string
	for _, r := range strings.Split(inner, ",") {
		if r = strings.TrimSpace(r); r != "" {
			regs = append(regs, r)
		}
	}
	return regs, len(regs) > 0
}

// armRegMentioned reports whether reg appears as a whole token in any
// instruction of body.  Whole-token matching keeps r1 from matching r10.
func armRegMentioned(body []string, reg string) bool {
	for _, line := range body {
		ib, ok := armInsnText(line)
		if !ok {
			continue
		}
		ib = armStripComment(ib)
		if idx := armTokenIndex(ib, reg); idx >= 0 {
			return true
		}
	}
	return false
}

// armTokenIndex finds reg as a whole token in s, or -1.
func armTokenIndex(s, reg string) int {
	for i := 0; i+len(reg) <= len(s); i++ {
		if s[i:i+len(reg)] != reg {
			continue
		}
		before := i == 0 || !armRegChar(s[i-1])
		after := i+len(reg) == len(s) || !armRegChar(s[i+len(reg)])
		if before && after {
			return i
		}
	}
	return -1
}

func armRegChar(c byte) bool {
	return c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c == '_'
}

// armRenameReg rewrites whole-token occurrences of from to to in one line.
func armRenameReg(line, from, to string) string {
	var b strings.Builder
	for i := 0; i < len(line); {
		if idx := armTokenIndex(line[i:], from); idx == 0 {
			b.WriteString(to)
			i += len(from)
			continue
		}
		b.WriteByte(line[i])
		i++
	}
	return b.String()
}

// armUsesStack reports whether the body still addresses sp-relative slots.  The
// frame adjust itself (`sub sp, #N` / `add sp, #N`) is not a slot use.
func armUsesStack(body []string) bool {
	for _, line := range body {
		ib, ok := armInsnText(line)
		if !ok {
			continue
		}
		ib = armStripComment(ib)
		if strings.Contains(ib, "[sp") || strings.Contains(ib, "sp]") {
			return true
		}
	}
	return false
}

func armPromoteLeafBody(body []string) []string {
	// A call would let a callee clobber whatever we rename, and a tail call can
	// leave through a register we renamed.
	for _, line := range body {
		ib, ok := armInsnText(line)
		if !ok {
			continue
		}
		if f := strings.Fields(armStripComment(ib)); len(f) > 0 && (f[0] == "bl" || f[0] == "blx") {
			return body
		}
	}
	pushAt, popAt := -1, -1
	var pushed, popped []string
	for i, line := range body {
		ib, ok := armInsnText(line)
		if !ok {
			continue
		}
		ib = armStripComment(ib)
		if regs, ok := armPrologueList(ib, "push", "push.w"); ok {
			if pushAt >= 0 {
				return body
			}
			pushAt, pushed = i, regs
		}
		if regs, ok := armPrologueList(ib, "pop", "pop.w"); ok {
			if popAt >= 0 {
				return body
			}
			popAt, popped = i, regs
		}
	}
	if pushAt < 0 || popAt < 0 || pushAt > popAt {
		return body
	}
	// A call-free function already leaves `lr` out of its push; if it is there
	// anyway, it only has to disappear with the rest.
	hasPC := false
	var saved []string
	for _, r := range pushed {
		if r == "lr" {
			continue
		}
		saved = append(saved, r)
	}
	poppedSet := map[string]bool{}
	for _, r := range popped {
		if r == "pc" {
			hasPC = true
			continue
		}
		poppedSet[r] = true
	}
	if len(saved) == 0 || len(poppedSet) != len(saved) {
		return body
	}
	for _, r := range saved {
		if !poppedSet[r] {
			return body
		}
	}
	// Two epilogue shapes exist: `pop {..., pc}`, and `pop {...}` followed by
	// `bx lr`.  In the second one the pop is redundant once nothing is saved.
	bxAt := -1
	if !hasPC {
		for j := popAt + 1; j < len(body); j++ {
			ib, ok := armInsnText(body[j])
			if !ok {
				continue
			}
			if strings.TrimSpace(armStripComment(ib)) == "bx lr" {
				bxAt = j
			}
			break
		}
		if bxAt < 0 {
			return body
		}
	}
	// Only the straight-line prologue/epilogue shape is handled: the label must
	// open the function and the push must be the first surviving instruction.
	for _, line := range body[:pushAt] {
		if _, ok := armInsnText(line); ok {
			return body
		}
	}
	// Only a function that never touches a stack slot is promoted: renaming a
	// saved register changes how many bytes the push occupies, and every `[sp,
	// #k]` in the body was computed against the old layout.
	if armUsesStack(body) {
		return body
	}
	// Pick a rename target per saved register: a caller-saved register nothing in
	// the body mentions.
	taken := map[string]bool{"sp": true, "lr": true, "pc": true}
	for _, r := range pushed {
		taken[r] = true
	}
	rename := map[string]string{}
	sorted := append([]string(nil), saved...)
	sort.Strings(sorted)
	for _, reg := range sorted {
		picked := ""
		for _, cand := range armLeafPromotePool {
			if taken[cand] || armRegMentioned(body, cand) {
				continue
			}
			picked = cand
			break
		}
		if picked == "" {
			break
		}
		taken[picked] = true
		rename[reg] = picked
	}
	if len(rename) == 0 {
		return body
	}
	if len(rename) != len(saved) {
		// A partial rename would leave the push/pop in place with a different
		// size, which the frame layout above sp does not expect, and it would
		// break the 8-byte interrupt-time alignment.  All or nothing.
		return body
	}
	out := make([]string, 0, len(body))
	names := make([]string, 0, len(rename))
	for r := range rename {
		names = append(names, r)
	}
	sort.Strings(names)
	for i, line := range body {
		switch {
		case i == pushAt:
			continue
		case i == popAt:
			if hasPC {
				// The pop carried the return; put a plain one in its place.
				out = append(out, "\tbx lr")
			}
			continue
		}
		nl := line
		for _, r := range names {
			nl = armRenameReg(nl, r, rename[r])
		}
		out = append(out, nl)
	}
	return armDropLeafFrame(out)
}

// armDropLeafFrame removes the `sub sp, #N` / `add sp, #N` pair of a frame that
// nothing addresses any more.
func armDropLeafFrame(body []string) []string {
	var subAt, addAt = -1, -1
	for i, line := range body {
		ib, ok := armInsnText(line)
		if !ok {
			continue
		}
		f := strings.Fields(armStripComment(ib))
		if len(f) < 2 {
			continue
		}
		if (f[0] == "sub" || f[0] == "subs") && strings.HasPrefix(f[1], "sp") && subAt < 0 {
			subAt = i
		}
		if (f[0] == "add" || f[0] == "adds") && strings.HasPrefix(f[1], "sp") {
			addAt = i
		}
	}
	if subAt < 0 || addAt < 0 || subAt > addAt {
		return body
	}
	out := make([]string, 0, len(body))
	for i, line := range body {
		if i == subAt || i == addAt {
			continue
		}
		out = append(out, line)
	}
	return out
}
