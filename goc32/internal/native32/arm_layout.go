package native32

import "strings"

// Layout passes over the emitted Thumb text.  Both only run on Thumb-2 wide
// targets, where a branch can reach any point in the function, so moving a
// block never needs a new trampoline.

var armCondMnemonics = map[string]bool{
	"beq": true, "bne": true, "bcs": true, "bhs": true, "bcc": true, "blo": true,
	"bmi": true, "bpl": true, "bvs": true, "bvc": true, "bhi": true, "bls": true,
	"bge": true, "blt": true, "bgt": true, "ble": true,
}

func armIsLabelName(line string) (string, bool) {
	if line == "" || line[0] == '\t' || line[0] == ' ' {
		return "", false
	}
	s := strings.TrimSpace(line)
	if !strings.HasSuffix(s, ":") {
		return "", false
	}
	name := strings.TrimSuffix(s, ":")
	if name == "" || strings.ContainsAny(name, " \t,\"") {
		return "", false
	}
	return name, true
}

// armInsnText returns the instruction text of a tab-indented, non-directive
// line.
func armInsnText(line string) (string, bool) {
	if !strings.HasPrefix(line, "\t") {
		return "", false
	}
	b := strings.TrimSpace(line)
	if b == "" || strings.HasPrefix(b, ".") || strings.HasPrefix(b, "@") {
		return "", false
	}
	return b, true
}

func armSplitCondBranch(body string) (mn, target string, ok bool) {
	f := strings.Fields(body)
	if len(f) != 2 || !armCondMnemonics[f[0]] {
		return "", "", false
	}
	return f[0], f[1], true
}

func armSplitBranch(body string) (mn, target string, ok bool) {
	f := strings.Fields(body)
	if len(f) != 2 {
		return "", "", false
	}
	if f[0] == "b" || armCondMnemonics[f[0]] {
		return f[0], f[1], true
	}
	return "", "", false
}

func armBlockEndsFlow(body string) bool {
	f := strings.Fields(body)
	if len(f) == 0 {
		return true
	}
	switch f[0] {
	case "b", "bx", "blx":
		return true
	case "pop":
		return strings.Contains(body, "pc")
	case "mov":
		return len(f) >= 2 && strings.TrimSuffix(f[1], ",") == "pc"
	}
	return armCondMnemonics[f[0]]
}

// armBranchTargets counts references to label from branches and .word
// directives.
func armBranchTargets(lines []string, label string) int {
	n := 0
	for _, line := range lines {
		body := strings.TrimSpace(line)
		if f := strings.Fields(body); len(f) == 2 &&
			(f[0] == "b" || armCondMnemonics[f[0]] || f[0] == ".word") && f[1] == label {
			n++
		}
		if lab, _, ok := armTbhTarget(line); ok && lab == label {
			n++
		}
	}
	return n
}

// armRotateLoops turns a while-shaped loop into a do-while shape: the header's
// condition is cloned into the latch so the hot body falls through and the
// back edge is the only branch inside the loop.  The original header stays as
// an entry guard.  Only headers whose whole body is straight-line instructions
// ending in one conditional branch, and whose only other entry is a single
// unconditional latch branch, are rotated; anything unusual is left alone.
func armRotateLoops(src string, wide bool) string {
	lines := strings.Split(src, "\n")
	for pass := 0; pass < 32; pass++ {
		changed := false
		// Find the unique unconditional branch candidates.
		for i := 0; i < len(lines) && !changed; i++ {
			body, ok := armInsnText(lines[i])
			if !ok {
				continue
			}
			mn, H, ok := armSplitBranch(body)
			if !ok || mn != "b" {
				continue
			}
			// Header definition must be unique and the only entry besides this
			// latch branch.
			hPos := -1
			count := 0
			for j, l := range lines {
				if name, ok := armIsLabelName(l); ok && name == H {
					hPos = j
					count++
				}
			}
			if count != 1 || armBranchTargets(lines, H) != 1 {
				continue
			}
			// Latch block must end at i.
			ls := i
			for ls > 0 {
				if _, ok := armIsLabelName(lines[ls-1]); ok {
					break
				}
				ls--
			}
			if ls == 0 {
				continue
			}
			latchLabel, ok := armIsLabelName(lines[ls-1])
			if !ok || latchLabel == H {
				continue
			}
			// Latch must be later in the layout than the header.
			if hPos > ls {
				continue
			}
			// Header block: next label line after hPos.
			hEnd := len(lines)
			for j := hPos + 1; j < len(lines); j++ {
				if _, ok := armIsLabelName(lines[j]); ok {
					hEnd = j
					break
				}
			}
			if hEnd == len(lines) {
				continue
			}
			// Thumb-1 conditional branches reach only +-254 bytes; rotate only
			// compact loops there so the cloned latch branch stays in range.
			if !wide && i-hEnd > 24 {
				continue
			}
			var condBody []string
			var lastBody string
			good := true
			for j := hPos + 1; j < hEnd; j++ {
				line := lines[j]
				if strings.TrimSpace(line) == "" {
					continue
				}
				ib, ok := armInsnText(line)
				if !ok {
					good = false
					break
				}
				if len(condBody) > 0 || true {
					condBody = append(condBody, ib)
				}
			}
			if !good || len(condBody) < 2 {
				continue
			}
			lastBody = condBody[len(condBody)-1]
			condBody = condBody[:len(condBody)-1]
			cc, T, ok := armSplitCondBranch(lastBody)
			if !ok {
				continue
			}
			// Every cloned instruction before the branch must be straight-line
			// (no branch, call or directive).
			for _, ib := range condBody {
				f := strings.Fields(ib)
				if len(f) == 0 || f[0] == "b" || f[0] == "bl" || f[0] == "bx" || f[0] == "blx" ||
					f[0] == "pop" || armCondMnemonics[f[0]] {
					good = false
					break
				}
			}
			if !good {
				continue
			}
			F, ok := armIsLabelName(lines[hEnd])
			if !ok {
				continue
			}
			// The header must be entered by fallthrough: the line before it
			// must not end control flow, or if another label sits right before,
			// the header is shared with it.
			prev := hPos - 1
			for prev >= 0 && strings.TrimSpace(lines[prev]) == "" {
				prev--
			}
			if prev >= 0 {
				if _, isLab := armIsLabelName(lines[prev]); isLab {
					continue
				}
				if pb, ok := armInsnText(lines[prev]); ok && armBlockEndsFlow(pb) {
					continue
				}
			}
			// Find the label that follows the latch in the layout.
			next := ""
			for j := i + 1; j < len(lines); j++ {
				if strings.TrimSpace(lines[j]) == "" {
					continue
				}
				if name, ok := armIsLabelName(lines[j]); ok {
					next = name
				}
				break
			}
			// Replace the latch branch with the cloned condition.
			out := make([]string, 0, len(lines)+len(condBody)+2)
			out = append(out, lines[:i]...)
			for _, ib := range condBody {
				out = append(out, "\t"+ib)
			}
			switch next {
			case T:
				out = append(out, "\t"+armInvert[cc]+" "+F)
			case F:
				out = append(out, "\t"+cc+" "+T)
			default:
				out = append(out, "\t"+armInvert[cc]+" "+F)
				out = append(out, "\tb "+T)
			}
			out = append(out, lines[i+1:]...)
			lines = out
			changed = true
		}
		if !changed {
			break
		}
	}
	return strings.Join(lines, "\n")
}

// armDeferColdArms pulls the fallthrough arm of a branch out of line when the
// arm simply falls into the branch's other target.  The join label then
// follows the branch directly, so the not-taken path stays contiguous and the
// branch only fires for the arm's rare case:
//
//	b<cc> J
//	A: ...
//	J:
//
// becomes
//
//	b<!cc> A
//	J: ...
//	...
//	A: ...
//	b J
func armDeferColdArms(src string, wide bool) string {
	if !wide {
		return src
	}
	lines := strings.Split(src, "\n")
	for pass := 0; pass < 32; pass++ {
		changed := false
		for i := 0; i < len(lines) && !changed; i++ {
			body, ok := armInsnText(lines[i])
			if !ok {
				continue
			}
			cc, J, ok := armSplitCondBranch(body)
			if !ok {
				continue
			}
			// Next line must be a local label A.
			ai := i + 1
			for ai < len(lines) && strings.TrimSpace(lines[ai]) == "" {
				ai++
			}
			if ai >= len(lines) {
				continue
			}
			A, ok := armIsLabelName(lines[ai])
			if !ok || !strings.HasPrefix(A, ".L") || A == J {
				continue
			}
			// A must be referenced only by falling through from the branch.
			if armBranchTargets(lines, A) != 0 {
				continue
			}
			// Find the next label after A; it must be J (fallthrough arm).
			aj := ai + 1
			for aj < len(lines) {
				if _, ok := armIsLabelName(lines[aj]); ok {
					break
				}
				aj++
			}
			if aj >= len(lines) {
				continue
			}
			Jname, ok := armIsLabelName(lines[aj])
			if !ok || Jname != J {
				continue
			}
			// A's body must be straight-line instructions and non-empty.
			if aj == ai+1 {
				continue
			}
			armInsns := make([]string, 0, aj-ai-1)
			good := true
			for j := ai + 1; j < aj; j++ {
				ib, ok := armInsnText(lines[j])
				if !ok {
					good = false
					break
				}
				f := strings.Fields(ib)
				if f[0] == "b" || f[0] == "bl" || f[0] == "bx" || f[0] == "blx" ||
					armCondMnemonics[f[0]] || (f[0] == "pop" && strings.Contains(ib, "pc")) ||
					(f[0] == "mov" && len(f) > 1 && strings.TrimSuffix(f[1], ",") == "pc") {
					good = false
					break
				}
				armInsns = append(armInsns, lines[j])
			}
			if !good || len(armInsns) == 0 {
				continue
			}
			// Insertion point: just before the function's .size line.
			sizeIdx := -1
			for j := len(lines) - 1; j >= 0; j-- {
				t := strings.TrimSpace(lines[j])
				if strings.HasPrefix(t, ".size ") {
					sizeIdx = j
					break
				}
			}
			if sizeIdx < 0 {
				continue
			}
			// The cold block must not be entered by falling out of the block
			// that precedes it; the epilogue ends in a terminator.
			prev := sizeIdx - 1
			for prev >= 0 && strings.TrimSpace(lines[prev]) == "" {
				prev--
			}
			if prev >= 0 {
				if pb, ok := armInsnText(lines[prev]); !ok || !armBlockEndsFlow(pb) {
					continue
				}
			}
			cold := make([]string, 0, len(armInsns)+2)
			cold = append(cold, A+":")
			cold = append(cold, armInsns...)
			cold = append(cold, "\tb "+J)
			// Remove the original A block and retarget the branch.
			out := make([]string, 0, len(lines))
			out = append(out, lines[:i]...)
			retarget := "\t" + armInvert[cc] + " " + A
			out = append(out, retarget)
			// Skip the old A block lines (ai..aj-1).
			rest := lines[aj:]
			// Find the .size line within rest.
			insertAt := -1
			for j, l := range rest {
				if strings.HasPrefix(strings.TrimSpace(l), ".size ") {
					insertAt = j
					break
				}
			}
			if insertAt < 0 {
				continue
			}
			out = append(out, rest[:insertAt]...)
			out = append(out, cold...)
			out = append(out, rest[insertAt:]...)
			lines = out
			changed = true
		}
		if !changed {
			break
		}
	}
	return strings.Join(lines, "\n")
}
