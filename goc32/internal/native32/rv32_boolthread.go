package native32

import (
	"os"
	"strconv"
	"strings"
)

// rv32ThreadBoolBranches removes the materialised flag of an if/else diamond:
//
//	li   r, 1
//	j    Lx
//	Lu:  li   r, 0
//	Lx:  <block that neither reads nor writes r>
//	beqz r, Ly
//
// Both arms are the only definitions of r that reach the branch, so the branch
// can be resolved at each arm instead.  The code between the merge label and
// the branch runs on both paths, so it is copied into each arm:
//
//	j    F          r == 1 does not branch, F is the block after the branch
//	Lu:  j    Ly    r == 0 branches
//	Lx:
//	F:
//
// Three instructions per iteration disappear in exchange for one copy of the
// shared block.  The shape is accepted only when every label involved has
// exactly the single reference the shape implies, the block between the merge
// and the branch leaves r alone, and r is dead once the branch has been passed.
func rv32ThreadBoolBranches(lines []string) []string {
	if os.Getenv("TOSCC_NO_BOOLTHREAD") != "" {
		return lines
	}
	for round := 0; round < 8; round++ {
		out, changed := rv32ThreadBoolOnce(lines)
		if !changed {
			return out
		}
		lines = out
	}
	return lines
}

type boolThreadPlan struct {
	drop map[int]bool
	put  map[int][]string
}

func rv32ThreadBoolOnce(lines []string) ([]string, bool) {
	n := len(lines)
	if n == 0 {
		return lines, false
	}
	labelIdx := map[string]int{}
	for k := 0; k < n; k++ {
		if name, ok := armIsLabelName(lines[k]); ok {
			if _, dup := labelIdx[name]; !dup {
				labelIdx[name] = k
			}
		}
	}
	refSites := map[string][]int{}
	refCond := map[string][]bool{}
	for k := 0; k < n; k++ {
		body, _, ok := rv32Body(lines[k])
		if !ok {
			continue
		}
		for _, t := range rv32JumpTargets(body) {
			refSites[t] = append(refSites[t], k)
			refCond[t] = append(refCond[t], rv32CondBranch(body))
		}
	}
	plan := boolThreadPlan{drop: map[int]bool{}, put: map[int][]string{}}
	for ix := 0; ix < n; ix++ {
		lx, ok := armIsLabelName(lines[ix])
		if !ok {
			continue
		}
		if sites := refSites[lx]; len(sites) != 1 || refCond[lx][0] {
			continue
		}
		rv32ThreadOneDiamond(lines, ix, lx, refSites, refCond, &plan)
	}
	if len(plan.drop) == 0 && len(plan.put) == 0 {
		return lines, false
	}
	out := make([]string, 0, n)
	for k := 0; k < n; k++ {
		if plan.drop[k] {
			continue
		}
		if s, ok := plan.put[k]; ok {
			out = append(out, s...)
			continue
		}
		out = append(out, lines[k])
	}
	return out, true
}

// rv32ThreadOneDiamond matches the shape at the merge label and records the
// rewrite, or records nothing.
func rv32ThreadOneDiamond(lines []string, ix int, lx string, refSites map[string][]int, refCond map[string][]bool, plan *boolThreadPlan) {
	n := len(lines)
	// The merged block: no other entry point, no control transfer, ending in a
	// conditional branch on a single register.
	br := -1
	for k := ix + 1; k < n; k++ {
		if _, isLabel := armIsLabelName(lines[k]); isLabel {
			return
		}
		body, _, ok := rv32Body(lines[k])
		if !ok {
			continue
		}
		f := strings.Fields(strings.ReplaceAll(body, ",", " "))
		if f[0] == "beqz" || f[0] == "bnez" {
			if len(f) == 3 && rv32IsReg(canonReg(f[1])) {
				br = k
			}
			break
		}
		if f[0] == "j" || f[0] == "ret" || f[0] == "jr" || f[0] == "tail" || f[0] == "call" ||
			f[0] == "jal" || rv32CondBranch(body) {
			return
		}
	}
	if br < 0 {
		return
	}
	bf := strings.Fields(strings.ReplaceAll(mustBody(lines[br]), ",", " "))
	reg, dest := canonReg(bf[1]), bf[2]
	for k := ix + 1; k < br; k++ {
		body, _, ok := rv32Body(lines[k])
		if !ok {
			continue
		}
		if rv32Writes(lines[k]) == reg || rv32HasReg(body, reg) {
			return
		}
	}
	// The block the untaken path falls into must be labelled: the rewrite has to
	// jump there.
	fall := ""
	for k := br + 1; k < n; k++ {
		if name, isLabel := armIsLabelName(lines[k]); isLabel {
			fall = name
			break
		}
		body, _, ok := rv32Body(lines[k])
		if ok && !strings.HasPrefix(strings.TrimSpace(body), ".") {
			return
		}
	}
	if fall == "" {
		return
	}
	// Arm one: `li reg, K` right before its unconditional jump to the merge.
	if sites := refSites[lx]; len(sites) != 1 {
		return
	}
	j1 := refSites[lx][0]
	if j1 == 0 || !strings.HasPrefix(mustBody(lines[j1]), "j ") {
		return
	}
	k1, ok := rv32ParseLiReg(lines[j1-1], reg)
	if !ok {
		return
	}
	// Arm two: a label reached by one condition, whose block is `li reg, K` and
	// then falls into the merge.
	lu, li2 := "", -1
	for k := ix - 1; k > 0; k-- {
		name, isLabel := armIsLabelName(lines[k])
		if !isLabel {
			continue
		}
		sites := refSites[name]
		if len(sites) != 1 || !refCond[name][0] {
			continue
		}
		k2, ok := rv32ParseLiReg(lines[k+1], reg)
		if !ok || k2 == k1 {
			continue
		}
		m := k + 2
		for m < n {
			if _, isLabel := armIsLabelName(lines[m]); isLabel {
				break
			}
			if body, _, ok := rv32Body(lines[m]); ok && !strings.HasPrefix(strings.TrimSpace(body), ".") {
				break
			}
			m++
		}
		if m >= n {
			continue
		}
		if nm, isLabel := armIsLabelName(lines[m]); !isLabel || nm != lx {
			continue
		}
		lu, li2 = name, k+1
		break
	}
	if lu == "" {
		return
	}
	// Nothing may read the flag once the branch is gone.
	if rv32RegLiveAfter(lines, br+1, reg) {
		return
	}
	taken := func(k int) bool {
		if bf[0] == "beqz" {
			return k == 0
		}
		return k == 1
	}
	target := func(k int) string {
		if taken(k) {
			return dest
		}
		return fall
	}
	// The block between the merge label and the branch runs on both paths, so
	// it has to be copied into each arm: that is what lets the branch go.
	block := make([]string, 0, br-ix)
	for k := ix + 1; k < br; k++ {
		block = append(block, lines[k])
		plan.drop[k] = true
	}
	arm1 := append(append([]string{}, block...), "\tj "+target(k1))
	arm2 := append(append([]string{}, block...), "\tj "+target(1-k1))
	plan.put[j1-1] = arm1
	plan.drop[j1] = true
	plan.put[li2] = arm2
	plan.drop[br] = true
}

// rv32ParseLiReg reports the constant of `li reg, K` for K in 0..1.
func rv32ParseLiReg(line, reg string) (int, bool) {
	body, _, ok := rv32Body(line)
	if !ok {
		return 0, false
	}
	f := strings.Fields(strings.ReplaceAll(body, ",", " "))
	if len(f) != 3 || f[0] != "li" || canonReg(f[1]) != reg {
		return 0, false
	}
	v, err := strconv.Atoi(f[2])
	if err != nil || v < 0 || v > 1 {
		return 0, false
	}
	return v, true
}

// rv32RegLiveAfter reports whether reg may be read on some path starting at
// position from, before it is written again.  It is a plain backward liveness
// over the whole function for a single register, so a read on a path that comes
// back through a loop counts.
func rv32RegLiveAfter(lines []string, from int, reg string) bool {
	n := len(lines)
	if from >= n {
		return false
	}
	labelIdx := map[string]int{}
	for k := 0; k < n; k++ {
		if name, ok := armIsLabelName(lines[k]); ok {
			if _, dup := labelIdx[name]; !dup {
				labelIdx[name] = k
			}
		}
	}
	succ := func(k int) []int {
		body, _, ok := rv32Body(lines[k])
		if !ok {
			if k+1 < n {
				return []int{k + 1}
			}
			return nil
		}
		f := strings.Fields(strings.ReplaceAll(body, ",", " "))
		switch f[0] {
		case "ret", "jr":
			return nil
		case "j", "tail":
			if len(f) > 1 {
				if t, ok := labelIdx[f[1]]; ok {
					return []int{t}
				}
			}
			return nil
		}
		out := []int{}
		for _, t := range rv32JumpTargets(body) {
			if idx, ok := labelIdx[t]; ok {
				out = append(out, idx)
			}
		}
		if k+1 < n {
			out = append(out, k+1)
		}
		return out
	}
	liveIn := make([]bool, n+1)
	for pass := 0; pass < n+2; pass++ {
		changed := false
		for k := n - 1; k >= 0; k-- {
			body, _, ok := rv32Body(lines[k])
			use, def := false, false
			if ok {
				f := strings.Fields(strings.ReplaceAll(body, ",", " "))
				if rv32Writes(lines[k]) == reg {
					def = true
					// A definition may still read its own destination, as in
					// `slli r, r, 2`, so only the operands are searched.
					ops := append([]string{f[0]}, f[2:]...)
					use = rv32HasReg(strings.Join(ops, " "), reg)
				} else {
					use = rv32HasReg(body, reg)
				}
			}
			live := use
			if !live && !def {
				for _, s := range succ(k) {
					if liveIn[s] {
						live = true
						break
					}
				}
			}
			if live != liveIn[k] {
				liveIn[k] = live
				changed = true
			}
		}
		if !changed {
			break
		}
	}
	return liveIn[from]
}
