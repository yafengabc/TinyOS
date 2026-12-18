package native32

import (
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// rv32HoistLoopConstants moves loop-invariant `li qX, imm` materialisations
// out of a rotated loop into caller-saved t registers loaded once before the
// header.  The compiler's q0/q1 are block-local scratch (dead at labels), so
// only those registers are candidates; the replacement register is chosen from
// the t registers unused anywhere in the function, and the loop must contain
// no calls that could clobber it.
func rv32HoistLoopConstants(lines []string) []string {
	for pass := 0; pass < 16; pass++ {
		if out, changed := rv32HoistOnce(lines); changed {
			lines = out
			continue
		}
		break
	}
	return lines
}

func rv32SplitLi(body string) (reg, imm string, ok bool) {
	f := strings.Fields(body)
	if len(f) != 3 || f[0] != "li" {
		return "", "", false
	}
	reg = strings.TrimSuffix(f[1], ",")
	imm = f[2]
	if reg != "q0" && reg != "q1" {
		return "", "", false
	}
	if _, err := strconv.ParseInt(imm, 0, 64); err != nil {
		return "", "", false
	}
	return reg, imm, true
}

func rv32ReplaceReg(body, old, nu string) string {
	re := regexp.MustCompile(`\b` + regexp.QuoteMeta(old) + `\b`)
	return re.ReplaceAllString(body, nu)
}

// rv32PickTRegs chooses up to n caller-saved t registers that are not mentioned
// inside [hPos, backIdx] and are not live across that span in either
// direction.  A register used only before the span (an earlier disjoint loop's
// hoisted constant or pointer) or only after it is safe to reuse.  Avoiding
// "used both before and after" protects constants hoisted out of an enclosing
// loop.
func rv32PickTRegs(lines []string, hPos, backIdx, n int) []string {
	var out []string
	for _, cand := range []string{"t0", "t1", "t2", "t3", "t4", "t5", "t6"} {
		before, inside, after := false, false, false
		for j, l := range lines {
			ib, _, ok := rv32Body(l)
			if !ok || !rv32HasReg(ib, cand) {
				continue
			}
			switch {
			case j < hPos:
				before = true
			case j <= backIdx:
				inside = true
			default:
				after = true
			}
		}
		if inside || (before && after) {
			continue
		}
		out = append(out, cand)
		if len(out) >= n {
			break
		}
	}
	return out
}

func rv32HoistOnce(lines []string) ([]string, bool) {
	// Find a rotated loop: body label F targeted by a single cond branch later,
	// preceded by a header label H whose block ends in a conditional exit.
	for fPos := 1; fPos < len(lines); fPos++ {
		F, ok := armIsLabelName(lines[fPos])
		if !ok || F == "" {
			continue
		}
		if rv32BranchTargets(lines, F) != 1 {
			continue
		}
		backIdx := -1
		for j := fPos + 1; j < len(lines); j++ {
			ib, _, ok := rv32Body(lines[j])
			if !ok {
				continue
			}
			if _, _, tgt, okc := rv32SplitCondBranch(ib); okc && tgt == F {
				backIdx = j
				break
			}
		}
		if backIdx < 0 {
			continue
		}
		// Header label and block right before F.
		hPos := -1
		for j := fPos - 1; j >= 0; j-- {
			if _, ok := armIsLabelName(lines[j]); ok {
				hPos = j
				break
			}
			if strings.TrimSpace(lines[j]) == "" {
				continue
			}
			if _, _, ok := rv32Body(lines[j]); !ok {
				hPos = -2
				break
			}
		}
		if hPos < 0 || hPos+1 >= fPos {
			continue
		}
		H, ok := armIsLabelName(lines[hPos])
		if !ok || rv32BranchTargets(lines, H) != 0 {
			continue
		}
		hLast := ""
		hGood := true
		for j := hPos + 1; j < fPos; j++ {
			if strings.TrimSpace(lines[j]) == "" {
				continue
			}
			ib, _, ok := rv32Body(lines[j])
			if !ok {
				hGood = false
				break
			}
			hLast = ib
		}
		if !hGood || hLast == "" {
			continue
		}
		if _, _, _, ok := rv32SplitCondBranch(hLast); !ok {
			continue
		}
		// Header entered by fallthrough.
		if hPos-1 >= 0 {
			if _, isLab := armIsLabelName(lines[hPos-1]); isLab {
				continue
			}
			if pb, _, ok := rv32Body(lines[hPos-1]); ok {
				mn := strings.Fields(pb)[0]
				if rv32BlockEndsFlow(mn) || mn == "bl" || mn == "blx" {
					continue
				}
			}
		}
		// Loop span is [hPos, backIdx].
		spanLabels := map[string]bool{}
		for j := hPos; j <= backIdx; j++ {
			if name, ok := armIsLabelName(lines[j]); ok {
				spanLabels[name] = true
			}
		}
		// No branch from outside the loop may target a label inside it
		// (otherwise the hoisted constant would not dominate that path).
		outsideJump := false
		for j, l := range lines {
			if j >= hPos && j <= backIdx {
				continue
			}
			ib, _, ok := rv32Body(l)
			if !ok {
				continue
			}
			if strings.HasPrefix(ib, "j ") {
				t := strings.TrimSpace(strings.TrimPrefix(ib, "j "))
				if spanLabels[t] {
					outsideJump = true
					break
				}
				continue
			}
			if _, _, t, okc := rv32SplitCondBranch(ib); okc && spanLabels[t] {
				outsideJump = true
				break
			}
		}
		if outsideJump {
			continue
		}
		// Collect constants and check for calls in the loop.
		counts := map[string]int{}
		hasCall := false
		for j := hPos; j <= backIdx; j++ {
			ib, _, ok := rv32Body(lines[j])
			if !ok {
				continue
			}
			mn := strings.Fields(ib)[0]
			if mn == "call" || mn == "tail" || mn == "jalr" || mn == "jal" || mn == "ecall" {
				hasCall = true
				break
			}
			if _, imm, ok := rv32SplitLi(ib); ok {
				counts[imm]++
			}
		}
		if hasCall || len(counts) == 0 {
			continue
		}
		free := rv32PickTRegs(lines, hPos, backIdx, 7)
		if len(free) == 0 {
			continue
		}
		// Pick the most frequent constants that fit in free registers.
		type cand struct {
			imm string
			n   int
		}
		var cands []cand
		for imm, n := range counts {
			cands = append(cands, cand{imm, n})
		}
		sort.Slice(cands, func(i, j int) bool {
			if cands[i].n != cands[j].n {
				return cands[i].n > cands[j].n
			}
			return cands[i].imm < cands[j].imm
		})
		if len(cands) > len(free) {
			cands = cands[:len(free)]
		}
		chosen := map[string]string{}
		for k, c := range cands {
			chosen[c.imm] = free[k]
		}
		// Rewrite the loop body, block by block (scratch q0/q1 do not live
		// across labels).
		active := map[string]string{}
		newLoop := make([]string, 0, backIdx-hPos+1)
		changed := false
		for j := hPos; j <= backIdx; j++ {
			if name, ok := armIsLabelName(lines[j]); ok {
				active = map[string]string{}
				newLoop = append(newLoop, lines[j])
				_ = name
				continue
			}
			ib, _, ok := rv32Body(lines[j])
			if !ok {
				newLoop = append(newLoop, lines[j])
				continue
			}
			if reg, imm, ok := rv32SplitLi(ib); ok {
				if t, yes := chosen[imm]; yes {
					active[reg] = t
					changed = true
					continue
				}
				delete(active, reg)
				newLoop = append(newLoop, lines[j])
				continue
			}
			nb := ib
			dst := rv32Writes(lines[j])
			if dst != "" && active[dst] != "" {
				sp := strings.IndexByte(ib, ' ')
				if sp > 0 {
					rest := ib[sp+1:]
					if comma := strings.IndexByte(rest, ','); comma >= 0 {
						src := rest[comma+1:]
						for old, nu := range active {
							src = rv32ReplaceReg(src, old, nu)
						}
						nb = ib[:sp+1] + rest[:comma+1] + src
					}
				}
				delete(active, dst)
			} else {
				for old, nu := range active {
					nb = rv32ReplaceReg(nb, old, nu)
				}
				if dst != "" {
					delete(active, dst)
				}
			}
			newLoop = append(newLoop, "\t"+nb)
		}
		if !changed {
			continue
		}
		// Emit the hoisted initialisers before the header label.
		out := make([]string, 0, len(lines)+len(cands))
		out = append(out, lines[:hPos]...)
		for k, c := range cands {
			out = append(out, "\tli "+free[k]+", "+c.imm)
		}
		out = append(out, newLoop...)
		out = append(out, lines[backIdx+1:]...)
		return out, true
	}
	return lines, false
}