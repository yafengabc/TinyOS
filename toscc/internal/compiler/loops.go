package compiler

// Compile-time evaluation of pure counted loops at the SSA level.
//
// A loop whose natural-loop region contains only phis, integer arithmetic,
// comparisons and branches, with constant initial phi values from a single
// preheader, is deterministic. We execute it concretely with 32-bit wrap
// semantics. If it terminates within a generous step budget, the loop is
// replaced by a direct edge from the preheader to the observed exit block and
// all externally-used loop values are substituted with their final constants.
// The normal optimizer then deletes the now-unreachable loop blocks and folds
// everything that depended on the loop result.
//
// This is how short fixed-trip pure loops (and helper-free accumulations) are
// reduced to constants, matching the closed-form loop simplification that
// optimizing compilers perform at -Oz.

func dominates(idom []int, entry, a, b int) bool {
	if a == b {
		return true
	}
	x := b
	for steps := 0; x >= 0 && steps <= len(idom); steps++ {
		if x == a {
			return true
		}
		if x == entry {
			return false
		}
		x = idom[x]
	}
	return false
}

func isPureEvalOp(op OpKind) bool {
	switch op {
	case OpMov, OpAdd, OpSub, OpMul, OpDiv, OpMod, OpAnd, OpOr, OpXor, OpShl, OpShr, OpAshr, OpCmp:
		return true
	}
	return false
}

func evalOperandConst(op Operand, vals map[int]int32) (int32, bool) {
	if op.Kind == OpndImm {
		return op.Imm, true
	}
	v, ok := vals[op.Reg]
	return v, ok
}

// evalOnePureLoop attempts to fold one pure constant-initialized natural loop
// in fn. On success it mutates fn and returns true.
func evalOnePureLoop(fn *Func) bool {
	n := len(fn.Blocks)
	if n < 2 {
		return false
	}
	preds, _ := buildCFG(fn)
	idom, _, _ := computeDominators(fn, preds)
	entry := fn.Entry

	for header := 0; header < n; header++ {
		var backedges, outside []int
		for _, p := range preds[header] {
			if p == header || dominates(idom, entry, header, p) {
				backedges = append(backedges, p)
			} else {
				outside = append(outside, p)
			}
		}
		if len(backedges) == 0 || len(outside) != 1 {
			continue
		}
		pre := outside[0]
		if pre == header || pre < 0 || pre >= n {
			continue
		}
		pt := blockTerm(fn, pre)
		if pt == nil || pt.Op != OpJmp || pt.Then != header {
			continue
		}

		// Natural loop body: header plus all predecessors of every latch,
		// walking backwards until the header.
		body := map[int]bool{header: true}
		stack := []int{}
		for _, latch := range backedges {
			if latch != header && !body[latch] {
				body[latch] = true
				stack = append(stack, latch)
			}
		}
		for len(stack) > 0 {
			x := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			for _, q := range preds[x] {
				if !body[q] {
					body[q] = true
					stack = append(stack, q)
				}
			}
		}
		if body[pre] {
			continue
		}
		allDominated := true
		for b := range body {
			if b < 0 || b >= n || !dominates(idom, entry, header, b) {
				allDominated = false
				break
			}
		}
		if !allDominated {
			continue
		}

		// Purity and terminator shape checks for every block in the region.
		ok := true
		bodyDefBlock := map[int]int{}
		var headerPhis []int
		hasPhi := false
		for b := range body {
			blk := fn.Blocks[b]
			if len(blk.Instrs) == 0 {
				ok = false
				break
			}
			term := blk.Instrs[len(blk.Instrs)-1]
			if term.Op != OpJmp && term.Op != OpBrCond {
				ok = false
				break
			}
			seenNonPhi := false
			for i := range blk.Instrs {
				in := &blk.Instrs[i]
				isTerm := i == len(blk.Instrs)-1
				if isTerm {
					continue
				}
				if in.Op == OpPhi {
					if seenNonPhi {
						ok = false
						break
					}
				} else {
					seenNonPhi = true
					if !isPureEvalOp(in.Op) {
						ok = false
						break
					}
				}
				if d, has := in.writesVReg(); has {
					bodyDefBlock[d] = b
					if b == header && in.Op == OpPhi {
						headerPhis = append(headerPhis, d)
						hasPhi = true
					}
				}
			}
			if !ok {
				break
			}
		}
		if !ok || !hasPhi {
			continue
		}

		// Header phi initial values from the preheader must be constants.
		initVals := map[int]int32{}
		initOK := true
		for i := range fn.Blocks[header].Instrs {
			phi := &fn.Blocks[header].Instrs[i]
			if phi.Op != OpPhi {
				break
			}
			found := false
			for _, a := range phi.PhiArgs {
				if a.Block == pre {
					if a.Value.Kind != OpndImm {
						initOK = false
					} else {
						initVals[phi.Dst] = a.Value.Imm
					}
					found = true
					break
				}
			}
			if !found {
				initOK = false
			}
		}
		if !initOK {
			continue
		}

		// Collect external uses of values defined inside the loop. They will
		// be replaced by concrete final values after successful simulation.
		extUsed := map[int]bool{}
		for b := 0; b < n; b++ {
			if body[b] {
				continue
			}
			blk := fn.Blocks[b]
			for i := range blk.Instrs {
				blk.Instrs[i].eachUseRO(func(op Operand) {
					if op.Kind == OpndReg {
						if _, defined := bodyDefBlock[op.Reg]; defined {
							extUsed[op.Reg] = true
						}
					}
				})
			}
		}

		// Concrete simulation. The initial header phi values come from the
		// preheader edge; every other value is computed during execution.
		vals := map[int]int32{}
		prev := pre
		cur := header
		steps := 0
		exitFrom, exitTarget := -1, -1
		simOK := true
		for {
			steps++
			if steps > 100000 {
				simOK = false
				break
			}
			if cur < 0 || cur >= n || !body[cur] {
				simOK = false
				break
			}
			blk := fn.Blocks[cur]
			nphi := 0
			// All phis in a block execute simultaneously: evaluate every
			// incoming operand against the pre-block value map, then commit.
			type phiUpdate struct {
				dst int
				val int32
			}
			var updates []phiUpdate
			for nphi < len(blk.Instrs) && blk.Instrs[nphi].Op == OpPhi {
				phi := &blk.Instrs[nphi]
				var val int32
				found := false
				for _, a := range phi.PhiArgs {
					if a.Block == prev {
						v, okv := evalOperandConst(a.Value, vals)
						if !okv {
							simOK = false
							break
						}
						val = v
						found = true
						break
					}
				}
				if !found || !simOK {
					simOK = false
					break
				}
				updates = append(updates, phiUpdate{dst: phi.Dst, val: val})
				nphi++
			}
			if !simOK {
				break
			}
			for _, u := range updates {
				vals[u.dst] = u.val
			}
			next := -1
			for i := nphi; i < len(blk.Instrs); i++ {
				in := &blk.Instrs[i]
				if in.Op == OpJmp {
					next = in.Then
					break
				}
				if in.Op == OpBrCond {
					cv, okc := evalOperandConst(in.X, vals)
					if !okc {
						simOK = false
						break
					}
					if cv != 0 {
						next = in.Then
					} else {
						next = in.Else
					}
					break
				}
				if !isPureEvalOp(in.Op) {
					simOK = false
					break
				}
				var xv, yv int32
				switch in.Op {
				case OpMov:
					v, okv := evalOperandConst(in.X, vals)
					if !okv {
						simOK = false
						break
					}
					vals[in.Dst] = v
				case OpCmp:
					xv, _ = evalOperandConst(in.X, vals)
					yv, _ = evalOperandConst(in.Y, vals)
					if _, okx := evalOperandConst(in.X, vals); !okx {
						simOK = false
						break
					}
					if _, oky := evalOperandConst(in.Y, vals); !oky {
						simOK = false
						break
					}
					r := int32(0)
					if foldCmpIR(in.Cond, xv, yv, in.Unsigned) {
						r = 1
					}
					vals[in.Dst] = r
				default:
					var okx, oky bool
					xv, okx = evalOperandConst(in.X, vals)
					yv, oky = evalOperandConst(in.Y, vals)
					if !okx || !oky {
						simOK = false
						break
					}
					r, okf := foldBinIR(in.Op, xv, yv, in.Unsigned)
					if !okf {
						simOK = false
						break
					}
					vals[in.Dst] = r
				}
				if !simOK {
					break
				}
			}
			if !simOK || next < 0 {
				simOK = false
				break
			}
			if body[next] {
				prev = cur
				cur = next
				continue
			}
			exitFrom = cur
			exitTarget = next
			break
		}
		if !simOK || exitFrom < 0 || exitTarget < 0 || exitTarget == pre || body[exitTarget] {
			continue
		}

		// Every externally used loop value must have a known final value and
		// its definition must have executed on the chosen exit path.
		validExt := true
		for r := range extUsed {
			if _, okv := vals[r]; !okv {
				validExt = false
				break
			}
			defB := bodyDefBlock[r]
			if !dominates(idom, entry, defB, exitFrom) {
				validExt = false
				break
			}
		}
		if !validExt {
			continue
		}

		// Validate phis in the exit block before committing any mutation.
		type exitPhiAdd struct {
			idx int
			val Operand
		}
		var phiAdds []exitPhiAdd
		if exitTarget >= 0 && exitTarget < n {
			eb := fn.Blocks[exitTarget]
			for i := range eb.Instrs {
				phi := &eb.Instrs[i]
				if phi.Op != OpPhi {
					break
				}
				found := false
				for _, a := range phi.PhiArgs {
					if a.Block == exitFrom {
						phiAdds = append(phiAdds, exitPhiAdd{idx: i, val: a.Value})
						found = true
						break
					}
				}
				if !found {
					validExt = false
				}
			}
		}
		if !validExt {
			continue
		}

		// Commit.
		for _, pa := range phiAdds {
			phi := &fn.Blocks[exitTarget].Instrs[pa.idx]
			phi.PhiArgs = append(phi.PhiArgs, PhiArg{Block: pre, Value: pa.val})
		}
		// The preheader unconditionally jumps into the header.
		pt = blockTerm(fn, pre)
		pt.Then = exitTarget
		// Replace all external uses of loop-defined values with constants.
		for r := range extUsed {
			replaceUses(fn, r, immOp(vals[r]))
		}
		return true
	}
	return false
}
