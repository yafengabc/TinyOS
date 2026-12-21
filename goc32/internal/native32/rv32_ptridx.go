package native32

import (
	"strconv"
	"strings"
)

// rv32PointerizeInducedLoops is the parameter-based cousin of
// rv32PointerizeLoops.  The earlier pass only recognizes an address prologue
// that starts from `la base, sym`; a loop over a function argument, which is
// what CoreMark's core_matrix.c is made of, looks like this:
//
//	.Lbody:
//	  add  x, b, i        ; b loop-invariant, i the induction variable
//	  slli y, x, K
//	  add  addr, c, y     ; c loop-invariant
//	  lh   v, 0(addr)
//	  ...
//	  addi i, i, 1
//	  bltu i, n, .Lbody
//
// and the three address instructions are re-executed for every element.  Since
// the address is affine in i with stride 1, it can be carried in a pointer:
//
//	  (before the header)
//	  add  p, b, i
//	  slli p, p, K
//	  add  p, p, c
//	.Lbody:
//	  lh   v, 0(p)
//	  ...
//	  addi p, p, 1<<K
//	  addi i, i, 1
//	  bltu i, n, .Lbody
//
// The loop condition and the induction variable are left untouched, so the
// exit state of the loop does not change.  Only loops with the rotated guard
// shape (header tests, latch branches back to the body label), a straight-line
// body, and a free t register are rewritten; the head `add` is deleted only
// when every one of its uses was rewritten, which is what happens when two
// arrays share one index expression.
func rv32PointerizeInducedLoops(lines []string) []string {
	return rv32TryPointerizeInduced(lines)
}

func rv32TryPointerizeInduced(lines []string) []string {
	for pass := 0; pass < 16; pass++ {
		cur, changed := rv32PointerizeInducedOnce(lines)
		if !changed {
			break
		}
		lines = cur
	}
	return lines
}

// rv32IndChain is one rewritten address expression inside a loop body.
type rv32IndChain struct {
	mem    []int // body indices of the memory accesses that used the address
	xi     int   // body index of `add x, p, q` (-1 when it must be kept)
	yi     int   // body index of `slli y, x, k`
	zi     int   // body index of `add addr, c, y`
	k      int
	ptr    string
	p, q   string // operands of the head add, in source order
	c      string // invariant added by the address add
	last   int    // body index of the last memory access
}

func rv32PointerizeInducedOnce(lines []string) ([]string, bool) {
	for fPos := 1; fPos < len(lines); fPos++ {
		bodyLabel, ok := armIsLabelName(lines[fPos])
		if !ok || bodyLabel == "" {
			continue
		}
		// The latch must be the only branch back to the body label.
		if rv32BranchTargets(lines, bodyLabel) != 1 {
			continue
		}
		// Header: walk back over the guard block to its label.
		hPos := -1
		for j := fPos - 1; j >= 0; j-- {
			if _, ok := armIsLabelName(lines[j]); ok {
				hPos = j
				break
			}
			if strings.TrimSpace(lines[j]) == "" {
				continue
			}
			ib, _, ok := rv32Body(lines[j])
			if !ok {
				hPos = -2
				break
			}
			_ = ib
		}
		if hPos < 0 || hPos+1 >= fPos {
			continue
		}
		hLabel, ok := armIsLabelName(lines[hPos])
		if !ok || hLabel == "" || rv32BranchTargets(lines, hLabel) != 0 {
			continue
		}
		// The header must fall through into the loop.
		if hPos-1 >= 0 {
			if _, isLab := armIsLabelName(lines[hPos-1]); isLab {
				continue
			}
			if pb, _, ok := rv32Body(lines[hPos-1]); ok {
				if rv32BlockEndsFlow(strings.Fields(pb)[0]) {
					continue
				}
			}
		}
		// Header must end in a conditional branch (the guard).
		hLast := ""
		for j := hPos + 1; j < fPos; j++ {
			if ib, _, ok := rv32Body(lines[j]); ok {
				hLast = ib
			}
		}
		if _, _, _, ok := rv32SplitCondBranch(hLast); !ok {
			continue
		}
		// Collect the straight-line body.
		bEnd := len(lines)
		for j := fPos + 1; j < len(lines); j++ {
			if _, isLab := armIsLabelName(lines[j]); isLab {
				bEnd = j
				break
			}
		}
		if bEnd == len(lines) {
			continue
		}
		// Latch: exactly one branch back to the body, no calls.
		backIdx := -1
		latchGood := true
		for j := bEnd + 1; j < len(lines); j++ {
			if _, isLab := armIsLabelName(lines[j]); isLab {
				break
			}
			ib, _, ok := rv32Body(lines[j])
			if !ok {
				continue
			}
			mn := strings.Fields(ib)[0]
			if _, _, tgt, okc := rv32SplitCondBranch(ib); okc && tgt == bodyLabel {
				if backIdx >= 0 {
					latchGood = false
				}
				backIdx = j
				continue
			}
			if rv32BlockEndsFlow(mn) {
				latchGood = false
				break
			}
		}
		if !latchGood || backIdx < 0 {
			continue
		}
		lastAfter := false
		for j := backIdx + 1; j < len(lines); j++ {
			if strings.TrimSpace(lines[j]) == "" {
				continue
			}
			if _, isLab := armIsLabelName(lines[j]); isLab {
				lastAfter = true
			}
			break
		}
		if !lastAfter {
			continue
		}
		// Straight-line body, no control flow inside.
		var body []string
		var bodyAt []int
		good := true
		for j := fPos + 1; j < bEnd; j++ {
			ib, _, ok := rv32Body(lines[j])
			if !ok {
				continue
			}
			if _, _, _, okc := rv32SplitCondBranch(ib); okc || rv32BlockEndsFlow(strings.Fields(ib)[0]) {
				good = false
				break
			}
			body = append(body, ib)
			bodyAt = append(bodyAt, j)
		}
		if !good || len(body) < 6 {
			continue
		}
		var latch []string
		for j := bEnd + 1; j <= backIdx; j++ {
			if ib, _, ok := rv32Body(lines[j]); ok {
				latch = append(latch, ib)
			}
		}
		// Def-use inside the body.
		defs := map[string][]int{}
		for i, ib := range body {
			if w := rv32Writes("\t" + ib); w != "" {
				ck := canonReg(w)
				defs[ck] = append(defs[ck], i)
			}
		}
		defBefore := func(reg string, at int) int {
			best := -1
			for _, d := range defs[canonReg(reg)] {
				if d < at {
					best = d
				}
			}
			return best
		}
		nextDef := func(reg string, d int) int {
			for _, nd := range defs[canonReg(reg)] {
				if nd > d {
					return nd
				}
			}
			return len(body)
		}
		readCount := func(ib, reg string) int {
			n := rv32CountReg(ib, reg)
			if sameReg(rv32Writes("\t"+ib), reg) {
				n--
			}
			if n < 0 {
				n = 0
			}
			return n
		}
		usesOfDef := func(reg string, d int) (count int, sites []int) {
			nd := nextDef(reg, d)
			for k := d + 1; k < nd; k++ {
				if readCount(body[k], reg) > 0 {
					count++
					sites = append(sites, k)
				}
			}
			return count, sites
		}
		// Loop invariance: not written in the header, body or latch.
		invariant := func(reg string) bool {
			if reg == "" {
				return false
			}
			for _, ib := range body {
				if sameReg(rv32Writes("\t"+ib), reg) {
					return false
				}
			}
			for _, ib := range latch {
				if sameReg(rv32Writes("\t"+ib), reg) {
					return false
				}
			}
			for j := hPos + 1; j < fPos; j++ {
				if sameReg(rv32Writes(lines[j]), reg) {
					return false
				}
			}
			return true
		}
		// Induction variable candidates: `addi i, i, 1` once per iteration.
		var ivs []string
		for _, ib := range append(append([]string{}, body...), latch...) {
			f := strings.Fields(ib)
			if len(f) == 4 && f[0] == "addi" {
				r := strings.TrimSuffix(f[1], ",")
				if sameReg(r, strings.TrimSuffix(f[2], ",")) && f[3] == "1" {
					ivs = append(ivs, r)
				}
			}
		}
		for _, iv := range ivs {
			ivOK := true
			inc := 0
			check := func(ib string) {
				if rv32AddiInc(ib, iv) {
					inc++
					return
				}
				if sameReg(rv32Writes("\t"+ib), iv) {
					ivOK = false
				}
			}
			for _, ib := range body {
				check(ib)
			}
			for _, ib := range latch {
				check(ib)
			}
			if !ivOK || inc != 1 {
				continue
			}
			for j := hPos + 1; j < fPos; j++ {
				if sameReg(rv32Writes(lines[j]), iv) {
					ivOK = false
				}
			}
			if !ivOK {
				continue
			}
			chains := rv32MatchIndChains(body, iv, invariant, defBefore, nextDef, usesOfDef, readCount)
			if len(chains) == 0 {
				continue
			}
			// Allocate one free t register per chain.
			taken := map[string]bool{}
			okAlloc := true
			for i := range chains {
				ptr := ""
				for _, cand := range []string{"t0", "t1", "t2", "t3", "t4", "t5", "t6"} {
					if taken[cand] {
						continue
					}
					used := false
					for _, l := range lines {
						if ib, _, ok := rv32Body(l); ok && rv32HasReg(ib, cand) {
							used = true
							break
						}
					}
					if !used {
						ptr = cand
						break
					}
				}
				if ptr == "" {
					okAlloc = false
					break
				}
				taken[ptr] = true
				chains[i].ptr = ptr
			}
			if !okAlloc {
				continue
			}
			// Rewrite.
			del := map[int]bool{}
			memOf := map[int]int{}   // body index -> chain
			bumpAfter := map[int]int{} // body index -> chain
			for ci := range chains {
				c := &chains[ci]
				for _, m := range c.mem {
					memOf[m] = ci
				}
				bumpAfter[c.last] = ci
				if c.xi >= 0 {
					del[c.xi] = true
				}
				del[c.yi] = true
				del[c.zi] = true
			}
			out := make([]string, 0, len(lines)+6)
			out = append(out, lines[:hPos]...)
			for _, c := range chains {
				out = append(out, "\tadd "+c.ptr+", "+c.p+", "+c.q)
				if c.k > 0 {
					out = append(out, "\tslli "+c.ptr+", "+c.ptr+", "+strconv.Itoa(c.k))
				}
				out = append(out, "\tadd "+c.ptr+", "+c.ptr+", "+c.c)
			}
			out = append(out, lines[hPos:fPos+1]...)
			bi := 0
			for j := fPos + 1; j < bEnd; j++ {
				ib, cmt, ok := rv32Body(lines[j])
				if !ok {
					out = append(out, lines[j])
					continue
				}
				cur := bi
				bi++
				if del[cur] {
					continue
				}
				line := lines[j]
				if ci, isMem := memOf[cur]; isMem {
					op, val, _, off, okm := rv32SplitMem(ib)
					if !okm {
						out = append(out, line)
						continue
					}
					rebased := "\t" + op + " " + val + ", " + strconv.Itoa(off) + "(" + chains[ci].ptr + ")"
					if cmt != "" {
						rebased += " " + cmt
					}
					line = rebased
				}
				out = append(out, line)
				if ci, isLast := bumpAfter[cur]; isLast {
					out = append(out, "\taddi "+chains[ci].ptr+", "+chains[ci].ptr+", "+strconv.Itoa(1<<chains[ci].k))
				}
			}
			out = append(out, lines[bEnd:]...)
			return out, true
		}
	}
	return lines, false
}

// rv32MatchIndChains finds every memory access in body whose address is
// `c + ((p op q) << k)` with i as the induction variable, and reports the
// instructions that become dead once the address is carried in a pointer.
func rv32MatchIndChains(body []string, iv string,
	invariant func(string) bool,
	defBefore func(string, int) int,
	nextDef func(string, int) int,
	usesOfDef func(string, int) (int, []int),
	readCount func(string, string) int) []rv32IndChain {

	type key struct {
		zi, yi, xi int
	}
	byAddr := map[string]*rv32IndChain{}
	var order []string
	for m, ib := range body {
		_, _, base, off, ok := rv32SplitMem(ib)
		if !ok {
			continue
		}
		if off < -2040 || off > 2040 {
			continue
		}
		zi := defBefore(base, m)
		if zi < 0 {
			continue
		}
		if nextDef(base, zi) != len(body) && nextDef(base, zi) <= m {
			continue
		}
		zdst, za, zb, okz := rv32SplitAdd(body[zi])
		if !okz || !sameReg(zdst, base) {
			continue
		}
		for _, pair := range [][2]string{{za, zb}, {zb, za}} {			slliReg, cReg := pair[0], pair[1]
			if sameReg(slliReg, cReg) || !invariant(cReg) {
				continue
			}
			yi := defBefore(slliReg, zi)
			if yi < 0 {
				continue
			}
			ydst, ysrc, k, oky := rv32SplitSlli(body[yi])
			if !oky || !sameReg(ydst, slliReg) || k < 0 || k > 7 {
				continue
			}
			if n, _ := usesOfDef(slliReg, yi); n != 1 {
				continue
			}
			xi := defBefore(ysrc, yi)
			if xi < 0 {
				continue
			}
			xdst, xa, xb, okx := rv32SplitAdd(body[xi])
			if !okx || !sameReg(xdst, ysrc) {
				continue
			}
			var p, q string
			switch {
			case sameReg(xa, iv) && invariant(xb):
				p, q = xa, xb
			case sameReg(xb, iv) && invariant(xa):
				p, q = xb, xa
			default:
				continue
			}
			if sameReg(xdst, iv) || sameReg(ysrc, iv) || sameReg(base, iv) {
				continue
			}
			if _, seen := byAddr[canonReg(base)]; !seen {
				byAddr[canonReg(base)] = &rv32IndChain{
					xi: xi, yi: yi, zi: zi, k: k,
					p: p, q: q, c: cReg, last: m,
				}
				order = append(order, canonReg(base))
			}
			ch := byAddr[canonReg(base)]
			ch.mem = append(ch.mem, m)
			if m > ch.last {
				ch.last = m
			}
			break
		}
	}
	chains := make([]rv32IndChain, 0, len(order))
	for _, k := range order {
		chains = append(chains, *byAddr[k])
	}
	// Keep the head add only when every use of it was rewritten.  Two arrays
	// sharing one index expression produce two chains over the same head, so
	// this has to be decided across all chains at once.
	allSlli := map[int]bool{}
	for _, c := range chains {
		allSlli[c.yi] = true
	}
	for i := range chains {
		c := &chains[i]
		_, sites := usesOfDef(rv32SplitAddDst(body[c.xi]), c.xi)
		keep := false
		for _, s := range sites {
			if !allSlli[s] {
				keep = true
				break
			}
		}
		if keep {
			c.xi = -1
		}
	}
	return chains
}

// rv32SplitAddDst returns the destination of `add d, a, b`.
func rv32SplitAddDst(body string) string {
	d, _, _, ok := rv32SplitAdd(body)
	if !ok {
		return ""
	}
	return d
}
