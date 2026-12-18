package native32

// Non-negative loop induction variables and srem+add fusion.
//
// Unsigned magic division is cheaper than the signed sequence because the
// sign correction (t >> s + (t < 0)) disappears.  It is only correct for
// x in [0, 2^31-1], so we prove that narrow range for a counted loop variable
// used by a guarded header:
//
//   - the guard header H checks `load a < bound` (signed) with
//     0 < bound <= 0x7ffffffe and branches to a true successor T whose only
//     predecessor is H;
//   - every non-loop predecessor of H ends with a non-negative constant store
//     to a, so the first iteration enters the body with a in [0, bound-1];
//   - inside the natural loop body (blocks reachable from T that can reach H)
//     every store to a is either a non-negative constant or `load a + 1`, and
//     there is exactly one such increment site per iteration.
//
// Under those conditions every value of a seen in the body is in
// [0, 0x7fffffff], and cannot wrap.  The same alloca may be reused as a
// counter by several loops; each loop is proved independently.
//
// The fused form matches rcc's t2_try_fused_mod_add: when `r = x % d` is
// immediately added to another value, emit `other + x - q*d` directly instead
// of materialising the remainder.

type armModPlan struct {
	fused  map[*Inst]*Inst // srem -> following add
	nonneg map[string]map[string]bool
	extra  map[uint64]int
}

func armOperandNonneg(v Value, def map[string]*Inst, direct map[string]bool, safe map[string]bool) bool {
	if v.Kind != VLocal || safe == nil {
		return false
	}
	d := def[v.Name]
	if d == nil || d.Op != "load" || len(d.Ops) != 1 {
		return false
	}
	p := d.Ops[0]
	return p.Kind == VLocal && direct[p.Name] && safe[p.Name]
}

func armPlanModAdd(f *Func, direct map[string]bool) *armModPlan {
	plan := &armModPlan{
		fused:  map[*Inst]*Inst{},
		nonneg: map[string]map[string]bool{},
		extra:  map[uint64]int{},
	}
	if len(f.Blocks) == 0 {
		return plan
	}
	def := map[string]*Inst{}
	uses := map[string]int{}
	type pos struct{ block, idx int }
	defPos := map[string]pos{}
	for bi, blk := range f.Blocks {
		for i, in := range blk.Insts {
			if in.Dst != "" {
				def[in.Dst] = in
				defPos[in.Dst] = pos{bi, i}
			}
			for _, op := range in.Ops {
				if op.Kind == VLocal {
					uses[op.Name]++
				}
			}
			for _, c := range in.Cases {
				if c.Val.Kind == VLocal {
					uses[c.Val.Name]++
				}
			}
			if in.Indirect && in.Callee != "" {
				uses[in.Callee]++
			}
		}
	}
	blockByLabel := map[string]*Block{}
	preds := map[string][]string{}
	for _, b := range f.Blocks {
		blockByLabel[b.Label] = b
	}
	for _, b := range f.Blocks {
		for _, s := range blockSuccessors(b) {
			preds[s] = append(preds[s], b.Label)
		}
	}

	// isSelfInc reports whether v is `load a + 1`.
	isSelfInc := func(v Value, a string) bool {
		if v.Kind != VLocal {
			return false
		}
		d := def[v.Name]
		if d == nil || d.Op != "add" || len(d.Ops) != 2 {
			return false
		}
		for k := 0; k < 2; k++ {
			o := d.Ops[k]
			inc := d.Ops[1-k]
			if o.Kind != VLocal {
				continue
			}
			ld := def[o.Name]
			if ld == nil || ld.Op != "load" || len(ld.Ops) != 1 {
				continue
			}
			if ld.Ops[0].Kind != VLocal || ld.Ops[0].Name != a {
				continue
			}
			if u, ok := armConst(inc); ok && inc.Kind == VInt && u == 1 {
				return true
			}
		}
		return false
	}

	// lastStoreTo returns the last instruction in blk that writes to a.
	lastStoreTo := func(blk *Block, a string) *Inst {
		var last *Inst
		for _, in := range blk.Insts {
			if in.Op == "store" && len(in.Ops) == 2 && in.Ops[1].Kind == VLocal && in.Ops[1].Name == a {
				last = in
			}
		}
		return last
	}

	// For every valid guard block H, try to prove its loop body values of the
	// guarded variable non-negative.
	for _, H := range f.Blocks {
		var guard *Inst
		var a string
		var tgt string
		for _, in := range H.Insts {
			if in.Op != "icmp" || in.Pred != "slt" || len(in.Ops) != 2 || in.Dst == "" {
				continue
			}
			v := in.Ops[0]
			if v.Kind != VLocal {
				continue
			}
			ld := def[v.Name]
			if ld == nil || ld.Op != "load" || len(ld.Ops) != 1 || ld.Ops[0].Kind != VLocal || !direct[ld.Ops[0].Name] {
				continue
			}
			b, ok := armConst(in.Ops[1])
			if !ok || in.Ops[1].Kind != VInt || b == 0 || b > 0x7ffffffe {
				continue
			}
			var foundBr *Inst
			for _, x := range H.Insts {
				if x.Op == "br" && len(x.Labels) == 2 && len(x.Ops) == 1 && x.Ops[0].Kind == VLocal && x.Ops[0].Name == in.Dst {
					foundBr = x
					break
				}
			}
			if foundBr == nil {
				continue
			}
			guard, a = in, ld.Ops[0].Name
			tgt = foundBr.Labels[0]
			break
		}
		if guard == nil {
			continue
		}
		// The true target must have H as its only predecessor.
		if ps := preds[tgt]; len(ps) != 1 || ps[0] != H.Label {
			continue
		}
		tblk := blockByLabel[tgt]
		if tblk == nil {
			continue
		}
		// H must not store to a (the guard compares the incoming value).
		hStores := false
		for _, in := range H.Insts {
			if in.Op == "store" && len(in.Ops) == 2 && in.Ops[1].Kind == VLocal && in.Ops[1].Name == a {
				hStores = true
				break
			}
		}
		if hStores {
			continue
		}
		// Blocks reachable from T without re-entering H.
		reach := map[string]bool{}
		stack := []string{tgt}
		for len(stack) > 0 {
			l := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			if reach[l] || l == H.Label {
				continue
			}
			reach[l] = true
			if b := blockByLabel[l]; b != nil {
				stack = append(stack, blockSuccessors(b)...)
			}
		}
		// Among them, blocks that can reach H.
		canReach := map[string]bool{}
		for l := range reach {
			b := blockByLabel[l]
			for _, s := range blockSuccessors(b) {
				if s == H.Label {
					canReach[l] = true
				}
			}
		}
		for changed := true; changed; {
			changed = false
			for l := range reach {
				if canReach[l] {
					continue
				}
				for _, s := range blockSuccessors(blockByLabel[l]) {
					if reach[s] && canReach[s] {
						canReach[l] = true
						changed = true
						break
					}
				}
			}
		}
		loopSet := map[string]bool{}
		for l := range canReach {
			loopSet[l] = true
		}
		if len(loopSet) == 0 {
			continue
		}
		// Non-loop predecessors of H must enter with a non-negative constant.
		bad := false
		for _, pl := range preds[H.Label] {
			if loopSet[pl] {
				continue
			}
			pb := blockByLabel[pl]
			if pb == nil {
				bad = true
				break
			}
			st := lastStoreTo(pb, a)
			if st == nil {
				bad = true
				break
			}
			u, ok := armConst(st.Ops[0])
			if !ok || u > 0x7fffffff {
				bad = true
				break
			}
		}
		if bad {
			continue
		}
		// Inspect stores to a inside the loop body.
		incCount := 0
		incBlock := ""
		for l := range loopSet {
			blk := blockByLabel[l]
			for _, in := range blk.Insts {
				if in.Op != "store" || len(in.Ops) != 2 || in.Ops[1].Kind != VLocal || in.Ops[1].Name != a {
					continue
				}
				v := in.Ops[0]
				if u, ok := armConst(v); ok && u <= 0x7fffffff {
					continue
				}
				if isSelfInc(v, a) {
					incCount++
					incBlock = l
					continue
				}
				bad = true
			}
		}
		if bad || incCount != 1 {
			continue
		}
		// The increment block must not be on an inner cycle (it would run
		// repeatedly without re-executing the header guard).
		seen := map[string]bool{}
		stack = stack[:0]
		stack = append(stack, incBlock)
		innerCycle := false
		for len(stack) > 0 && !innerCycle {
			l := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			for _, s := range blockSuccessors(blockByLabel[l]) {
				if s == H.Label || !loopSet[s] {
					continue
				}
				if s == incBlock {
					innerCycle = true
					break
				}
				if !seen[s] {
					seen[s] = true
					stack = append(stack, s)
				}
			}
		}
		if innerCycle {
			continue
		}
		for l := range loopSet {
			if plan.nonneg[l] == nil {
				plan.nonneg[l] = map[string]bool{}
			}
			plan.nonneg[l][a] = true
		}
	}

	// Fuse `%r = srem x, C` followed immediately by `add other, %r`.
	for bi, blk := range f.Blocks {
		for i := 0; i+1 < len(blk.Insts); i++ {
			in := blk.Insts[i]
			add := blk.Insts[i+1]
			if in.Op != "srem" || in.Dst == "" || len(in.Ops) != 2 || add.Op != "add" || add.Dst == "" || len(add.Ops) != 2 {
				continue
			}
			if uses[in.Dst] != 1 {
				continue
			}
			idx := -1
			for k, op := range add.Ops {
				if op.Kind == VLocal && op.Name == in.Dst {
					if idx >= 0 {
						idx = -2
						break
					}
					idx = k
				}
			}
			if idx < 0 {
				continue
			}
			other := add.Ops[1-idx]
			if other.Kind == VLocal {
				if p, ok := defPos[other.Name]; ok && p.block == bi && p.idx > i {
					continue
				}
			}
			if !armOperandNonneg(in.Ops[0], def, direct, plan.nonneg[blk.Label]) {
				continue
			}
			c, ok := armConst(in.Ops[1])
			if !ok || in.Ops[1].Kind != VInt || c < 2 || c > 0x7fffffff {
				continue
			}
			if _, _, ok := armUnsignedDivMagic(uint32(c)); !ok {
				continue
			}
			plan.fused[in] = add
		}
	}

	// Hoist candidates: the unsigned magic (hot) and the divisor (cold, filled
	// only after the regular candidates) for fused sites inside cyclic blocks.
	isCyc := map[string]bool{}
	for _, b := range armCyclicBlocks(f) {
		isCyc[b.Label] = true
	}
	for _, blk := range f.Blocks {
		if !isCyc[blk.Label] {
			continue
		}
		for _, in := range blk.Insts {
			if plan.fused[in] == nil {
				continue
			}
			c, ok := armConst(in.Ops[1])
			if !ok || c < 2 || c > 0x7fffffff {
				continue
			}
			m, _, ok := armUnsignedDivMagic(uint32(c))
			if !ok {
				continue
			}
			if uint64(m) > hoistMinConst && uint64(m) <= hoistMaxConst {
				plan.extra[uint64(m)]++
			}
			plan.extra[uint64(c)] = 0
		}
	}
	return plan
}
