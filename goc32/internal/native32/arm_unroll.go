package native32

import (
	"fmt"
	"strconv"
	"strings"
)

// armUnrollLoops doubles simple rotated counted loops:
//
//	H: cmp i, bound
//	   b<exit> T
//	F: body
//	L: adds i, i, #1
//	   cmp i, bound
//	   b<!exit> F
//	T: ...
//
// becomes two copies of the body with a mid-loop exit check, cutting the
// per-iteration loop overhead in half.  Only straight-line, single-block
// bodies whose exit target immediately follows the latch are touched; anything
// else is left unchanged.

func armUnrollLoops(src string, wide bool) string {
	if !wide {
		return src
	}
	lines := strings.Split(src, "\n")
	out := make([]string, 0, len(lines)+16)
	for i := 0; i < len(lines); i++ {
		// Match a rotated header: H: cmp; b<cc> T; F:
		if name, ok := armIsLabelName(lines[i]); ok && name != "" {
			hEnd := -1
			for j := i + 1; j < len(lines); j++ {
				if _, ok := armIsLabelName(lines[j]); ok {
					hEnd = j
					break
				}
			}
			if hEnd > i {
				var hInsns []string
				good := true
				for j := i + 1; j < hEnd; j++ {
					if strings.TrimSpace(lines[j]) == "" {
						continue
					}
					ib, ok := armInsnText(lines[j])
					if !ok {
						good = false
						break
					}
					hInsns = append(hInsns, ib)
				}
				if good && len(hInsns) == 2 && strings.HasPrefix(hInsns[0], "cmp ") {
					cc, exitT, ok := armSplitCondBranch(hInsns[1])
					if ok {
						F, okF := armIsLabelName(lines[hEnd])
						if okF {
							if rep, consumed, ok := armTryUnroll(lines, hEnd, F, hInsns[0], cc, exitT); ok {
								// Keep the header label, cmp and exit branch.
								out = append(out, lines[i:hEnd+1]...)
								out = append(out, rep...)
								i = consumed
								continue
							}
						}
					}
				}
			}
		}
		out = append(out, lines[i])
	}
	return strings.Join(out, "\n")
}

// armTryUnroll inspects the block at body label line hEnd.  On success it
// returns the replacement lines for lines[hEnd+1 .. consumed] (everything
// from the body through the latch branch, including the body label already
// present in out is kept by the caller) and the last consumed line index.
func armTryUnroll(lines []string, hEnd int, F, cmpLine, exitCC, exitT string) ([]string, int, bool) {
	if armBranchTargets(lines, F) != 1 {
		return nil, 0, false
	}
	// Find the next label after F: must be the latch label, with only
	// straight-line instructions between F and it.
	lPos := -1
	for j := hEnd + 1; j < len(lines); j++ {
		if _, ok := armIsLabelName(lines[j]); ok {
			lPos = j
			break
		}
	}
	if lPos < 0 {
		return nil, 0, false
	}
	var body []string
	for j := hEnd + 1; j < lPos; j++ {
		if strings.TrimSpace(lines[j]) == "" {
			continue
		}
		ib, ok := armInsnText(lines[j])
		if !ok {
			return nil, 0, false
		}
		if armUnrollUnsafeInsn(ib) {
			return nil, 0, false
		}
		body = append(body, ib)
	}
	if len(body) == 0 || len(body) > 24 {
		return nil, 0, false
	}
	latchLabel, ok := armIsLabelName(lines[lPos])
	if !ok {
		return nil, 0, false
	}
	latchRefs := armBranchTargets(lines, latchLabel)
	// Latch must be exactly: increment; cmp; back branch.
	var lInsns []string
	backLine := -1
	for j := lPos + 1; j < len(lines); j++ {
		if strings.TrimSpace(lines[j]) == "" {
			continue
		}
		ib, ok := armInsnText(lines[j])
		if !ok {
			return nil, 0, false
		}
		if _, _, isBr := armSplitBranch(ib); isBr {
			lInsns = append(lInsns, ib)
			backLine = j
			break
		}
		lInsns = append(lInsns, ib)
		if len(lInsns) > 3 {
			return nil, 0, false
		}
	}
	if backLine < 0 || len(lInsns) != 3 {
		return nil, 0, false
	}
	inc, cmp2, back := lInsns[0], lInsns[1], lInsns[2]
	if cmp2 != cmpLine {
		return nil, 0, false
	}
	backCC, backT, ok := armSplitCondBranch(back)
	if !ok || backT != F || backCC != armInvert[exitCC] {
		return nil, 0, false
	}
	if !armUnrollIncByOne(inc) {
		return nil, 0, false
	}
	// Exit target must be the label immediately after the latch.
	nextLabel := ""
	for j := backLine + 1; j < len(lines); j++ {
		if strings.TrimSpace(lines[j]) == "" {
			continue
		}
		if name, ok := armIsLabelName(lines[j]); ok {
			nextLabel = name
		}
		break
	}
	if nextLabel != exitT {
		return nil, 0, false
	}
	// Tiny loop bodies get 16x unrolling to amortize the counter/compare/branch
	// overhead while keeping code growth and branch distance moderate; medium
	// bodies use 4x and larger ones 2x.
	factor := 2
	if len(body) <= 4 {
		factor = 16
	} else if len(body) <= 6 {
		factor = 4
	}
	// Never unroll a loop whose constant trip bound is no larger than the
	// chosen factor: every copy would still carry an exit check and the
	// duplicated text only bloats the hot function.
	if cf := strings.Fields(cmpLine); len(cf) == 3 && strings.HasPrefix(cf[2], "#") {
		if v, err := strconv.Atoi(strings.TrimPrefix(cf[2], "#")); err == nil && v >= 0 && v <= factor {
			return nil, 0, false
		}
	}
	if len(body) <= 6 && exitCC == "bge" {
		keepLatch := ""
		if latchRefs != 0 {
			keepLatch = latchLabel
		}
		if fast, ok := armFastUnroll(lines, F, exitT, body, inc, cmpLine, exitCC, factor, backCC, keepLatch); ok {
			return fast, backLine, true
		}
	}
	if latchRefs != 0 {
		return nil, 0, false
	}
	rep := make([]string, 0, len(body)*factor+factor*3)
	for k := 0; k < factor; k++ {
		for _, ib := range body {
			rep = append(rep, "\t"+ib)
		}
		rep = append(rep, "\t"+inc, "\t"+cmpLine)
		if k == factor-1 {
			rep = append(rep, "\t"+backCC+" "+F)
		} else {
			rep = append(rep, "\t"+exitCC+" "+exitT)
		}
	}
	return rep, backLine, true
}

// armFastUnroll emits a grouped unroll: one guard checks that a full group
// of factor iterations stays below the bound, then the body repeats factor
// times with only the counter increment between copies.  When fewer than a
// full group remain, a scalar tail loop finishes the last iterations.  This
// removes the per-copy cmp/branch pair that the simple form still emits.
//
// r3 is used as the guard scratch; the body must not mention it.
func armFastUnroll(lines []string, F, exitT string, body []string, inc, cmpLine, exitCC string, factor int, backCC, latchLabel string) ([]string, bool) {
	cf := strings.Fields(cmpLine)
	if len(cf) != 3 || cf[0] != "cmp" {
		return nil, false
	}
	iReg := strings.TrimSuffix(cf[1], ",")
	bound := cf[2]
	if iReg == "r3" || bound == "r3" {
		return nil, false
	}
	incf := strings.Fields(inc)
	if len(incf) != 4 || strings.TrimSuffix(incf[1], ",") != iReg {
		return nil, false
	}
	// Bound immediates must stay encodable after the guard; the guard relies
	// on the original signed exit compare (bge) and a non-negative index step.
	if strings.HasPrefix(bound, "#") {
		v, err := strconv.Atoi(strings.TrimPrefix(bound, "#"))
		if err != nil || v < 0 {
			return nil, false
		}
	}
	for _, ib := range body {
		if armHasReg(ib, "r3") {
			return nil, false
		}
	}
	labels := map[string]bool{}
	for _, l := range lines {
		if name, ok := armIsLabelName(l); ok {
			labels[name] = true
		}
	}
	mkLabel := func(base string) string {
		for n := 0; ; n++ {
			name := base
			if n > 0 {
				name = fmt.Sprintf("%s%d", base, n)
			}
			if !labels[name] {
				labels[name] = true
				return name
			}
		}
	}
	tail := mkLabel(F + "_ut")
	tailBody := mkLabel(F + "_ub")

	rep := make([]string, 0, len(body)*factor+factor+16)
	rep = append(rep,
		fmt.Sprintf("\tadds r3, %s, #%d", iReg, factor-1),
		"\tcmp r3, "+bound,
		"\t"+exitCC+" "+tail,
	)
	for k := 0; k < factor; k++ {
		for _, ib := range body {
			rep = append(rep, "\t"+ib)
		}
		rep = append(rep, "\t"+inc)
	}
	rep = append(rep, "\t"+cmpLine, "\t"+backCC+" "+F)
	rep = append(rep, tail+":", "\t"+cmpLine, "\t"+exitCC+" "+exitT, tailBody+":")
	for _, ib := range body {
		rep = append(rep, "\t"+ib)
	}
	rep = append(rep, "\t"+inc, "\t"+cmpLine, "\t"+backCC+" "+tailBody)
	if latchLabel != "" {
		rep = append(rep, latchLabel+":", "\t"+inc, "\t"+cmpLine, "\t"+backCC+" "+F)
	}
	return rep, true
}

func armUnrollIncByOne(insn string) bool {
	f := strings.Fields(insn)
	if len(f) != 4 || f[0] != "adds" || f[3] != "#1" {
		return false
	}
	r1 := strings.TrimSuffix(f[1], ",")
	r2 := strings.TrimSuffix(f[2], ",")
	return r1 == r2
}

func armUnrollUnsafeInsn(insn string) bool {
	if armCondMnemonics[insn] {
		return true
	}
	f := strings.Fields(insn)
	if len(f) == 0 {
		return true
	}
	switch f[0] {
	case "b", "bl", "bx", "blx", "pop", "cbz", "cbnz", "it", "ite", "itt", "itte", "svc":
		return true
	}
	return false
}
