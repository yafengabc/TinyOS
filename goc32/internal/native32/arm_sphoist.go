package native32

import (
	"os"
	"strconv"
	"strings"
)

// The emitter spills a value the register allocator could not keep and then
// reloads it from its frame slot inside the loop body:
//
//	.L10: ldr  r3, [sp, #36]        ; the B matrix pointer, spilled once
//	      ldrsh r4, [r11, r12, lsl #1]
//	      ldrsh r12, [r3, r1, lsl #1]
//
// Nothing writes that slot in the loop, and nothing else writes r3 either, so
// the load is loop invariant: it is the same word every iteration.  Lifting it
// above the header trades one instruction per iteration for one per loop.
//
//		ldr  r3, [sp, #36]
//	.L10: ldrsh r4, [r11, r12, lsl #1]
//
// Conditions: the loop is entered through its header only (no branch from
// outside lands at or past the header), every write of the destination inside
// the loop is this very same load, nothing in the loop reads the destination
// before that first load, the slot is never stored inside the loop, no address
// of the frame escapes it, the loop contains no call or IT block, and the
// destination is not a return register (r0/r1) whose value could reach the
// epilogue by falling out of the loop.
//
// Kill switch: TOSCC_NO_ARMSPHOIST.

func armHoistLoopSlotLoads(src string) string {
	if os.Getenv("TOSCC_NO_ARMSPHOIST") != "" {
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
		out = append(out, armSlotHoistFunc(lines[start:end])...)
		i = end
	}
	return strings.Join(out, "\n")
}

func armSlotHoistFunc(body []string) []string {
	for round := 0; round < 4; round++ {
		next, changed := armSlotHoistOnce(body)
		body = next
		if !changed {
			break
		}
	}
	return body
}

func armSlotHoistOnce(body []string) ([]string, bool) {
	for _, r := range armLoopRegions(body) {
		if next, ok := armSlotHoistRegion(body, r[0], r[1]); ok {
			return next, true
		}
	}
	return body, false
}

func armSlotHoistRegion(body []string, start, end int) ([]string, bool) {
	if end <= start+2 || end-start > 200 {
		return nil, false
	}
	stored := map[int]bool{}
	for i := start; i <= end; i++ {
		t, ok := armInsnText(body[i])
		if !ok {
			continue
		}
		b := armStripComment(t)
		f := strings.Fields(b)
		if len(f) == 0 {
			continue
		}
		switch f[0] {
		case "bl", "blx", "bx", "pop", "it":
			return nil, false
		}
		// A frame address escaping into a register means the slot may be
		// written through that pointer, which this pass cannot see.
		if armAddSpAny.MatchString(b) || armAddR4.MatchString(b) {
			return nil, false
		}
		if m := armWordSp.FindStringSubmatch(b); m != nil && m[1] == "str" {
			stored[armSpOffset(m[3])] = true
		}
		if m := armSizeSp.FindStringSubmatch(b); m != nil && strings.HasPrefix(m[1], "str") {
			stored[armSpOffset(m[3])] = true
		}
	}
	// No branch from outside the loop may land at or past the header: such an
	// entry would skip the hoisted load on its first pass, and the loop would
	// then spin with a stale register because every copy inside was removed.
	labels := map[string][]int{}
	for i, line := range body {
		if name, ok := armIsLabelName(line); ok {
			labels[name] = append(labels[name], i)
		}
	}
	for i := 0; i < len(body); i++ {
		t, ok := armInsnText(body[i])
		if !ok {
			continue
		}
		f := strings.Fields(armStripComment(t))
		if len(f) != 2 || !strings.HasPrefix(f[1], ".L") {
			continue
		}
		if f[0] != "b" && !armCondMnemonics[f[0]] {
			continue
		}
		for _, li := range labels[f[1]] {
			if li >= start && li <= end && (i < start || i > end) {
				return nil, false
			}
		}
	}
	for j := start + 1; j <= end; j++ {
		t, ok := armInsnText(body[j])
		if !ok {
			continue
		}
		b := armStripComment(t)
		m := armWordSp.FindStringSubmatch(b)
		if m == nil || m[1] != "ldr" {
			continue
		}
		reg := m[2]
		if reg == "r0" || reg == "r1" {
			continue // may still be the return value when the loop falls out
		}
		if stored[armSpOffset(m[3])] {
			continue
		}
		// Every write of the register inside the loop must be this exact load,
		// so the single hoisted copy reproduces all of them.
		dup := true
		var keep []int
		for i := start; i <= end; i++ {
			ti, ok := armInsnText(body[i])
			if !ok {
				continue
			}
			bi := armStripComment(ti)
			if armWrites(bi) != reg {
				continue
			}
			if bi != b {
				dup = false
				break
			}
			keep = append(keep, i)
		}
		if !dup || len(keep) == 0 {
			continue
		}
		bad := false
		for i := start + 1; i < keep[0]; i++ {
			ti, ok := armInsnText(body[i])
			if !ok {
				continue
			}
			if armHasReg(armStripComment(ti), reg) {
				bad = true
				break
			}
		}
		if bad {
			continue
		}
		drop := map[int]bool{}
		for _, i := range keep {
			drop[i] = true
		}
		out := make([]string, 0, len(body)+1)
		for i, line := range body {
			if i == start {
				out = append(out, "\t"+b)
			}
			if drop[i] {
				continue
			}
			out = append(out, line)
		}
		return out, true
	}
	return nil, false
}

func armSpOffset(s string) int {
	if s == "" {
		return 0
	}
	v, err := strconv.Atoi(s)
	if err != nil {
		return 1 << 30
	}
	return v
}
