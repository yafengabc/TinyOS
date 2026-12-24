package native32

import (
	"os"
	"regexp"
	"strconv"
	"strings"
)

// A function whose entire body forwards its arguments to one callee and
// returns that callee's result does not need a frame of its own:
//
//	crc16:                    crc16:
//		push {lr}                 b crcu16
//		sub sp, #4
//	.Lcrc16_entry:
//		bl crcu16
//	.Lret_crc16:
//		add sp, #4
//		pop {pc}
//
// CoreMark's crc chain (crcu32 -> crc16 -> crcu16 -> crcu8) is walked once per
// state byte, so each purely forwarding wrapper costs a push/pop pair, a frame
// adjust and a call/return pair for nothing.
//
// Guards, all of which are structural - the rewrite either matches completely or
// not at all: exactly one `bl` in the function and no other real instruction
// besides prologue and epilogue, prologue is `push {…lr}` with `sub sp, #N`, the
// epilogue is the mirrored `add sp, #N` / `pop {…pc}`, the frame is never
// addressed, no other label or branch exists, and neither the entry nor the
// return label is referenced anywhere else in the function.  Because nothing is
// moved or reshaped, the arguments the callee receives are exactly the ones this
// function received.
//
// Kill switch: TOSCC_NO_ARMTAILCALL.

var (
	armPushLR     = regexp.MustCompile(`^push \{(?:lr|(?:r[4-9]|r1[01])(?:, (?:r[4-9]|r1[01]))*, lr)\}$`)
	armPushLROnly = regexp.MustCompile(`^push \{[^}]*\}$`)
	armPopPC      = regexp.MustCompile(`^pop \{[^}]*pc\}$`)
	armSubSpRe    = regexp.MustCompile(`^sub sp, #([0-9]+)$`)
	armAddSpRet   = regexp.MustCompile(`^add sp, #([0-9]+)$`)
	armMemSpRe    = regexp.MustCompile(`\[sp\b`)
)

func armForwardTailCalls(src string) string {
	if os.Getenv("TOSCC_NO_ARMTAILCALL") != "" {
		return src
	}
	if !strings.Contains(src, "bl ") {
		return src
	}
	if p := os.Getenv("TOSCC_TC_DUMP"); p != "" && strings.Contains(src, "crcu16") {
		os.WriteFile(p, []byte(src), 0o644)
	}
	lines := strings.Split(src, "\n")

	entryLabel, retLabel := "", ""
	nbl := 0
	blTarget := ""
	sub, add := "", ""
	for _, l := range lines {
		if !strings.HasPrefix(l, "\t") {
			t := strings.TrimSpace(l)
			if strings.HasPrefix(t, ".L") && strings.HasSuffix(t, ":") {
				switch {
				case strings.Contains(t, "_entry:"):
					if entryLabel != "" {
						return src
					}
					entryLabel = t
				case strings.HasPrefix(t, ".Lret_"):
					if retLabel != "" {
						return src
					}
					retLabel = t
				default:
					return src
				}
			}
			continue
		}
		b := armStripComment(strings.TrimSpace(l))
		if b == "" || strings.HasPrefix(b, ".") {
			continue
		}
		f := strings.Fields(b)
		switch {
		case f[0] == "bl":
			nbl++
			if len(f) < 2 {
				return src
			}
			blTarget = f[1]
		case armPushLROnly.MatchString(b):
			if !armPushLR.MatchString(b) {
				return src
			}
		case armPopPC.MatchString(b):
			// epilogue
		case armSubSpRe.MatchString(b):
			m := armSubSpRe.FindStringSubmatch(b)
			sub = m[1]
		case armAddSpRet.MatchString(b):
			m := armAddSpRet.FindStringSubmatch(b)
			add = m[1]
		default:
			return src
		}
		if armMemSpRe.MatchString(b) {
			return src
		}
	}
	if nbl != 1 || blTarget == "" || entryLabel == "" || retLabel == "" {
		return src
	}
	if sub != add {
		return src
	}
	n, err := strconv.Atoi(sub)
	if err != nil || n%4 != 0 {
		return src
	}
	for _, l := range lines {
		t := strings.TrimSpace(l)
		if !strings.HasPrefix(l, "\t") && strings.HasPrefix(t, ".L") && strings.HasSuffix(t, ":") {
			continue
		}
		if strings.Contains(l, strings.TrimSuffix(entryLabel, ":")) ||
			strings.Contains(l, strings.TrimSuffix(retLabel, ":")) {
			return src
		}
	}

	out := make([]string, 0, len(lines))
	for _, l := range lines {
		if !strings.HasPrefix(l, "\t") {
			t := strings.TrimSpace(l)
			if strings.HasPrefix(t, ".L") && strings.HasSuffix(t, ":") {
				continue
			}
			out = append(out, l)
			continue
		}
		b := armStripComment(strings.TrimSpace(l))
		if b == "" || strings.HasPrefix(b, ".") {
			out = append(out, l)
			continue
		}
		if strings.HasPrefix(b, "bl ") {
			out = append(out, "\tgoc32jmp "+blTarget)
			continue
		}
	}
	return strings.Join(out, "\n")
}
