package native32

import (
	"os"
	"regexp"
	"strings"
)

// In the unrolled matrix inner loop an indexed short load recomputes the row
// base every element:
//
//	adds  r12, r1, r8
//	ldrsh r4, [r11, r12, lsl #1]
//
// If the index is `rowBase + k`, k steps by one per element and exits on
// k == N, the load can post-increment the base instead:
//
//	ldrsh r4, [r11], #2
//
// The base is restored at the inner-loop exit (subtracting N*2, since N
// elements were consumed) and advanced by one row (adding N*2) at the outer
// loop's continuation label.  The pass only matches a complete nested loop
// shape with a zero-initialized inner counter, matching increment/compare
// per copy, and a base register untouched elsewhere in the function.
//
// Kill switch: TOSCC_NO_ARMPOSTIDX.

var (
	armPostAddRe  = regexp.MustCompile(`^adds (r(?:[0-9]|1[0-2])), (r(?:[0-9]|1[0-2])), (r(?:[0-9]|1[0-2]))$`)
	armPostLdRe   = regexp.MustCompile(`^ldrsh (r(?:[0-9]|1[0-2])), \[(r(?:[0-9]|1[0-2])), (r(?:[0-9]|1[0-2])), lsl #1\]$`)
	armPostIncRe  = regexp.MustCompile(`^adds (r(?:[0-9]|1[0-2])), (r(?:[0-9]|1[0-2])), #1$`)
	armPostZeroRe = regexp.MustCompile(`^(?:movs|movw) (r(?:[0-9]|1[0-2])), #0$`)
	armPostCmpRe  = regexp.MustCompile(`^cmp (r(?:[0-9]|1[0-2])), (r(?:[0-9]|1[0-2]))$`)
	armPostBccRe  = regexp.MustCompile(`^(bhi|bhs|blo|bls|beq|bne|bgt|ble|bge|blt|b) (\.L\S+)$`)
)

func armPostIncArrayLoads(src string, wide bool) string {
	if !wide || os.Getenv("TOSCC_NO_ARMPOSTIDX") != "" {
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
		out = append(out, armPostIncFunc(lines[start:end])...)
		i = end
	}
	return strings.Join(out, "\n")
}

type armPostPair struct {
	idx, next int
	t, d      string
}

func armPostIncFunc(body []string) []string {
	// Process one loop at a time; after a rewrite the inner-loop pair is
	// gone, so the next pass either finds another function loop or stops.
	for pass := 0; pass < 4; pass++ {
		next, ok := armPostIncOnce(body)
		if !ok {
			break
		}
		body = next
	}
	return body
}

func armPostIncOnce(body []string) ([]string, bool) {
	labels := map[string]int{}
	firstLocal := len(body)
	for i, line := range body {
		if name, ok := armIsLabelName(line); ok {
			labels[name] = i
			if firstLocal == len(body) && strings.HasPrefix(name, ".L") {
				firstLocal = i
			}
		}
	}
	for _, r := range armLoopRegions(body) {
		start, end := r[0], r[1]
		if end <= start+4 || start >= len(body) {
			continue
		}
		// Collect adjacent adds+ldrsh pairs in the loop.
		var pairs []armPostPair
		var pairLd = map[int]bool{}
		base, row, k := "", "", ""
		for i := start + 1; i+1 < end; i++ {
			t1, ok1 := armInsnText(body[i])
			t2, ok2 := armInsnText(body[i+1])
			if !ok1 || !ok2 {
				continue
			}
			m1 := armPostAddRe.FindStringSubmatch(armStripComment(t1))
			if m1 == nil {
				continue
			}
			m2 := armPostLdRe.FindStringSubmatch(armStripComment(t2))
			if m2 == nil || m2[1] == m1[1] || m2[3] != m1[1] {
				continue
			}
			if base == "" {
				base, row, k = m2[2], m1[2], m1[3]
			}
			if m2[2] != base || m1[2] != row || m1[3] != k {
				continue
			}
			if m2[1] == base || m2[1] == row || m2[1] == k {
				continue
			}
			if base == row || base == k || row == k {
				continue
			}
			pairs = append(pairs, armPostPair{i, i + 1, m1[1], m2[1]})
			pairLd[i+1] = true
		}
		if base == "" || len(pairs) == 0 {
			continue
		}
		if !armVolatile(pairs[0].t) || armLoopWritesReg(body, start, end, base) ||
			armLoopWritesReg(body, start, end, row) {
			continue
		}
		// Find the comparator N from the loop's counter test; it must not be
		// written in the loop.
		nreg := ""
		for _, line := range body[start : end+1] {
			t, ok := armInsnText(line)
			if !ok {
				continue
			}
			if cm := armPostCmpRe.FindStringSubmatch(armStripComment(t)); cm != nil && cm[1] == k {
				nreg = cm[2]
				break
			}
		}
		if nreg == "" || armLoopWritesReg(body, start, end, nreg) {
			continue
		}
		// Each pair must be followed by one k increment and one cmp k,N, and
		// each removed temporary must be dead at its next mention.
		good := true
		incCount := 0
		for pi, p := range pairs {
			segEnd := end - 1
			if pi+1 < len(pairs) {
				segEnd = pairs[pi+1].idx - 1
			}
			incAt, cmpAt := -1, -1
			for i := p.next + 1; i <= segEnd; i++ {
				t, ok := armInsnText(body[i])
				if !ok {
					good = false
					break
				}
				b := armStripComment(t)
				if im := armPostIncRe.FindStringSubmatch(b); im != nil &&
					im[1] == k && im[2] == k {
					if incAt >= 0 {
						good = false
						break
					}
					incAt = i
					continue
				}
				if cm := armPostCmpRe.FindStringSubmatch(b); cm != nil &&
					cm[1] == k && cm[2] == nreg && incAt >= 0 && cmpAt < 0 {
					cmpAt = i
				}
			}
			if !good || incAt < 0 || cmpAt < 0 {
				good = false
				break
			}
			incCount++
			if p.d != p.t {
				// The index temporary's next mention must be a pure write.
				for i := p.next + 1; i <= end; i++ {
					t, ok := armInsnText(body[i])
					if !ok {
						if _, isLab := armIsLabelName(body[i]); isLab {
							if armVolatile(p.t) {
								break
							}
						}
						continue
					}
					b := armStripComment(t)
					if armHasReg(b, p.t) {
						if armWrites(b) != p.t || armReadsReg(b, p.t) {
							good = false
						}
						break
					}
					f := strings.Fields(b)
					if len(f) > 0 && armHoistBranchLike(f[0]) {
						if !armVolatile(p.t) {
							good = false
						}
						break
					}
				}
			}
			if !good {
				break
			}
		}
		if !good || incCount != len(pairs) {
			continue
		}
		// Header guard: the nearest branch before the loop body is the guard
		// branch, preceded by `cmp k,N`; only straight-line setup sits between
		// the guard and the body label.  The guard target is the label
		// immediately after the backedge.
		bi := -1
		for i := start - 1; i >= 0 && i >= start-12; i-- {
			t, ok := armInsnText(body[i])
			if !ok {
				if _, isLab := armIsLabelName(body[i]); isLab {
					continue
				}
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
		cm := armPostCmpRe.FindStringSubmatch(armStripComment(tcmp))
		if cm == nil || cm[1] != k || cm[2] != nreg {
			continue
		}
		hdrCmp := bi - 1
		hdrBranch, ok := armInsnText(body[bi])
		if !ok {
			continue
		}
		hm := armPostBccRe.FindStringSubmatch(armStripComment(hdrBranch))
		if hm == nil || hm[1] == "b" {
			continue
		}
		exitLabel := hm[2]
		lexPos, ok := labels[exitLabel]
		if !ok || lexPos <= end || lexPos != end+1 {
			continue
		}
		// Setup between guard branch and loop label must be straight-line.
		for i := bi + 1; i < start; i++ {
			t, ok := armInsnText(body[i])
			if !ok {
				good = false
				break
			}
			f := strings.Fields(armStripComment(t))
			if len(f) > 0 && armHoistBranchLike(f[0]) {
				good = false
				break
			}
		}
		if !good {
			continue
		}
		// Counter zeroing before the guard.
		zeroed := false
		for i := hdrCmp - 1; i >= 0 && i >= hdrCmp-8; i-- {
			if _, ok := armIsLabelName(body[i]); ok {
				continue
			}
			t, ok := armInsnText(body[i])
			if !ok {
				continue
			}
			b := armStripComment(t)
			if armHasReg(b, k) {
				if zm := armPostZeroRe.FindStringSubmatch(b); zm != nil && zm[1] == k {
					zeroed = true
				}
				break
			}
		}
		if !zeroed {
			continue
		}
		// Outer row advance: at the j-loop continue block after Lexit, the
		// next label receives `adds base, base, N, lsl #1`.
		if lexPos+4 >= len(body) {
			continue
		}
		outerPos := -1
		if t, ok := armInsnText(body[lexPos+1]); ok {
			jinc := armPostIncRe.FindStringSubmatch(armStripComment(t))
			if jinc != nil && jinc[1] == jinc[2] {
				jr := jinc[1]
				if t2, ok := armInsnText(body[lexPos+2]); ok {
					if jc := armPostCmpRe.FindStringSubmatch(armStripComment(t2)); jc != nil &&
						jc[1] == jr && jc[2] == nreg {
						if t3, ok := armInsnText(body[lexPos+3]); ok {
							if jb := armPostBccRe.FindStringSubmatch(armStripComment(t3)); jb != nil &&
								strings.HasPrefix(jb[1], "b") {
								if jpos, ok := labels[jb[2]]; ok && jpos < lexPos {
									if _, ok := armIsLabelName(body[lexPos+4]); ok && lexPos+5 < len(body) {
										if t4, ok := armInsnText(body[lexPos+5]); ok &&
											armSetsFlags(armStripComment(t4)) {
											outerPos = lexPos + 4
										}
									}
								}
							}
						}
					}
				}
			}
		}
		if outerPos < 0 {
			continue
		}
		// Base register must be untouched after the prologue except for these
		// pair loads and push/pop save/restore.
		for i, line := range body {
			if i < firstLocal || pairLd[i] {
				continue
			}
			t, ok := armInsnText(line)
			if !ok {
				continue
			}
			f := strings.Fields(armStripComment(t))
			if len(f) > 0 && (f[0] == "push" || f[0] == "pop") {
				continue
			}
			if armHasReg(armStripComment(t), base) {
				good = false
				break
			}
		}
		if !good {
			continue
		}
		// Apply: replace each add+ldrsh pair with post-increment ldrsh, then
		// insert the restore after Lexit and row advance after Louter.
		drop := map[int]bool{}
		replace := map[int]string{}
		for _, p := range pairs {
			replace[p.idx] = "\tldrsh " + p.d + ", [" + base + "], #2"
			drop[p.idx+1] = true
		}
		out := make([]string, 0, len(body)+2)
		for i, line := range body {
			if drop[i] {
				continue
			}
			if nl, ok := replace[i]; ok {
				out = append(out, nl)
			} else {
				out = append(out, line)
			}
			if i == lexPos {
				out = append(out, "\tsubs "+base+", "+base+", "+nreg+", lsl #1")
			}
			if i == outerPos {
				out = append(out, "\tadds "+base+", "+base+", "+nreg+", lsl #1")
			}
		}
		return out, true
	}
	return body, false
}
