package native32

import (
	"regexp"
	"strconv"
	"strings"
)

var (
	armFrameSubRe  = regexp.MustCompile(`^\tsub sp, #([0-9]+)$`)
	armFrameAddRe  = regexp.MustCompile(`^\tadd sp, #([0-9]+)$`)
	armFramePushRe = regexp.MustCompile(`^\tpush(?:\.w)? \{([^}]*)\}$`)
	armFrameSpMem  = regexp.MustCompile(`\[sp(?:, #(-?[0-9]+))?\]`)
)

// armShrinkFrameSpace reduces a function's allocated stack body to the highest
// sp-relative slot it actually references after all peepholes have run.  This
// is a general counterpart to dead-slot elimination: even when a temporary's
// store/load is folded away, the frame layout still reserved its words and
// padding.  Reducing the prologue/epilogue adjust keeps stack depth small for
// recursive and memory-constrained targets without touching offsets.
//
// The pass is deliberately conservative: it only handles a single
// `sub sp, #N` / `add sp, #N` pair, and bails on any sp use it cannot parse
// (variable stack, register-indexed sp access, or r4 frame addressing).
func armShrinkFrameSpace(src string) string {
	lines := strings.Split(src, "\n")
	subIdx, addIdx := -1, -1
	frame := 0
	for i, line := range lines {
		b := armStripComment(strings.TrimSpace(line))
		if b == "" || !strings.HasPrefix(line, "\t") {
			continue
		}
		if m := armFrameSubRe.FindStringSubmatch(line); m != nil {
			if subIdx >= 0 {
				return src
			}
			v, err := strconv.Atoi(m[1])
			if err != nil || v <= 0 {
				return src
			}
			subIdx, frame = i, v
			continue
		}
		if m := armFrameAddRe.FindStringSubmatch(line); m != nil {
			if addIdx >= 0 {
				return src
			}
			addIdx = i
		}
	}
	if subIdx < 0 || addIdx < 0 || addIdx <= subIdx {
		return src
	}
	// Match the epilogue adjustment to the prologue.
	m := armFrameAddRe.FindStringSubmatch(lines[addIdx])
	if m == nil || m[1] != strconv.Itoa(frame) {
		return src
	}
	// Any other stack-pointer mutation (multi-chunk adjust or dynamic alloca)
	// makes the frame bound uncertain.
	for i, line := range lines {
		if i == subIdx || i == addIdx {
			continue
		}
		if !strings.HasPrefix(line, "\t") {
			continue
		}
		if armFrameSubRe.MatchString(line) || armFrameAddRe.MatchString(line) {
			return src
		}
	}
	// Count pushed registers to preserve the AAPCS 8-byte stack alignment.
	pushBytes := 0
	pushCount := 0
	for i := 0; i < subIdx; i++ {
		if m := armFramePushRe.FindStringSubmatch(lines[i]); m != nil {
			pushCount++
			regs := strings.Split(m[1], ",")
			pushBytes = len(regs) * 4
		}
	}
	if pushCount > 1 {
		return src
	}
	// Find the highest sp-relative byte actually touched after the prologue.
	need := 0
	for i, line := range lines {
		if i == subIdx || i == addIdx || !strings.HasPrefix(line, "\t") {
			continue
		}
		b := armStripComment(strings.TrimSpace(line))
		if b == "" || strings.HasPrefix(b, ".") {
			continue
		}
		rest := armFrameSpMem.ReplaceAllStringFunc(b, func(hit string) string {
			sm := armFrameSpMem.FindStringSubmatch(hit)
			off := 0
			if sm[1] != "" {
				v, err := strconv.Atoi(sm[1])
				if err != nil || v < 0 {
					need = -1
					return hit
				}
				off = v
			}
			if off+4 > need {
				need = off + 4
			}
			return ""
		})
		if need < 0 {
			return src
		}
		if strings.Contains(rest, "sp") {
			return src
		}
	}
	body := (need + 3) / 4 * 4
	for (pushBytes+body)%8 != 0 {
		body += 4
	}
	if body >= frame {
		return src
	}
	out := make([]string, 0, len(lines))
	for i, line := range lines {
		if i == subIdx {
			if body > 0 {
				out = append(out, "\tsub sp, #"+strconv.Itoa(body))
			}
			continue
		}
		if i == addIdx {
			if body > 0 {
				out = append(out, "\tadd sp, #"+strconv.Itoa(body))
			}
			continue
		}
		out = append(out, line)
	}
	return strings.Join(out, "\n")
}
