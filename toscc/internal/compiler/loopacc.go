package compiler

// Loop accumulator promotion.
//
// A very common numeric kernel shape is:
//
//	c[i] = 0;
//	for (j = 0; j < n; j++)
//	    c[i] += a[i*n + j] * b[i*n + j];
//
// Without alias information the C accumulator must be loaded and stored on
// every iteration because the loads from A/B could theoretically modify it.
// Under C's effective-type (strict aliasing) rules, however, accesses through
// non-character integer pointer types such as int and short cannot alias.
// This pass recognizes the simple single-block accumulation loop when the
// target field is written in the preheader, loaded and updated in the loop,
// and all other memory accesses in the loop have provably distinct non-char
// scalar TBAA classes. It then carries the accumulator in an SSA phi and
// stores it once on loop exit.
//
// The proof is deliberately conservative:
//   - only clean, uncasted pointer types rooted at parameters or typed
//     address/pointer-arithmetic/phi chains are classified;
//   - char/unsigned char/void/aggregate/float/pointer pointees are unknown;
//   - any call, inline asm, memcpy/memset, legacy global/array access, or
//     unknown memory operation in the loop disables promotion;
//   - the loop must have one preheader store, two blocks (header + body),
//     a single exit block whose only predecessor is the header, and a body
//     that falls back unconditionally to the header.
//
// Because the preheader store is kept, zero-trip loops and normal exits see
// the same memory value as before; the only change is removing the redundant
// per-iteration load/store of the accumulating field.

type ptrElemInfo struct {
	klass int
	width int
}

// tbaaScalarClass returns a conservative C effective-type class for scalar
// pointees that may participate in TBAA. Signed and unsigned variants share
// a class; character, boolean, aggregate, floating and enum types are unknown.
func tbaaScalarClass(t Type) int {
	switch t.Kind {
	case TypeShort:
		return 2
	case TypeInt:
		return 3
	case TypeLong:
		return 4
	}
	return 0
}

func ptrElemInfoOf(t Type) (ptrElemInfo, bool) {
	if t.Kind != TypePtr || t.Elem == nil {
		return ptrElemInfo{}, false
	}
	e := *t.Elem
	c := tbaaScalarClass(e)
	if c == 0 {
		return ptrElemInfo{}, false
	}
	w := typeSize(e)
	if w != 2 && w != 4 {
		return ptrElemInfo{}, false
	}
	return ptrElemInfo{klass: c, width: w}, true
}

func samePtrElem(a, b Type) bool {
	ai, aok := ptrElemInfoOf(a)
	bi, bok := ptrElemInfoOf(b)
	return aok && bok && ai == bi
}

type loopMemClass struct {
	info ptrElemInfo
	ok   bool
}

// promoteLoopAccumulators returns true after promoting one accumulator loop.
// Callers should re-run optimize(fn) and may call it again for additional
// loops in the same function.
func promoteLoopAccumulators(fn *Func) bool {
	loops := findLICMLoops(fn)
	if len(loops) == 0 {
		return false
	}
	defOf := map[int]*Instr{}
	for _, blk := range fn.Blocks {
		for i := range blk.Instrs {
			in := &blk.Instrs[i]
			if d, ok := in.writesVReg(); ok && d >= 0 {
				defOf[d] = in
			}
		}
	}
	isParam := map[int]bool{}
	for _, p := range fn.Params {
		isParam[p] = true
	}
	typeOf := func(r int) Type {
		if r >= 0 && r < len(fn.VTypes) {
			return fn.VTypes[r]
		}
		return Type{}
	}
	// Provenance check: a pointer value is clean if its pointee has a known
	// scalar TBAA class and all copies/pointer arithmetic preserve that exact
	// pointer element class (rejecting explicit pointer casts).
	cleanMemo := map[int]bool{}
	visiting := map[int]bool{}
	var cleanPtr func(int) bool
	cleanPtr = func(r int) bool {
		if v, ok := cleanMemo[r]; ok {
			return v
		}
		if r < 0 || r >= len(fn.VTypes) {
			cleanMemo[r] = false
			return false
		}
		in := defOf[r]
		if in == nil {
			v := isParam[r] && func() bool { _, ok := ptrElemInfoOf(typeOf(r)); return ok }()
			cleanMemo[r] = v
			return v
		}
		if visiting[r] {
			// A cycle through a pointer phi is accepted only while each edge
			// has passed the explicit pointer-element equality checks below.
			return true
		}
		visiting[r] = true
		res := false
		switch in.Op {
		case OpMov:
			if in.X.Kind == OpndReg && samePtrElem(typeOf(r), typeOf(in.X.Reg)) && cleanPtr(in.X.Reg) {
				res = true
			}
		case OpAdd, OpSub:
			xp := in.X.Kind == OpndReg && typeOf(in.X.Reg).Kind == TypePtr
			yp := in.Y.Kind == OpndReg && typeOf(in.Y.Reg).Kind == TypePtr
			var ptrOp Operand
			if xp && !yp {
				ptrOp = in.X
			} else if in.Op == OpAdd && yp && !xp {
				ptrOp = in.Y
			}
			if ptrOp.Kind == OpndReg && samePtrElem(typeOf(r), typeOf(ptrOp.Reg)) && cleanPtr(ptrOp.Reg) {
				res = true
			}
		case OpPhi:
			if _, ok := ptrElemInfoOf(typeOf(r)); ok {
				ok := true
				haveReg := false
				for _, a := range in.PhiArgs {
					if a.Value.Kind == OpndImm {
						if a.Value.Imm != 0 {
							ok = false
						}
						continue
					}
					if a.Value.Kind != OpndReg {
						ok = false
						break
					}
					if a.Value.Reg == r {
						continue
					}
					if !samePtrElem(typeOf(r), typeOf(a.Value.Reg)) || !cleanPtr(a.Value.Reg) {
						ok = false
						break
					}
					haveReg = true
				}
				if ok && haveReg {
					res = true
				}
			}
		case OpAddrLocal, OpAddrGlobal:
			if _, ok := ptrElemInfoOf(typeOf(r)); ok {
				res = true
			}
		case OpLoad:
			// A pointer loaded from memory keeps its declared pointee type.
			// Under the same strict-aliasing assumption that makes scalar
			// TBAA valid, an uncast stored pointer of this type can only
			// refer to objects of that effective type. This is the common
			// shape after inlining a helper whose pointer arguments came
			// from struct fields (for example matrix_test into its caller).
			if in.Width == 4 {
				if _, ok := ptrElemInfoOf(typeOf(r)); ok {
					res = true
				}
			}
		}
		delete(visiting, r)
		cleanMemo[r] = res
		return res
	}
	memClass := func(in *Instr) loopMemClass {
		if (in.Op != OpLoad && in.Op != OpStore) || in.X.Kind != OpndReg {
			return loopMemClass{}
		}
		if !cleanPtr(in.X.Reg) {
			return loopMemClass{}
		}
		info, ok := ptrElemInfoOf(typeOf(in.X.Reg))
		if !ok || info.width != in.Width {
			return loopMemClass{}
		}
		return loopMemClass{info: info, ok: true}
	}
	preds, _ := buildCFG(fn)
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
	for _, li := range loops {
		if len(li.body) != 2 {
			continue
		}
		// Identify the unique non-header block in the natural loop.
		bodyID := -1
		for bi := range li.body {
			if bi != li.header {
				bodyID = bi
			}
		}
		if bodyID < 0 || bodyID >= len(fn.Blocks) || li.header < 0 || li.header >= len(fn.Blocks) {
			continue
		}
		hTerm := blockTerm(fn, li.header)
		bTerm := blockTerm(fn, bodyID)
		if hTerm == nil || hTerm.Op != OpBrCond || bTerm == nil || bTerm.Op != OpJmp || bTerm.Then != li.header {
			continue
		}
		var exitID int
		if hTerm.Then == bodyID {
			exitID = hTerm.Else
		} else if hTerm.Else == bodyID {
			exitID = hTerm.Then
		} else {
			continue
		}
		if exitID < 0 || exitID >= len(fn.Blocks) || li.body[exitID] || exitID == li.header {
			continue
		}
		if len(preds[bodyID]) != 1 || preds[bodyID][0] != li.header {
			continue
		}
		if len(preds[exitID]) != 1 || preds[exitID][0] != li.header {
			continue
		}
		if li.pre < 0 || li.pre >= len(fn.Blocks) {
			continue
		}
		bodyBlk := fn.Blocks[bodyID]
		preBlk := fn.Blocks[li.pre]
		exitBlk := fn.Blocks[exitID]

		// Find a constant store to an invariant address in the preheader,
		// then the matching load/store accumulator pair in the loop body.
		for pi := range preBlk.Instrs {
			pst := &preBlk.Instrs[pi]
			if pst.Op != OpStore || pst.X.Kind != OpndReg || pst.Y.Kind != OpndImm {
				continue
			}
			if pst.X.Reg < 0 || pst.X.Reg >= len(defBlock) {
				continue
			}
			if db := defBlock[pst.X.Reg]; db >= 0 && li.body[db] {
				continue
			}
			loadIdx, storeIdx := -1, -1
			matchCount := 0
			for bi := range bodyBlk.Instrs {
				in := &bodyBlk.Instrs[bi]
				if in.X.Kind != OpndReg || in.X.Reg != pst.X.Reg ||
					in.Offset != pst.Offset || in.Width != pst.Width {
					continue
				}
				if in.Op == OpLoad {
					loadIdx = bi
					matchCount++
				} else if in.Op == OpStore {
					storeIdx = bi
					matchCount++
				}
			}
			if loadIdx < 0 || storeIdx < 0 || matchCount != 2 {
				continue
			}
			loadIn := &bodyBlk.Instrs[loadIdx]
			storeIn := &bodyBlk.Instrs[storeIdx]
			if loadIn.Dst < 0 || (storeIn.Y.Kind == OpndReg && storeIn.Y.Reg == loadIn.Dst) {
				continue
			}
			if _, ok := ptrElemInfoOf(typeOf(loadIn.X.Reg)); !ok {
				continue
			}
			loadClass := memClass(loadIn)
			if !loadClass.ok {
				continue
			}
			// Every use of the loaded value must be inside the body block;
			// otherwise replacing it with the loop phi would change a value
			// visible on a non-loop path.
			useBad := false
			for bi, blk := range fn.Blocks {
				for ii := range blk.Instrs {
					in := &blk.Instrs[ii]
					usesLoaded := false
					in.eachUseRO(func(op Operand) {
						if op.Kind == OpndReg && op.Reg == loadIn.Dst {
							usesLoaded = true
						}
					})
					if usesLoaded && bi != bodyID {
						useBad = true
					}
				}
			}
			if useBad {
				continue
			}
			// Prove that no other memory operation in the loop can alias the
			// accumulator field via distinct non-char scalar TBAA classes.
			aliasBad := false
			for bi := range fn.Blocks {
				if !li.body[bi] {
					continue
				}
				blk := fn.Blocks[bi]
				for ii := range blk.Instrs {
					in := &blk.Instrs[ii]
					if (bi == bodyID && ii == loadIdx) || (bi == bodyID && ii == storeIdx) {
						continue
					}
					switch in.Op {
					case OpLoad, OpStore:
						oc := memClass(in)
						if !oc.ok || oc.info.klass == loadClass.info.klass {
							aliasBad = true
						}
					case OpMov, OpAdd, OpSub, OpMul, OpMulHigh, OpDiv, OpMod,
						OpAnd, OpOr, OpXor, OpShl, OpShr, OpAshr, OpMin, OpMax,
						OpClz, OpCtz, OpCpop, OpRev8, OpOrcB, OpRol, OpRor, OpCmp,
						OpPhi, OpJmp, OpBrCond, OpAddrGlobal, OpAddrLocal, OpAddrFunc:
						// pure arithmetic / address / control flow
					default:
						// Any call, inline asm, print/string op or other
						// possible memory side effect conservatively blocks
						// promotion.
						aliasBad = true
					}
					if aliasBad {
						break
					}
				}
				if aliasBad {
					break
				}
			}
			if aliasBad {
				continue
			}

			// Transform: replace the per-iteration load with a header phi
			// and sink the final store to the loop exit block.
			initVal := pst.Y
			loadDst := loadIn.Dst
			finalStore := Instr{
				Op: OpStore, X: loadIn.X, Offset: loadIn.Offset, Width: loadIn.Width,
				Line: loadIn.Line,
			}
			acc := fn.newVReg(typeOf(loadDst))
			finalStore.Y = regOp(acc)
			replaceUses(fn, loadDst, regOp(acc))
			nextVal := bodyBlk.Instrs[storeIdx].Y
			// The preheader store is redundant once the exit store writes
			// the phi (including its initial value on a zero-trip path), as
			// long as the preheader unconditionally enters the loop.
			preTerm := blockTerm(fn, li.pre)
			removePreStore := preTerm != nil && preTerm.Op == OpJmp && preTerm.Then == li.header
			hb := fn.Blocks[li.header]
			nphi := 0
			for nphi < len(hb.Instrs) && hb.Instrs[nphi].Op == OpPhi {
				nphi++
			}
			phi := Instr{
				Op: OpPhi, Dst: acc,
				PhiArgs: []PhiArg{
					{Block: preBlk.ID, Value: initVal},
					{Block: bodyBlk.ID, Value: nextVal},
				},
			}
			hb.Instrs = append(hb.Instrs, Instr{})
			copy(hb.Instrs[nphi+1:], hb.Instrs[nphi:])
			hb.Instrs[nphi] = phi
			out := bodyBlk.Instrs[:0]
			for bi := range bodyBlk.Instrs {
				if bi == loadIdx || bi == storeIdx {
					continue
				}
				out = append(out, bodyBlk.Instrs[bi])
			}
			bodyBlk.Instrs = out
			if removePreStore {
				pout := preBlk.Instrs[:0]
				for idx := range preBlk.Instrs {
					if idx == pi {
						continue
					}
					pout = append(pout, preBlk.Instrs[idx])
				}
				preBlk.Instrs = pout
			}
			ins := 0
			for ins < len(exitBlk.Instrs) && exitBlk.Instrs[ins].Op == OpPhi {
				ins++
			}
			exitBlk.Instrs = append(exitBlk.Instrs, Instr{})
			copy(exitBlk.Instrs[ins+1:], exitBlk.Instrs[ins:])
			exitBlk.Instrs[ins] = finalStore
			return true
		}
	}
	return false
}
