package native32

import (
	"sort"
	"strconv"
	"strings"
)

// rv32FoldBlockDeltas absorbs `addi r, r, c` into the addressing mode of the
// memory instructions that follow it inside the same basic block.  After loop
// unrolling a pointer induction variable is advanced once per copy:
//
//	lh  a4, 0(t0)
//	addi t0, t0, 2
//	lh  a4, 0(t0)
//	addi t0, t0, 2
//	...
//
// which is the same as one pointer and steadily growing offsets:
//
//	lh  a4, 0(t0)
//	lh  a4, 2(t0)
//	...
//	addi t0, t0, 16
//
// The pending delta is materialised before any other use of the register, before
// a call (the t registers are caller-saved), and at the end of the block, so the
// register value on every edge out of the block is unchanged.
func rv32FoldBlockDeltas(lines []string) []string {
	out := make([]string, 0, len(lines))
	delta := map[string]int{}
	flush := func() {
		if len(delta) == 0 {
			return
		}
		regs := make([]string, 0, len(delta))
		for r, d := range delta {
			if d != 0 {
				regs = append(regs, r)
			}
		}
		sort.Strings(regs)
		for _, r := range regs {
			out = append(out, "\taddi "+r+", "+r+", "+strconv.Itoa(delta[r]))
		}
		delta = map[string]int{}
	}
	materialiseOne := func(reg string) {
		d := delta[canonReg(reg)]
		if d == 0 {
			return
		}
		out = append(out, "\taddi "+reg+", "+reg+", "+strconv.Itoa(d))
		delete(delta, canonReg(reg))
	}
	foldable := func(reg string) bool {
		// sp is the frame pointer: folding into its offsets would collide with
		// the slots the frame layout assigned, and the prologue/epilogue keep
		// their own copies of it.
		return reg != "" && !sameReg(reg, "sp")
	}
	for _, line := range lines {
		body, cmt, ok := rv32Body(line)
		if !ok {
			// Label, directive, blank: the block ends here.
			flush()
			out = append(out, line)
			continue
		}
		f := strings.Fields(body)
		mn := f[0]
		// A branch, jump or return leaves the block: the pending deltas have to
		// be written back before it, or the merged `addi` would end up in the
		// shadow of the branch and the register would never advance.
		if rv32BlockEndsFlow(mn) {
			flush()
		}
		// Fold `addi r, r, c`.
		if mn == "addi" && len(f) == 4 {
			dst := strings.TrimSuffix(f[1], ",")
			src := strings.TrimSuffix(f[2], ",")
			if sameReg(dst, src) && foldable(dst) {
				if c, err := strconv.Atoi(f[3]); err == nil {
					delta[canonReg(dst)] += c
					continue
				}
			}
		}
		// Rebase a memory access on the pending delta.
		if op, val, base, off, okm := rv32SplitMem(body); okm {
			if d := delta[canonReg(val)]; d != 0 {
				materialiseOne(val)
			}
			if d := delta[canonReg(base)]; d != 0 && foldable(base) {
				if no := off + d; no >= -2040 && no <= 2040 {
					rebased := "\t" + op + " " + val + ", " + strconv.Itoa(no) + "(" + base + ")"
					if cmt != "" {
						rebased += " " + cmt
					}
					out = append(out, rebased)
					continue
				}
			}
		}
		// Any other instruction: materialise the deltas of every register it
		// mentions, then emit it unchanged.
		mentioned := make([]string, 0, len(delta))
		for r := range delta {
			if rv32HasReg(body, r) {
				mentioned = append(mentioned, r)
			}
		}
		sort.Strings(mentioned)
		for _, r := range mentioned {
			materialiseOne(r)
		}
		out = append(out, line)
	}
	flush()
	return out
}
