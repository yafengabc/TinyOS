package native32

import (
	"fmt"
	"strconv"
	"strings"
)

// armPointerizeLoops rewrites simple rotated array-index loops into pointer
// induction loops with grouped unrolling:
//
//	H: cmp i, bound
//	   bge T
//	F: value = (i << S) + i + j
//	   store value, [base, i, lsl #K]
//	L: i += 1; cmp i, bound; blt F
//	T: ...
//
// becomes a counted pointer loop whose value and address advance by constants
// while the hot path uses writeback stores/loads (stmia/ldmia single register)
// so each element is two instructions:
//
//	F: stmia p!, {v}; adds v, v, #delta
//	   cmp p, end; blo F
//
// The original index i is materialized to bound on normal exit and left alone
// on the header's skip path, preserving the loop's post-state.  Only loops
// with straight-line bodies, an immediately following exit label, and no
// external latch references are touched.

const armPtrUnroll = 32

func armPointerizeLoops(src string, wide bool) string {
	if !wide {
		return src
	}
	lines := strings.Split(src, "\n")
	out := make([]string, 0, len(lines)+64)
	for i := 0; i < len(lines); i++ {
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
							if rep, consumed, ok := armTryPointerize(lines, hEnd, F, hInsns[0], cc, exitT); ok {
								// Keep the header label/cmp/branch, then emit
								// the init + pointer loop (which includes F:).
								out = append(out, lines[i:hEnd]...)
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

func armPtrFields(insn string) []string {
	return strings.FieldsFunc(insn, func(r rune) bool {
		switch r {
		case ' ', '\t', ',', '[', ']':
			return true
		}
		return false
	})
}

func armLowReg(r string) bool {
	if !strings.HasPrefix(r, "r") || len(r) < 2 {
		return false
	}
	n, err := strconv.Atoi(r[1:])
	return err == nil && n >= 0 && n < 8
}

func armPtrImmTok(tok string) (int, bool) {
	if !strings.HasPrefix(tok, "#") {
		return 0, false
	}
	v, err := strconv.Atoi(strings.TrimPrefix(tok, "#"))
	if err != nil {
		return 0, false
	}
	return v, true
}

func armPtrScratch(r string) bool {
	return r == "r1" || r == "r2" || r == "r3"
}

// armMatchPtrWriteBody matches
//
//	adds tmp, i, i, lsl #S
//	adds tmp, tmp, j
//	str  tmp, [base, i, lsl #K]
func armMatchPtrWriteBody(body []string, iReg string) (tmp, base, j string, s, k int, ok bool) {
	if len(body) != 3 {
		return "", "", "", 0, 0, false
	}
	t0 := armPtrFields(body[0])
	if len(t0) != 6 || t0[0] != "adds" || t0[2] != iReg || t0[3] != iReg || t0[4] != "lsl" {
		return "", "", "", 0, 0, false
	}
	s, ok = armPtrImmTok(t0[5])
	if !ok || s < 1 || s > 2 {
		return "", "", "", 0, 0, false
	}
	tmp = t0[1]
	if tmp == iReg || !armLowReg(tmp) {
		return "", "", "", 0, 0, false
	}
	t1 := armPtrFields(body[1])
	if len(t1) != 4 || t1[0] != "adds" || t1[2] != tmp {
		return "", "", "", 0, 0, false
	}
	val := t1[1]
	j = t1[3]
	if j == "r0" || j == tmp || j == iReg || armPtrScratch(j) || !armLowReg(val) {
		return "", "", "", 0, 0, false
	}
	t2 := armPtrFields(body[2])
	if len(t2) != 6 || t2[0] != "str" || t2[1] != val || t2[3] != iReg || t2[4] != "lsl" {
		return "", "", "", 0, 0, false
	}
	base = t2[2]
	if armPtrScratch(base) || base == "r0" || base == iReg || base == tmp || base == val || base == j {
		return "", "", "", 0, 0, false
	}
	k, ok = armPtrImmTok(t2[5])
	if !ok || k < 1 || k > 3 {
		return "", "", "", 0, 0, false
	}
	return tmp, base, j, s, k, true
}

// armMatchPtrReadBody matches
//
//	ldr  tmp, [base, i, lsl #K]
//	adds acc, acc, tmp
func armMatchPtrReadBody(body []string, iReg string) (tmp, base, acc string, k int, ok bool) {
	if len(body) != 2 {
		return "", "", "", 0, false
	}
	t0 := armPtrFields(body[0])
	if len(t0) != 6 || t0[0] != "ldr" || t0[3] != iReg || t0[4] != "lsl" {
		return "", "", "", 0, false
	}
	tmp = t0[1]
	base = t0[2]
	k, ok = armPtrImmTok(t0[5])
	if !ok || k < 1 || k > 3 || armPtrScratch(base) {
		return "", "", "", 0, false
	}
	t1 := armPtrFields(body[1])
	if len(t1) != 4 || t1[0] != "adds" || t1[1] != t1[2] || t1[3] != tmp {
		return "", "", "", 0, false
	}
	acc = t1[1]
	if !armLowReg(acc) || armPtrScratch(acc) || acc == "r0" || acc == base || acc == iReg || tmp == acc || tmp == base || tmp == iReg || base == "r0" {
		return "", "", "", 0, false
	}
	return tmp, base, acc, k, true
}

func armTryPointerize(lines []string, hEnd int, F, cmpLine, exitCC, exitT string) ([]string, int, bool) {
	if exitCC != "bge" || armBranchTargets(lines, F) != 1 {
		return nil, 0, false
	}
	cf := strings.Fields(cmpLine)
	if len(cf) != 3 || cf[0] != "cmp" {
		return nil, 0, false
	}
	iReg := strings.TrimSuffix(cf[1], ",")
	bound, ok := armPtrImmTok(cf[2])
	if !ok || bound <= 0 || !armLowReg(iReg) || iReg == "r0" || armPtrScratch(iReg) {
		return nil, 0, false
	}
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
		if !ok || armUnrollUnsafeInsn(ib) {
			return nil, 0, false
		}
		body = append(body, ib)
	}
	latchLabel, ok := armIsLabelName(lines[lPos])
	if !ok || armBranchTargets(lines, latchLabel) != 0 {
		return nil, 0, false
	}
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
	if backLine < 0 || len(lInsns) != 3 || lInsns[1] != cmpLine {
		return nil, 0, false
	}
	backCC, backT, ok := armSplitCondBranch(lInsns[2])
	if !ok || backCC != "blt" || backT != F || !armUnrollIncByOne(lInsns[0]) {
		return nil, 0, false
	}
	incf := strings.Fields(lInsns[0])
	if len(incf) != 4 || strings.TrimSuffix(incf[1], ",") != iReg {
		return nil, 0, false
	}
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

	// Decide whether this is the write or read shape.
	_, writeBase, writeJ, writeS, writeK, isWrite := armMatchPtrWriteBody(body, iReg)
	readTmp, readBase, readAcc, readK, isRead := armMatchPtrReadBody(body, iReg)
	if !isWrite && !isRead {
		return nil, 0, false
	}
	base, k := writeBase, writeK
	if isRead {
		base, k = readBase, readK
	}
	offset := bound << k
	if offset <= 0 || offset > 0xffff {
		return nil, 0, false
	}

	labels := map[string]bool{}
	for _, l := range lines {
		if name, ok := armIsLabelName(l); ok {
			labels[name] = true
		}
	}
	mkLabel := func(baseName string) string {
		for n := 0; ; n++ {
			name := baseName
			if n > 0 {
				name = fmt.Sprintf("%s%d", baseName, n)
			}
			if !labels[name] {
				labels[name] = true
				return name
			}
		}
	}
	tail := mkLabel(F + "_pt")
	tailBody := mkLabel(F + "_ptb")
	done := mkLabel(F + "_ptd")

	rep := make([]string, 0, 96)
	// p = base + (i << K)
	// groups = (bound - i) >> log2(armPtrUnroll), so the hot group loop
	// needs only subs/bne per group instead of a three-instruction bounds
	// guard, while the scalar tail finishes the remainder by pointer compare.
	log2 := 0
	for 1<<log2 < armPtrUnroll {
		log2++
	}
	// In the common shape the loop index is dead after the prologue and r1/r3
	// only carry the group counter and the end pointer.  Reuse the index as
	// the counter and defer the end pointer to the tail so r1/r3 can hold
	// values for a three-register stmia/ldmia, cutting instructions per element
	// from two to four per three.
	grouped := iReg != "r0"
	// The rewritten write path computes into r0 regardless of the original
	// scratch register, so grouped triples are always available when the index
	// register is not r0.
	rep = append(rep,
		fmt.Sprintf("\tlsls r2, %s, #%d", iReg, k),
		fmt.Sprintf("\tadds r2, %s, r2", base))
	if !grouped {
		rep = append(rep,
			fmt.Sprintf("\tmovw r3, #%d", offset),
			fmt.Sprintf("\tadds r3, %s, r3", base))
	}
	// All four low registers r0-r3 are free scratch here (the matchers keep
	// base, index and offset out of them).  A write loop always computes its
	// value into r0 regardless of which scratch the body happened to use;
	// the old body is replaced, so r3 as the multiply temporary is harmless.
	acc := "r0"
	if !isWrite {
		acc = readAcc
	}
	delta := 0
	if isWrite {
		delta = (1 << writeS) + 1
		// v = (i << S) + i + j
		rep = append(rep,
			fmt.Sprintf("\tlsls %s, %s, #%d", acc, iReg, writeS),
			fmt.Sprintf("\tadds %s, %s, %s", acc, acc, iReg),
			fmt.Sprintf("\tadds %s, %s, %s", acc, acc, writeJ))
	}
	countReg := "r1"
	if grouped {
		countReg = iReg
	}
	rep = append(rep,
		fmt.Sprintf("\tmovw r1, #%d", bound),
		fmt.Sprintf("\tsubs r1, r1, %s", iReg),
		fmt.Sprintf("\tlsrs %s, r1, #%d", countReg, log2),
		fmt.Sprintf("\tcmp %s, #0", countReg),
		"\tbeq "+tail,
		F+":")
	if grouped {
		triples := armPtrUnroll / 3
		singles := armPtrUnroll % 3
		for n := 0; n < triples; n++ {
			if isWrite {
				rep = append(rep,
					fmt.Sprintf("\tadds r1, r0, #%d", delta),
					fmt.Sprintf("\tadds r3, r1, #%d", delta),
					"\tstmia r2!, {r0, r1, r3}",
					fmt.Sprintf("\tadds r0, r3, #%d", delta))
			} else {
				rep = append(rep,
					"\tldmia r2!, {r0, r1, r3}",
					fmt.Sprintf("\tadds %s, %s, r0", readAcc, readAcc),
					fmt.Sprintf("\tadds %s, %s, r1", readAcc, readAcc),
					fmt.Sprintf("\tadds %s, %s, r3", readAcc, readAcc))
			}
		}
		for n := 0; n < singles; n++ {
			if isWrite {
				rep = append(rep,
					"\tstmia r2!, {r0}",
					fmt.Sprintf("\tadds r0, r0, #%d", delta))
			} else {
				rep = append(rep,
					"\tldmia r2!, {r0}",
					fmt.Sprintf("\tadds %s, %s, r0", readAcc, readAcc))
			}
		}
	} else {
		for n := 0; n < armPtrUnroll; n++ {
			if isWrite {
				rep = append(rep,
					fmt.Sprintf("\tstmia r2!, {%s}", acc),
					fmt.Sprintf("\tadds %s, %s, #%d", acc, acc, delta))
			} else {
				rep = append(rep,
					"\tldmia r2!, {r0}",
					fmt.Sprintf("\tadds %s, %s, r0", readAcc, readAcc))
			}
		}
	}
	rep = append(rep,
		fmt.Sprintf("\tsubs %s, %s, #1", countReg, countReg),
		"\tbne "+F,
		tail+":")
	if grouped {
		rep = append(rep,
			fmt.Sprintf("\tmovw r3, #%d", offset),
			fmt.Sprintf("\tadds r3, %s, r3", base))
	}
	rep = append(rep,
		"\tcmp r2, r3",
		"\tbhs "+done,
		tailBody+":")
	if isWrite && !grouped {
		rep = append(rep,
			fmt.Sprintf("\tstmia r2!, {%s}", acc),
			fmt.Sprintf("\tadds %s, %s, #%d", acc, acc, delta))
	} else if isWrite {
		rep = append(rep,
			"\tstmia r2!, {r0}",
			fmt.Sprintf("\tadds r0, r0, #%d", delta))
	} else {
		rep = append(rep,
			"\tldmia r2!, {r0}",
			fmt.Sprintf("\tadds %s, %s, r0", readAcc, readAcc))
	}
	rep = append(rep,
		"\tcmp r2, r3",
		"\tblo "+tailBody,
		done+":",
		fmt.Sprintf("\tmovw %s, #%d", iReg, bound))
	_ = readTmp
	return rep, backLine, true
}
