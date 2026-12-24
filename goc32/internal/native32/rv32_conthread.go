package native32

import (
	"os"
	"strings"
)

// Sign facts, as a bitmask of which of <0, ==0, >0 can still hold.
const (
	fNeg  = 1
	fZero = 2
	fPos  = 4
)

// rv32ThreadCondJumps removes a taken branch from the two-way merge loop.
// core_list_mergesort comes out of the emitter as
//
//	blt zero, s1, .L14      # taken means s1 > 0
//	...
//
// .L14:
//
//	bnez s1, .L24           # already decided by the branch that got us here
//
// so the first branch can name .L24 directly.  The other shape is a `j` reached
// by a branch's fallthrough:
//
//	bge zero, s1, .L16      # falling through means s1 > 0
//	j .L14
//
// .L14:
//
//	bnez s1, .L24
//
// Only the first instruction of the target block matters: the edge carries the
// sign fact, and any other path into that label runs the test itself anyway.
func rv32ThreadCondJumps(lines []string) []string {
	if os.Getenv("TOSCC_NO_THREAD") != "" {
		return lines
	}
	labels := map[string]int{}
	for i, ln := range lines {
		if name, ok := rv32AsmLabel(strings.TrimSpace(ln)); ok {
			labels[name] = i + 1
		}
	}
	for i, ln := range lines {
		body, c, ok := rv32Body(ln)
		if !ok || c != "" {
			continue
		}
		op, o := rv32Operands(body)
		// The branch's own taken edge.
		if reg, mask, ok := rv32BranchTest(op, o); ok {
			lines[i] = rv32ThreadRetarget(lines, i, reg, o[len(o)-1], mask, labels)
			continue
		}
		// `j .M` right after a branch: the fallthrough edge.
		if op != "j" || len(o) != 1 || i == 0 {
			continue
		}
		pb, _, ok := rv32Body(lines[i-1])
		if !ok {
			continue
		}
		pop, po := rv32Operands(pb)
		reg, mask, ok := rv32BranchTest(pop, po)
		if !ok || len(po) == 0 {
			continue
		}
		lines[i] = rv32ThreadRetarget(lines, i, reg, o[0], 7&^mask, labels)
	}
	return lines
}

// rv32ThreadRetarget points the jump or branch at lines[i] at the target of
// the first instruction of its target block, when that instruction tests the
// same register and mask already decides it.
func rv32ThreadRetarget(lines []string, i int, reg, label string, mask int, labels map[string]int) string {
	at, ok := labels[label]
	if !ok || mask == 0 {
		return lines[i]
	}
	var line string
	found := false
	for ; at < len(lines); at++ {
		t := strings.TrimSpace(lines[at])
		if t == "" || strings.HasPrefix(t, ".balign") || strings.HasPrefix(t, "#") {
			continue
		}
		if _, isLab := rv32AsmLabel(t); isLab {
			continue
		}
		line = lines[at]
		found = true
		break
	}
	if !found {
		return lines[i]
	}
	body, c, ok := rv32Body(line)
	if !ok || c != "" {
		return lines[i]
	}
	op, o := rv32Operands(body)
	treg, tmask, ok := rv32BranchTest(op, o)
	if !ok || !sameReg(treg, reg) || mask&^tmask != 0 {
		return lines[i]
	}
	target := o[len(o)-1]
	if target == label {
		return lines[i]
	}
	idx := strings.LastIndex(lines[i], label)
	if idx < 0 || idx+len(label) != len(strings.TrimRight(lines[i], " \t")) {
		return lines[i]
	}
	return lines[i][:idx] + target
}

// rv32BranchTest reduces a branch to the register it asks about and the sign
// mask that holds on its taken edge.
func rv32BranchTest(op string, o []string) (string, int, bool) {
	switch {
	case len(o) == 2:
		switch op {
		case "bnez":
			return o[0], fNeg | fPos, true
		case "beqz":
			return o[0], fZero, true
		case "bgtz":
			return o[0], fPos, true
		case "blez":
			return o[0], fNeg | fZero, true
		}
	case len(o) == 3 && sameReg(o[0], "zero"):
		switch op {
		case "blt": // 0 < r
			return o[1], fPos, true
		case "bge": // 0 >= r
			return o[1], fNeg | fZero, true
		case "bltu": // 0 < r unsigned: r != 0
			return o[1], fNeg | fPos, true
		case "bgeu": // 0 >= r unsigned: r == 0
			return o[1], fZero, true
		}
	case len(o) == 3 && sameReg(o[1], "zero"):
		switch op {
		case "blt": // r < 0
			return o[0], fNeg, true
		case "bge": // r >= 0
			return o[0], fZero | fPos, true
		case "bltu": // r != 0
			return o[0], fNeg | fPos, true
		case "bgeu": // r >= 0 unsigned: always
			return o[0], fNeg | fZero | fPos, true
		}
	}
	return "", 0, false
}
