package native32

// Dead store elimination for non-escaping scalar allocas (P1-3).
//
// When two stores to the same direct alloca occur in one basic block with no
// intervening load of that cell, the earlier store's value is never observed.
// Calls and stores through other pointers cannot touch a direct alloca (its
// address is only used as a load/store pointer), so they do not break the
// chain.  DCE then removes the computation feeding the dropped store.

func dseModule(m *Module) {
	for _, f := range m.Funcs {
		dseFunc(f)
	}
}

func dseFunc(f *Func) {
	direct := findDirectAllocas(f)
	if len(direct) == 0 {
		return
	}
	for _, blk := range f.Blocks {
		seen := map[string]bool{} // a later store to this alloca survives
		drop := map[*Inst]bool{}
		for i := len(blk.Insts) - 1; i >= 0; i-- {
			in := blk.Insts[i]
			switch in.Op {
			case "store":
				if len(in.Ops) >= 2 && in.Ops[1].Kind == VLocal && direct[in.Ops[1].Name] {
					name := in.Ops[1].Name
					if seen[name] {
						drop[in] = true
						continue
					}
					seen[name] = true
				}
			case "load":
				if len(in.Ops) >= 1 && in.Ops[0].Kind == VLocal && direct[in.Ops[0].Name] {
					delete(seen, in.Ops[0].Name)
				}
			}
		}
		if len(drop) == 0 {
			continue
		}
		kept := blk.Insts[:0]
		for _, in := range blk.Insts {
			if !drop[in] {
				kept = append(kept, in)
			}
		}
		blk.Insts = kept
	}
}
