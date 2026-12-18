package native32

// Dominator-based global value numbering for pure scalar operations (P1-3).
//
// Within a basic block localCSE merges duplicates.  Across blocks the same
// pure expression can be reused whenever the earlier definition dominates the
// later one: the earlier instruction executes on every path to the later use
// and SSA operands are immutable.  A dominator-tree walk carries the visible
// expression table; each duplicate is replaced by the dominating definition.

func globalCVNModule(m *Module) {
	for _, f := range m.Funcs {
		globalCVNFunc(f)
	}
}

func globalCVNFunc(f *Func) {
	if len(f.Blocks) < 2 {
		return
	}
	n := len(f.Blocks)
	idx := map[string]int{}
	for i, b := range f.Blocks {
		idx[b.Label] = i
	}
	succ := make([][]int, n)
	preds := make([][]int, n)
	for i, b := range f.Blocks {
		for _, s := range blockSuccessors(b) {
			if j, ok := idx[s]; ok {
				succ[i] = append(succ[i], j)
				preds[j] = append(preds[j], i)
			}
		}
	}
	// Dominator sets.
	dom := make([]map[int]bool, n)
	all := map[int]bool{}
	for i := 0; i < n; i++ {
		all[i] = true
	}
	for i := range dom {
		dom[i] = map[int]bool{}
		if i == 0 {
			dom[i][0] = true
			continue
		}
		for k := range all {
			dom[i][k] = true
		}
	}
	for changed := true; changed; {
		changed = false
		for i := 1; i < n; i++ {
			if len(preds[i]) == 0 {
				continue
			}
			next := map[int]bool{}
			for k := range dom[preds[i][0]] {
				next[k] = true
			}
			for _, p := range preds[i][1:] {
				for k := range next {
					if !dom[p][k] {
						delete(next, k)
					}
				}
			}
			next[i] = true
			if len(next) != len(dom[i]) {
				dom[i] = next
				changed = true
			} else {
				for k := range next {
					if !dom[i][k] {
						dom[i] = next
						changed = true
						break
					}
				}
			}
		}
	}
	idom := make([]int, n)
	for i := range idom {
		idom[i] = -1
	}
	for i := 1; i < n; i++ {
		best, bestLen := -1, -1
		for d := range dom[i] {
			if d == i {
				continue
			}
			if len(dom[d]) > bestLen {
				best, bestLen = d, len(dom[d])
			}
		}
		idom[i] = best
	}
	children := make([][]int, n)
	for i := 1; i < n; i++ {
		if idom[i] >= 0 {
			children[idom[i]] = append(children[idom[i]], i)
		}
	}
	subst := map[string]Value{}
	drop := map[*Inst]bool{}
	var walk func(b int, scope map[string]string)
	walk = func(b int, scope map[string]string) {
		blk := f.Blocks[b]
		localScope := make(map[string]string, len(scope))
		for k, v := range scope {
			localScope[k] = v
		}
		for _, in := range blk.Insts {
			for i := range in.Ops {
				in.Ops[i] = foldResolve(in.Ops[i], subst)
			}
			for i := range in.Cases {
				in.Cases[i].Val = foldResolve(in.Cases[i].Val, subst)
			}
			if in.Indirect && in.Callee != "" {
				if v, ok := subst[in.Callee]; ok && v.Kind == VLocal {
					in.Callee = v.Name
				}
			}
			if !csePureInst(in) {
				continue
			}
			key := cseKey(in)
			if prev, ok := localScope[key]; ok {
				subst[in.Dst] = Value{Kind: VLocal, Name: prev}
				drop[in] = true
				continue
			}
			localScope[key] = in.Dst
		}
		for _, c := range children[b] {
			walk(c, localScope)
		}
	}
	walk(0, map[string]string{})
	if len(drop) == 0 {
		return
	}
	for _, blk := range f.Blocks {
		kept := blk.Insts[:0]
		for _, in := range blk.Insts {
			if drop[in] {
				continue
			}
			for i := range in.Ops {
				in.Ops[i] = foldResolve(in.Ops[i], subst)
			}
			for i := range in.Cases {
				in.Cases[i].Val = foldResolve(in.Cases[i].Val, subst)
			}
			if in.Indirect && in.Callee != "" {
				if v, ok := subst[in.Callee]; ok && v.Kind == VLocal {
					in.Callee = v.Name
				}
			}
			kept = append(kept, in)
		}
		blk.Insts = kept
	}
}
