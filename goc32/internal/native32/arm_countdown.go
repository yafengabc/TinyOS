package native32

import (
	"os"
	"regexp"
	"strings"
)

// After the post-increment A load, the matrix inner loop still computes the B
// index and bumps a separate k counter:
//
//	mla   r0, r8, r6, r5
//	ldrsh r12, [r3, r0, lsl #1]
//	...
//	adds  r8, r8, #1
//	cmp   r8, r6
//	blo   .L10
//
// The loop's spare volatile register can hold the B index (starting at j,
// advancing by N per element), and a countdown replaces both the multiply and
// the compare:
//
//	ldrsh r12, [r3, r1, lsl #1]
//	adds  r1, r1, r6
//	...
//	subs  r8, r8, #1
//	bne   .L10
//
// The header guard and the zero-init are rewritten to match the countdown.
// Only the complete nested-loop shape with matching increment/cmp/branch tails
// and a spare volatile register absent from the loop is rewritten.
//
// Kill switch: TOSCC_NO_ARMCOUNTDOWN.

var (
	armCdMlaRe  = regexp.MustCompile(`^mla (r(?:[0-9]|1[0-2])), (r(?:[0-9]|1[0-2])), (r(?:[0-9]|1[0-2])), (r(?:[0-9]|1[0-2]))$`)
	armCdLdRe   = regexp.MustCompile(`^ldrsh (r(?:[0-9]|1[0-2])), \[(r(?:[0-9]|1[0-2])), (r(?:[0-9]|1[0-2])), lsl #1\]$`)
	armCdIncRe  = regexp.MustCompile(`^adds (r(?:[0-9]|1[0-2])), (r(?:[0-9]|1[0-2])), #1$`)
	armCdCmpRe  = regexp.MustCompile(`^cmp (r(?:[0-9]|1[0-2])), (r(?:[0-9]|1[0-2]))$`)
	armCdBccRe  = regexp.MustCompile(`^(bhi|bhs|blo|bls|beq|bne|bgt|ble|bge|blt) (\.L\S+)$`)
	armCdInitRe = regexp.MustCompile(`^(?:movs|movw) (r(?:[0-9]|1[0-2])), #0$`)
)

func armCountdownLoops(src string, wide bool) string {
	if !wide || os.Getenv("TOSCC_NO_ARMCOUNTDOWN") != "" {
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
		out = append(out, armCountdownFunc(lines[start:end])...)
		i = end
	}
	return strings.Join(out, "\n")
}

type armCdCopy struct {
	mlaIdx, ldIdx, incIdx, cmpIdx, brIdx int
	a, d, bbase, jreg                    string
	brTarget                             string
}

func armCountdownFunc(body []string) []string {
	for pass := 0; pass < 4; pass++ {
		next, ok := armCountdownOnce(body)
		if !ok {
			break
		}
		body = next
	}
	return body
}

func armCountdownOnce(body []string) ([]string, bool) {
	labels := map[string]int{}
	for i, line := range body {
		if name, ok := armIsLabelName(line); ok {
			labels[name] = i
		}
	}
	for _, r := range armLoopRegions(body) {
		start, end := r[0], r[1]
		if end <= start+5 || start >= len(body) {
			continue
		}
		startName, ok := armIsLabelName(body[start])
		if !ok {
			continue
		}
		// Header: nearest branch before the body, preceded by cmp k,N.
		bi := -1
		for i := start - 1; i >= 0 && i >= start-12; i-- {
			t, tok := armInsnText(body[i])
			if !tok {
				continue
			}
			f := strings.Fields(armStripComment(t))
			if len(f) > 0 && armHoistBranchLike(f[0]) {
				bi = i
				break
			}
		}
		if bi <= 0 {
			continue
		}
		tcmp, ok := armInsnText(body[bi-1])
		if !ok {
			continue
		}
		cm := armCdCmpRe.FindStringSubmatch(armStripComment(tcmp))
		if cm == nil {
			continue
		}
		k, nreg := cm[1], cm[2]
		if k == nreg {
			continue
		}
		hb, ok := armInsnText(body[bi])
		if !ok {
			continue
		}
		hm := armCdBccRe.FindStringSubmatch(armStripComment(hb))
		if hm == nil || hm[1] != "bhs" {
			continue
		}
		lex := hm[2]
		lexPos, ok := labels[lex]
		if !ok || lexPos != end+1 {
			continue
		}
		// Counter zeroed before the guard.
		initIdx := -1
		for i := bi - 2; i >= 0 && i >= bi-9; i-- {
			if _, ok := armIsLabelName(body[i]); ok {
				continue
			}
			t, ok := armInsnText(body[i])
			if !ok {
				continue
			}
			b := armStripComment(t)
			if armHasReg(b, k) {
				if zm := armCdInitRe.FindStringSubmatch(b); zm != nil && zm[1] == k {
					initIdx = i
				}
				break
			}
		}
		if initIdx < 0 {
			continue
		}
		// Setup between guard and body: straight-line and must not touch k.
		good := true
		for i := bi + 1; i < start; i++ {
			t, ok := armInsnText(body[i])
			if !ok {
				good = false
				break
			}
			b := armStripComment(t)
			f := strings.Fields(b)
			if len(f) > 0 && armHoistBranchLike(f[0]) {
				good = false
				break
			}
			if armWrites(b) == k {
				good = false
				break
			}
		}
		if !good {
			continue
		}
		// Find mla+ldrsh copies.
		var copies []armCdCopy
		jreg := ""
		for i := start + 1; i+1 < end; i++ {
			t1, ok1 := armInsnText(body[i])
			t2, ok2 := armInsnText(body[i+1])
			if !ok1 || !ok2 {
				continue
			}
			m1 := armCdMlaRe.FindStringSubmatch(armStripComment(t1))
			m2 := armCdLdRe.FindStringSubmatch(armStripComment(t2))
			if m1 == nil || m2 == nil || m1[2] != k || m1[3] != nreg || m2[3] != m1[1] {
				continue
			}
			a := m1[1]
			d, bbase := m2[1], m2[2]
			jr := m1[4]
			if !armVolatile(a) || jr == k || jr == nreg || jr == a || a == k || a == nreg ||
				d == k || d == nreg || d == jr || d == bbase || a == bbase {
				continue
			}
			if jreg == "" {
				jreg = jr
			} else if jr != jreg {
				continue
			}
			copies = append(copies, armCdCopy{mlaIdx: i, ldIdx: i + 1, a: a, d: d, bbase: bbase, jreg: jr})
		}
		if len(copies) == 0 || jreg == "" ||
			armLoopWritesReg(body, start, end, jreg) || armLoopWritesReg(body, start, end, nreg) {
			continue
		}
		// Validate tails and dead old mla destination.
		for ci := range copies {
			c := &copies[ci]
			segEnd := end
			if ci+1 < len(copies) {
				segEnd = copies[ci+1].mlaIdx - 1
			}
			if c.a != c.d {
				for i := c.ldIdx + 1; i <= segEnd; i++ {
					t, ok := armInsnText(body[i])
					if !ok {
						if _, isLab := armIsLabelName(body[i]); isLab && armVolatile(c.a) {
							break
						}
						continue
					}
					b := armStripComment(t)
					if armHasReg(b, c.a) {
						if armWrites(b) != c.a || armReadsReg(b, c.a) {
							good = false
						}
						break
					}
				}
			}
			for i := c.ldIdx + 1; i <= segEnd && i < len(body); i++ {
				t, ok := armInsnText(body[i])
				if !ok {
					good = false
					break
				}
				b := armStripComment(t)
				f := strings.Fields(b)
				if len(f) > 0 && armHoistBranchLike(f[0]) {
					good = false
					break
				}
				im := armCdIncRe.FindStringSubmatch(b)
				if im == nil {
					continue
				}
				if im[1] != k || im[2] != k || i+2 > segEnd {
					good = false
					break
				}
				t2, ok2 := armInsnText(body[i+1])
				t3, ok3 := armInsnText(body[i+2])
				if !ok2 || !ok3 {
					good = false
					break
				}
				cm2 := armCdCmpRe.FindStringSubmatch(armStripComment(t2))
				bm := armCdBccRe.FindStringSubmatch(armStripComment(t3))
				if cm2 == nil || cm2[1] != k || cm2[2] != nreg || bm == nil {
					good = false
					break
				}
				if (bm[2] == lex && bm[1] != "bhs") ||
					(bm[2] == startName && bm[1] != "blo") {
					good = false
					break
				}
				c.incIdx, c.cmpIdx, c.brIdx = i, i+1, i+2
				c.brTarget = bm[2]
				break
			}
			if !good || c.incIdx == 0 {
				good = false
				break
			}
			if c.brTarget != lex && c.brTarget != startName {
				good = false
				break
			}
		}
		if !good {
			continue
		}
		// Every mention of k in the loop must be one of the transformed
		// mla/inc/cmp uses.
		allowed := map[int]bool{}
		for _, c := range copies {
			allowed[c.mlaIdx] = true
			allowed[c.incIdx] = true
			allowed[c.cmpIdx] = true
		}
		for i := start; i <= end; i++ {
			if allowed[i] {
				continue
			}
			t, ok := armInsnText(body[i])
			if !ok {
				continue
			}
			if armHasReg(armStripComment(t), k) {
				good = false
				break
			}
		}
		if !good {
			continue
		}
		// Choose a spare volatile register absent from the loop.
		idxReg := ""
		for _, cand := range []string{"r1", "r2", "r3", "r12"} {
			if cand == k || cand == nreg || cand == jreg || armLoopMentionsReg(body, start, end, cand) {
				continue
			}
			idxReg = cand
			break
		}
		if idxReg == "" {
			continue
		}
		repl := map[int]string{}
		drop := map[int]bool{}
		for _, c := range copies {
			drop[c.mlaIdx] = true
			repl[c.ldIdx] = "\tldrsh " + c.d + ", [" + c.bbase + ", " + idxReg + ", lsl #1]\n\tadds " + idxReg + ", " + idxReg + ", " + nreg
			br := "bne " + c.brTarget
			if c.brTarget == lex {
				br = "beq " + lex
			}
			repl[c.incIdx] = "\tsubs " + k + ", " + k + ", #1\n\t" + br
			drop[c.cmpIdx] = true
			drop[c.brIdx] = true
		}
		out := make([]string, 0, len(body)+len(copies))
		for i, line := range body {
			if i == initIdx {
				out = append(out, "\tmov "+k+", "+nreg)
				continue
			}
			if i == bi-1 {
				out = append(out, "\tcmp "+k+", #0")
				continue
			}
			if i == bi {
				out = append(out, "\tbeq "+lex)
				continue
			}
			if i == start {
				out = append(out, "\tmov "+idxReg+", "+jreg)
			}
			if drop[i] {
				continue
			}
			if nl, ok := repl[i]; ok {
				out = append(out, strings.Split(nl, "\n")...)
				continue
			}
			out = append(out, line)
		}
		return out, true
	}
	return body, false
}
