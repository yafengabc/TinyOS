package native32

import (
	"os"
	"strconv"
	"strings"
)

// Constant-state back-edge threading for rotated state machines.
//
// coremark's core_state_transition is a state machine rotated so that the loop
// condition is tested at the bottom:
//
//	.L5: beq a2, t2, .L4        # loop condition: state != CORE_INVALID
//	.L2: xori a4, s0, 44        # ',' ends the token
//	    ...dispatch: beq a2, tX, C_X ...
//	C4:  ...                    # case body
//	.L3: lbu s0, 1(a3)          # preload the next byte
//	     addi a3, a3, 1
//	     bnez s0, .L5
//	.L4: <exit>
//
// Every case body leaves the state in a2 as a literal (`li a2, 4`), so the edge
// back into the dispatcher re-derives a value that is already known, and the
// invalid-state test at the bottom can never fire from such an edge.  Threading
// the edge instead - a private copy of the preload that runs the character test
// that guards the dispatcher and then branches straight into the case body of
// that literal - drops the invalid-state test and the whole dispatch chain from
// the hot path.  The digit loop of core_state_transition goes from 13
// instructions per character to 9.
//
// The character test in front of the dispatcher is not optional: ',' has a
// meaning of its own in every state, so the copy re-runs it (and keeps its
// handler) and only the case selection is short-circuited.
//
// A case label is only used as a seed when the dispatcher is its single
// reference and it is not entered by falling through.  An edge is only
// retargeted when every path from that case to the preload agrees on one
// literal, no call intervenes, the state register is only ever set by `li` on
// the way, and the case body reads the byte the preload loads.

// rv32ThreadStateEdges applies the rewrite to every matching state machine.
func rv32ThreadStateEdges(lines []string) []string {
	if os.Getenv("TOSCC_NO_STATETHREAD") != "" {
		return lines
	}
	return rv32ThreadStateEdgesOnce(lines)
}

func rv32ThreadStateEdgesOnce(lines []string) []string {
	labels := map[string]int{}
	for i, l := range lines {
		if n, ok := armIsLabelName(l); ok {
			labels[n] = i
		}
	}

	// Locate the rotated preload block and the state test it branches into.
	qi := -1
	R, B, exit := "", "", ""
	k := 0
	testBody := ""
	testIdx := -1
	for i := 0; i+2 < len(lines); i++ {
		bi, _, ok := rv32Body(lines[i])
		if !ok {
			continue
		}
		op, r, base, off, okm := rv32SplitMem(bi)
		if !okm || op != "lbu" || off < 1 || off > 8 {
			continue
		}
		b2, _, ok2 := rv32Body(lines[i+1])
		if !ok2 {
			continue
		}
		f2 := strings.Fields(b2)
		if len(f2) != 4 || f2[0] != "addi" || !sameReg(rotReg(f2[1]), base) || !sameReg(rotReg(f2[2]), base) {
			continue
		}
		if v, err := strconv.Atoi(f2[3]); err != nil || v != off {
			continue
		}
		b3, _, ok3 := rv32Body(lines[i+2])
		if !ok3 {
			continue
		}
		op3, reg3, tgt, okb := rv32ParseBranch(b3)
		if !okb || op3 != "bnez" || !sameReg(reg3, r) {
			continue
		}
		// The zero-byte path has to fall out of the loop: the label the block
		// falls into must be the exit the state test also uses.
		e := ""
		for q := i + 3; q < len(lines); q++ {
			if n, ok := armIsLabelName(lines[q]); ok {
				e = n
				break
			}
			if _, _, okl := rv32Body(lines[q]); okl {
				break
			}
		}
		if e == "" {
			continue
		}
		// The branch target has to start with the invalid-state test.
		ti, okt := labels[tgt]
		if !okt {
			continue
		}
		first := -1
		for q := ti + 1; q < len(lines); q++ {
			if _, ok := armIsLabelName(lines[q]); ok {
				break
			}
			if _, _, okl := rv32Body(lines[q]); okl {
				first = q
				break
			}
		}
		if first < 0 {
			continue
		}
		ft, _, okf := rv32Body(lines[first])
		if !okf {
			continue
		}
		fo, fops := rv32Operands(ft)
		if fo != "beq" || len(fops) != 3 || fops[2] != e {
			continue
		}
		qi, R, B, exit, k, testBody = i, r, base, e, off, ft
		testIdx = first
		break
	}
	if qi < 0 {
		return lines
	}
	qLabel := ""
	for q := qi - 1; q >= 0; q-- {
		if n, ok := armIsLabelName(lines[q]); ok {
			qLabel = n
			break
		}
		if _, _, okl := rv32Body(lines[q]); okl {
			break
		}
	}
	if qLabel == "" {
		return lines
	}
	// The state register is the one the invalid test looks at.
	_, tops := rv32Operands(testBody)
	if len(tops) != 3 {
		return lines
	}
	stateReg := tops[0]
	if stateReg == "" || sameReg(stateReg, R) || sameReg(stateReg, B) {
		return lines
	}

	// The character test between the invalid test and the dispatcher.  It has to
	// be straight-line, free of the state register, and end in a conditional
	// branch into the dispatch; the label it falls into handles that character.
	prefixStart, prefixEnd := -1, -1
	dispatchLabel, charTarget := "", ""
	q := testIdx + 1
	for q < len(lines) {
		if _, ok := armIsLabelName(lines[q]); ok {
			q++
			continue
		}
		if _, _, okb := rv32Body(lines[q]); !okb {
			q++
			continue
		}
		break
	}
	prefixStart = q
	for q < len(lines) {
		if _, ok := armIsLabelName(lines[q]); ok {
			prefixStart = -1
			break
		}
		b, _, okb := rv32Body(lines[q])
		if !okb {
			q++
			continue
		}
		op, ops := rv32Operands(b)
		if tgt, okj := rv32JumpTarget(op, ops); okj {
			prefixEnd, dispatchLabel = q, tgt
			break
		}
		switch op {
		case "j", "ret", "jr", "unreachable", "tail", "call", "jal", "jalr":
			prefixStart = -1
		}
		if prefixStart < 0 || q-prefixStart > 6 {
			prefixStart = -1
			break
		}
		if w := rv32Writes(lines[q]); w != "" && sameReg(w, stateReg) {
			prefixStart = -1
			break
		}
		q++
	}
	if prefixStart < 0 || prefixEnd < 0 || q >= len(lines) {
		return lines
	}
	// The branch has to lead into the dispatch, and the fall-through label has
	// to be the character's own handler.
	di, okd := labels[dispatchLabel]
	if !okd {
		return lines
	}
	db := -1
	for r := di + 1; r < len(lines); r++ {
		if _, ok := armIsLabelName(lines[r]); ok {
			break
		}
		if bb, _, okb := rv32Body(lines[r]); okb {
			db = r
			_ = bb
			break
		}
	}
	if db < 0 {
		return lines
	}
	dbody, _, okdb := rv32Body(lines[db])
	if !okdb {
		return lines
	}
	dop, dops := rv32Operands(dbody)
	if dop != "beq" || len(dops) != 3 || !sameReg(dops[0], stateReg) {
		return lines
	}
	for r := prefixEnd + 1; r < len(lines); r++ {
		if n, ok := armIsLabelName(lines[r]); ok {
			_ = n
			charTarget = n
			break
		}
		if _, _, okb := rv32Body(lines[r]); okb {
			break
		}
	}
	if charTarget == "" {
		return lines
	}

	// The literals the dispatcher compares against, and where each case lives.
	consts := map[string]int64{}
	caseOf := map[int64]string{}
	for q := 0; q < qi; q++ {
		b, _, okb := rv32Body(lines[q])
		if !okb {
			continue
		}
		if reg, val, okl := rv32ParseLi(lines[q]); okl {
			consts[canonReg(reg)] = val
			continue
		}
		op, ops := rv32Operands(b)
		switch op {
		case "call", "jal", "jalr", "tail":
			consts = map[string]int64{}
			continue
		}
		if w := rv32Writes(lines[q]); w != "" {
			delete(consts, canonReg(w))
		}
		if op != "beq" || len(ops) != 3 || !sameReg(ops[0], stateReg) {
			continue
		}
		v, okv := consts[canonReg(ops[1])]
		if !okv {
			continue
		}
		if _, dup := caseOf[v]; !dup {
			caseOf[v] = ops[2]
		}
	}
	if len(caseOf) < 2 {
		return lines
	}

	// Walk from every case body to the preload and record the state each edge
	// carries.
	edges := map[int]map[int64]bool{}
	for v, lbl := range caseOf {
		if lbl == exit || lbl == qLabel {
			continue
		}
		if rv32BranchTargets(lines, lbl) != 1 {
			continue
		}
		start, okc := labels[lbl]
		if !okc || rv32FallsThrough(lines, start) {
			continue
		}
		// The case body has to consume the byte the preload loads.
		if !rv32StateBlockReads(lines, start, R) {
			continue
		}
		type node struct {
			idx int
			v   int64
		}
		seen := map[int]map[int64]bool{}
		stack := []node{{start + 1, v}}
		for len(stack) > 0 {
			nd := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			q, cv := nd.idx, nd.v
			for q < len(lines) {
				b, _, okb := rv32Body(lines[q])
				if !okb {
					q++
					continue
				}
				op, ops := rv32Operands(b)
				switch op {
				case "call", "jal", "jalr", "tail", "ret", "jr",
					"ecall", "ebreak", "unreachable":
					q = len(lines)
					continue
				}
				if op == "j" {
					if len(ops) != 1 {
						q = len(lines)
						continue
					}
					t := strings.TrimSpace(ops[0])
					if t == qLabel {
						rv32StateAddEdge(edges, q, cv)
						q = len(lines)
						continue
					}
					ti, okt := labels[t]
					if !okt {
						q = len(lines)
						continue
					}
					q = ti + 1
					if rv32StateSeen(seen, q, cv) {
						q = len(lines)
					}
					continue
				}
				if tgt, okj := rv32JumpTarget(op, ops); okj {
					if tgt == qLabel {
						rv32StateAddEdge(edges, q, cv)
						q = len(lines)
						continue
					}
					if ti, okt := labels[tgt]; okt && !rv32StateSeen(seen, ti+1, cv) {
						stack = append(stack, node{ti + 1, cv})
					}
				}
				if w := rv32Writes(lines[q]); w != "" && sameReg(w, stateReg) {
					reg, val, okl := rv32ParseLi(lines[q])
					if !okl || !sameReg(reg, stateReg) {
						q = len(lines)
						continue
					}
					cv = val
				}
				q++
			}
		}
	}

	// Retarget the edges whose literal is unambiguous.
	retarget := map[int]int64{}
	want := map[int64]bool{}
	for q, vals := range edges {
		if len(vals) != 1 {
			continue
		}
		var v int64
		for x := range vals {
			v = x
		}
		if _, okc := caseOf[v]; !okc {
			continue
		}
		retarget[q] = v
		want[v] = true
	}
	if len(retarget) == 0 {
		return lines
	}
	copyOf := func(v int64) string {
		return qLabel + "_st" + strconv.FormatInt(v, 10)
	}
	emitCopy := func(v int64) []string {
		b := []string{
			copyOf(v) + ":",
			"\tlbu " + R + ", " + strconv.Itoa(k) + "(" + B + ")",
			"\taddi " + B + ", " + B + ", " + strconv.Itoa(k),
		}
		if caseOf[v] == exit {
			return append(b, "\tj "+exit)
		}
		b = append(b, "\tbeqz "+R+", "+exit)
		for r := prefixStart; r <= prefixEnd; r++ {
			if r == prefixEnd {
				nl, okn := rv32SetJumpTarget(lines[r], dispatchLabel, caseOf[v])
				if !okn {
					return nil
				}
				b = append(b, nl)
				continue
			}
			if _, _, okb := rv32Body(lines[r]); okb {
				b = append(b, lines[r])
			}
		}
		return append(b, "\tj "+charTarget)
	}
	out := make([]string, 0, len(lines)+8*len(want))
	for q, line := range lines {
		if v, okr := retarget[q]; okr {
			if nl, okn := rv32SetJumpTarget(line, qLabel, copyOf(v)); okn {
				line = nl
			}
		}
		if strings.HasPrefix(line, "\t.size ") {
			vs := make([]int64, 0, len(want))
			for v := range want {
				vs = append(vs, v)
			}
			rv32StateSortInts(vs)
			for _, v := range vs {
				if rows := emitCopy(v); rows != nil {
					out = append(out, rows...)
				}
			}
		}
		out = append(out, line)
	}
	return out
}

// rv32FallsThrough reports that the block at label is entered by its
// predecessor running off the end, which would carry a state the seed does not
// know about.
func rv32FallsThrough(lines []string, label int) bool {
	for q := label - 1; q >= 0; q-- {
		if _, ok := armIsLabelName(lines[q]); ok {
			continue
		}
		b, _, okb := rv32Body(lines[q])
		if !okb {
			continue
		}
		op, ops := rv32Operands(b)
		switch op {
		case "j", "ret", "jr", "unreachable", "tail":
			return false
		}
		if _, okj := rv32JumpTarget(op, ops); okj {
			return false
		}
		return true
	}
	return false
}

// rv32StateBlockReads reports whether the block at label reads reg before
// writing it.
func rv32StateBlockReads(lines []string, label int, reg string) bool {
	for q := label + 1; q < len(lines); q++ {
		if _, ok := armIsLabelName(lines[q]); ok {
			return false
		}
		b, _, okb := rv32Body(lines[q])
		if !okb || !rv32HasReg(b, reg) {
			continue
		}
		if w := rv32Writes(lines[q]); w != "" && sameReg(w, reg) && !rv32ReadsReg(b, reg) {
			return false
		}
		return true
	}
	return false
}

// rv32JumpTarget returns the branch target of a conditional jump.
func rv32JumpTarget(op string, ops []string) (string, bool) {
	switch op {
	case "beq", "bne", "blt", "bge", "bltu", "bgeu":
		if len(ops) == 3 {
			return ops[2], true
		}
	case "beqz", "bnez":
		if len(ops) == 2 {
			return ops[1], true
		}
	}
	return "", false
}

func rv32StateAddEdge(edges map[int]map[int64]bool, idx int, v int64) {
	m, ok := edges[idx]
	if !ok {
		m = map[int64]bool{}
		edges[idx] = m
	}
	m[v] = true
}

func rv32StateSeen(seen map[int]map[int64]bool, idx int, v int64) bool {
	m, ok := seen[idx]
	if !ok {
		m = map[int64]bool{}
		seen[idx] = m
	}
	if m[v] {
		return true
	}
	m[v] = true
	return false
}

func rv32StateSortInts(v []int64) {
	for i := 1; i < len(v); i++ {
		for j := i; j > 0 && v[j] < v[j-1]; j-- {
			v[j], v[j-1] = v[j-1], v[j]
		}
	}
}

// rv32SetJumpTarget rewrites the target label of a jump or conditional branch.
func rv32SetJumpTarget(line, old, dst string) (string, bool) {
	b, comment, ok := rv32Body(line)
	if !ok {
		return "", false
	}
	op, ops := rv32Operands(b)
	var nb string
	if op == "j" {
		if len(ops) != 1 || strings.TrimSpace(ops[0]) != old {
			return "", false
		}
		nb = "j " + dst
	} else {
		if _, okj := rv32JumpTarget(op, ops); !okj || strings.TrimSpace(ops[len(ops)-1]) != old {
			return "", false
		}
		nb = op + " " + strings.Join(ops[:len(ops)-1], ", ") + ", " + dst
	}
	if comment != "" {
		nb += " " + comment
	}
	return "\t" + nb, true
}

