package native32

import (
	"strconv"
	"strings"
)

// Loop accumulator promotion.
//
// The emitter is a stack machine and a value that survives the back edge of a
// loop lives in the frame pool.  For an accumulator that the source keeps in
// memory (`*r += a*b` inside an inner loop) this shows up as one load and one
// store per element:
//
//	.L10:                          .L10:
//	  sub  a4, s3, s2                sw   a7, 0(s9)      # previous value
//	  slti a4, a4, 4                 sub  a4, s3, s2
//	  bnez a4, .L10_ut               slti a4, a4, 4
//	  lw   a7, 0(s9)                 bnez a4, .L10_ut
//	  lh   a6, 0(t0)          ==>    lh   a6, 0(t0)
//	  lh   a1, 0(t1)                 lh   a1, 0(t1)
//	  add  t1, t1, t2                add  t1, t1, t2
//	  mul  a0, a6, a1                mul  a0, a6, a1
//	  add  a7, a7, a0                add  a7, a7, a0
//	  sw   a7, 0(s9)                 ...
//	  ...
//	  j    .L10                      j    .L10
//
// The value only has to reach memory when the loop is left, and every way out
// of the block passes the top of the block first, so the store moves there and
// the load moves to the preheader.

// rv32PromoteLoopAccumulators rewrites every self-loop block whose only memory
// writes go to one loop-invariant address.
func rv32PromoteLoopAccumulators(lines []string) []string {
	for pass := 0; pass < 32; pass++ {
		next, ok := rv32PromoteOneLoopAccumulator(lines)
		if !ok {
			return lines
		}
		lines = next
	}
	return lines
}

func rv32PromoteOneLoopAccumulator(lines []string) ([]string, bool) {
	labelAt := map[string]int{}
	for i, line := range lines {
		if name, ok := rv32BlockName(line); ok {
			labelAt[name] = i
		}
	}
	for j := 0; j < len(lines); j++ {
		body, _, ok := rv32Body(lines[j])
		if !ok {
			continue
		}
		f := strings.Fields(body)
		if len(f) != 2 || f[0] != "j" {
			continue
		}
		start, ok := labelAt[f[1]]
		if !ok || start >= j {
			continue
		}
		// The label must be reached only by this back edge and by falling into
		// it: an extra entry point would skip the preheader load.
		if rv32BranchTargets(lines, f[1]) != 1 {
			continue
		}
		if out, ok := rv32PromoteBlockAccumulator(lines, start, j); ok {
			return out, true
		}
	}
	return nil, false
}

// rv32PromoteBlockAccumulator promotes the accumulator of the straight-line
// self-loop block [start, j] (label at start, `j label` at j).
func rv32PromoteBlockAccumulator(lines []string, start, j int) ([]string, bool) {
	type access struct {
		at        int
		store     bool
		reg, base string
		off       int
	}
	var mem []access
	for i := start + 1; i < j; i++ {
		b, cmt, ok := rv32Body(lines[i])
		if !ok {
			continue
		}
		if rv32IsCallBody(b) {
			return nil, false
		}
		op, val, mbase, moff, okm := rv32SplitMem(b)
		if !okm {
			continue
		}
		if op != "sw" && op != "sh" && op != "sb" &&
			op != "lw" && op != "lh" && op != "lhu" && op != "lb" && op != "lbu" {
			return nil, false
		}
		if strings.Contains(cmt, "goc32pool") && mbase == "sp" && op[0] == 's' {
			// A frame-pool slot is not part of the data the loop walks.
			continue
		}
		mem = append(mem, access{at: i, store: op[0] == 's', reg: val, base: mbase, off: moff})
	}
	if len(mem) < 2 {
		return nil, false
	}
	// The candidate is anchored on the first store: the address the loop writes
	// back to.  Loads of other addresses keep their meaning (they never write
	// memory), but a load through the same base register could alias the slot
	// and is only accepted for the slot itself.
	acc, base, off := "", "", 0
	for _, m := range mem {
		if m.store {
			acc, base, off = m.reg, m.base, m.off
			break
		}
	}
	if acc == "" || base == "sp" || base == acc || sameReg(base, acc) {
		return nil, false
	}
	if next, ok := rv32InlineAccPoolCopy(lines, start, j, acc); ok {
		return next, true
	}
	loadAt := -1
	var storeAt []int
	for _, m := range mem {
		if m.store {
			if m.reg != acc || m.base != base || m.off != off {
				return nil, false
			}
			storeAt = append(storeAt, m.at)
			continue
		}
		if m.base == base && m.off == off {
			if m.reg != acc || loadAt >= 0 {
				return nil, false
			}
			loadAt = m.at
			continue
		}
		if sameReg(m.base, base) {
			return nil, false
		}
	}
	if loadAt < 0 || len(storeAt) == 0 {
		return nil, false
	}
	// The address has to be the same in every iteration, and the accumulator
	// has to be free of any other definition in the block, otherwise the value
	// moved out of the block is not the one the source produced.
	drop := map[int]bool{loadAt: true}
	for _, i := range storeAt {
		drop[i] = true
	}
	seenLoad := false
	for i := start + 1; i < j; i++ {
		b, _, ok := rv32Body(lines[i])
		if !ok {
			continue
		}
		if sameReg(rv32Writes("\t"+b), base) {
			return nil, false
		}
		if i == loadAt {
			seenLoad = true
			continue
		}
		if sameReg(rv32Writes("\t"+b), acc) && !seenLoad {
			// A definition of the accumulator before the load would leave the
			// preheader load without a reader on the first iteration only, but
			// it also means the block computes a fresh value first: leave it.
			return nil, false
		}
	}
	out := make([]string, 0, len(lines)+2)
	// The load goes in front of the alignment directive that guards the loop
	// head, so the head keeps the alignment the unroller gave it.
	ins := start
	for ins > 0 {
		t := strings.TrimSpace(lines[ins-1])
		if strings.HasPrefix(t, ".balign") || strings.HasPrefix(t, ".p2align") {
			ins--
			continue
		}
		break
	}
	for i, line := range lines {
		if i == ins {
			// The preheader load, then the label, then the write-back of the
			// value the previous iteration left in the accumulator: every exit
			// from the block passes this point before it can leave.
			out = append(out, rv32MemLine("lw", acc, off, base))
		}
		if i == start {
			out = append(out, line)
			// The value the previous iteration left in the accumulator reaches
			// memory before anything can leave the block.
			out = append(out, rv32MemLine("sw", acc, off, base))
			continue
		}
		if drop[i] {
			continue
		}
		out = append(out, line)
	}
	return out, true
}

func rv32MemLine(op, reg string, off int, base string) string {
	return "\t" + op + " " + reg + ", " + strconv.Itoa(off) + "(" + base + ")"
}

// rv32InlineAccPoolCopy removes a frame-pool round trip of the accumulator
// inside the block: the emitter spills the value it is about to accumulate
// into, then reloads it into the scratch pair for one element of the unrolled
// body.  Both halves go and the scratch register is renamed, but only for
// q0/q1 - those two are dead at block boundaries, so nothing outside the block
// can observe the difference.
func rv32InlineAccPoolCopy(lines []string, start, j int, acc string) ([]string, bool) {
	for i := start + 1; i < j; i++ {
		b, cmt, ok := rv32Body(lines[i])
		if !ok || !strings.Contains(cmt, "goc32pool") {
			continue
		}
		op, val, mbase, moff, okm := rv32SplitMem(b)
		if !okm || op != "sw" || mbase != "sp" || !sameReg(val, acc) {
			continue
		}
		k := -1
		y := ""
		safe := true
		for q := i + 1; q < j; q++ {
			bq, _, okq := rv32Body(lines[q])
			if !okq {
				continue
			}
			if sameReg(rv32Writes("\t"+bq), acc) {
				safe = false
				break
			}
			opq, vq, baseq, offq, okm2 := rv32SplitMem(bq)
			if !okm2 || baseq != "sp" || offq != moff {
				continue
			}
			if opq != "lw" {
				safe = false
				break
			}
			k, y = q, vq
			break
		}
		if !safe || k < 0 {
			continue
		}
		if !sameReg(y, acc) && !sameReg(y, "q0") && !sameReg(y, "q1") {
			continue
		}
		out := make([]string, 0, len(lines))
		for q, line := range lines {
			if q == i || q == k {
				continue
			}
			if q > k && q <= j && !sameReg(y, acc) {
				line = rv32ReplaceRegInLine(line, y, acc)
			}
			out = append(out, line)
		}
		return out, true
	}
	return nil, false
}
