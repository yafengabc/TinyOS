package native32

// A getelementptr whose every index is constant zero produces the base
// pointer itself.  The front end emits one for every string literal and many
// global/array accesses, and the emitter would otherwise materialise a fresh
// SSA value (plus a register or slot move) for an address it already has.
// Run this after inlining so it cannot perturb the inliner's size budget.

func foldNoopGEPs(m *Module, crossBlock bool) {
	for _, f := range m.Funcs {
		foldNoopGEPsFunc(f, crossBlock)
	}
}

func gepIndicesZero(indices []Value) bool {
	for _, idx := range indices {
		switch idx.Kind {
		case VInt:
			if idx.I != 0 {
				return false
			}
		case VBool:
			if idx.U&1 != 0 {
				return false
			}
		default:
			return false
		}
	}
	return true
}

func foldNoopGEPsFunc(f *Func, crossBlock bool) {
	useCount := map[string]int{}
	useBlock := map[string]int{}
	for bi, blk := range f.Blocks {
		for _, in := range blk.Insts {
			for _, op := range in.Ops {
				if op.Kind == VLocal {
					useCount[op.Name]++
					if _, ok := useBlock[op.Name]; !ok {
						useBlock[op.Name] = bi
					}
				}
			}
			for _, c := range in.Cases {
				if c.Val.Kind == VLocal {
					useCount[c.Val.Name]++
					if _, ok := useBlock[c.Val.Name]; !ok {
						useBlock[c.Val.Name] = bi
					}
				}
			}
			if in.Indirect && in.Callee != "" {
				useCount[in.Callee]++
				if _, ok := useBlock[in.Callee]; !ok {
					useBlock[in.Callee] = bi
				}
			}
		}
	}
	subst := map[string]Value{}
	drop := map[*Inst]bool{}
	def := map[string]*Inst{}
	for bi, blk := range f.Blocks {
		for _, in := range blk.Insts {
			if in.Dst == "" || in.Op != "getelementptr" || len(in.Ops) == 0 {
				continue
			}
			// Keep a GEP that LICM hoisted out of a loop: folding it to a
			// global would rematerialise the symbol address inside the loop.
			if useCount[in.Dst] != 1 || (!crossBlock && useBlock[in.Dst] != bi) || !gepIndicesZero(in.Ops[1:]) {
				continue
			}
			subst[in.Dst] = in.Ops[0]
			drop[in] = true
			def[in.Dst] = in
		}
	}
	protectIndirectCallees(f, subst, drop, def)
	if len(subst) == 0 {
		return
	}
	resolve := func(v Value) Value {
		for i := 0; i < 64 && v.Kind == VLocal; i++ {
			n, ok := subst[v.Name]
			if !ok {
				break
			}
			v = n
		}
		return v
	}
	for _, blk := range f.Blocks {
		kept := blk.Insts[:0]
		for _, in := range blk.Insts {
			if drop[in] {
				continue
			}
			for i := range in.Ops {
				in.Ops[i] = resolve(in.Ops[i])
			}
			for i := range in.Cases {
				in.Cases[i].Val = resolve(in.Cases[i].Val)
			}
			if in.Indirect && in.Callee != "" {
				if v := resolve(Value{Kind: VLocal, Name: in.Callee}); v.Kind == VLocal {
					in.Callee = v.Name
				}
			}
			kept = append(kept, in)
		}
		blk.Insts = kept
	}
}
