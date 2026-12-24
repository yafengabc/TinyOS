package native32

import (
	"os"
	"regexp"
	"strings"
)

// armHoistLoopInvariants lifts a loop-invariant `mul` (and the plain `adds`
// chains built on it) out of the innermost loop:
//
//	.Lh: cmp  r8, r6
//	     bhs  .Lx
//	.Lb: mul  r2, r7, r6        ; invariant: r7, r6 unchanged in the loop
//	     add  r12, r2, r5
//	     ldr  r12, [r9, r12, lsl #2]
//
// becomes
//
//	     mul  r2, r7, r6
//	.Lh: cmp  r8, r6
//	     ...
//
// Conditions: the loop is entered through its header label only (no branch
// from outside the loop lands past the header), the value's destination is a
// volatile register that nothing else in the loop writes, every write of that
// destination in the loop is the very same invariant instruction, the loop
// contains no call, and - for `adds`, which sets flags - the header starts with
// a flag-setting instruction so the hoisted flags die immediately.
var (
	armHoistMulRe  = regexp.MustCompile(`^mul (r(?:[0-9]|1[0-2])), (r(?:[0-9]|1[0-2])), (r(?:[0-9]|1[0-2]))$`)
	armHoistAddsRe = regexp.MustCompile(`^adds (r(?:[0-9]|1[0-2])), (r(?:[0-9]|1[0-2])), (r(?:[0-9]|1[0-2]))(, lsl #[0-9]+)?$`)
)

func armHoistLoopInvariants(src string) string {
	if os.Getenv("TOSCC_NO_ARMLOOPHOIST") != "" {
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
		out = append(out, armHoistFunc(lines[start:end])...)
		i = end
	}
	return strings.Join(out, "\n")
}

func armHoistFunc(body []string) []string {
	for round := 0; round < 4; round++ {
		next, changed := armHoistOnce(body)
		body = next
		if !changed {
			break
		}
	}
	return body
}

// armHoistOnce finds one innermost loop with a hoistable value and returns the
// rewritten function.  It reports whether anything changed.
func armHoistOnce(body []string) ([]string, bool) {
	regions := armLoopRegions(body)
	// Innermost first: the smallest region that still has a candidate wins.
	for _, r := range regions {
		if next, ok := armHoistRegion(body, r[0], r[1]); ok {
			return next, true
		}
	}
	return body, false
}

// armLoopRegions returns [start,end] line ranges of loops, smallest first.  A
// loop is a backward branch to a label that is not the function's own label -
// the shape every rotation/unroll pass leaves behind.
func armLoopRegions(body []string) [][2]int {
	labels := map[string]int{}
	for i, line := range body {
		if name, ok := armIsLabelName(line); ok {
			if _, dup := labels[name]; !dup {
				labels[name] = i
			}
		}
	}
	type region struct {
		start, end int
	}
	var rs []region
	for i, line := range body {
		t, ok := armInsnText(line)
		if !ok {
			continue
		}
		f := strings.Fields(armStripComment(t))
		if len(f) != 2 {
			continue
		}
		op, target := f[0], f[1]
		if op != "b" && !armCondMnemonics[op] {
			continue
		}
		if !strings.HasPrefix(target, ".L") {
			continue
		}
		s, ok := labels[target]
		if !ok || s >= i {
			continue
		}
		rs = append(rs, region{s, i})
	}
	// Smallest first.
	for i := 1; i < len(rs); i++ {
		for j := i; j > 0 && rs[j].end-rs[j].start < rs[j-1].end-rs[j-1].start; j-- {
			rs[j], rs[j-1] = rs[j-1], rs[j]
		}
	}
	out := make([][2]int, 0, len(rs))
	for _, r := range rs {
		out = append(out, [2]int{r.start, r.end})
	}
	return out
}

// armHoistRegion tries to hoist one invariant definition out of body[start:end].
func armHoistRegion(body []string, start, end int) ([]string, bool) {
	if end <= start+2 {
		return nil, false
	}
	written := map[string]bool{}
	call := false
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
		case "bl", "blx", "pop":
			call = true
		}
		if w := armWrites(b); w != "" {
			written[w] = true
		}
	}
	if call {
		return nil, false
	}
	// No branch from outside the loop may land past the header: such an entry
	// would skip the hoisted definition on its first pass.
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
	// `adds` sets flags.  Hoisting it above the loop body is only safe when a
	// flag-setting instruction sits between the insertion point and the first
	// conditional branch: the emitted header always opens with `cmp`, and in a
	// rotated loop the exit test is above the body label anyway.
	addsOK := false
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
		if armCondMnemonics[f[0]] || f[0] == "cbz" || f[0] == "cbnz" {
			break
		}
		if armSetsFlags(b) {
			addsOK = true
			break
		}
	}
	for i := start + 1; i < end; i++ {
		t, ok := armInsnText(body[i])
		if !ok {
			continue
		}
		b := armStripComment(t)
		var dst, a, c string
		isAdds := false
		if m := armHoistMulRe.FindStringSubmatch(b); m != nil {
			dst, a, c = m[1], m[2], m[3]
		} else if m := armHoistAddsRe.FindStringSubmatch(b); m != nil && addsOK {
			dst, a, c = m[1], m[2], m[3]
			isAdds = true
		} else {
			continue
		}
		if !armVolatile(dst) || a == dst || c == dst {
			continue
		}
		if written[a] || written[c] {
			continue
		}
		// Every write of the destination inside the loop must be this exact
		// instruction, so removing them all is safe.
		dup := true
		var keep []int
		for j := start; j <= end; j++ {
			tj, ok := armInsnText(body[j])
			if !ok {
				continue
			}
			bj := armStripComment(tj)
			if armWrites(bj) != dst {
				continue
			}
			if bj != b {
				dup = false
				break
			}
			keep = append(keep, j)
		}
		if !dup || len(keep) == 0 {
			continue
		}
		// Removing an `adds` also removes the flags it sets.  Reject unless
		// every copy's flags are overwritten by another flag-setting
		// instruction before any branch or conditional consumer.
		if isAdds {
			flagsOK := true
			for _, j := range keep {
				if !armLoopFlagsDie(body, j+1, end, nil) {
					flagsOK = false
					break
				}
			}
			if !flagsOK {
				continue
			}
		}
		// The definition must precede every use on the entry path.
		first := keep[0]
		bad := false
		for j := start + 1; j < first; j++ {
			tj, ok := armInsnText(body[j])
			if !ok {
				continue
			}
			if armReadsReg(armStripComment(tj), dst) || armHasReg(armStripComment(tj), dst) {
				bad = true
				break
			}
		}
		if bad {
			continue
		}
		// Hoist: drop every copy in the loop, plant one above the header.
		drop := map[int]bool{}
		for _, j := range keep {
			drop[j] = true
		}
		ins := "\t" + b
		out := make([]string, 0, len(body)+1)
		for j, line := range body {
			if j == start {
				out = append(out, ins)
			}
			if drop[j] {
				continue
			}
			out = append(out, line)
		}
		return out, true
	}
	return nil, false
}
