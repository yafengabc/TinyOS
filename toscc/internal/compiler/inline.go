package compiler

// Function inlining on typed SSA IR. A small non-recursive callee is cloned
// into a caller at a call site:
//
//   B: ...; r = call f(args...)      B: ...; jmp f.entry'
//      ...; terminator        =>    f.entry': cloned f blocks, each ret -> jmp B.post
//                                   B.post: r = phi(ret0, ret1, ...); ...; terminator
//
// Caller phis in successor blocks have their B predecessor renamed to B.post.
// After each inline the caller is re-optimized, which folds constants,
// removes now-unreachable branches and simplifies the cloned CFG.

func computeRecursiveFuncs(m *Module) map[string]bool {
	callees := map[string][]string{}
	for _, fn := range m.Funcs {
		seen := map[string]bool{}
		for _, blk := range fn.Blocks {
			for i := range blk.Instrs {
				in := &blk.Instrs[i]
				if in.Op == OpCall && !seen[in.FuncName] {
					seen[in.FuncName] = true
					callees[fn.Name] = append(callees[fn.Name], in.FuncName)
				}
			}
		}
	}
	rec := map[string]bool{}
	for _, fn := range m.Funcs {
		// DFS from each direct callee; reaching fn.Name means a cycle.
		var visit func(string, map[string]bool) bool
		visit = func(cur string, onPath map[string]bool) bool {
			if cur == fn.Name {
				return true
			}
			if onPath[cur] {
				return false
			}
			onPath[cur] = true
			for _, nxt := range callees[cur] {
				if visit(nxt, onPath) {
					return true
				}
			}
			delete(onPath, cur)
			return false
		}
		for _, c := range callees[fn.Name] {
			if visit(c, map[string]bool{}) {
				rec[fn.Name] = true
				break
			}
		}
	}
	return rec
}

func inlineInstrCount(fn *Func) int {
	n := 0
	for _, b := range fn.Blocks {
		n += len(b.Instrs)
	}
	return n
}

const (
	inlineMaxCalleeInstr  = 24
	inlineMaxCalleeBlocks = 12
	inlineMaxCallerInstr  = 600
)

func callSiteIsTail(blk *Block, ii int) bool {
	in := &blk.Instrs[ii]
	if in.Op == OpTailCall {
		return true
	}
	if in.Op != OpCall || ii+2 != len(blk.Instrs) {
		return false
	}
	ret := &blk.Instrs[ii+1]
	if ret.Op != OpRet {
		return false
	}
	if !ret.HasVal {
		return true
	}
	return ret.X.Kind == OpndReg && ret.X.Reg == in.Dst
}

func callsDirectly(fn *Func, name string) bool {
	for _, blk := range fn.Blocks {
		for i := range blk.Instrs {
			in := &blk.Instrs[i]
			if (in.Op == OpCall || in.Op == OpTailCall) && in.FuncName == name {
				return true
			}
		}
	}
	return false
}

func findInlineTarget(m *Module, caller *Func, rec map[string]bool, sites map[string]int) (bidx, iidx int, callee *Func, ok bool) {
	callerLimit := inlineMaxCallerInstr
	calleeLimit := inlineMaxCalleeInstr
	blockLimit := inlineMaxCalleeBlocks
	if m.FullC {
		// Full-C: only inline functions with a single call site in the whole
		// translation unit (no code duplication; the callee can then be
		// pruned, leaving the call-sequence/prologue savings as pure profit).
		callerLimit = 4000
		calleeLimit = 500
		blockLimit = 2000
	}
	if m.ARMCodeSize {
		callerLimit = 8000
		calleeLimit = 500
		blockLimit = 200
	}
	if inlineInstrCount(caller) > callerLimit {
		return
	}
	for bi, blk := range caller.Blocks {
		for ii := range blk.Instrs {
			in := &blk.Instrs[ii]
			if in.Op != OpCall && !(m.ARMCodeSize && in.Op == OpTailCall) {
				continue
			}
			ci, exists := m.FuncIndex[in.FuncName]
			if !exists {
				continue
			}
			cf := m.Funcs[ci]
			tailSite := callSiteIsTail(blk, ii)
			if cf == caller || cf.Variadic || cf.VaSaveVar >= 0 {
				continue
			}
			if rec[cf.Name] {
				if !m.ARMCodeSize || sites[cf.Name] > 1 || !tailSite || callsDirectly(cf, cf.Name) {
					continue
				}
			}
			multiSite := false
			if m.FullC && sites[cf.Name] > 1 {
				// Multi-site inlining is worth it for tiny straight-line helpers
				// and for small branchy helpers called with several constant
				// arguments (constant folding collapses their control flow).
				straightTiny := false
				straightLimit := 10
				if m.SpeedMode {
					straightLimit = 14
				}
				if len(cf.Blocks) == 1 && inlineInstrCount(cf) <= straightLimit {
					hasCtrl := false
					for j := range cf.Blocks[0].Instrs {
						switch cf.Blocks[0].Instrs[j].Op {
						case OpTailCall, OpJmp, OpBrCond, OpSwitch:
							hasCtrl = true
						case OpCall:
							// -O2 removes the call/return overhead of tiny
							// single-call helpers such as rcc's ir_a/ir_op
							// accessors; the default size mode keeps them out
							// of line.
							if !m.SpeedMode {
								hasCtrl = true
							}
						}
					}
					straightTiny = !hasCtrl
				}
				constArgs := 0
				for _, a := range in.Args {
					if a.Kind == OpndImm {
						constArgs++
					}
				}
				singleConstBranch := false
				if constArgs == 1 && len(cf.Params) > 0 {
					carg := -1
					for ai, a := range in.Args {
						if a.Kind == OpndImm {
							carg = ai
							break
						}
					}
					if carg >= 0 && carg < len(cf.Params) {
						pv := cf.Params[carg]
						for _, cb := range cf.Blocks {
							for j := range cb.Instrs {
								cmp := &cb.Instrs[j]
								if cmp.Op != OpCmp {
									continue
								}
								if (cmp.X.Kind == OpndReg && cmp.X.Reg == pv && cmp.Y.Kind == OpndImm) ||
									(cmp.Y.Kind == OpndReg && cmp.Y.Reg == pv && cmp.X.Kind == OpndImm) {
									singleConstBranch = true
								}
							}
						}
					}
				}
				constSpecial := len(cf.Blocks) > 0 && len(cf.Blocks) <= 10 &&
					inlineInstrCount(cf) <= 48 && constArgs >= 1 && funcIsPureForInline(m, cf) &&
					(constArgs >= 2 || (singleConstBranch && len(cf.Blocks) <= 7 && inlineInstrCount(cf) <= 16))
				if !straightTiny && !constSpecial {
					continue
				}
				multiSite = true
			}
			if len(cf.Blocks) == 0 || len(cf.Blocks) > blockLimit {
				continue
			}
			if inlineInstrCount(cf) > calleeLimit {
				continue
			}
			if m.FullC && !m.ARMCodeSize && len(cf.Blocks) > 68 && inlineInstrCount(cf) < 260 {
				continue
			}
			// A large single-site callee is only a win when the caller is a
			// thin wrapper: inlining replaces the wrapper body and lets the
			// linker drop the callee (e.g. printfloat -> printfloat_n).  Into
			// an already large function it raises register pressure and grows
			// total code size.
			if m.FullC && !multiSite && len(cf.Blocks) > 120 && inlineInstrCount(caller) > 64 {
				continue
			}
			if m.FullC && !multiSite && !m.ARMCodeSize {
				hasTail := false
				for _, cb := range cf.Blocks {
					for j := range cb.Instrs {
						if cb.Instrs[j].Op == OpTailCall {
							hasTail = true
						}
					}
				}
				if hasTail {
					continue
				}
			}
			// Do not inline a callee whose entry block has phis (not expected
			// in our construction, but would need an extra edge argument).
			if len(cf.Blocks[0].Instrs) > 0 && cf.Blocks[0].Instrs[0].Op == OpPhi {
				continue
			}
			return bi, ii, cf, true
		}
	}
	return 0, 0, nil, false
}

func funcIsPureForInline(m *Module, start *Func) bool {
	state := map[string]int{} // 1 = visiting, 2 = pure, 3 = impure
	var pure func(fn *Func) bool
	pure = func(fn *Func) bool {
		switch state[fn.Name] {
		case 2:
			return true
		case 1, 3:
			return false
		}
		state[fn.Name] = 1
		ok := true
		for _, blk := range fn.Blocks {
			for i := range blk.Instrs {
				in := &blk.Instrs[i]
				switch in.Op {
				case OpStore, OpStoreGlobal, OpArrayStore, OpMemcpy, OpMemset, OpVarSet,
					OpPrintInt, OpPrintFix, OpPrintStr, OpStrCpy, OpStrCat, OpNative, OpInlineAsm:
					ok = false
				case OpCallIndirect:
					ok = false
				case OpCall, OpTailCall:
					ci, exists := m.FuncIndex[in.FuncName]
					if !exists || !pure(m.Funcs[ci]) {
						ok = false
					}
				}
				if !ok {
					break
				}
			}
			if !ok {
				break
			}
		}
		if ok {
			state[fn.Name] = 2
		} else {
			state[fn.Name] = 3
		}
		return ok
	}
	return pure(start)
}

func mapOpndV(op Operand, vmap []Operand) Operand {
	if op.Kind == OpndReg && op.Reg >= 0 && op.Reg < len(vmap) {
		return vmap[op.Reg]
	}
	return op
}

func inlineCallAt(m *Module, caller *Func, bidx, iidx int, callee *Func) {
	// Block IDs are block-slice indices after optimization/CFG cleanup.
	nOrig := len(caller.Blocks)
	origB := caller.Blocks[bidx]
	bID := origB.ID
	oldInstrs := append([]Instr(nil), origB.Instrs...)
	callIn := oldInstrs[iidx]
	tailCall := callIn.Op == OpTailCall

	// 1. Map callee parameters to call arguments and allocate fresh caller
	//    vregs for all other callee vregs.
	vmap := make([]Operand, len(callee.VTypes))
	paramPos := map[int]int{}
	for i, p := range callee.Params {
		paramPos[p] = i
	}
	for old := 0; old < len(callee.VTypes); old++ {
		if pi, isParam := paramPos[old]; isParam {
			if pi < len(callIn.Args) {
				vmap[old] = callIn.Args[pi]
			} else {
				vmap[old] = immOp(0)
			}
		} else {
			nv := caller.newVReg(callee.VTypes[old])
			vmap[old] = regOp(nv)
		}
	}

	// Full-C callees may own stack objects (locals whose address is taken,
	// aggregates, loop-local scalars). Move them into the caller's object
	// table and rebase OpAddrLocal indices while cloning.
	objBase := len(caller.Objects)
	hasLocalObjs := len(callee.Objects) > 0
	if hasLocalObjs {
		caller.Objects = append(caller.Objects, callee.Objects...)
	}

	// 2. Append the continuation block and placeholder clones of callee blocks.
	var bpost *Block
	if !tailCall {
		bpost = &Block{ID: nOrig}
		caller.Blocks = append(caller.Blocks, bpost)
	}
	blockMap := map[int]int{}
	for _, cb := range callee.Blocks {
		nb := &Block{ID: len(caller.Blocks)}
		caller.Blocks = append(caller.Blocks, nb)
		blockMap[cb.ID] = nb.ID
	}

	// 3. Clone callee instructions with mapped operands/blocks; returns become
	//    jumps to the continuation block and contribute phi operands.
	var retBlocks []int
	var retVals []Operand
	for _, cb := range callee.Blocks {
		nb := caller.Blocks[blockMap[cb.ID]]
		for _, in := range cb.Instrs {
			ni := in
			// Deep-copy slice payloads before mapping: the callee's own
			// Args/PhiArgs must not be mutated while cloning into a caller.
			if in.Args != nil {
				ni.Args = append([]Operand(nil), in.Args...)
			}
			if in.PhiArgs != nil {
				ni.PhiArgs = append([]PhiArg(nil), in.PhiArgs...)
			}
			ni.eachUse(func(op *Operand) {
				*op = mapOpndV(*op, vmap)
			})
			if d, hasDst := in.writesVReg(); hasDst && d >= 0 {
				mapped := mapOpndV(regOp(d), vmap)
				if mapped.Kind == OpndReg {
					ni.Dst = mapped.Reg
				}
			}
			if ni.Op == OpPhi {
				// eachUse already mapped phi values; map predecessor block ids.
				for j := range ni.PhiArgs {
					ni.PhiArgs[j].Block = blockMap[ni.PhiArgs[j].Block]
				}
				ni.Var = 0
			}
			if ni.Op == OpAddrLocal && hasLocalObjs {
				ni.Var += objBase
			}
			if ni.Op == OpTailCall {
				if tailCall {
					nb.Instrs = append(nb.Instrs, ni)
					continue
				}
				call := Instr{Op: OpCall, Dst: -1, FuncName: ni.FuncName, Args: ni.Args, Line: ni.Line}
				ret := Instr{Op: OpRet, Line: ni.Line}
				if callee.RetType.Kind != TypeVoid {
					nv := caller.newVReg(callee.RetType)
					call.Dst = nv
					ret.HasVal = true
					ret.X = regOp(nv)
				}
				nb.Instrs = append(nb.Instrs, call, ret)
				continue
			}
			switch ni.Op {
			case OpJmp:
				ni.Then = blockMap[in.Then]
			case OpBrCond:
				ni.Then = blockMap[in.Then]
				ni.Else = blockMap[in.Else]
			case OpRet:
				if tailCall {
					break
				}
				val := immOp(0)
				if in.HasVal {
					val = ni.X // already mapped by eachUse
				}
				retBlocks = append(retBlocks, nb.ID)
				retVals = append(retVals, val)
				ni = Instr{Op: OpJmp, Then: bpost.ID, Line: in.Line}
			}
			nb.Instrs = append(nb.Instrs, ni)
		}
	}

	// 4. The original terminator (and any suffix) moves to bpost, so phis in
	//    original caller blocks that named bID as predecessor now name bpost.
	for bi := 0; bi < nOrig && !tailCall; bi++ {
		blk := caller.Blocks[bi]
		for ii := range blk.Instrs {
			if blk.Instrs[ii].Op != OpPhi {
				break
			}
			for j := range blk.Instrs[ii].PhiArgs {
				if blk.Instrs[ii].PhiArgs[j].Block == bID {
					blk.Instrs[ii].PhiArgs[j].Block = bpost.ID
				}
			}
		}
	}

	// 5. Split the caller block around the call.
	prefix := append([]Instr(nil), oldInstrs[:iidx]...)
	prefix = append(prefix, Instr{Op: OpJmp, Then: blockMap[callee.Entry], Line: callIn.Line})
	caller.Blocks[bidx].Instrs = prefix
	if !tailCall {
		suffix := append([]Instr(nil), oldInstrs[iidx+1:]...)
		bpost.Instrs = suffix
	}

	// 6. Define the call result at bpost with a phi over all return blocks.
	if !tailCall && callIn.Dst >= 0 {
		phi := Instr{Op: OpPhi, Dst: callIn.Dst, Line: callIn.Line}
		for i, rb := range retBlocks {
			phi.PhiArgs = append(phi.PhiArgs, PhiArg{Block: rb, Value: retVals[i]})
		}
		bpost.Instrs = append([]Instr{phi}, bpost.Instrs...)
	}
}

// inlinePass inlines small non-recursive calls throughout the module. Each
// caller is re-optimized immediately after each inline so downstream decisions
// see simplified code (and calls in now-dead branches disappear).
func inlinePass(m *Module) bool {
	rec := computeRecursiveFuncs(m)
	sites := map[string]int{}
	for _, fn := range m.Funcs {
		for _, blk := range fn.Blocks {
			for i := range blk.Instrs {
				if blk.Instrs[i].Op == OpCall || (m.ARMCodeSize && blk.Instrs[i].Op == OpTailCall) {
					sites[blk.Instrs[i].FuncName]++
				}
			}
		}
	}
	changed := false
	for _, fn := range m.Funcs {
		for step := 0; step < 64; step++ {
			bi, ii, callee, ok := findInlineTarget(m, fn, rec, sites)
			if !ok {
				break
			}
			inlineCallAt(m, fn, bi, ii, callee)
			optimize(fn)
			changed = true
		}
	}
	return changed
}
