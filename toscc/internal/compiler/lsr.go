package compiler

import "sort"

// Loop address strength reduction at the typed SSA level.
//
// A simple counted loop with a header phi i = phi(pre: init, latch: i+step)
// typically contains address expressions base + i*stride, where base is
// loop-invariant. Replacing them with a pointer phi p initialized to
// base + init*stride and incremented by step*stride in the latch removes
// the per-iteration multiply/shift/add chain.

type lsrInduction struct {
	phi   int
	init  Operand
	step  int32
	latch int
}

func strengthReduceLoops(fn *Func) bool {
	n := len(fn.Blocks)
	if n < 3 {
		return false
	}
	preds, succs := buildCFG(fn)
	// DFS to find backedges (edges to a gray ancestor).
	color := make([]int, n) // 0 white, 1 gray, 2 black
	type backEdge struct{ from, to int }
	var backedges []backEdge
	seenEdge := map[[2]int]bool{}
	var dfs func(int)
	dfs = func(b int) {
		color[b] = 1
		for _, s := range succs[b] {
			if s < 0 || s >= n {
				continue
			}
			if color[s] == 1 {
				key := [2]int{b, s}
				if !seenEdge[key] {
					seenEdge[key] = true
					backedges = append(backedges, backEdge{b, s})
				}
			} else if color[s] == 0 {
				dfs(s)
			}
		}
		color[b] = 2
	}
	dfs(fn.Entry)
	if len(backedges) == 0 {
		return false
	}
	// Group backedges by header and build natural loop bodies.
	type loopInfo struct {
		header  int
		latches []int
		body    map[int]bool
		pre     int
	}
	loops := map[int]*loopInfo{}
	var loopOrder []int
	for _, be := range backedges {
		li := loops[be.to]
		if li == nil {
			li = &loopInfo{header: be.to, body: map[int]bool{be.to: true}}
			loops[be.to] = li
			loopOrder = append(loopOrder, be.to)
		}
		li.latches = append(li.latches, be.from)
		if be.from != be.to && !li.body[be.from] {
			li.body[be.from] = true
			stack := []int{be.from}
			for len(stack) > 0 {
				x := stack[len(stack)-1]
				stack = stack[:len(stack)-1]
				for _, p := range preds[x] {
					if !li.body[p] {
						li.body[p] = true
						stack = append(stack, p)
					}
				}
			}
		}
	}
	// Global definition blocks and use counts for candidate validity checks.
	defBlock := make([]int, len(fn.VTypes))
	for i := range defBlock {
		defBlock[i] = -1
	}
	useCount := make([]int, len(fn.VTypes))
	for bi, blk := range fn.Blocks {
		for i := range blk.Instrs {
			if d, ok := blk.Instrs[i].writesVReg(); ok && d >= 0 && d < len(defBlock) {
				defBlock[d] = bi
			}
			blk.Instrs[i].eachUseRO(func(op Operand) {
				if op.Kind == OpndReg && op.Reg >= 0 && op.Reg < len(useCount) {
					useCount[op.Reg]++
				}
			})
		}
	}
	allUsesInBody := func(reg int, body map[int]bool) bool {
		ok := true
		for bi, blk := range fn.Blocks {
			if body[bi] {
				continue
			}
			for i := range blk.Instrs {
				blk.Instrs[i].eachUseRO(func(op Operand) {
					if op.Kind == OpndReg && op.Reg == reg {
						ok = false
					}
				})
			}
		}
		return ok
	}
	ptrType := Type{Kind: TypePtr, Elem: &Type{Kind: TypeChar}}

	for _, h := range loopOrder {
		li := loops[h]
		if len(li.latches) != 1 {
			continue
		}
		bodyBlocks := make([]int, 0, len(li.body))
		for bi := range li.body {
			bodyBlocks = append(bodyBlocks, bi)
		}
		sort.Ints(bodyBlocks)
		latch := li.latches[0]
		if latch == h || latch < 0 || latch >= n {
			continue
		}
		lt := blockTerm(fn, latch)
		if lt == nil || lt.Op != OpJmp || lt.Then != h {
			continue
		}
		// Unique outside predecessor (preheader candidate).
		pre := -1
		outside := 0
		for _, p := range preds[h] {
			if !li.body[p] {
				outside++
				pre = p
			}
		}
		if outside != 1 || pre < 0 || pre >= n {
			continue
		}
		pt := blockTerm(fn, pre)
		if pt == nil {
			continue
		}
		if !((pt.Op == OpJmp && pt.Then == h) ||
			(pt.Op == OpBrCond && (pt.Then == h || pt.Else == h))) {
			continue
		}
		// Induction variables in header phis.
		var inds []lsrInduction
		preID, latchID := fn.Blocks[pre].ID, fn.Blocks[latch].ID
		for i := range fn.Blocks[h].Instrs {
			phi := &fn.Blocks[h].Instrs[i]
			if phi.Op != OpPhi {
				break
			}
			var initOp, updOp Operand
			havePre, haveLatch := false, false
			for _, a := range phi.PhiArgs {
				if a.Block == preID {
					initOp, havePre = a.Value, true
				}
				if a.Block == latchID {
					updOp, haveLatch = a.Value, true
				}
			}
			if !havePre || !haveLatch || initOp.Kind != OpndImm || updOp.Kind != OpndReg {
				continue
			}
			var step int32
			found := false
			for j := range fn.Blocks[latch].Instrs {
				in := &fn.Blocks[latch].Instrs[j]
				if d, ok := in.writesVReg(); !ok || d != updOp.Reg {
					continue
				}
				switch in.Op {
				case OpAdd:
					if in.X.Kind == OpndReg && in.X.Reg == phi.Dst && in.Y.Kind == OpndImm {
						step, found = in.Y.Imm, true
					} else if in.Y.Kind == OpndReg && in.Y.Reg == phi.Dst && in.X.Kind == OpndImm {
						step, found = in.X.Imm, true
					}
				case OpSub:
					if in.X.Kind == OpndReg && in.X.Reg == phi.Dst && in.Y.Kind == OpndImm {
						step, found = -in.Y.Imm, true
					}
				}
			}
			if found && step != 0 {
				inds = append(inds, lsrInduction{phi: phi.Dst, init: initOp, step: step, latch: latch})
			}
		}
		if len(inds) == 0 {
			continue
		}
		// Find address expressions base + (iv * stride).
		type exprKey struct {
			base   int
			iv     int
			stride int32
		}
		type cand struct {
			key  exprKey
			addr int
			der  int // derived iv*stride vreg, or -1 for direct iv
		}
		ivMap := map[int]lsrInduction{}
		for _, ind := range inds {
			ivMap[ind.phi] = ind
		}
		type derInfo struct {
			iv     int
			stride int32
			mul    bool
		}
		derived := map[int]derInfo{}
		var derivedOrder []int
		for _, bi := range bodyBlocks {
			blk := fn.Blocks[bi]
			for i := range blk.Instrs {
				in := &blk.Instrs[i]
				d, ok := in.writesVReg()
				if !ok || d < 0 {
					continue
				}
				switch in.Op {
				case OpMul:
					if in.X.Kind == OpndReg && in.Y.Kind == OpndImm && in.Y.Imm != 0 {
						if _, ok := ivMap[in.X.Reg]; ok {
							derived[d] = derInfo{in.X.Reg, in.Y.Imm, true}
							derivedOrder = append(derivedOrder, d)
						}
					} else if in.Y.Kind == OpndReg && in.X.Kind == OpndImm && in.X.Imm != 0 {
						if _, ok := ivMap[in.Y.Reg]; ok {
							derived[d] = derInfo{in.Y.Reg, in.X.Imm, true}
							derivedOrder = append(derivedOrder, d)
						}
					}
				case OpShl:
					if in.X.Kind == OpndReg && in.Y.Kind == OpndImm {
						k := in.Y.Imm
						if k > 0 && k < 31 {
							if _, ok := ivMap[in.X.Reg]; ok {
								derived[d] = derInfo{in.X.Reg, int32(uint32(1) << uint(k)), false}
								derivedOrder = append(derivedOrder, d)
							}
						}
					}
				}
			}
		}
		// A pure address instruction (OpAddrGlobal/OpAddrLocal) defined inside
		// the loop can be recreated in the preheader, which makes the base
		// invariant for the pointer-induction transformation below. This is
		// common for global array bases emitted directly in the loop body.
		cloneableAddr := func(r int) bool {
			db := defBlock[r]
			if db < 0 || db >= len(fn.Blocks) {
				return false
			}
			for i := range fn.Blocks[db].Instrs {
				in := &fn.Blocks[db].Instrs[i]
				if d, ok := in.writesVReg(); ok && d == r {
					return in.Op == OpAddrGlobal || in.Op == OpAddrLocal
				}
			}
			return false
		}
		var cands []cand
		seenAddr := map[int]bool{}
		for _, bi := range bodyBlocks {
			blk := fn.Blocks[bi]
			for i := range blk.Instrs {
				in := &blk.Instrs[i]
				if in.Op != OpAdd {
					continue
				}
				d, ok := in.writesVReg()
				if !ok || d < 0 || seenAddr[d] {
					continue
				}
				// Try (derived, invariant base) in either order.
				check := func(part, base Operand) bool {
					if base.Kind != OpndReg || part.Kind != OpndReg {
						return false
					}
					db := defBlock[base.Reg]
					if db >= 0 && li.body[db] && !cloneableAddr(base.Reg) {
						return false
					}
					var iv int
					var stride int32
					der := -1
					if info, ok := derived[part.Reg]; ok {
						if useCount[part.Reg] != 1 {
							return false
						}
						iv, stride, der = info.iv, info.stride, part.Reg
					} else if _, ok := ivMap[part.Reg]; ok {
						iv, stride = part.Reg, 1
					} else {
						return false
					}
					if useCount[d] == 0 || !allUsesInBody(d, li.body) {
						return false
					}
					cands = append(cands, cand{key: exprKey{base.Reg, iv, stride}, addr: d, der: der})
					seenAddr[d] = true
					return true
				}
				if !check(in.X, in.Y) {
					check(in.Y, in.X)
				}
			}
		}
		if len(cands) == 0 {
			// No invariant-base address: turn non-power-of-two multiplies of
			// an induction variable into offset induction phis.
			type offKey struct {
				iv     int
				stride int32
			}
			var offOrder []offKey
			groups := map[offKey][]int{}
			for _, d := range derivedOrder {
				info := derived[d]
				if !info.mul || info.stride == 0 {
					continue
				}
				if _, pow := isPowerOfTwo(info.stride); pow {
					continue
				}
				if useCount[d] == 0 || !allUsesInBody(d, li.body) {
					continue
				}
				key := offKey{info.iv, info.stride}
				if _, exists := groups[key]; !exists {
					offOrder = append(offOrder, key)
				}
				groups[key] = append(groups[key], d)
			}
			type offCreate struct {
				key    offKey
				phiDst int
			}
			var created []offCreate
			var latchInstrs []Instr
			for _, key := range offOrder {
				ind, ok := ivMap[key.iv]
				if !ok {
					continue
				}
				delta := int32(int64(ind.step) * int64(key.stride))
				if delta == 0 {
					continue
				}
				typ := fn.VTypes[groups[key][0]]
				initVal := int32(int64(ind.init.Imm) * int64(key.stride))
				phiDst := fn.newVReg(typ)
				next := fn.newVReg(typ)
				latchInstrs = append(latchInstrs, Instr{
					Op: OpAdd, Dst: next, X: regOp(phiDst), Y: immOp(delta),
					Line: fn.Blocks[latch].Instrs[len(fn.Blocks[latch].Instrs)-1].Line,
				})
				phi := Instr{
					Op: OpPhi, Dst: phiDst,
					PhiArgs: []PhiArg{{Block: preID, Value: immOp(initVal)}, {Block: latchID, Value: regOp(next)}},
				}
				hb := fn.Blocks[h]
				nphi := 0
				for nphi < len(hb.Instrs) && hb.Instrs[nphi].Op == OpPhi {
					nphi++
				}
				hb.Instrs = append(hb.Instrs, Instr{})
				copy(hb.Instrs[nphi+1:], hb.Instrs[nphi:])
				hb.Instrs[nphi] = phi
				created = append(created, offCreate{key: key, phiDst: phiDst})
			}
			if len(created) == 0 {
				continue
			}
			if len(latchInstrs) > 0 {
				lb := fn.Blocks[latch]
				t := lb.Instrs[len(lb.Instrs)-1]
				lb.Instrs = append(append(lb.Instrs[:len(lb.Instrs)-1], latchInstrs...), t)
			}
			for _, c := range created {
				for _, d := range groups[c.key] {
					replaceUses(fn, d, regOp(c.phiDst))
				}
			}
			return true
		}
		// Create one pointer phi per unique (base, iv, stride), insert phi,
		// preheader initialization and latch increments, then replace uses.
		type created struct {
			key     exprKey
			phiDst  int
			nextReg int
		}
		createdMap := map[exprKey]int{}
		var creations []created
		var preInstrs, latchInstrs []Instr
		hoistedBase := map[int]int{}
		for _, c := range cands {
			if _, exists := createdMap[c.key]; exists {
				continue
			}
			ind, ok := ivMap[c.key.iv]
			if !ok {
				continue
			}
			// Recreate a loop-local pure address base in the preheader if
			// needed so it can seed the pointer induction.
			baseReg := c.key.base
			if db := defBlock[baseReg]; db >= 0 && li.body[db] && cloneableAddr(baseReg) {
				if nv, ok := hoistedBase[baseReg]; ok {
					baseReg = nv
				} else {
					var orig *Instr
					for i := range fn.Blocks[db].Instrs {
						in := &fn.Blocks[db].Instrs[i]
						if d, ok := in.writesVReg(); ok && d == baseReg {
							orig = in
							break
						}
					}
					if orig == nil {
						continue
					}
					nv := fn.newVReg(fn.VTypes[baseReg])
					cp := *orig
					cp.Dst = nv
					preInstrs = append(preInstrs, cp)
					hoistedBase[baseReg] = nv
					baseReg = nv
				}
			}
			// Initial pointer = base + init*stride.
			off := int32(int64(ind.init.Imm) * int64(c.key.stride))
			initVal := regOp(baseReg)
			if off != 0 {
				iv := fn.newVReg(ptrType)
				preInstrs = append(preInstrs, Instr{
					Op: OpAdd, Dst: iv, X: regOp(baseReg), Y: immOp(off),
					Line: fn.Blocks[pre].Instrs[len(fn.Blocks[pre].Instrs)-1].Line,
				})
				initVal = regOp(iv)
			}
			phiDst := fn.newVReg(ptrType)
			next := fn.newVReg(ptrType)
			delta := int32(int64(ind.step) * int64(c.key.stride))
			latchInstrs = append(latchInstrs, Instr{
				Op: OpAdd, Dst: next, X: regOp(phiDst), Y: immOp(delta),
				Line: fn.Blocks[latch].Instrs[len(fn.Blocks[latch].Instrs)-1].Line,
			})
			phi := Instr{
				Op: OpPhi, Dst: phiDst,
				PhiArgs: []PhiArg{{Block: preID, Value: initVal}, {Block: latchID, Value: regOp(next)}},
			}
			// Insert after existing phis in header.
			hb := fn.Blocks[h]
			nphi := 0
			for nphi < len(hb.Instrs) && hb.Instrs[nphi].Op == OpPhi {
				nphi++
			}
			hb.Instrs = append(hb.Instrs, Instr{})
			copy(hb.Instrs[nphi+1:], hb.Instrs[nphi:])
			hb.Instrs[nphi] = phi
			createdMap[c.key] = phiDst
			creations = append(creations, created{key: c.key, phiDst: phiDst, nextReg: next})
		}
		if len(creations) == 0 {
			continue
		}
		// Apply preheader/latch insertions before terminators.
		if len(preInstrs) > 0 {
			pb := fn.Blocks[pre]
			t := pb.Instrs[len(pb.Instrs)-1]
			pb.Instrs = append(append(pb.Instrs[:len(pb.Instrs)-1], preInstrs...), t)
		}
		if len(latchInstrs) > 0 {
			lb := fn.Blocks[latch]
			t := lb.Instrs[len(lb.Instrs)-1]
			lb.Instrs = append(append(lb.Instrs[:len(lb.Instrs)-1], latchInstrs...), t)
		}
		// Replace address uses and drop the original derived/address ops when
		// they become dead (DCE/optimize does the final cleanup).
		for _, c := range cands {
			if phiDst, ok := createdMap[c.key]; ok {
				replaceUses(fn, c.addr, regOp(phiDst))
			}
		}
		return true
	}
	return false
}
