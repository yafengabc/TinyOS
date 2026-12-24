package native32

import (
	"regexp"
	"strconv"
	"strings"
)

var (
	rv32FrameSubRe = regexp.MustCompile(`^\taddi sp, sp, -([0-9]+)$`)
	rv32FrameAddRe = regexp.MustCompile(`^\taddi sp, sp, ([0-9]+)$`)
	rv32FrameSpMem = regexp.MustCompile(`(-?[0-9]+)\(sp\)`)
)

// rv32ShrinkFrameSpace is the RV32 counterpart of armShrinkFrameSpace: after
// the RV32 peepholes remove dead slot traffic, it reduces the prologue/
// epilogue stack adjustment to the highest sp-relative slot actually used.
// The RISC-V ABI requires 16-byte stack alignment, so the new frame is rounded
// up to 16 bytes.  Functions using a large-frame `li q0 + add sp` adjustment
// or any unparsed use of sp are left untouched.
func rv32ShrinkFrameSpace(lines []string) []string {
	subIdx, addIdx := -1, -1
	frame := 0
	for i, line := range lines {
		if m := rv32FrameSubRe.FindStringSubmatch(line); m != nil {
			if subIdx >= 0 {
				return lines
			}
			v, err := strconv.Atoi(m[1])
			if err != nil || v <= 0 {
				return lines
			}
			subIdx, frame = i, v
			continue
		}
		if m := rv32FrameAddRe.FindStringSubmatch(line); m != nil {
			if addIdx >= 0 {
				return lines
			}
			addIdx = i
		}
	}
	if subIdx < 0 || addIdx < 0 || addIdx <= subIdx {
		return lines
	}
	if m := rv32FrameAddRe.FindStringSubmatch(lines[addIdx]); m == nil || m[1] != strconv.Itoa(frame) {
		return lines
	}
	for i, line := range lines {
		if i == subIdx || i == addIdx {
			continue
		}
		if rv32FrameSubRe.MatchString(line) || rv32FrameAddRe.MatchString(line) {
			return lines
		}
	}
	need := 0
	for i, line := range lines {
		if i == subIdx || i == addIdx {
			continue
		}
		body, _, ok := rv32Body(line)
		if !ok {
			continue
		}
		rest := rv32FrameSpMem.ReplaceAllStringFunc(body, func(hit string) string {
			sm := rv32FrameSpMem.FindStringSubmatch(hit)
			off, err := strconv.Atoi(sm[1])
			if err != nil || off < 0 {
				need = -1
				return hit
			}
			if off+4 > need {
				need = off + 4
			}
			return ""
		})
		if need < 0 {
			return lines
		}
		if strings.Contains(rest, "sp") {
			return lines
		}
	}
	if need <= 0 {
		need = 0
	}
	newFrame := (need + 15) / 16 * 16
	if newFrame >= frame {
		return lines
	}
	out := make([]string, 0, len(lines))
	for i, line := range lines {
		if i == subIdx {
			if newFrame > 0 {
				out = append(out, "\taddi sp, sp, -"+strconv.Itoa(newFrame))
			}
			continue
		}
		if i == addIdx {
			if newFrame > 0 {
				out = append(out, "\taddi sp, sp, "+strconv.Itoa(newFrame))
			}
			continue
		}
		out = append(out, line)
	}
	return out
}
