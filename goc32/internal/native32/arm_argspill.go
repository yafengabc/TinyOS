package native32

import (
	"os"
	"regexp"
	"strconv"
	"strings"
)

// Every function that takes arguments stores them into frame slots in the
// prologue and, after the `.L<fn>_entry:` label, loads them straight back into
// the same registers - the label is a join point the emitter cannot prove
// single-entry.  For a wrapper such as
//
//	crc16:
//		push {lr}
//		sub sp, #20
//		str r0, [sp, #8]      ; <- dead
//		str r1, [sp, #12]     ; <- dead
//	.Lcrc16_entry:
//		ldr r0, [sp, #8]      ; <- dead
//		ldr r1, [sp, #12]     ; <- dead
//		bl crcu16
//
// that is four of the ten instructions, and CoreMark walks a chain of such
// wrappers (crcu32 -> crc16 -> crcu16 -> crcu8) once per state byte.
//
// This pass deletes the pair when the slot is used exactly once in the whole
// function (one plain store, one plain load of the same register), nothing
// branches to the entry label, no sized access touches the slot, no frame
// address escapes, and the register still holds the stored value at the load.
//
// It is deliberately narrower than label-transparent slot forwarding, which was
// measured at +19 ticks because it also dropped live slots across labels.
//
// Kill switch: TOSCC_NO_ARMARGSPILL.

var armMovSpRe = regexp.MustCompile(`^mov (r(?:[0-9]|1[0-2])), sp$`)

func armDropDeadArgSpills(src string) string {
	if os.Getenv("TOSCC_NO_ARMARGSPILL") != "" {
		return src
	}
	if !strings.Contains(src, "_entry:") {
		return src
	}
	lines := strings.Split(src, "\n")
	ent := -1
	label := ""
	for i, l := range lines {
		t := strings.TrimSpace(l)
		if strings.HasPrefix(t, ".L") && strings.HasSuffix(t, "_entry:") {
			if ent >= 0 {
				return src
			}
			ent, label = i, t
		}
	}
	if ent < 0 {
		return src
	}
	for i, l := range lines {
		if i == ent {
			continue
		}
		if strings.Contains(l, strings.TrimSuffix(label, ":")) {
			return src
		}
	}
	for _, l := range lines {
		b := armStripComment(strings.TrimSpace(l))
		if armAddSpAny.MatchString(b) || armAddrAddRe.MatchString(b) || armMovSpRe.MatchString(b) {
			return src
		}
	}

	type slot struct {
		store, load int
		reg         string
	}
	stores := map[int]slot{}
	loads := map[int][]int{}
	sized := map[int]bool{}
	for i, l := range lines {
		if !strings.HasPrefix(l, "\t") {
			continue
		}
		b := armStripComment(strings.TrimSpace(l))
		if m := armSizeSp.FindStringSubmatch(b); m != nil {
			off, _ := strconv.Atoi(m[3])
			sized[off] = true
			continue
		}
		m := armWordSp.FindStringSubmatch(b)
		if m == nil {
			continue
		}
		off := 0
		if m[3] != "" {
			off, _ = strconv.Atoi(m[3])
		}
		if m[1] == "str" {
			if _, dup := stores[off]; dup {
				stores[off] = slot{store: -1}
				continue
			}
			stores[off] = slot{store: i, reg: m[2]}
		} else {
			loads[off] = append(loads[off], i)
		}
	}

	kill := map[int]bool{}
	for off, st := range stores {
		if st.store < 0 || st.store >= ent || sized[off] {
			continue
		}
		// First read of the slot after the entry label.
		li := -1
		for _, j := range loads[off] {
			if j > ent {
				li = j
				break
			}
		}
		if li < 0 {
			continue
		}
		lm := armWordSp.FindStringSubmatch(armStripComment(strings.TrimSpace(lines[li])))
		if lm == nil || lm[2] != st.reg {
			continue
		}
		ok := true
		for j := st.store + 1; j < li; j++ {
			if j == ent {
				continue
			}
			if !strings.HasPrefix(lines[j], "\t") {
				ok = false
				break
			}
			b := armStripComment(strings.TrimSpace(lines[j]))
			if b == "" {
				continue
			}
			f := strings.Fields(b)
			if len(f) == 0 {
				ok = false
				break
			}
			switch {
			case f[0] == "bl", f[0] == "blx", f[0] == "b", f[0] == "bx",
				f[0] == "cbz", f[0] == "cbnz", armCondMnemonics[f[0]]:
				ok = false
			case armWrites(b) == st.reg:
				ok = false
			}
			if !ok {
				break
			}
		}
		if !ok {
			continue
		}
		kill[li] = true
		if len(loads[off]) == 1 {
			kill[st.store] = true
		}
	}
	if len(kill) == 0 {
		return src
	}
	out := make([]string, 0, len(lines))
	for i, l := range lines {
		if kill[i] {
			continue
		}
		out = append(out, l)
	}
	return strings.Join(out, "\n")
}
