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

// foldInvariantPointerOffsets hoists a constant/invariant offset out of an
// induction pointer phi when every use of the phi inside the loop is either
// the latch update (p + delta) or an add of the same invariant offset
// (p + off):
//
//	p = phi [pre: init], [latch: p+delta]
//	a = p + off                      =>  p = phi [pre: init+off], ...
//	use(a)                               use(p)
//
// The pointer phi itself is shifted by off once in the preheader, removing
// the per-iteration offset add (for example B[k*N+j] where j is fixed in the
// k loop: the j*2 offset is folded into the pointer's initial value).
func foldInvariantPointerOffsets(fn *Func) bool {
	loops := findLICMLoops(fn)
	if len(loops) == 0 {
		return false
	}
	defBlock := make([]int, len(fn.VTypes))
	for i := range defBlock {
		defBlock[i] = -1
	}
	for bi, blk := range fn.Blocks {
		for i := range blk.Instrs {
			if d, ok := blk.Instrs[i].writesVReg(); ok && d >= 0 && d < len(defBlock) {
				defBlock[d] = bi
			}
		}
	}
	changed := false
	for _, li := range loops {
		if len(li.body) == 0 || li.pre < 0 || li.pre >= len(fn.Blocks) {
			continue
		}
		hb := fn.Blocks[li.header]
		preID := fn.Blocks[li.pre].ID
		isInv := func(op Operand) bool {
			if op.Kind == OpndImm {
				return true
			}
			if op.Kind != OpndReg || op.Reg < 0 || op.Reg >= len(defBlock) {
				return false
			}
			db := defBlock[op.Reg]
			return db < 0 || !li.body[db]
		}
		for pidx := 0; pidx < len(hb.Instrs) && hb.Instrs[pidx].Op == OpPhi; pidx++ {
			phi := &hb.Instrs[pidx]
			if len(phi.PhiArgs) != 2 {
				continue
			}
			p := phi.Dst
			var init Operand
			havePre, haveOther := false, false
			for _, a := range phi.PhiArgs {
				if a.Block == preID {
					init, havePre = a.Value, true
				} else {
					haveOther = true
				}
			}
			if !havePre || !haveOther {
				continue
			}
			// Find the update definition feeding the latch phi argument.
			updateDst := -1
			for _, a := range phi.PhiArgs {
				if a.Block != preID && a.Value.Kind == OpndReg {
					updateDst = a.Value.Reg
				}
			}
			updateOK := false
			deltaInv := false
			type useSite struct {
				blk *Block
				idx int
			}
			var offsetSites []useSite
			off := Operand{}
			haveOff := false
			allOK := true
			for bi := range fn.Blocks {
				blk := fn.Blocks[bi]
				for ii := range blk.Instrs {
					in := &blk.Instrs[ii]
					usesP := false
					in.eachUseRO(func(op Operand) {
						if op.Kind == OpndReg && op.Reg == p {
							usesP = true
						}
					})
					if !usesP {
						continue
					}
					if in.Op == OpAdd && in.Dst == updateDst && li.body[bi] {
						var other Operand
						switch {
						case in.X.Kind == OpndReg && in.X.Reg == p:
							other = in.Y
						case in.Y.Kind == OpndReg && in.Y.Reg == p:
							other = in.X
						default:
							allOK = false
						}
						if allOK && isInv(other) {
							updateOK = true
							deltaInv = true
							continue
						}
						allOK = false
						continue
					}
					if in.Op == OpAdd && li.body[bi] && (in.X.Kind == OpndReg && in.X.Reg == p || in.Y.Kind == OpndReg && in.Y.Reg == p) {
						var other Operand
						if in.X.Kind == OpndReg && in.X.Reg == p {
							other = in.Y
						} else {
							other = in.X
						}
						if !isInv(other) || (other.Kind == OpndReg && other.Reg == p) {
							allOK = false
							continue
						}
						if !haveOff {
							off = other
							haveOff = true
						} else if off != other {
							allOK = false
							continue
						}
						offsetSites = append(offsetSites, useSite{blk: blk, idx: ii})
						continue
					}
					allOK = false
				}
			}
			if !allOK || !updateOK || !deltaInv || !haveOff || len(offsetSites) == 0 {
				continue
			}
			if off.Kind == OpndImm && off.Imm == 0 {
				continue
			}
			// Reject a direct use of p by the update itself being counted as
			// an offset site (it is handled above); off must be a register or
			// nonzero immediate and not p.
			if off.Kind == OpndReg && off.Reg == p {
				continue
			}
			// Insert init + off in the preheader and rewrite the phi init.
			x, y := init, off
			if x.Kind == OpndImm && y.Kind == OpndReg {
				x, y = y, x
			}
			nv := fn.newVReg(fn.VTypes[p])
			pb := fn.Blocks[li.pre]
			line := 0
			if len(pb.Instrs) > 0 {
				line = pb.Instrs[len(pb.Instrs)-1].Line
			}
			addIn := Instr{Op: OpAdd, Dst: nv, X: x, Y: y, Line: line}
			if len(pb.Instrs) == 0 {
				pb.Instrs = append(pb.Instrs, addIn)
			} else {
				t := pb.Instrs[len(pb.Instrs)-1]
				pb.Instrs = append(pb.Instrs[:len(pb.Instrs)-1], addIn)
				pb.Instrs = append(pb.Instrs, t)
			}
			for k := range phi.PhiArgs {
				if phi.PhiArgs[k].Block == preID {
					phi.PhiArgs[k].Value = regOp(nv)
				}
			}
			for _, site := range offsetSites {
				addrDst := site.blk.Instrs[site.idx].Dst
				replaceUses(fn, addrDst, regOp(p))
			}
			changed = true
		}
	}
	return changed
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
			if !havePre || !haveLatch || updOp.Kind != OpndReg {
				continue
			}
			// The induction start is usually 0, but an offset induction phi
			// created by an earlier LSR round may start at a loop-invariant
			// register (for example i*N carried into the inner loop). Pointer
			// phis themselves are excluded by their pointer type.
			if initOp.Kind == OpndImm {
				// ok
			} else if initOp.Kind == OpndReg && initOp.Reg >= 0 && initOp.Reg < len(defBlock) &&
				(fn.VTypes[phi.Dst].Kind != TypePtr) {
				db := defBlock[initOp.Reg]
				if db >= 0 && li.body[db] {
					continue
				}
			} else {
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
		// Find address expressions base + (iv * factor). The factor may be
		// a constant or a loop-invariant runtime register (for example
		// B[k*N+j] where N is a function parameter); in the latter case the
		// pointer phi advances by N*scale each iteration instead of
		// recomputing the multiply and address adds in the loop body.
		type exprKey struct {
			base   int
			iv     int
			reg    int   // runtime factor register, or -1 for constant factor
			factor int32 // constant stride, or multiplier applied to reg
		}
		type cand struct {
			key  exprKey
			addr int
			der  int // derived iv*factor vreg, or -1 for direct iv
		}
		ivMap := map[int]lsrInduction{}
		for _, ind := range inds {
			ivMap[ind.phi] = ind
		}
		type derInfo struct {
			iv     int
			reg    int   // runtime invariant factor register, or -1 for constant
			factor int64 // constant stride (reg < 0) or multiplier of reg
			mul    bool
		}
		derived := map[int]derInfo{}
		var derivedOrder []int
		isInvReg := func(r int) bool {
			if r < 0 {
				return false
			}
			if _, isIV := ivMap[r]; isIV {
				return false
			}
			db := defBlock[r]
			return db < 0 || !li.body[db]
		}
		addDerived := func(d int, info derInfo) {
			if info.factor == 0 || info.factor < -1<<31 || info.factor > (1<<31)-1 {
				return
			}
			derived[d] = info
			derivedOrder = append(derivedOrder, d)
		}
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
					// iv * constant, iv * invariant-register, or a derived
					// value scaled by a constant.
					scaleDerived := func(src int, imm int32) bool {
						if imm == 0 {
							return false
						}
						if _, isIV := ivMap[src]; isIV {
							addDerived(d, derInfo{iv: src, reg: -1, factor: int64(imm), mul: true})
							return true
						}
						if info, ok := derived[src]; ok {
							info.factor *= int64(imm)
							info.mul = true
							addDerived(d, info)
							return true
						}
						return false
					}
					if in.X.Kind == OpndReg && in.Y.Kind == OpndImm {
						if scaleDerived(in.X.Reg, in.Y.Imm) {
							continue
						}
					} else if in.Y.Kind == OpndReg && in.X.Kind == OpndImm {
						if scaleDerived(in.Y.Reg, in.X.Imm) {
							continue
						}
					}
					if in.X.Kind == OpndReg && in.Y.Kind == OpndReg {
						if _, ok := ivMap[in.X.Reg]; ok && isInvReg(in.Y.Reg) {
							addDerived(d, derInfo{iv: in.X.Reg, reg: in.Y.Reg, factor: 1, mul: true})
						} else if _, ok := ivMap[in.Y.Reg]; ok && isInvReg(in.X.Reg) {
							addDerived(d, derInfo{iv: in.Y.Reg, reg: in.X.Reg, factor: 1, mul: true})
						}
					}
				case OpShl:
					if in.X.Kind == OpndReg && in.Y.Kind == OpndImm {
						k := in.Y.Imm
						if k > 0 && k < 31 {
							shift := int64(1) << uint(k)
							if _, ok := ivMap[in.X.Reg]; ok {
								addDerived(d, derInfo{iv: in.X.Reg, reg: -1, factor: shift, mul: false})
							} else if info, ok := derived[in.X.Reg]; ok {
								info.factor *= shift
								addDerived(d, info)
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
					var freg int
					var factor int32
					der := -1
					if info, ok := derived[part.Reg]; ok {
						iv, freg, factor, der = info.iv, info.reg, int32(info.factor), part.Reg
					} else if _, ok := ivMap[part.Reg]; ok {
						iv, freg, factor = part.Reg, -1, 1
					} else {
						return false
					}
					if useCount[d] == 0 || !allUsesInBody(d, li.body) {
						return false
					}
					cands = append(cands, cand{key: exprKey{base.Reg, iv, freg, factor}, addr: d, der: der})
					seenAddr[d] = true
					return true
				}
				if !check(in.X, in.Y) {
					check(in.Y, in.X)
				}
			}
		}
		// A derived index shared by several address expressions (for example
		// A[i*N+j] and B[j] sharing the scaled j) is still profitable when
		// every use is one of the candidate address adds; replacing all of
		// them removes the shared shift/multiply as well. Keep a candidate
		// whose derived value has only candidate uses.
		if len(cands) > 0 {
			candAddr := map[int]bool{}
			for _, c := range cands {
				candAddr[c.addr] = true
			}
			badDer := map[int]bool{}
			for _, c := range cands {
				if c.der < 0 || badDer[c.der] {
					continue
				}
				for _, blk := range fn.Blocks {
					for i := range blk.Instrs {
						in := &blk.Instrs[i]
						usesDer := false
						in.eachUseRO(func(op Operand) {
							if op.Kind == OpndReg && op.Reg == c.der {
								usesDer = true
							}
						})
						if !usesDer {
							continue
						}
						if in.Op != OpAdd || !candAddr[in.Dst] {
							badDer[c.der] = true
						}
					}
				}
			}
			if len(badDer) > 0 {
				filtered := cands[:0]
				for _, c := range cands {
					if c.der >= 0 && badDer[c.der] {
						continue
					}
					filtered = append(filtered, c)
				}
				cands = filtered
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
				if info.reg >= 0 || !info.mul || info.factor == 0 {
					continue
				}
				stride := int32(info.factor)
				if _, pow := isPowerOfTwo(stride); pow {
					continue
				}
				if useCount[d] == 0 || !allUsesInBody(d, li.body) {
					continue
				}
				key := offKey{info.iv, stride}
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
				if !ok || ind.init.Kind != OpndImm {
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
		preLine := fn.Blocks[pre].Instrs[len(fn.Blocks[pre].Instrs)-1].Line
		latchLine := fn.Blocks[latch].Instrs[len(fn.Blocks[latch].Instrs)-1].Line
		intType := Type{Kind: TypeInt}
		type scaleKey struct {
			reg   int
			coeff int32
		}
		scaledCache := map[scaleKey]int{}
		makeScaled := func(reg int, coeff int32, line int) int {
			if coeff == 1 {
				return reg
			}
			dst := fn.newVReg(intType)
			if coeff > 0 && coeff&(coeff-1) == 0 {
				k := int32(0)
				for v := coeff; v > 1; v >>= 1 {
					k++
				}
				preInstrs = append(preInstrs, Instr{
					Op: OpShl, Dst: dst, X: regOp(reg), Y: immOp(k), Line: line,
				})
			} else {
				preInstrs = append(preInstrs, Instr{
					Op: OpMul, Dst: dst, X: regOp(reg), Y: immOp(coeff), Line: line,
				})
			}
			return dst
		}
		for _, c := range cands {
			if _, exists := createdMap[c.key]; exists {
				continue
			}
			ind, ok := ivMap[c.key.iv]
			if !ok {
				continue
			}
			var initCoeff, deltaCoeff int64
			if c.key.reg >= 0 {
				if ind.init.Kind != OpndImm {
					continue
				}
				initCoeff = int64(ind.init.Imm) * int64(c.key.factor)
				deltaCoeff = int64(ind.step) * int64(c.key.factor)
				if initCoeff != int64(int32(initCoeff)) || deltaCoeff == 0 ||
					deltaCoeff != int64(int32(deltaCoeff)) {
					continue
				}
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
			resType := ptrType
			if c.addr >= 0 && c.addr < len(fn.VTypes) {
				resType = fn.VTypes[c.addr]
			}
			// Initial pointer/index = base + init * stride.
			initVal := regOp(baseReg)
			if c.key.reg >= 0 {
				if initCoeff != 0 {
					sk := scaleKey{c.key.reg, int32(initCoeff)}
					scaled, ok := scaledCache[sk]
					if !ok {
						scaled = makeScaled(c.key.reg, int32(initCoeff), preLine)
						scaledCache[sk] = scaled
					}
					iv := fn.newVReg(resType)
					preInstrs = append(preInstrs, Instr{
						Op: OpAdd, Dst: iv, X: regOp(baseReg), Y: regOp(scaled), Line: preLine,
					})
					initVal = regOp(iv)
				}
			} else if ind.init.Kind == OpndImm {
				off := int32(int64(ind.init.Imm) * int64(c.key.factor))
				if off != 0 {
					iv := fn.newVReg(resType)
					preInstrs = append(preInstrs, Instr{
						Op: OpAdd, Dst: iv, X: regOp(baseReg), Y: immOp(off), Line: preLine,
					})
					initVal = regOp(iv)
				}
			} else if ind.init.Kind == OpndReg {
				sk := scaleKey{ind.init.Reg, c.key.factor}
				scaled, ok := scaledCache[sk]
				if !ok {
					scaled = makeScaled(ind.init.Reg, c.key.factor, preLine)
					scaledCache[sk] = scaled
				}
				iv := fn.newVReg(resType)
				preInstrs = append(preInstrs, Instr{
					Op: OpAdd, Dst: iv, X: regOp(baseReg), Y: regOp(scaled), Line: preLine,
				})
				initVal = regOp(iv)
			}
			phiDst := fn.newVReg(resType)
			next := fn.newVReg(resType)
			if c.key.reg >= 0 {
				sk := scaleKey{c.key.reg, int32(deltaCoeff)}
				deltaReg, ok := scaledCache[sk]
				if !ok {
					deltaReg = makeScaled(c.key.reg, int32(deltaCoeff), preLine)
					scaledCache[sk] = deltaReg
				}
				latchInstrs = append(latchInstrs, Instr{
					Op: OpAdd, Dst: next, X: regOp(phiDst), Y: regOp(deltaReg), Line: latchLine,
				})
			} else {
				delta := int32(int64(ind.step) * int64(c.key.factor))
				latchInstrs = append(latchInstrs, Instr{
					Op: OpAdd, Dst: next, X: regOp(phiDst), Y: immOp(delta), Line: latchLine,
				})
			}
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
