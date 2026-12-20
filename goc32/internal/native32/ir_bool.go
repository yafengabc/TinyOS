package native32

// threadBoolLoads eliminates the boolean temporary the C front end uses for
// short-circuit conditions.  A `while (a && b)` comes out of the front end as
//
//	br cond, Ltrue, Lfalse
//	Lfalse: store false, ptr cell; br join
//	Ltrue:  ... compute b ...
//	        store b, ptr cell; br join
//	join:   x = load cell; br x, body, exit
//
// The pass duplicates the join branch into each predecessor (using the stored
// condition or constant) and drops the join block.  This is a CFG rewrite only:
// the cell is a direct alloca whose only uses are these stores and the one
// load, so removing it cannot affect anything else.

func threadBoolLoads(m *Module) {
	for _, f := range m.Funcs {
		threadBoolFunc(f)
	}
}

func threadBoolFunc(f *Func) {
	for pass := 0; pass < 64; pass++ {
		if !threadBoolOnce(f) {
			return
		}
	}
}

func threadBoolOnce(f *Func) bool {
	// Index blockers and predecessors.
	idx := map[string]int{}
	for i, b := range f.Blocks {
		idx[b.Label] = i
	}
	preds := map[string][]int{}
	for i, b := range f.Blocks {
		for _, s := range blockSuccessors(b) {
			if _, ok := idx[s]; ok {
				preds[s] = append(preds[s], i)
			}
		}
	}
	for bi := 1; bi < len(f.Blocks); bi++ {
		blk := f.Blocks[bi]
		if len(blk.Insts) != 2 {
			continue
		}
		ld, br := blk.Insts[0], blk.Insts[1]
		if ld.Op != "load" || ld.Dst == "" || len(ld.Ops) != 1 || ld.Ops[0].Kind != VLocal ||
			ld.Ty == nil || ld.Ty.Size() != 1 || br.Op != "br" ||
			len(br.Ops) != 1 || br.Ops[0].Kind != VLocal || br.Ops[0].Name != ld.Dst ||
			len(br.Labels) != 2 {
			continue
		}
		cell := ld.Ops[0].Name
		ps := preds[blk.Label]
		if len(ps) == 0 {
			continue
		}
		// The loaded boolean may feed other expressions too (e.g. another
		// short-circuit temp); only a load whose single use is this branch can
		// be dropped with the join block.
		loadUses := 0
		for _, b := range f.Blocks {
			for _, in := range b.Insts {
				for _, op := range in.Ops {
					if op.Kind == VLocal && op.Name == ld.Dst {
						loadUses++
					}
				}
				for _, c := range in.Cases {
					if c.Val.Kind == VLocal && c.Val.Name == ld.Dst {
						loadUses++
					}
				}
			}
		}
		if loadUses != 1 {
			continue
		}
		// Every use of the cell must be the alloca, this load, or one store in
		// each predecessor.  No other block may read or write it.
		storeIn := map[int]*Inst{}
		bad := false
		for i, b := range f.Blocks {
			for _, in := range b.Insts {
				for oi, op := range in.Ops {
					if op.Kind != VLocal || op.Name != cell {
						continue
					}
					if in.Op == "alloca" && oi == 0 {
						continue
					}
					if i == bi && in == ld {
						continue
					}
					if in.Op == "store" && oi == 1 && len(in.Ops) >= 2 &&
						in.Ty != nil && in.Ty.Size() == 1 {
						if _, already := storeIn[i]; already {
							bad = true
						}
						storeIn[i] = in
						continue
					}
					bad = true
				}
				for _, c := range in.Cases {
					if c.Val.Kind == VLocal && c.Val.Name == cell {
						bad = true
					}
				}
				if in.Indirect && in.Callee == cell {
					bad = true
				}
			}
		}
		if bad || len(storeIn) != len(ps) {
			continue
		}
		// Each predecessor must be an unconditional jump to the join block,
		// so the store is the last effect before the branch.
		predOK := true
		for _, pi := range ps {
			p := f.Blocks[pi]
			if _, ok := storeIn[pi]; !ok {
				predOK = false
				break
			}
			last := p.Insts[len(p.Insts)-1]
			if last.Op != "br" || len(last.Labels) != 1 || last.Labels[0] != blk.Label {
				predOK = false
				break
			}
		}
		if !predOK {
			continue
		}
		// Keep clear of existing phis in the join's successors: threading
		// would add new predecessor edges that their incoming lists must name.
		tgtPhis := false
		for _, l := range br.Labels {
			for _, in := range f.Blocks[idx[l]].Insts {
				if in.Op == "phi" {
					tgtPhis = true
					break
				}
			}
		}
		if tgtPhis {
			continue
		}
		// Rewrite each predecessor's terminator before touching block order.
		valueOK := true
		for _, pi := range ps {
			switch storeIn[pi].Ops[0].Kind {
			case VInt, VBool, VLocal, VNull, VUndef:
			default:
				valueOK = false
			}
		}
		if !valueOK {
			continue
		}
		for _, pi := range ps {
			p := f.Blocks[pi]
			st := storeIn[pi]
			val := st.Ops[0]
			last := p.Insts[len(p.Insts)-1]
			var nb Inst
			switch val.Kind {
			case VInt, VBool:
				if val.U != 0 {
					nb = Inst{Op: "br", Labels: []string{br.Labels[0]}}
				} else {
					nb = Inst{Op: "br", Labels: []string{br.Labels[1]}}
				}
			case VLocal:
				// If this predecessor is reached through a unique edge from a
				// conditional branch on the very same value, the stored flag
				// is known on that edge.  Turning the join branch back into an
				// unconditional branch removes the shared boolean SSA value
				// and lets each branch fold its comparison locally.
				known, truth := false, false
				if len(preds[p.Label]) == 1 {
					cb := f.Blocks[preds[p.Label][0]]
					if len(cb.Insts) > 0 {
						cbr := cb.Insts[len(cb.Insts)-1]
						if cbr.Op == "br" && len(cbr.Ops) == 1 && len(cbr.Labels) == 2 &&
							cbr.Ops[0].Kind == VLocal && cbr.Ops[0].Name == val.Name {
							if cbr.Labels[0] == p.Label {
								known, truth = true, true
							} else if cbr.Labels[1] == p.Label {
								known, truth = true, false
							}
						}
					}
				}
				if known {
					if truth {
						nb = Inst{Op: "br", Labels: []string{br.Labels[0]}}
					} else {
						nb = Inst{Op: "br", Labels: []string{br.Labels[1]}}
					}
				} else {
					nb = Inst{Op: "br", Ops: []Value{val}, Labels: []string{br.Labels[0], br.Labels[1]}}
				}
			case VNull, VUndef:
				nb = Inst{Op: "br", Labels: []string{br.Labels[1]}}
			}
			kept := p.Insts[:0]
			for _, in := range p.Insts {
				if in == st || in == last {
					continue
				}
				kept = append(kept, in)
			}
			kept = append(kept, &nb)
			p.Insts = kept
		}
		// Drop the join block.  Its alloca/store debris is cleaned by DCE.
		out := f.Blocks[:bi]
		out = append(out, f.Blocks[bi+1:]...)
		f.Blocks = out
		direct := findDirectAllocas(f)
		if direct != nil {
			dropDeadAllocas(f)
		}
		return true
	}
	return false
}
