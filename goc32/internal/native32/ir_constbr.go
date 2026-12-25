package native32

// FoldConstantBranches simplifies conditional branches whose condition folded
// to a constant, and drops any blocks left unreachable.  Size-mode only: it
// removes the dead zero-iteration do/while conditions and similar constant
// tests that otherwise reach the emitters as `li r, #0; bnez r, L`.
//
// The branch becomes an unconditional jump to the surviving target (the
// backend's jump removal drops it when that block is next in layout).  Phi
// incoming lists are pruned to match the new CFG.
func FoldConstantBranches(m *Module) {
	for _, f := range m.Funcs {
		foldConstBranchesFunc(f)
	}
}

func foldConstBranchesFunc(f *Func) bool {
	changedAny := false
	for pass := 0; pass < 32; pass++ {
		changed := false
		for _, b := range f.Blocks {
			if len(b.Insts) == 0 {
				continue
			}
			br := b.Insts[len(b.Insts)-1]
			if br.Op != "br" || len(br.Ops) != 1 || len(br.Labels) != 2 {
				continue
			}
			u, ok := irConstU32(br.Ops[0])
			if !ok {
				continue
			}
			taken, other := br.Labels[1], br.Labels[0]
			if u != 0 {
				taken, other = br.Labels[0], br.Labels[1]
			}
			if taken != other {
				// The edge to the untaken label disappears.
				prunePhiIncoming(f.Blocks, other, b.Label)
			}
			br.Ops = nil
			br.Labels = []string{taken}
			changed = true
		}
		if !changed {
			break
		}
		changedAny = true
		pruneInvalidPhiEdges(f)
		removeUnreachableBlocks(f)
		pruneInvalidPhiEdges(f)
	}
	return changedAny
}

func prunePhiIncoming(blocks []*Block, label, pred string) {
	for _, b := range blocks {
		if b.Label != label {
			continue
		}
		for _, in := range b.Insts {
			if in.Op != "phi" {
				continue
			}
			keptOps := in.Ops[:0]
			keptLabs := in.Labels[:0]
			for i, l := range in.Labels {
				if l == pred {
					continue
				}
				keptOps = append(keptOps, in.Ops[i])
				keptLabs = append(keptLabs, l)
			}
			in.Ops, in.Labels = keptOps, keptLabs
		}
	}
}

func pruneInvalidPhiEdges(f *Func) bool {
	idx := map[string]bool{}
	for _, b := range f.Blocks {
		idx[b.Label] = true
	}
	preds := map[string]map[string]bool{}
	for _, b := range f.Blocks {
		for _, s := range blockSuccessors(b) {
			if !idx[s] {
				continue
			}
			if preds[s] == nil {
				preds[s] = map[string]bool{}
			}
			preds[s][b.Label] = true
		}
	}
	changed := false
	for _, b := range f.Blocks {
		for _, in := range b.Insts {
			if in.Op != "phi" {
				continue
			}
			var keptOps []Value
			var keptLabs []string
			for i, l := range in.Labels {
				if !preds[b.Label][l] {
					changed = true
					continue
				}
				keptOps = append(keptOps, in.Ops[i])
				keptLabs = append(keptLabs, l)
			}
			in.Ops, in.Labels = keptOps, keptLabs
		}
	}
	return changed
}
