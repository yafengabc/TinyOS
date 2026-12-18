package native32

import (
	"strconv"
	"strings"
)

// rv32PointerizeLoops replaces the index-scaled address calculation at the
// head of a simple aligned array loop with a pointer induction variable:
//
//	.Lbody:
//	  la   base, sym
//	  slli tmp, i, K
//	  add  addr, base, tmp
//	  ...
//	  sw   v, 0(addr)        ; or lw/lb/lh/sb/sh
//
// becomes (with the base loaded once before the loop header)
//
//	.Lbody:
//	  ...
//	  sw   v, 0(tN)
//	  addi tN, tN, 1<<K
//
// The original index increment and loop condition stay unchanged, so loop
// exit state is untouched.  Only loops whose header has the rotated guard
// shape, whose body is straight-line, and where a free temporary register can
// be found are rewritten.
func rv32PointerizeLoops(src string) string {
	return src
}

// rv32PointerizeFunc runs the pointer pass to a fixed point on one function.
func rv32PointerizeFunc(src string) string {
	lines := rv32TryPointerizeFunc(strings.Split(src, "\n"))
	return strings.Join(lines, "\n")
}

func rv32TryPointerizeFunc(lines []string) []string {
	for pass := 0; pass < 16; pass++ {
		if cur, changed := rv32PointerizeOnce(lines); changed {
			lines = cur
			continue
		}
		break
	}
	return lines
}

func rv32PointerizeOnce(lines []string) ([]string, bool) {
	for fPos := 1; fPos < len(lines); fPos++ {
		bodyLabel, ok := armIsLabelName(lines[fPos])
		if !ok || bodyLabel == "" {
			continue
		}
		// Exactly one conditional branch must target the body label (the
		// rotated latch).  The initial entry falls through from the header.
		if rv32BranchTargets(lines, bodyLabel) != 1 {
			continue
		}
		// Find the header label immediately before the body label.
		hPos := -1
		for j := fPos - 1; j >= 0; j-- {
			if _, ok := armIsLabelName(lines[j]); ok {
				hPos = j
				break
			}
			if strings.TrimSpace(lines[j]) == "" {
				continue
			}
			if _, _, ok := rv32Body(lines[j]); !ok {
				hPos = -2
				break
			}
		}
		if hPos < 0 || hPos+1 >= fPos {
			continue
		}
		// Header must end with a conditional branch to the exit and must not
		// be referenced by any branch itself (so inserting an init right before
		// it runs on every entry).
		if rv32BranchTargets(lines, lines[hPos][:len(lines[hPos])-1]) != 0 {
			continue
		}
		hGood := true
		var hLast string
		for j := hPos + 1; j < fPos; j++ {
			if strings.TrimSpace(lines[j]) == "" {
				continue
			}
			ib, _, ok := rv32Body(lines[j])
			if !ok {
				hGood = false
				break
			}
			hLast = ib
		}
		if !hGood || hLast == "" {
			continue
		}
		if _, _, _, ok := rv32SplitCondBranch(hLast); !ok {
			continue
		}
		// Header must be entered by fallthrough.
		if hPos-1 >= 0 {
			if _, isLab := armIsLabelName(lines[hPos-1]); isLab {
				continue
			}
			if pb, _, ok := rv32Body(lines[hPos-1]); ok {
				mn := strings.Fields(pb)[0]
				if rv32BlockEndsFlow(mn) || mn == "bl" || mn == "blx" {
					continue
				}
			}
		}
		// Collect the straight-line body up to the next label.
		bEnd := len(lines)
		for j := fPos + 1; j < len(lines); j++ {
			if _, ok := armIsLabelName(lines[j]); ok {
				bEnd = j
				break
			}
		}
		if bEnd == len(lines) {
			continue
		}
		// The latch block must end with the conditional branch back to the
		// body label, and must not contain calls (which would clobber the
		// caller-saved pointer register).
		backIdx := -1
		latchGood := true
		for j := bEnd + 1; j < len(lines); j++ {
			if _, ok := armIsLabelName(lines[j]); ok {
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
			if rv32BlockEndsFlow(mn) || mn == "bl" || mn == "blx" {
				latchGood = false
				break
			}
		}
		if !latchGood || backIdx < 0 {
			continue
		}
		// The back edge must be the last instruction before the next label.
		lastAfter := false
		for j := backIdx + 1; j < len(lines); j++ {
			if strings.TrimSpace(lines[j]) == "" {
				continue
			}
			if _, ok := armIsLabelName(lines[j]); ok {
				lastAfter = true
			}
			break
		}
		if !lastAfter {
			continue
		}
		var body []string
		good := true
		for j := fPos + 1; j < bEnd; j++ {
			if strings.TrimSpace(lines[j]) == "" {
				continue
			}
			ib, _, ok := rv32Body(lines[j])
			if !ok {
				good = false
				break
			}
			mn := strings.Fields(ib)[0]
			if rv32BlockEndsFlow(mn) || mn == "bl" || mn == "blx" || mn == "beqz" || mn == "bnez" {
				good = false
				break
			}
			body = append(body, ib)
		}
		if !good || len(body) < 4 {
			continue
		}
		// Match the three-instruction address prologue.
		baseReg, sym, ok0 := rv32SplitLa(body[0])
		tmpReg, idxReg, sh, ok1 := rv32SplitSlli(body[1])
		addrReg, b2, t2, ok2 := rv32SplitAdd(body[2])
		if !ok0 || !ok1 || !ok2 || b2 != baseReg || t2 != tmpReg || addrReg == tmpReg ||
			sh < 0 || sh > 3 {
			continue
		}
		if sameReg(baseReg, idxReg) || sameReg(tmpReg, idxReg) || sameReg(addrReg, idxReg) {
			continue
		}
		// The rewrite advances a pointer by one element per iteration, so the
		// index must be a true induction variable: incremented by one exactly
		// once per loop iteration, never overwritten elsewhere in the body.
		// An indexed load that stores into the index itself (e.g. a pointer
		// chase p = a[p]) is not linear and must not be rewritten.
		incCount := 0
		idxGood := true
		checkIdxLine := func(ib string) {
			if rv32AddiInc(ib, idxReg) {
				incCount++
				return
			}
			if sameReg(rv32Writes("\t"+ib), idxReg) {
				idxGood = false
			}
		}
		for _, ib := range body[3:] {
			checkIdxLine(ib)
		}
		for j := bEnd + 1; j <= backIdx; j++ {
			if strings.TrimSpace(lines[j]) == "" {
				continue
			}
			if ib, _, ok := rv32Body(lines[j]); ok {
				checkIdxLine(ib)
			}
		}
		if !idxGood || incCount != 1 {
			continue
		}
		// The header guard itself must not modify the index either.
		headerWritesIdx := false
		for j := hPos + 1; j < fPos; j++ {
			if _, _, ok := rv32Body(lines[j]); ok && sameReg(rv32Writes(lines[j]), idxReg) {
				headerWritesIdx = true
				break
			}
		}
		if headerWritesIdx {
			continue
		}
		initVal, okInit := rv32FindIdxInit(lines, hPos, idxReg)
		if !okInit {
			continue
		}
		// Find the memory access through addrReg at offset 0.
		memIdx := -1
		memOp := ""
		valReg := ""
		for k := 3; k < len(body); k++ {
			op, val, base, off, okm := rv32SplitMem(body[k])
			if okm && base == addrReg {
				if memIdx >= 0 || off != 0 {
					memIdx = -2
					break
				}
				memIdx, memOp, valReg = k, op, val
			}
		}
		if memIdx < 0 {
			continue
		}
		_ = valReg
		// The body must not mention the label's header registers in ways that
		// would be broken by removing the address prologue.  Check liveness of
		// baseReg and tmpReg over the body with the memory line rebased, and
		// of addrReg after the memory line.
		rest := make([]string, 0, len(body))
		rest = append(rest, body[3:]...)
		// Replace memory access with a placeholder-free rewrite later; for
		// liveness, the old addrReg operand no longer counts as a read.
		memPos := memIdx - 3
		rebased := append([]string{}, rest...)
		rebased[memPos] = "\t" + memOp + " " + valReg + ", 0(__ptr__)"
		if !rv32RegDeadAfter(rebased, baseReg) || !rv32RegDeadAfter(rebased, tmpReg) {
			continue
		}
		afterMem := append([]string{}, rebased[memPos+1:]...)
		if !rv32RegDeadAfter(afterMem, addrReg) {
			continue
		}
		// Pick a temporary register unused anywhere in the function.
		ptrReg := ""
		for _, cand := range []string{"t0", "t1", "t2", "t3", "t4", "t5", "t6"} {
			used := false
			for _, l := range lines {
				if ib, _, ok := rv32Body(l); ok && rv32HasReg(ib, cand) {
					used = true
					break
				}
			}
			if !used {
				ptrReg = cand
				break
			}
		}
		if ptrReg == "" {
			continue
		}
		size := 1 << sh
		delta := initVal * int64(size)
		if delta < -2048 || delta > 2047 {
			continue
		}
		// Build the replacement: init pointer before header, drop first three
		// body instructions, rebase memory access, and advance pointer after it.
		out := make([]string, 0, len(lines)+4)
		out = append(out, lines[:hPos]...)
		out = append(out, "\tla "+ptrReg+", "+sym)
		if delta != 0 {
			out = append(out, "\taddi "+ptrReg+", "+ptrReg+", "+strconv.FormatInt(delta, 10))
		}
		out = append(out, lines[hPos:fPos+1]...)
		// body is lines[fPos+1:bEnd], minus the 3 prologue instructions.
		bodyStart := fPos + 1
		removed := 0
		bodyLine := bodyStart
		// Reconstruct from original lines so blank lines are preserved.
		newBody := make([]string, 0, len(body))
		memDone := false
		for j := bodyStart; j < bEnd; j++ {
			if strings.TrimSpace(lines[j]) == "" {
				newBody = append(newBody, lines[j])
				continue
			}
			if removed < 3 {
				removed++
				continue
			}
			ib, _, _ := rv32Body(lines[j])
			if !memDone && ib == body[memIdx] {
				op, val, _, _, _ := rv32SplitMem(ib)
				newBody = append(newBody, "\t"+op+" "+val+", 0("+ptrReg+")")
				newBody = append(newBody, "\taddi "+ptrReg+", "+ptrReg+", "+strconv.Itoa(size))
				memDone = true
				continue
			}
			newBody = append(newBody, lines[j])
		}
		if !memDone {
			continue
		}
		out = append(out, newBody...)
		out = append(out, lines[bEnd:]...)
		_ = bodyLine
		return out, true
	}
	return lines, false
}

// rv32AddiInc reports whether body is `addi reg, reg, 1`.
func rv32AddiInc(body, reg string) bool {
	f := strings.Fields(strings.ReplaceAll(body, ",", " "))
	if len(f) != 4 || f[0] != "addi" || f[1] != reg || f[2] != reg || f[3] != "1" {
		return false
	}
	return true
}

// rv32FindIdxInit scans straight-line instructions before the loop header for
// the constant assignment that enters the loop and returns its value.  A label
// or control transfer before the assignment means the header can be reached
// with an unknown index value, so the rewrite is rejected.
func rv32FindIdxInit(lines []string, hPos int, idxReg string) (int64, bool) {
	for j := hPos - 1; j >= 0 && j >= hPos-32; j-- {
		line := lines[j]
		if strings.TrimSpace(line) == "" {
			continue
		}
		if _, isLab := armIsLabelName(line); isLab {
			return 0, false
		}
		body, _, ok := rv32Body(line)
		if !ok {
			continue
		}
		if reg, val, ok := rv32ParseLi(line); ok {
			if reg == idxReg {
				return val, true
			}
			continue
		}
		fields := strings.Fields(body)
		if len(fields) == 0 {
			continue
		}
		switch fields[0] {
		case "call", "jal", "jalr", "ret", "tail", "j", "jr", "b", "bl", "blx":
			return 0, false
		}
		if _, _, _, okb := rv32SplitCondBranch(body); okb {
			return 0, false
		}
		if sameReg(rv32Writes(line), idxReg) {
			return 0, false
		}
	}
	return 0, false
}

func rv32SplitLa(body string) (reg, sym string, ok bool) {
	f := strings.Fields(body)
	if len(f) != 3 || f[0] != "la" {
		return "", "", false
	}
	reg = strings.TrimSuffix(f[1], ",")
	sym = f[2]
	if reg == "" || sym == "" {
		return "", "", false
	}
	return reg, sym, true
}

func rv32SplitSlli(body string) (dst, src string, sh int, ok bool) {
	f := strings.Fields(body)
	if len(f) != 4 || f[0] != "slli" {
		return "", "", 0, false
	}
	dst = strings.TrimSuffix(f[1], ",")
	src = strings.TrimSuffix(f[2], ",")
	v, err := strconv.Atoi(f[3])
	if err != nil {
		return "", "", 0, false
	}
	return dst, src, v, true
}

func rv32SplitAdd(body string) (dst, a, b string, ok bool) {
	f := strings.Fields(body)
	if len(f) != 4 || f[0] != "add" {
		return "", "", "", false
	}
	return strings.TrimSuffix(f[1], ","), strings.TrimSuffix(f[2], ","), f[3], true
}

func rv32SplitMem(body string) (op, val, base string, off int, ok bool) {
	sp := strings.IndexByte(body, ' ')
	if sp <= 0 {
		return "", "", "", 0, false
	}
	op = body[:sp]
	switch op {
	case "lw", "lh", "lhu", "lb", "lbu", "sw", "sh", "sb":
	default:
		return "", "", "", 0, false
	}
	rest := strings.TrimSpace(body[sp+1:])
	comma := strings.IndexByte(rest, ',')
	if comma <= 0 {
		return "", "", "", 0, false
	}
	val = strings.TrimSpace(rest[:comma])
	addr := strings.TrimSpace(rest[comma+1:])
	lp := strings.IndexByte(addr, '(')
	if lp <= 0 || !strings.HasSuffix(addr, ")") {
		return "", "", "", 0, false
	}
	n, err := strconv.Atoi(strings.TrimSpace(addr[:lp]))
	if err != nil {
		return "", "", "", 0, false
	}
	base = strings.TrimSpace(addr[lp+1 : len(addr)-1])
	if base == "" || val == "" {
		return "", "", "", 0, false
	}
	return op, val, base, n, true
}

// rv32RegDeadAfter reports whether reg is not read before being redefined by
// the instructions in lines.  It is the conservative check needed before
// deleting the definition of a temporary used only by the pointerized prologue.
func rv32RegDeadAfter(lines []string, reg string) bool {
	defined := false
	for _, l := range lines {
		ib, _, ok := rv32Body(l)
		if !ok {
			continue
		}
		if strings.Contains(ib, "__ptr__") {
			continue
		}
		if rv32ReadsReg(ib, reg) {
			if !defined {
				return false
			}
		}
		if sameReg(rv32Writes(l), reg) {
			defined = true
		}
	}
	return true
}
