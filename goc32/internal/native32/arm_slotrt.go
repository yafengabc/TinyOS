package native32

import (
	"os"
	"regexp"
	"strconv"
	"strings"
)

// A value computed in a scratch register is sometimes bounced through a
// frame slot and loaded into the real argument register a couple of
// instructions later:
//
//	ldr r1, [r7, #4]
//	str r1, [sp, #20]
//	ldr r1, [r5, #4]
//	ldr r0, [sp, #20]
//
// When the slot is used nowhere else in the function and r0 is untouched in
// between, the load can write r0 directly, dropping both the store and the
// reload.  That is two instructions off every comparator call in CoreMark's
// merge loop.
//
// Kill switch: TOSCC_NO_ARMSLOTRT.

var armSlotLdrSrcRe = regexp.MustCompile(`^ldr (r(?:[0-9]|1[0-2])), (.+)$`)

func armEliminateSlotRoundtrip(src string) string {
	if os.Getenv("TOSCC_NO_ARMSLOTRT") != "" {
		return src
	}
	if !strings.Contains(src, "[sp, #") {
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
		out = append(out, armSlotRoundtripFunc(lines[start:end])...)
		i = end
	}
	return strings.Join(out, "\n")
}

func armSlotRoundtripFunc(body []string) []string {
	for pass := 0; pass < 16; pass++ {
		changed := false
		for i := 0; i+3 < len(body); i++ {
			ib, ok := armInsnText(body[i])
			if !ok {
				continue
			}
			m := armSlotLdrSrcRe.FindStringSubmatch(armStripComment(ib))
			if m == nil {
				continue
			}
			rt := m[1]
			strLine, ok := armInsnText(body[i+1])
			if !ok {
				continue
			}
			sm := armWordSp.FindStringSubmatch(armStripComment(strLine))
			if sm == nil || sm[1] != "str" || sm[2] != rt {
				continue
			}
			off, err := strconv.Atoi(sm[3])
			if err != nil {
				continue
			}
			found := -1
			rd := ""
			good := true
			for j := i + 2; j < len(body) && j <= i+8; j++ {
				t, tok := armInsnText(body[j])
				if !tok {
					good = false
					break
				}
				b := armStripComment(t)
				lm := armWordSp.FindStringSubmatch(b)
				if lm != nil && lm[1] == "ldr" {
					lo, err := strconv.Atoi(lm[3])
					if err == nil && lo == off && lm[2] != rt {
						found = j
						rd = lm[2]
						break
					}
				}
				f := strings.Fields(b)
				if len(f) == 0 {
					continue
				}
				if armHoistBranchLike(f[0]) || f[0] == "bl" {
					good = false
					break
				}
			}
			if !good || found < 0 || rd == "" {
				continue
			}
			// The destination must not be touched between the original load
			// and the delayed stack load.
			for j := i + 2; j < found; j++ {
				t, tok := armInsnText(body[j])
				if !tok {
					good = false
					break
				}
				if armHasReg(armStripComment(t), rd) {
					good = false
					break
				}
			}
			if !good {
				continue
			}
			// Only these two accesses may refer to this slot in the function.
			refs := 0
			slotOK := true
			for _, line := range body {
				t, tok := armInsnText(line)
				if !tok {
					continue
				}
				b := armStripComment(t)
				if mm := armWordSp.FindStringSubmatch(b); mm != nil {
					o, err := strconv.Atoi(mm[3])
					if err == nil && o == off {
						refs++
					}
				} else if mm := armSizeSp.FindStringSubmatch(b); mm != nil {
					o, err := strconv.Atoi(mm[3])
					if err == nil && o == off {
						slotOK = false
					}
				} else if strings.Contains(b, "[sp") {
					// Multi-register or otherwise unmodelled frame access.
					slotOK = false
				}
				if mm := armAddSpAny.FindStringSubmatch(b); mm != nil {
					slotOK = false
				}
				if mm := armAddR4.FindStringSubmatch(b); mm != nil {
					slotOK = false
				}
				if armMovSpRe.MatchString(b) {
					slotOK = false
				}
			}
			if !slotOK || refs != 2 {
				continue
			}
			// Build: ldr rd, <src> ; keep intervening lines ; drop store/load.
			out := make([]string, 0, len(body)-2)
			out = append(out, body[:i]...)
			out = append(out, "\tldr "+rd+", "+m[2])
			out = append(out, body[i+2:found]...)
			out = append(out, body[found+1:]...)
			body = out
			changed = true
			break
		}
		if !changed {
			break
		}
	}
	return body
}
