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
	xi     int   // body index of the induction term (-1 when it must be kept)
	yi     int   // body index of `slli y, x, k`
	zi     int   // body index of `add addr, c, y`
	k      int
	ptr    string
	step   string // register holding the per-iteration step, "" for 1<<k
	iv     string // the induction variable
	w      string // multiplier of the induction term, "" for the plain add form
	mi     int    // body index of the `mul` producing the term, -1 if none
	mdst   string // destination of that mul
	q      string // invariant added to the term, "" if none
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
			// Allocate one free t register per chain, plus one more for the
			// per-iteration step when the term is a multiplication.
			taken := map[string]bool{}
			pickFree := func() string {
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
						return cand
					}
				}
				return ""
			}
			okAlloc := true
			for i := range chains {
				ptr := pickFree()
				if ptr == "" {
					okAlloc = false
					break
				}
				taken[ptr] = true
				chains[i].ptr = ptr
				if chains[i].w != "" {
					st := pickFree()
					if st == "" {
						okAlloc = false
						break
					}
					taken[st] = true
					chains[i].step = st
				}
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
					// The mul that fed the induction term dies with it when the
					// term had no other reader.
					if c.mi >= 0 {
						if n, _ := usesOfDef(c.mdst, c.mi); n == 1 {
							del[c.mi] = true
						}
					}
				}
				del[c.yi] = true
				del[c.zi] = true
			}
			out := make([]string, 0, len(lines)+6)
			out = append(out, lines[:hPos]...)
			for _, c := range chains {
				if c.w != "" {
					out = append(out, "\tmul "+c.ptr+", "+c.iv+", "+c.w)
					if c.q != "" {
						out = append(out, "\tadd "+c.ptr+", "+c.ptr+", "+c.q)
					}
				} else if c.q != "" {
					out = append(out, "\tadd "+c.ptr+", "+c.iv+", "+c.q)
				} else {
					out = append(out, "\tmv "+c.ptr+", "+c.iv)
				}
				if c.k > 0 {
					out = append(out, "\tslli "+c.ptr+", "+c.ptr+", "+strconv.Itoa(c.k))
				}
				out = append(out, "\tadd "+c.ptr+", "+c.ptr+", "+c.c)
				if c.step != "" {
					if c.k > 0 {
						out = append(out, "\tslli "+c.step+", "+c.w+", "+strconv.Itoa(c.k))
					} else {
						out = append(out, "\tmv "+c.step+", "+c.w)
					}
				}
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
					c := chains[ci]
					if c.step != "" {
						out = append(out, "\tadd "+c.ptr+", "+c.ptr+", "+c.step)
					} else {
						out = append(out, "\taddi "+c.ptr+", "+c.ptr+", "+strconv.Itoa(1<<c.k))
					}
				}
			}
			out = append(out, lines[bEnd:]...)
			return out, true
		}
	}
	return lines, false
}

// rv32MatchIndChains finds every memory access in body whose address is
// `c + ((x) << k)` where x is an affine function of the induction variable --
// either `iv + q` or `iv * w` or `iv * w + q` -- and reports the instructions
// that become dead once the address is carried in a pointer.
func rv32MatchIndChains(body []string, iv string,
	invariant func(string) bool,
	defBefore func(string, int) int,
	nextDef func(string, int) int,
	usesOfDef func(string, int) (int, []int),
	readCount func(string, string) int) []rv32IndChain {

	// mulSplit reports `mul d, a, b`.
	mulSplit := func(ib string) (dst, a, b string, ok bool) {
		f := strings.Fields(ib)
		if len(f) != 4 || f[0] != "mul" {
			return "", "", "", false
		}
		return strings.TrimSuffix(f[1], ","), strings.TrimSuffix(f[2], ","), f[3], true
	}
	// term classifies the head of an address expression into the induction
	// variable, an optional multiplier, and an optional invariant added to it.
	// It also reports the `mul` that makes the multiplier, because that
	// instruction dies once the address is carried in a pointer.
	term := func(reg string, at int) (ivReg, w, q string, mi int, mdst string, ok bool) {
		d := defBefore(reg, at)
		if d < 0 {
			return "", "", "", -1, "", false
		}
		if dst, a, b, okA := rv32SplitAdd(body[d]); okA && sameReg(dst, reg) {
			for _, pair := range [][2]string{{a, b}, {b, a}} {
				t, other := pair[0], pair[1]
				if !invariant(other) {
					continue
				}
				if sameReg(t, iv) {
					return iv, "", other, -1, "", true
				}
				if md := defBefore(t, d); md >= 0 {
					if mdst2, ma, mb, okM := mulSplit(body[md]); okM && sameReg(mdst2, t) {
						for _, mp := range [][2]string{{ma, mb}, {mb, ma}} {
							if sameReg(mp[0], iv) && invariant(mp[1]) {
								return iv, mp[1], other, md, mdst2, true
							}
						}
					}
				}
			}
			return "", "", "", -1, "", false
		}
		if dst, a, b, okM := mulSplit(body[d]); okM && sameReg(dst, reg) {
			for _, mp := range [][2]string{{a, b}, {b, a}} {
				if sameReg(mp[0], iv) && invariant(mp[1]) {
					return iv, mp[1], "", d, dst, true
				}
			}
		}
		return "", "", "", -1, "", false
	}
	byAddr := map[string]*rv32IndChain{}
	var order []string
	for m, ib := range body {
		_, _, base, off, ok := rv32SplitMem(ib)
		if !ok || off < -2040 || off > 2040 {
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
		for _, pair := range [][2]string{{za, zb}, {zb, za}} {
			slliReg, cReg := pair[0], pair[1]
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
			xi := -1
			ivReg, w, q, mi, mdst := iv, "", "", -1, ""
			if !sameReg(ysrc, iv) {
				xi = defBefore(ysrc, yi)
				if xi < 0 {
					continue
				}
				var okf bool
				ivReg, w, q, mi, mdst, okf = term(ysrc, yi)
				if !okf || !sameReg(ivReg, iv) {
					continue
				}
			}
			if sameReg(base, iv) {
				continue
			}
			// One register can hold two different addresses inside a loop body
			// when it is redefined in between, so the chain is keyed by the
			// definition that produced the base, not by the register alone.
			key := canonReg(base) + "/" + strconv.Itoa(zi)
			if _, seen := byAddr[key]; !seen {
				byAddr[key] = &rv32IndChain{
					xi: xi, yi: yi, zi: zi, k: k,
					iv: iv, w: w, q: q, mi: mi, mdst: mdst, c: cReg, last: m,
				}
				order = append(order, key)
			}
			ch := byAddr[key]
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
	// Drop the induction term only when every use of it was rewritten.  Two
	// arrays sharing one index expression produce two chains over the same
	// term, so this has to be decided across all chains at once.
	allSlli := map[int]bool{}
	for _, c := range chains {
		allSlli[c.yi] = true
	}
	for i := range chains {
		c := &chains[i]
		if c.xi < 0 {
			continue
		}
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

