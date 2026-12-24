package native32

import (
	"strconv"
	"strings"
)

// Unrolled-loop form of armPromoteLoopAccumulators.
//
// armUnrollLoops doubles small counted loops and emits an early exit check
// after the first copy:
//
//	.L10:
//	  ... first copy ...
//	  ubfx r0, r10, #5, #7
//	  mla  r0, r4, r0, r12      ; r12 was loaded from [r2] earlier
//	  str  r0, [r2]
//	  subs r8, r8, #1
//	  beq  .L7                  ; early exit
//	  ... second copy ...
//	  subs r8, r8, #1
//	  bne  .L10
//	.L7:
//
// The same memory accumulator is loaded and stored in every copy, and the
// store-source register is also reused as a temporary before the update.  The
// pass promotes the accumulator in the store-source register and, for each
// copy, renames that clobbering temporary live range to a register whose old
// value is dead after the clobber (for the example, the product temporary r10
// becomes `ubfx r10, r10, ...`, and the update reads r0 as the accumulator).
// The final store goes on the exit path reached by both the back-edge
// fallthrough and every early-exit branch; branches from outside the loop still
// target the original exit label and skip the store.
//
// The shape is accepted only when every copy has the same candidate store
// address, exactly one word load and one word store of that address, the update
// is immediately followed by the store, and all register liveness conditions
// hold.  Calls, indirect branches, unsupported stores, and branches other than
// early exits to the loop's exit label are rejected.

func armInsnParts(body string) (mn string, ops []string, ok bool) {
	body = strings.TrimSpace(body)
	i := strings.IndexAny(body, " \t")
	if i < 0 {
		return body, nil, false
	}
	mn = body[:i]
	rest := strings.TrimSpace(body[i:])
	if rest == "" {
		return mn, nil, false
	}
	for _, p := range strings.Split(rest, ",") {
		p = strings.TrimSpace(p)
		if p == "" {
			return "", nil, false
		}
		ops = append(ops, p)
	}
	return mn, ops, true
}

func armJoinInsn(mn string, ops []string) string {
	return "\t" + mn + " " + strings.Join(ops, ", ")
}

func armLoopSimpleReg(s string) bool {
	return armRegRe.MatchString(strings.TrimSpace(s))
}

func armLoopMaybeMemOp(body string) (string, bool) {
	m, isMem, ok := armLoopParseMem(body)
	if isMem {
		if ok {
			return m.op, true
		}
		f := strings.Fields(body)
		if len(f) == 0 {
			return "", false
		}
		return f[0], true
	}
	f := strings.Fields(body)
	if len(f) > 0 {
		mn := f[0]
		if strings.HasPrefix(mn, "stm") || strings.HasPrefix(mn, "ldm") ||
			mn == "push" || mn == "pop" {
			return mn, true
		}
	}
	return "", false
}

func armLoopAddrsBase(body, base string) bool {
	i := strings.Index(body, "[")
	if i < 0 {
		return false
	}
	rest := strings.TrimSpace(body[i+1:])
	if !strings.HasPrefix(rest, base) {
		return false
	}
	if len(rest) == len(base) {
		return true
	}
	c := rest[len(base)]
	return c == ',' || c == ']' || c == ' ' || c == '\t'
}

// armLoopCycleReadBeforeWrite reports whether reg is read before its next write
// while scanning the loop's instruction texts cyclically from pos+1.
func armLoopCycleReadBeforeWrite(all []string, pos int, reg string) bool {
	if len(all) == 0 {
		return false
	}
	for step := 1; step <= len(all); step++ {
		s := all[(pos+step)%len(all)]
		if armAccWritesReg(s, reg) {
			return false
		}
		if armHasReg(s, reg) {
			return true
		}
	}
	return false
}

type armUnrollCopy struct {
	segIdx     int
	loadLine   int
	storeLine  int
	clobberLn  int
	updateLn   int
	tmp, ren   string
	clobberNew string
	updateNew  string
	midRewrite map[int]string
	renPos     int
}

// armPromoteUnrolledLoopBody handles the multi-copy, early-exit loop shape.
func armPromoteUnrolledLoopBody(lines []string, h, b int, label, exitLabel string) ([]string, bool) {
	type segment struct {
		idx []int
		ins []string
	}
	var segs []segment
	var earlyIdx []int
	var cur segment
	allText := make([]string, 0, b-h)
	allPos := map[int]int{}
	for i := h + 1; i < b; i++ {
		if strings.TrimSpace(lines[i]) == "" {
			continue
		}
		if _, ok := armIsLabelName(lines[i]); ok {
			return nil, false
		}
		ib, ok := armInsnText(lines[i])
		if !ok {
			return nil, false
		}
		ib = armStripComment(ib)
		if ib == "" {
			continue
		}
		f := strings.Fields(ib)
		if len(f) == 0 {
			return nil, false
		}
		mn := f[0]
		if mn == "bl" || mn == "blx" || mn == "b" || mn == "bx" ||
			mn == "goc32jmp" || mn == "push" || mn == "pop" ||
			mn == "svc" || mn == "udf" || strings.HasPrefix(mn, "it") {
			return nil, false
		}
		allPos[i] = len(allText)
		allText = append(allText, ib)
		if armCondMnemonics[mn] || mn == "cbz" || mn == "cbnz" {
			if f[len(f)-1] != exitLabel {
				return nil, false
			}
			earlyIdx = append(earlyIdx, i)
			if len(cur.ins) > 0 {
				segs = append(segs, cur)
			}
			cur = segment{}
			continue
		}
		cur.idx = append(cur.idx, i)
		cur.ins = append(cur.ins, ib)
	}
	if len(cur.ins) > 0 {
		segs = append(segs, cur)
	}
	if len(earlyIdx) == 0 || len(segs) < 2 {
		return nil, false
	}

	// Determine the candidate store address from the first segment and require
	// every segment to write the same word address from the same register.
	var gbase, gacc string
	goff := 0
	type segStore struct {
		pos int
		m   armLoopMem
	}
	stores := make([]segStore, len(segs))
	for si := range segs {
		seg := &segs[si]
		found := -1
		var sm armLoopMem
		for k, in := range seg.ins {
			m, isMem, ok := armLoopParseMem(in)
			if !isMem {
				continue
			}
			if !ok {
				if mn, mem := armLoopMaybeMemOp(in); mem && (strings.HasPrefix(mn, "str") || strings.HasPrefix(mn, "stm") || mn == "push" || mn == "pop") {
					return nil, false
				}
				continue
			}
			if armLoopIsStore(m.op) {
				if found >= 0 || m.op != "str" || m.writeback || m.base == "sp" || m.off < 0 || m.off > 4095 {
					return nil, false
				}
				found = k
				sm = m
			}
		}
		if found < 0 {
			return nil, false
		}
		stores[si] = segStore{found, sm}
		if si == 0 {
			gbase, goff, gacc = sm.base, sm.off, sm.reg
		} else if sm.base != gbase || sm.off != goff || sm.reg != gacc {
			return nil, false
		}
	}
	if gbase == "" || gbase == "sp" || gacc == "" {
		return nil, false
	}
	for _, s := range allText {
		if armAccWritesReg(s, gbase) {
			return nil, false
		}
	}

	copies := make([]armUnrollCopy, 0, len(segs))
	for si := range segs {
		seg := &segs[si]
		ci := armUnrollCopy{segIdx: si, loadLine: -1, storeLine: seg.idx[stores[si].pos],
			clobberLn: -1, updateLn: -1, midRewrite: map[int]string{}}
		loadPos := -1
		for k, in := range seg.ins {
			m, isMem, ok := armLoopParseMem(in)
			if !isMem {
				continue
			}
			if !ok {
				mn, mem := armLoopMaybeMemOp(in)
				if mem && (strings.HasPrefix(mn, "str") || strings.HasPrefix(mn, "stm")) {
					return nil, false
				}
				if mem && armLoopAddrsBase(in, gbase) {
					return nil, false
				}
				continue
			}
			if armLoopIsStore(m.op) {
				if m.op != "str" || m.writeback || m.base != gbase || m.off != goff || m.reg != gacc {
					return nil, false
				}
				continue
			}
			if m.base == gbase && m.off == goff {
				if m.op != "ldr" || m.writeback || loadPos >= 0 {
					return nil, false
				}
				loadPos = k
				ci.loadLine = seg.idx[k]
				ci.tmp = m.reg
			}
		}
		storePos := stores[si].pos
		if loadPos < 0 {
			return nil, false
		}
		ci.storeLine = seg.idx[storePos]
		if ci.tmp == gacc || ci.tmp == gbase || !armVolatile(ci.tmp) {
			return nil, false
		}
		if storePos == 0 {
			return nil, false
		}
		updatePos := storePos - 1
		if armWrites(seg.ins[updatePos]) != gacc {
			return nil, false
		}
		ci.updateLn = seg.idx[updatePos]

		var aw []int
		for k, in := range seg.ins {
			if armAccWritesReg(in, gacc) {
				aw = append(aw, k)
			}
		}
		if len(aw) < 1 || len(aw) > 2 {
			return nil, false
		}
		clobberPos := -1
		for _, k := range aw {
			if k != updatePos {
				if clobberPos >= 0 || k > updatePos {
					return nil, false
				}
				clobberPos = k
			}
		}
		if clobberPos >= 0 && (clobberPos < loadPos || clobberPos >= updatePos) {
			return nil, false
		}
		if clobberPos >= 0 {
			ci.clobberLn = seg.idx[clobberPos]
		}

		// tmp is loaded once and not touched between that load and the update;
		// earlier uses as a scratch are fine because the load overwrites it.
		// After the update its next mention in the loop must be a definition.
		for k, in := range seg.ins {
			if k <= loadPos {
				continue
			}
			if armAccWritesReg(in, ci.tmp) {
				return nil, false
			}
			if k < updatePos && armHasReg(in, ci.tmp) {
				return nil, false
			}
		}
		if armLoopCycleReadBeforeWrite(allText, allPos[ci.updateLn], ci.tmp) {
			return nil, false
		}

		// Validate mentions of acc in the segment: none before the clobber or
		// update, reads of the clobber result between them, the store source,
		// and nothing after the store.
		for k, in := range seg.ins {
			if k == clobberPos || k == updatePos || k == storePos {
				continue
			}
			if clobberPos >= 0 && k > clobberPos && k < updatePos {
				continue
			}
			if armHasReg(in, gacc) {
				return nil, false
			}
		}
		for k := storePos + 1; k < len(seg.ins); k++ {
			if armHasReg(seg.ins[k], gacc) {
				return nil, false
			}
		}

		ren := ""
		if clobberPos >= 0 {
			mn, cop, ok := armInsnParts(seg.ins[clobberPos])
			if !ok || mn == "ldr" || strings.HasPrefix(mn, "ldr") || strings.HasPrefix(mn, "str") {
				return nil, false
			}
			if cop[0] != gacc {
				return nil, false
			}
			for _, src := range cop[1:] {
				if !armLoopSimpleReg(src) || src == gacc || src == gbase || src == ci.tmp {
					continue
				}
				if armHasReg(seg.ins[updatePos], src) {
					continue
				}
				conflict := false
				for k := clobberPos + 1; k < updatePos; k++ {
					if armHasReg(seg.ins[k], src) {
						conflict = true
						break
					}
				}
				if conflict {
					continue
				}
				if armLoopCycleReadBeforeWrite(allText, allPos[seg.idx[clobberPos]], src) {
					continue
				}
				if !armVolatile(src) {
					outside := false
					for li, line := range lines {
						if li >= h && li <= b {
							continue
						}
						t, ok := armInsnText(line)
						if !ok {
							continue
						}
						t = armStripComment(t)
						f := strings.Fields(t)
						if len(f) == 0 || f[0] == "push" || f[0] == "pop" {
							continue
						}
						if armHasReg(t, src) {
							outside = true
							break
						}
					}
					if outside {
						continue
					}
				}
				ren = src
				break
			}
			if ren == "" {
				return nil, false
			}
			ci.ren = ren
			ci.renPos = allPos[ci.clobberLn]
		}

		// Rewrite the update line: old acc temporary -> ren (if any) and the
		// loaded memory value -> acc.
		umn, uops, ok := armInsnParts(seg.ins[updatePos])
		if !ok || uops[0] != gacc {
			return nil, false
		}
		seenTmp := 0
		for i := 1; i < len(uops); i++ {
			op := uops[i]
			if op == ci.tmp {
				uops[i] = gacc
				seenTmp++
				continue
			}
			if armLoopSimpleReg(op) {
				if op == gacc {
					if ren == "" {
						return nil, false
					}
					uops[i] = ren
				} else if op == ren {
					return nil, false
				}
				continue
			}
			if strings.HasPrefix(op, "#") || strings.HasPrefix(op, "lsl ") ||
				strings.HasPrefix(op, "lsr ") || strings.HasPrefix(op, "asr ") {
				continue
			}
			return nil, false
		}
		if seenTmp != 1 {
			return nil, false
		}
		ci.updateNew = armJoinInsn(umn, uops)

		if clobberPos >= 0 {
			cmn, cops, ok := armInsnParts(seg.ins[clobberPos])
			if !ok || cops[0] != gacc {
				return nil, false
			}
			for _, op := range cops[1:] {
				if op == gacc {
					return nil, false
				}
			}
			cops[0] = ren
			ci.clobberNew = armJoinInsn(cmn, cops)
			for k := clobberPos + 1; k < updatePos; k++ {
				if armHasReg(seg.ins[k], gacc) {
					ci.midRewrite[seg.idx[k]] = armRenameReg("\t"+seg.ins[k], gacc, ren)
				}
			}
		}
		copies = append(copies, ci)
	}

	// If the clobber live range is renamed, its old register must not be read
	// before the next definition anywhere in the loop body; the check above
	// already validated the cyclic scan from the clobber.
	_ = label

	storeLabel := exitLabel + "_accst"
	exists := map[string]bool{}
	for _, line := range lines {
		if n, ok := armIsLabelName(line); ok {
			exists[n] = true
		}
	}
	for exists[storeLabel] {
		storeLabel += "_"
	}
	memLine := func(op, reg string) string {
		if goff == 0 {
			return "\t" + op + " " + reg + ", [" + gbase + "]"
		}
		return "\t" + op + " " + reg + ", [" + gbase + ", #" + strconv.Itoa(goff) + "]"
	}
	drop := map[int]bool{}
	replace := map[int]string{}
	for _, ci := range copies {
		drop[ci.loadLine] = true
		drop[ci.storeLine] = true
		if ci.clobberLn >= 0 {
			replace[ci.clobberLn] = ci.clobberNew
		}
		replace[ci.updateLn] = ci.updateNew
		for li, nl := range ci.midRewrite {
			replace[li] = nl
		}
	}
	for _, ei := range earlyIdx {
		f := strings.Fields(strings.TrimSpace(lines[ei]))
		if len(f) == 0 {
			return nil, false
		}
		f[len(f)-1] = storeLabel
		replace[ei] = "\t" + strings.Join(f, " ")
	}
	out := make([]string, 0, len(lines)+3)
	for i, line := range lines {
		if i == h {
			out = append(out, memLine("ldr", gacc))
		}
		if drop[i] {
			continue
		}
		if nl, ok := replace[i]; ok {
			out = append(out, nl)
		} else {
			out = append(out, line)
		}
		if i == b {
			out = append(out, storeLabel+":")
			out = append(out, memLine("str", gacc))
		}
	}
	return out, true
}
