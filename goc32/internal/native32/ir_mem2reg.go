package native32

// Block-local mem2reg for non-escaping scalar allocas (P1-2 first stage).
//
// A 4-byte direct alloca whose loads and stores all live in one acyclic basic
// block can be promoted to SSA values in that block: stores update the current
// SSA value, loads are replaced by it, and the alloca/load/store instructions
// disappear.  Loops are excluded conservatively (a block that can reach itself
// may carry the cell across iterations and needs a phi), as are cells whose
// first access in the block is a load (an uninitialised read).

func mem2regModule(m *Module) {
	for _, f := range m.Funcs {
		mem2regFunc(f)
	}
}

func blockCanReach(start int, succ [][]int) bool {
	seen := make([]bool, len(succ))
	stack := append([]int{}, succ[start]...)
	for len(stack) > 0 {
		n := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if n == start {
			return true
		}
		if seen[n] {
			continue
		}
		seen[n] = true
		stack = append(stack, succ[n]...)
	}
	return false
}

func mem2regFunc(f *Func) {
	if len(f.Blocks) == 0 {
		return
	}
	direct := findDirectAllocas(f)
	if len(direct) == 0 {
		return
	}
	calleeUse := indirectCalleeNames(f)
	// CFG successor indices and acyclicity of each block.
	blockIdx := map[string]int{}
	for i, b := range f.Blocks {
		blockIdx[b.Label] = i
	}
	succ := make([][]int, len(f.Blocks))
	for i, b := range f.Blocks {
		for _, s := range blockSuccessors(b) {
			if j, ok := blockIdx[s]; ok {
				succ[i] = append(succ[i], j)
			}
		}
	}
	acyclic := make([]bool, len(f.Blocks))
	for i := range f.Blocks {
		acyclic[i] = !blockCanReach(i, succ)
	}
	type info struct {
		block    int
		first    string // first access op: "load" or "store"
		sizeGood bool
		accesses int
	}
	infos := map[string]*info{}
	bad := map[string]bool{}
	for bi, b := range f.Blocks {
		for _, in := range b.Insts {
			switch in.Op {
			case "alloca":
				if in.Dst != "" && direct[in.Dst] && in.Ty != nil && in.Ty.Size() == 4 {
					infos[in.Dst] = &info{block: bi, sizeGood: true}
				}
			case "load", "store":
				if len(in.Ops) == 0 {
					continue
				}
				var name string
				if in.Op == "load" && in.Ops[0].Kind == VLocal {
					name = in.Ops[0].Name
				} else if in.Op == "store" && len(in.Ops) >= 2 && in.Ops[1].Kind == VLocal {
					name = in.Ops[1].Name
				}
				inf := infos[name]
				if inf == nil {
					continue
				}
				// A promoted load result can be replaced by a constant or
				// global, which cannot be named as an indirect-call callee.
				// Leave the cell in memory when such a load feeds a call.
				if in.Op == "load" && calleeUse[in.Dst] {
					bad[name] = true
				}
				if in.Ty == nil || in.Ty.Size() != 4 {
					bad[name] = true
					continue
				}
				if inf.first == "" {
					inf.first = in.Op
				}
				inf.accesses++
				if bi != inf.block {
					bad[name] = true
				}
			}
		}
	}
	for name, inf := range infos {
		if bad[name] || inf.accesses == 0 || inf.first != "store" || !acyclic[inf.block] {
			delete(infos, name)
		}
	}
	if len(infos) == 0 {
		return
	}
	subst := map[string]Value{}
	drop := map[*Inst]bool{}
	for bi, b := range f.Blocks {
		cur := map[string]Value{}
		for _, in := range b.Insts {
			for i := range in.Ops {
				in.Ops[i] = foldResolve(in.Ops[i], subst)
			}
			switch in.Op {
			case "alloca":
				if _, ok := infos[in.Dst]; ok && bi == infos[in.Dst].block {
					drop[in] = true
				}
			case "load":
				if len(in.Ops) >= 1 && in.Ops[0].Kind == VLocal {
					if _, ok := infos[in.Ops[0].Name]; ok {
						if v, exists := cur[in.Ops[0].Name]; exists {
							subst[in.Dst] = v
							drop[in] = true
						}
					}
				}
			case "store":
				if len(in.Ops) >= 2 && in.Ops[1].Kind == VLocal {
					if _, ok := infos[in.Ops[1].Name]; ok {
						cur[in.Ops[1].Name] = in.Ops[0]
						drop[in] = true
					}
				}
			}
		}
	}
	if len(drop) == 0 {
		return
	}
	for _, b := range f.Blocks {
		kept := b.Insts[:0]
		for _, in := range b.Insts {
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
		b.Insts = kept
	}
}
