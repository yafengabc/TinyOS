package compiler

import (
	"fmt"
	"sort"
	"strings"
)

// optimize turns the promoted SSA IR into a smaller, simpler SSA form:
// constant folding, algebraic simplification, trivial-phi removal, CFG
// cleanup and dead-code elimination. All passes preserve SSA and never move
// memory operations across each other (only unused loads are deleted).
func optimize(fn *Func) {
	// Scalarize small non-escaping stack objects (local structs and aggregate
	// return temporaries) into SSA variables before running the main loop.
	if scalarReplaceSmallLocals(fn) {
		dce(fn)
	}
	// Counted loops whose induction variable is only used by the loop test
	// and its latch update can test a decremented counter against zero.
	foldLoopCountdown(fn)
	// Variables should have been promoted before optimization.
	for round := 0; round < 20; round++ {
		changed := false
		if foldAddressOffsets(fn) {
			changed = true
		}
		if foldTruncatingStores(fn) {
			changed = true
		}
		if foldLoadExtensions(fn) {
			changed = true
		}
		if foldNarrowExtends(fn) {
			changed = true
		}
		if foldKnownBits(fn) {
			changed = true
		}
		if cseBlocks(fn) {
			changed = true
		}
		if cseMemoryBlock(fn) {
			changed = true
		}
		if cseGlobal(fn) {
			changed = true
		}
		if reuseReadOnlyLoopLoads(fn) {
			changed = true
		}
		if foldSimplify(fn) {
			changed = true
		}
		if foldBoolSelect(fn) {
			changed = true
		}
		if foldBoolArithSelect(fn) {
			changed = true
		}
		if forwardGlobals(fn) {
			changed = true
		}
		if dseDeadLocalStores(fn) {
			changed = true
		}
		if dseGlobals(fn) {
			changed = true
		}
		if threadPhiBranches(fn) {
			changed = true
		}
		if threadImpliedCompareBranches(fn) {
			changed = true
		}
		if cleanupCFG(fn) {
			changed = true
		}
		if propagateGlobalConsts(fn) {
			changed = true
		}
		if dce(fn) {
			changed = true
		}
		if stripDeadCallResults(fn) {
			changed = true
		}
		if !changed {
			break
		}
	}
	cleanupCFG(fn)
	compactStackObjects(fn)
}

// foldAddressOffsets folds a "base + constant" address computation directly
// into the offset field of every load/store that consumes it. This turns
// addi a1,a2,4; sw x,0(a1); lw x,0(a1) into sw x,4(a2); lw x,4(a2), removing
// the address temporary and instruction even when the same field address is
// read and written. The fold is only applied when every use is a memory
// operand whose combined offset still fits in int32; address arithmetic used
// by anything else is left untouched.
func foldAddressOffsets(fn *Func) bool {
	hasUses := map[int]bool{}
	for _, blk := range fn.Blocks {
		for i := range blk.Instrs {
			blk.Instrs[i].eachUseRO(func(op Operand) {
				if op.Kind == OpndReg {
					hasUses[op.Reg] = true
				}
			})
		}
	}
	changed := false
	for {
		folded := 0
		for _, blk := range fn.Blocks {
			out := blk.Instrs[:0]
			for i := range blk.Instrs {
				in := blk.Instrs[i]
				if (in.Op == OpAdd || in.Op == OpSub) && in.X.Kind == OpndReg &&
					in.Y.Kind == OpndImm && in.Dst >= 0 && in.Dst != in.X.Reg &&
					in.Y.Imm != 0 && hasUses[in.Dst] {
					delta := int64(in.Y.Imm)
					if in.Op == OpSub {
						delta = -delta
					}
					ok := false
					if delta != 0 {
						ok = true
						for _, b := range fn.Blocks {
							for j := range b.Instrs {
								u := &b.Instrs[j]
								usesDst := false
								u.eachUseRO(func(op Operand) {
									if op.Kind == OpndReg && op.Reg == in.Dst {
										usesDst = true
									}
								})
								if !usesDst {
									continue
								}
								if (u.Op != OpLoad && u.Op != OpStore) ||
									u.X.Kind != OpndReg || u.X.Reg != in.Dst {
									ok = false
									break
								}
								noff := int64(u.Offset) + delta
								if noff < -1<<31 || noff >= 1<<31 {
									ok = false
									break
								}
							}
							if !ok {
								break
							}
						}
					}
					if ok {
						// All uses are memory operations with in-range offsets;
						// rewrite them now and drop the address instruction.
						for _, b := range fn.Blocks {
							for j := range b.Instrs {
								u := &b.Instrs[j]
								if (u.Op == OpLoad || u.Op == OpStore) &&
									u.X.Kind == OpndReg && u.X.Reg == in.Dst {
									u.X = in.X
									u.Offset += int32(delta)
								}
							}
						}
						hasUses[in.Dst] = false
						folded++
						changed = true
						continue
					}
				}
				out = append(out, in)
			}
			blk.Instrs = out
		}
		if folded == 0 {
			break
		}
	}
	return changed
}

// foldTruncatingStores drops char/short sign/zero-extension chains whose only
// consumer is a 1- or 2-byte store: the store itself writes just the low byte(s).
func foldTruncatingStores(fn *Func) bool {
	uses := map[int]int{}
	for _, blk := range fn.Blocks {
		for i := range blk.Instrs {
			blk.Instrs[i].eachUseRO(func(op Operand) {
				if op.Kind == OpndReg {
					uses[op.Reg]++
				}
			})
		}
	}
	changed := false
	for _, blk := range fn.Blocks {
		defs := map[int]*Instr{}
		for i := range blk.Instrs {
			in := &blk.Instrs[i]
			if d, ok := in.writesVReg(); ok {
				defs[d] = in
			}
		}
		for i := range blk.Instrs {
			st := &blk.Instrs[i]
			if st.Op != OpStore || (st.Width != 1 && st.Width != 2) || st.Y.Kind != OpndReg {
				continue
			}
			yreg := st.Y.Reg
			if uses[yreg] != 1 {
				continue
			}
			d := defs[yreg]
			if d == nil {
				continue
			}
			bits := uint(8 * st.Width)
			mask := int32((uint32(1) << bits) - 1)
			if d.Op == OpAnd && d.Y.Kind == OpndImm && d.Y.Imm == mask {
				st.Y = d.X
				changed = true
				continue
			}
			if d.Op == OpAshr && d.Y.Kind == OpndImm && d.Y.Imm == int32(32-bits) && d.X.Kind == OpndReg {
				tmp := d.X.Reg
				if uses[tmp] == 1 {
					if sh := defs[tmp]; sh != nil && sh.Op == OpShl && sh.Y.Kind == OpndImm &&
						sh.Y.Imm == int32(32-bits) && sh.X.Kind == OpndReg {
						st.Y = sh.X
						changed = true
					}
				}
			}
		}
	}
	return changed
}

// foldNarrowExtends removes sign/zero-extension pairs around a value already
// constrained by a small constant mask:
//
//	(and x, mask) << k >> k  ==  (and x, mask)
//
// when mask keeps every possible value inside the non-negative range of the
// target narrow width (for arithmetic right shift) or inside its unsigned
// range (for logical right shift). This is common for promoted char/short
// values and avoids redundant sext.b/sext.h/zext.h instructions.
func foldNarrowExtends(fn *Func) bool {
	changed := false
	for _, blk := range fn.Blocks {
		defs := map[int]*Instr{}
		for i := range blk.Instrs {
			in := &blk.Instrs[i]
			if d, ok := in.writesVReg(); ok && d >= 0 {
				defs[d] = in
			}
		}
		for i := range blk.Instrs {
			in := &blk.Instrs[i]
			if (in.Op != OpAshr && in.Op != OpShr) || in.Y.Kind != OpndImm || in.X.Kind != OpndReg {
				continue
			}
			k := in.Y.Imm
			if k <= 0 || k >= 32 {
				continue
			}
			sh := defs[in.X.Reg]
			if sh == nil || sh.Op != OpShl || sh.X.Kind != OpndReg || sh.Y.Kind != OpndImm || sh.Y.Imm != k {
				continue
			}
			and := defs[sh.X.Reg]
			if and == nil || and.Op != OpAnd || and.X.Kind != OpndReg || and.Y.Kind != OpndImm {
				continue
			}
			mask := uint64(uint32(and.Y.Imm))
			width := uint(32 - k)
			var limit uint64
			if in.Op == OpAshr {
				// Keep the narrow value's sign bit clear.
				limit = uint64(1) << (width - 1)
			} else {
				limit = uint64(1) << width
			}
			if mask >= limit {
				continue
			}
			replaceUses(fn, in.Dst, regOp(and.Dst))
			changed = true
		}
	}
	return changed
}

// foldLoadExtensions folds narrow load sign/zero-extension idioms into the
// load's own extension mode:
//
//	lb/lh followed only by & 0xff/& 0xffff  -> lbu/lhu
//	lbu/lhu followed only by shl+sar sign-extension chain -> lb/lh
func foldLoadExtensions(fn *Func) bool {
	uses := map[int]int{}
	for _, blk := range fn.Blocks {
		for i := range blk.Instrs {
			blk.Instrs[i].eachUseRO(func(op Operand) {
				if op.Kind == OpndReg {
					uses[op.Reg]++
				}
			})
		}
	}
	changed := false
	for _, blk := range fn.Blocks {
		defs := map[int]*Instr{}
		for i := range blk.Instrs {
			in := &blk.Instrs[i]
			if d, ok := in.writesVReg(); ok {
				defs[d] = in
			}
		}
		for i := range blk.Instrs {
			in := &blk.Instrs[i]
			if in.Op != OpAnd || in.Y.Kind != OpndImm || in.X.Kind != OpndReg {
				continue
			}
			var wantWidth int
			switch in.Y.Imm {
			case 0xff:
				wantWidth = 1
			case 0xffff:
				wantWidth = 2
			default:
				continue
			}
			def := defs[in.X.Reg]
			if def == nil || def.Op != OpLoad || def.Width != wantWidth || def.Unsigned || uses[def.Dst] != 1 {
				continue
			}
			def.Unsigned = true
			replaceUses(fn, in.Dst, regOp(def.Dst))
			changed = true
		}
		for i := range blk.Instrs {
			in := &blk.Instrs[i]
			if in.Op != OpAshr || in.Y.Kind != OpndImm || in.X.Kind != OpndReg {
				continue
			}
			sh := in.Y.Imm
			if sh != 24 && sh != 16 {
				continue
			}
			wantWidth := 1
			if sh == 16 {
				wantWidth = 2
			}
			shl := defs[in.X.Reg]
			if shl == nil || shl.Op != OpShl || shl.Y.Kind != OpndImm || shl.Y.Imm != sh || shl.X.Kind != OpndReg {
				continue
			}
			def := defs[shl.X.Reg]
			if def == nil || def.Op != OpLoad || def.Width != wantWidth || !def.Unsigned {
				continue
			}
			if uses[def.Dst] != 1 || uses[shl.Dst] != 1 {
				continue
			}
			def.Unsigned = false
			replaceUses(fn, in.Dst, regOp(def.Dst))
			changed = true
		}
	}
	return changed
}

type cseKey struct {
	op       OpKind
	aKind    OperandKind
	aReg     int
	aImm     int32
	bKind    OperandKind
	bReg     int
	bImm     int32
	unsigned bool
	cond     CmpCond
	sym      string
	obj      int
	offset   int32
	width    int
	// Memory object class for OpLoad keys (0 unknown, 1 local, 2 global).
	memKind       uint8
	memObj        int
	memSym        string
	memOff        int32
	memOffUnknown bool
}

type ptrClass struct {
	kind       uint8
	obj        int
	sym        string
	off        int32
	offUnknown bool
}

const (
	ptrUnknown uint8 = 0
	ptrLocal   uint8 = 1
	ptrGlobal  uint8 = 2
)

// computePtrClasses tracks simple pointer provenance through addresses, copies,
// phis and constant pointer offsets. It is used only to prove that stores to
// one named object cannot alias loads from another; anything uncertain stays
// unknown and remains conservatively clobbered.
func computePtrClasses(fn *Func) []ptrClass {
	classes := make([]ptrClass, len(fn.VTypes))
	sameObj := func(a, b ptrClass) bool {
		return a.kind == b.kind && a.obj == b.obj && a.sym == b.sym
	}
	classOfOp := func(op Operand) ptrClass {
		if op.Kind == OpndReg && op.Reg >= 0 && op.Reg < len(classes) {
			return classes[op.Reg]
		}
		return ptrClass{}
	}
	for iter := 0; iter < 32; iter++ {
		changed := false
		for _, blk := range fn.Blocks {
			for i := range blk.Instrs {
				in := &blk.Instrs[i]
				d, ok := in.writesVReg()
				if !ok || d < 0 || classes[d].kind != ptrUnknown {
					continue
				}
				var c ptrClass
				got := false
				switch in.Op {
				case OpAddrLocal:
					c, got = ptrClass{kind: ptrLocal, obj: in.Var}, true
				case OpAddrGlobal:
					c, got = ptrClass{kind: ptrGlobal, sym: in.SymName}, true
				case OpMov:
					if in.X.Kind == OpndReg {
						c = classOfOp(in.X)
						got = c.kind != ptrUnknown
					}
				case OpAdd:
					cx, cy := classOfOp(in.X), classOfOp(in.Y)
					if cx.kind != ptrUnknown && cy.kind == ptrUnknown {
						c, got = cx, true
						if in.Y.Kind == OpndImm && !c.offUnknown {
							c.off += in.Y.Imm
						} else {
							c.offUnknown = true
						}
					} else if cy.kind != ptrUnknown && cx.kind == ptrUnknown {
						c, got = cy, true
						if in.X.Kind == OpndImm && !c.offUnknown {
							c.off += in.X.Imm
						} else {
							c.offUnknown = true
						}
					}
				case OpSub:
					cx, cy := classOfOp(in.X), classOfOp(in.Y)
					if cx.kind != ptrUnknown && cy.kind == ptrUnknown {
						c, got = cx, true
						if in.Y.Kind == OpndImm && !c.offUnknown {
							c.off -= in.Y.Imm
						} else {
							c.offUnknown = true
						}
					}
				case OpPhi:
					var first ptrClass
					have, good := false, true
					for _, a := range in.PhiArgs {
						if a.Value.Kind != OpndReg || a.Value.Reg == d {
							continue
						}
						ac := classOfOp(a.Value)
						if ac.kind == ptrUnknown {
							good = false
							break
						}
						if !have {
							first, have = ac, true
						} else if !sameObj(first, ac) {
							good = false
							break
						} else if first.offUnknown || ac.offUnknown || first.off != ac.off {
							first.offUnknown = true
						}
					}
					if good && have {
						c, got = first, true
					}
				}
				if got {
					classes[d] = c
					changed = true
				}
			}
		}
		if !changed {
			break
		}
	}
	return classes
}

func ptrClassesAliasMem(sc ptrClass, soff int32, sw int, lk cseKey) bool {
	lc := ptrClass{kind: lk.memKind, obj: lk.memObj, sym: lk.memSym,
		off: lk.memOff, offUnknown: lk.memOffUnknown}
	return ptrClassAliasRange(sc, soff, sw, lc, lk.offset, lk.width)
}

func ptrClassAliasRange(sc ptrClass, soff int32, sw int, lc ptrClass, loff int32, lw int) bool {
	if sc.kind == ptrUnknown || lc.kind == ptrUnknown {
		return true
	}
	if sc.kind != lc.kind {
		return false
	}
	if sc.kind == ptrLocal {
		if sc.obj != lc.obj {
			return false
		}
	} else if sc.sym != lc.sym {
		return false
	}
	if sc.offUnknown || lc.offUnknown {
		return true
	}
	ss := int64(sc.off) + int64(soff)
	ls := int64(lc.off) + int64(loff)
	return ss < ls+int64(lw) && ls < ss+int64(sw)
}

func pureCSEKey(in *Instr, subst map[int]int) (cseKey, bool) {
	_ = subst
	k := cseKey{unsigned: in.Unsigned, cond: in.Cond}
	if in.Op == OpCmp {
		// Compare results are cheap to materialize and fusing them with
		// branches is sensitive to their exact block placement; keep them out
		// of cross-block CSE.
		return k, false
	}
	switch in.Op {
	case OpAdd, OpSub, OpMul, OpDiv, OpMod, OpAnd, OpOr, OpXor, OpShl, OpShr, OpAshr, OpCmp:
		k.op = in.Op
		k.aKind, k.aReg, k.aImm = in.X.Kind, in.X.Reg, in.X.Imm
		k.bKind, k.bReg, k.bImm = in.Y.Kind, in.Y.Reg, in.Y.Imm
		return k, true
	case OpAddrGlobal, OpAddrFunc:
		k.op, k.sym = in.Op, in.SymName
		return k, true
	case OpAddrLocal:
		k.op, k.obj = in.Op, in.Var
		return k, true
	case OpLoad:
		k.op = OpLoad
		k.aKind, k.aReg, k.aImm = in.X.Kind, in.X.Reg, in.X.Imm
		k.offset = in.Offset
		k.width = in.Width
		if in.Width == 4 {
			k.unsigned = false
		}
		return k, true
	}
	return k, false
}

func resolveKeyKey(k *cseKey, subst map[int]int) {
	if subst == nil {
		return
	}
	if k.aKind == OpndReg {
		if r, ok := subst[k.aReg]; ok {
			k.aReg = r
		}
	}
	if k.bKind == OpndReg {
		if r, ok := subst[k.bReg]; ok {
			k.bReg = r
		}
	}
}

func isMemCSEKey(k cseKey) bool { return k.op == OpLoad }

// cseGlobal computes globally available pure expressions and loads across
// basic blocks (a forward must-availability dataflow). A value available on
// every incoming path replaces recomputation in dominated branches, which is
// common in short-circuit condition chains and struct field tests.
func cseGlobal(fn *Func) bool {
	nb := len(fn.Blocks)
	if nb < 2 {
		return false
	}
	preds, succs := buildCFG(fn)
	classes := computePtrClasses(fn)
	inState := make([]map[cseKey]Operand, nb)
	outState := make([]map[cseKey]Operand, nb)
	for b := 0; b < nb; b++ {
		inState[b] = map[cseKey]Operand{}
		outState[b] = map[cseKey]Operand{}
	}
	classOfReg := func(r int) ptrClass {
		if r >= 0 && r < len(classes) {
			return classes[r]
		}
		return ptrClass{}
	}
	transfer := func(b int, in map[cseKey]Operand) map[cseKey]Operand {
		cur := make(map[cseKey]Operand, len(in)+8)
		for k, v := range in {
			cur[k] = v
		}
		subst := map[int]int{}
		blk := fn.Blocks[b]
		killAllMem := func() {
			for k := range cur {
				if isMemCSEKey(k) {
					delete(cur, k)
				}
			}
		}
		killStoreMem := func(inI *Instr) {
			op := inI.X
			sc := ptrClass{}
			if op.Kind == OpndReg {
				r := op.Reg
				if rr, ok := subst[r]; ok {
					op.Reg = rr
				}
				sc = classOfReg(op.Reg)
			}
			sw := inI.Width
			if sw <= 0 {
				sw = 4
			}
			for k := range cur {
				if isMemCSEKey(k) && ptrClassesAliasMem(sc, inI.Offset, sw, k) {
					delete(cur, k)
				}
			}
			if inI.Width == 4 && op.Kind != OpndImm {
				val := inI.Y
				if val.Kind == OpndReg {
					if rr, ok := subst[val.Reg]; ok {
						val = regOp(rr)
					}
				}
				k := cseKey{op: OpLoad, aKind: op.Kind, aReg: op.Reg, aImm: op.Imm,
					offset: inI.Offset, width: 4, memKind: sc.kind, memObj: sc.obj, memSym: sc.sym,
					memOff: sc.off, memOffUnknown: sc.offUnknown}
				cur[k] = val
			}
		}
		for i := range blk.Instrs {
			inI := &blk.Instrs[i]
			switch inI.Op {
			case OpCall, OpCallIndirect, OpTailCall, OpMemcpy, OpMemset, OpStoreGlobal, OpArrayStore,
				OpPrintInt, OpPrintFix, OpPrintStr, OpStrLen, OpStrCmp, OpStrCpy, OpStrCat, OpAtoi, OpInlineAsm, OpNative:
				killAllMem()
			case OpStore:
				killStoreMem(inI)
			}
			k, ok := pureCSEKey(inI, nil)
			if !ok {
				continue
			}
			resolveKeyKey(&k, subst)
			if k.op == OpLoad {
				c := ptrClass{}
				if k.aKind == OpndReg {
					c = classOfReg(k.aReg)
				}
				k.memKind, k.memObj, k.memSym = c.kind, c.obj, c.sym
				k.memOff, k.memOffUnknown = c.off, c.offUnknown
			}
			if prev, exists := cur[k]; exists && inI.Dst >= 0 &&
				(prev.Kind != OpndReg || prev.Reg != inI.Dst) {
				if prev.Kind == OpndReg {
					subst[inI.Dst] = prev.Reg
				}
				continue
			}
			if inI.Dst >= 0 {
				cur[k] = regOp(inI.Dst)
			}
		}
		return cur
	}
	equalMaps := func(a, b map[cseKey]Operand) bool {
		if len(a) != len(b) {
			return false
		}
		for k, v := range a {
			if bv, ok := b[k]; !ok || bv != v {
				return false
			}
		}
		return true
	}
	computeIn := func(b int) map[cseKey]Operand {
		if b == fn.Entry || len(preds[b]) == 0 {
			return map[cseKey]Operand{}
		}
		merged := make(map[cseKey]Operand, len(outState[preds[b][0]]))
		for k, v := range outState[preds[b][0]] {
			merged[k] = v
		}
		for _, p := range preds[b][1:] {
			po := outState[p]
			for k, v := range merged {
				if pv, ok := po[k]; !ok || pv != v {
					delete(merged, k)
				}
			}
		}
		return merged
	}
	queue := make([]int, 0, nb)
	inQueue := make([]bool, nb)
	for b := 0; b < nb; b++ {
		queue = append(queue, b)
		inQueue[b] = true
	}
	for iter := 0; len(queue) > 0 && iter < 100000; iter++ {
		b := queue[0]
		queue = queue[1:]
		inQueue[b] = false
		merged := computeIn(b)
		inState[b] = merged
		out := transfer(b, merged)
		if !equalMaps(out, outState[b]) {
			outState[b] = out
			for _, s := range succs[b] {
				if s >= 0 && s < nb && !inQueue[s] {
					inQueue[s] = true
					queue = append(queue, s)
				}
			}
		}
	}
	// Apply the converged solution and collect all value replacements, then
	// rewrite uses in one linear pass (avoid O(n^2) per-replacement scans).
	replacements := map[int]Operand{}
	changed := false
	for b := 0; b < nb; b++ {
		cur := make(map[cseKey]Operand, len(inState[b])+8)
		for k, v := range inState[b] {
			cur[k] = v
		}
		subst := map[int]int{}
		blk := fn.Blocks[b]
		killAllMem := func() {
			for k := range cur {
				if isMemCSEKey(k) {
					delete(cur, k)
				}
			}
		}
		killStoreMem := func(inI *Instr) {
			op := inI.X
			sc := ptrClass{}
			if op.Kind == OpndReg {
				r := op.Reg
				if rr, ok := subst[r]; ok {
					op.Reg = rr
				}
				sc = classOfReg(op.Reg)
			}
			sw := inI.Width
			if sw <= 0 {
				sw = 4
			}
			for k := range cur {
				if isMemCSEKey(k) && ptrClassesAliasMem(sc, inI.Offset, sw, k) {
					delete(cur, k)
				}
			}
			if inI.Width == 4 && op.Kind != OpndImm {
				val := inI.Y
				if val.Kind == OpndReg {
					if rr, ok := subst[val.Reg]; ok {
						val = regOp(rr)
					}
				}
				k := cseKey{op: OpLoad, aKind: op.Kind, aReg: op.Reg, aImm: op.Imm,
					offset: inI.Offset, width: 4, memKind: sc.kind, memObj: sc.obj, memSym: sc.sym,
					memOff: sc.off, memOffUnknown: sc.offUnknown}
				cur[k] = val
			}
		}
		out := make([]Instr, 0, len(blk.Instrs))
		for i := range blk.Instrs {
			inI := blk.Instrs[i]
			switch inI.Op {
			case OpCall, OpCallIndirect, OpTailCall, OpMemcpy, OpMemset, OpStoreGlobal, OpArrayStore,
				OpPrintInt, OpPrintFix, OpPrintStr, OpStrLen, OpStrCmp, OpStrCpy, OpStrCat, OpAtoi, OpInlineAsm, OpNative:
				killAllMem()
			case OpStore:
				killStoreMem(&inI)
			}
			k, ok := pureCSEKey(&inI, nil)
			if ok {
				resolveKeyKey(&k, subst)
				if k.op == OpLoad {
					c := ptrClass{}
					if k.aKind == OpndReg {
						c = classOfReg(k.aReg)
					}
					k.memKind, k.memObj, k.memSym = c.kind, c.obj, c.sym
					k.memOff, k.memOffUnknown = c.off, c.offUnknown
				}
				if prev, exists := cur[k]; exists && inI.Dst >= 0 &&
					(prev.Kind != OpndReg || prev.Reg != inI.Dst) {
					if prev.Kind == OpndReg {
						subst[inI.Dst] = prev.Reg
					}
					replacements[inI.Dst] = prev
					changed = true
					continue
				}
				if inI.Dst >= 0 {
					cur[k] = regOp(inI.Dst)
				}
			}
			out = append(out, inI)
		}
		blk.Instrs = out
	}
	if changed {
		resolve := func(op Operand) Operand {
			for n := 0; n < 64 && op.Kind == OpndReg; n++ {
				nxt, ok := replacements[op.Reg]
				if !ok {
					return op
				}
				op = nxt
			}
			return op
		}
		for _, blk := range fn.Blocks {
			for i := range blk.Instrs {
				blk.Instrs[i].eachUse(func(op *Operand) {
					if op.Kind == OpndReg {
						if nv := resolve(*op); nv != *op {
							*op = nv
						}
					}
				})
			}
		}
	}
	return changed
}

// cseBlocks removes duplicate pure computations within a basic block. Only
// side-effect-free arithmetic/compare and constant address operations are
// eligible; loads are not (memory may change between them).
func cseBlocks(fn *Func) bool {
	changed := false
	for _, blk := range fn.Blocks {
		seen := map[cseKey]int{}
		out := make([]Instr, 0, len(blk.Instrs))
		for _, in := range blk.Instrs {
			eligible := false
			var key cseKey
			switch in.Op {
			case OpAdd, OpSub, OpMul, OpDiv, OpMod, OpAnd, OpOr, OpXor, OpShl, OpShr, OpAshr, OpCmp:
				eligible = true
				key = cseKey{op: in.Op, unsigned: in.Unsigned, cond: in.Cond}
				key.aKind, key.aReg, key.aImm = in.X.Kind, in.X.Reg, in.X.Imm
				key.bKind, key.bReg, key.bImm = in.Y.Kind, in.Y.Reg, in.Y.Imm
			case OpAddrGlobal:
				eligible = true
				key = cseKey{op: in.Op, sym: in.SymName}
			case OpAddrLocal:
				eligible = true
				key = cseKey{op: in.Op, obj: in.Var}
			}
			if !eligible {
				out = append(out, in)
				continue
			}
			if prev, ok := seen[key]; ok {
				replaceUses(fn, in.Dst, regOp(prev))
				// Also rewrite uses already placed in the current output slice.
				for i := range out {
					out[i].eachUse(func(op *Operand) {
						if op.Kind == OpndReg && op.Reg == in.Dst {
							*op = regOp(prev)
						}
					})
				}
				changed = true
				continue
			}
			seen[key] = in.Dst
			out = append(out, in)
		}
		blk.Instrs = out
	}
	return changed
}

type memKey struct {
	aKind    OperandKind
	aReg     int
	aImm     int32
	offset   int32
	width    int
	unsigned bool
}

// cseMemoryBlock removes repeated loads of the same address/offset within a
// basic block until an intervening store/call, and forwards a 4-byte store to
// a following load from the same address.
func cseMemoryBlock(fn *Func) bool {
	changed := false
	classes := computePtrClasses(fn)
	storeClass := func(op Operand) ptrClass {
		if op.Kind == OpndReg && op.Reg >= 0 && op.Reg < len(classes) {
			return classes[op.Reg]
		}
		return ptrClass{}
	}
	for _, blk := range fn.Blocks {
		known := map[memKey]Operand{}
		out := make([]Instr, 0, len(blk.Instrs))
		for _, in := range blk.Instrs {
			switch in.Op {
			case OpCall, OpCallIndirect, OpTailCall, OpMemcpy, OpMemset,
				OpPrintInt, OpPrintFix, OpPrintStr, OpStrLen, OpStrCmp, OpStrCpy, OpStrCat, OpAtoi, OpInlineAsm, OpNative:
				known = map[memKey]Operand{}
			case OpStore:
				sc := storeClass(in.X)
				for k := range known {
					lc := ptrClass{}
					if k.aKind == OpndReg && k.aReg >= 0 && k.aReg < len(classes) {
						lc = classes[k.aReg]
					}
					sw := in.Width
					if sw <= 0 {
						sw = 4
					}
					if ptrClassAliasRange(sc, in.Offset, sw, lc, k.offset, k.width) {
						delete(known, k)
					}
				}
				if in.Width == 4 && in.X.Kind != OpndImm {
					k := memKey{aKind: in.X.Kind, aReg: in.X.Reg, aImm: in.X.Imm,
						offset: in.Offset, width: 4}
					known[k] = in.Y
				}
			case OpLoad:
				u := in.Unsigned
				if in.Width == 4 {
					u = false
				}
				k := memKey{aKind: in.X.Kind, aReg: in.X.Reg, aImm: in.X.Imm,
					offset: in.Offset, width: in.Width, unsigned: u}
				if prev, ok := known[k]; ok {
					replaceUses(fn, in.Dst, prev)
					for i := range out {
						out[i].eachUse(func(op *Operand) {
							if op.Kind == OpndReg && op.Reg == in.Dst {
								*op = prev
							}
						})
					}
					changed = true
					continue
				}
				known[k] = regOp(in.Dst)
			}
			out = append(out, in)
		}
		blk.Instrs = out
	}
	return changed
}

// forwardGlobals forwards a known scalar global value from a StoreGlobal to
// later LoadGlobal instructions in the same basic block (SSA locals only; no
// pointers/aliases exist in this subset, and distinct globals occupy disjoint
// words). Calls conservatively clobber all globals.
func forwardGlobals(fn *Func) bool {
	changed := false
	for _, blk := range fn.Blocks {
		known := map[int]Operand{}
		out := make([]Instr, 0, len(blk.Instrs))
		for i := range blk.Instrs {
			in := blk.Instrs[i]
			switch in.Op {
			case OpLoadGlobal:
				if val, ok := known[in.Word]; ok {
					replaceUses(fn, in.Dst, val)
					replaceUsesInSlice(out, in.Dst, val)
					changed = true
					continue
				}
			case OpStoreGlobal:
				known[in.Word] = in.X
			case OpCall, OpCallIndirect, OpPrintInt, OpPrintFix, OpPrintStr, OpStrLen, OpStrCmp, OpStrCpy, OpStrCat, OpAtoi, OpInlineAsm, OpNative:
				known = map[int]Operand{}
			}
			out = append(out, in)
		}
		blk.Instrs = out
	}
	return changed
}

func replaceUsesIn(in *Instr, oldReg int, repl Operand) {
	in.eachUse(func(op *Operand) {
		if op.Kind == OpndReg && op.Reg == oldReg {
			*op = repl
		}
	})
}

func replaceUsesInSlice(instrs []Instr, oldReg int, repl Operand) {
	for i := range instrs {
		replaceUsesIn(&instrs[i], oldReg, repl)
	}
}

func replaceUses(fn *Func, oldReg int, repl Operand) {
	for _, blk := range fn.Blocks {
		for i := range blk.Instrs {
			replaceUsesIn(&blk.Instrs[i], oldReg, repl)
		}
	}
}

func isPureSSA(in *Instr) bool {
	switch in.Op {
	case OpMov, OpAdd, OpSub, OpMul, OpDiv, OpMod, OpAnd, OpOr, OpXor, OpShl, OpShr, OpAshr, OpCmp,
		OpLoadGlobal, OpArrayLoad, OpPhi, OpAddrGlobal, OpAddrLocal, OpAddrFunc, OpFMul, OpFDiv:
		return true
	}
	return false
}

func isBinaryOp(op OpKind) bool {
	switch op {
	case OpAdd, OpSub, OpMul, OpDiv, OpMod, OpAnd, OpOr, OpXor, OpShl, OpShr, OpAshr:
		return true
	}
	return false
}

// simplifyBinary returns a replacement operand (and ok=true) if the
// instruction can be replaced by an operand, or mutates the instruction
// (e.g. mul-by-power-of-two -> shl) and returns rewritten=true.
func simplifyBinary(in *Instr) (repl Operand, ok bool, rewritten bool) {
	if in.X.Kind == OpndImm && in.Y.Kind == OpndImm {
		if isBinaryOp(in.Op) {
			if r, okc := foldBinIR(in.Op, in.X.Imm, in.Y.Imm, in.Unsigned); okc {
				return immOp(r), true, false
			}
		}
		if in.Op == OpCmp {
			r := int32(0)
			if foldCmpIR(in.Cond, in.X.Imm, in.Y.Imm, in.Unsigned) {
				r = 1
			}
			return immOp(r), true, false
		}
	}
	if in.Op == OpCmp {
		if in.X.Kind == OpndReg && in.Y.Kind == OpndReg && in.X.Reg == in.Y.Reg {
			switch in.Cond {
			case CmpEq, CmpLe, CmpGe:
				return immOp(1), true, false
			case CmpNe, CmpLt, CmpGt:
				return immOp(0), true, false
			}
		}
		if in.X.Kind == OpndImm && in.Y.Kind != OpndImm {
			in.X, in.Y = in.Y, in.X
			in.Cond = flipCmp(in.Cond)
			return Operand{}, false, true
		}
		return Operand{}, false, false
	}
	if !isBinaryOp(in.Op) {
		return Operand{}, false, false
	}
	// canonicalize constants to the right for commutative ops
	switch in.Op {
	case OpAdd, OpMul, OpAnd, OpOr, OpXor:
		if in.X.Kind == OpndImm && in.Y.Kind != OpndImm {
			in.X, in.Y = in.Y, in.X
			rewritten = true
		}
	}
	if in.Y.Kind != OpndImm {
		return Operand{}, false, rewritten
	}
	c := in.Y.Imm
	switch in.Op {
	case OpAdd:
		if c == 0 {
			return in.X, true, false
		}
	case OpSub:
		if c == 0 {
			return in.X, true, false
		}
	case OpMul:
		if c == 0 {
			return immOp(0), true, false
		}
		if c == 1 {
			return in.X, true, false
		}
		if k, okp := isPowerOfTwo(c); okp && k > 0 {
			in.Op = OpShl
			in.Y = immOp(int32(k))
			in.Unsigned = false
			return Operand{}, false, true
		}
	case OpAnd:
		if c == 0 {
			return immOp(0), true, false
		}
		if c == -1 {
			return in.X, true, false
		}
	case OpOr:
		if c == 0 {
			return in.X, true, false
		}
		if c == -1 {
			return immOp(-1), true, false
		}
	case OpXor:
		if c == 0 {
			return in.X, true, false
		}
	case OpDiv:
		if c == 1 {
			return in.X, true, false
		}
		if in.Unsigned {
			if k, okp := isPowerOfTwo(c); okp {
				in.Op = OpShr
				in.Y = immOp(int32(k))
				in.Unsigned = false
				return Operand{}, false, true
			}
		}
	case OpMod:
		if in.Unsigned {
			if k, okp := isPowerOfTwo(c); okp {
				if k == 0 {
					return immOp(0), true, false
				}
				in.Op = OpAnd
				in.Y = immOp(c - 1)
				in.Unsigned = false
				return Operand{}, false, true
			}
		} else if c == 1 {
			return immOp(0), true, false
		}
	case OpShl, OpShr, OpAshr:
		k := int32(u32(c) & 31)
		if k == 0 {
			return in.X, true, false
		}
		in.Y = immOp(k)
		if k != c {
			return Operand{}, false, true
		}
	}
	return Operand{}, false, rewritten
}

func foldSimplify(fn *Func) bool {
	changed := false
	replaceInOut := func(out []Instr, old int, repl Operand) {
		replaceUses(fn, old, repl)
		replaceUsesInSlice(out, old, repl)
	}
	for b := 0; b < len(fn.Blocks); b++ {
		blk := fn.Blocks[b]
		out := make([]Instr, 0, len(blk.Instrs))
		cmpDef := map[int]Instr{}
		andDef := map[int]Instr{}
		for i := range blk.Instrs {
			in := blk.Instrs[i]
			switch in.Op {
			case OpMov:
				if in.X.Kind == OpndReg && in.X.Reg == in.Dst {
					// self move: nothing to do, but removing leaves dst
					// undefined; such a move should not be produced.
					changed = true
					continue
				}
				replaceInOut(out, in.Dst, in.X)
				changed = true
				continue
			case OpAdd, OpSub, OpMul, OpDiv, OpMod, OpAnd, OpOr, OpXor, OpShl, OpShr, OpAshr, OpCmp:
				// Fold (x cmp y) != 0 / == 0 when the comparison feeding it
				// was just materialized in this block. This removes the
				// seqz/snez pairs produced by ! and logical truthiness.
				if in.Op == OpCmp && in.X.Kind == OpndReg && in.Y.Kind == OpndImm && in.Y.Imm == 0 &&
					(in.Cond == CmpEq || in.Cond == CmpNe) {
					if inner, ok := cmpDef[in.X.Reg]; ok {
						cond := inner.Cond
						if in.Cond == CmpEq {
							cond = negateCmp(cond)
						}
						in = Instr{Op: OpCmp, Dst: in.Dst, Cond: cond, Unsigned: inner.Unsigned,
							X: inner.X, Y: inner.Y, Line: in.Line}
						changed = true
					}
				}
				if in.Op == OpAnd && in.Y.Kind == OpndImm && in.X.Kind == OpndReg {
					// A boolean result is already 0/1, so masking it with any
					// low-bit mask either preserves it or forces zero.
					if _, ok := cmpDef[in.X.Reg]; ok {
						if in.Y.Imm&1 != 0 {
							replaceInOut(out, in.Dst, in.X)
						} else {
							replaceInOut(out, in.Dst, immOp(0))
						}
						changed = true
						continue
					}
					if prev, ok := andDef[in.X.Reg]; ok && prev.Y.Kind == OpndImm {
						mask := in.Y.Imm & prev.Y.Imm
						if mask == prev.Y.Imm {
							in = Instr{Op: OpMov, Dst: in.Dst, X: regOp(prev.Dst), Line: in.Line}
						} else {
							in.X = prev.X
							in.Y = immOp(mask)
						}
						changed = true
					}
				}
				// Combine (x >= lo) & (x <= hi) into a single unsigned range
				// test (unsigned)(x - lo) <= (hi - lo), valid for 32-bit x
				// when 0 <= lo <= hi and the span fits in 31 bits. This is
				// the common ASCII digit/range check shape.
				if in.Op == OpAnd && in.X.Kind == OpndReg && in.Y.Kind == OpndReg {
					c1, ok1 := cmpDef[in.X.Reg]
					c2, ok2 := cmpDef[in.Y.Reg]
					if ok1 && ok2 && c1.Op == OpCmp && c2.Op == OpCmp &&
						c1.X == c2.X && c1.X.Kind == OpndReg && c1.Unsigned == c2.Unsigned &&
						c1.Y.Kind == OpndImm && c2.Y.Kind == OpndImm {
						ge, le := c1, c2
						if ge.Cond == CmpLe && le.Cond == CmpGe {
							ge, le = le, ge
						}
						if ge.Cond == CmpGe && le.Cond == CmpLe {
							lo, hi := int64(ge.Y.Imm), int64(le.Y.Imm)
							if lo >= 0 && hi >= lo && hi-lo <= 0x7fffffff {
								tmp := fn.newVReg(Type{Kind: TypeInt})
								out = append(out, Instr{
									Op: OpSub, Dst: tmp, X: ge.X, Y: immOp(int32(lo)), Line: in.Line,
								})
								in = Instr{
									Op: OpCmp, Dst: in.Dst, Cond: CmpLe, Unsigned: true,
									X: regOp(tmp), Y: immOp(int32(hi - lo)), Line: in.Line,
								}
								changed = true
							}
						}
					}
				}
				repl, ok, rewritten := simplifyBinary(&in)
				if ok {
					replaceInOut(out, in.Dst, repl)
					changed = true
					continue
				}
				if rewritten {
					changed = true
				}
				if in.Op == OpCmp {
					cmpDef[in.Dst] = in
				} else {
					delete(cmpDef, in.Dst)
				}
				if in.Op == OpAnd && in.Y.Kind == OpndImm {
					andDef[in.Dst] = in
				} else {
					delete(andDef, in.Dst)
				}
				out = append(out, in)
				continue
			case OpPhi:
				// trivial constant/self phi handling
				if len(in.PhiArgs) == 0 {
					replaceInOut(out, in.Dst, immOp(0))
					changed = true
					continue
				}
				if len(in.PhiArgs) == 1 {
					replaceInOut(out, in.Dst, in.PhiArgs[0].Value)
					changed = true
					continue
				}
				if in.PhiArgs[0].Value.Kind == OpndImm {
					allSame := true
					for _, a := range in.PhiArgs[1:] {
						if a.Value.Kind != OpndImm || a.Value.Imm != in.PhiArgs[0].Value.Imm {
							allSame = false
							break
						}
					}
					if allSame {
						replaceInOut(out, in.Dst, in.PhiArgs[0].Value)
						changed = true
						continue
					}
				}
				out = append(out, in)
				continue
			case OpBrCond:
				if in.X.Kind == OpndImm {
					target := in.Else
					if in.X.Imm != 0 {
						target = in.Then
					}
					out = append(out, Instr{Op: OpJmp, Then: target, Line: in.Line})
					changed = true
					continue
				}
				if in.Then == in.Else {
					out = append(out, Instr{Op: OpJmp, Then: in.Then, Line: in.Line})
					changed = true
					continue
				}
				out = append(out, in)
				continue
			default:
				out = append(out, in)
			}
		}
		blk.Instrs = out
	}
	return changed
}

// foldBoolSelect collapses a branch that only materializes a boolean 0/1 phi:
//
//	B: ...; br cond, T, F      B: ...; jmp M
//	T: jmp M              =>   M: ... (cond used in place of the phi)
//	F: jmp M
//	M: p = phi [T: 1], [F: 0]
//
// The condition must be known to produce exactly 0 or 1 (comparison or boolean
// operation), and T/F must have no other predecessors or uses, so p is exactly
// cond. The now-empty T/F blocks are removed by CFG cleanup. This turns ternary
// truth conversions such as "cond ? 1 : 0" into the comparison itself.
func foldBoolSelect(fn *Func) bool {
	nb := len(fn.Blocks)
	if nb < 3 {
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
	state := map[int]int{} // 1 visiting, 2 bool, 3 not-bool
	var isBool func(int) bool
	isBool = func(r int) bool {
		switch state[r] {
		case 2:
			return true
		case 1, 3:
			return false
		}
		in := defOf[r]
		if in == nil {
			state[r] = 3
			return false
		}
		state[r] = 1
		ok := false
		switch in.Op {
		case OpCmp:
			ok = true
		case OpMov:
			if in.X.Kind == OpndReg {
				ok = isBool(in.X.Reg)
			}
		case OpAnd:
			// x & 1 (and x & 0) are always boolean, even when x itself is
			// an arbitrary integer.
			if (in.X.Kind == OpndImm && (in.X.Imm == 0 || in.X.Imm == 1)) ||
				(in.Y.Kind == OpndImm && (in.Y.Imm == 0 || in.Y.Imm == 1)) {
				ok = true
				break
			}
			fallthrough
		case OpOr, OpXor:
			b := func(op Operand) bool {
				if op.Kind == OpndReg {
					return isBool(op.Reg)
				}
				return op.Kind == OpndImm && (op.Imm == 0 || op.Imm == 1)
			}
			ok = b(in.X) && b(in.Y)
		}
		if ok {
			state[r] = 2
		} else {
			state[r] = 3
		}
		return ok
	}
	preds, _ := buildCFG(fn)
	type match struct {
		bIdx, mIdx, phiIdx int
		cond               int
	}
	var matches []match
	for bi, blk := range fn.Blocks {
		if len(blk.Instrs) == 0 {
			continue
		}
		br := &blk.Instrs[len(blk.Instrs)-1]
		if br.Op != OpBrCond || br.X.Kind != OpndReg || !isBool(br.X.Reg) {
			continue
		}
		T, F := br.Then, br.Else
		if T == F || T < 0 || T >= nb || F < 0 || F >= nb || T == bi || F == bi {
			continue
		}
		if len(preds[T]) != 1 || preds[T][0] != bi || len(preds[F]) != 1 || preds[F][0] != bi {
			continue
		}
		tb, fb := fn.Blocks[T], fn.Blocks[F]
		if len(tb.Instrs) != 1 || len(fb.Instrs) != 1 {
			continue
		}
		tt, ft := &tb.Instrs[0], &fb.Instrs[0]
		if tt.Op != OpJmp || ft.Op != OpJmp || tt.Then != ft.Then {
			continue
		}
		M := tt.Then
		if M < 0 || M >= nb || M == T || M == F || M == bi {
			continue
		}
		if len(preds[M]) != 2 {
			continue
		}
		hasT, hasF := false, false
		for _, p := range preds[M] {
			if p == T {
				hasT = true
			}
			if p == F {
				hasF = true
			}
		}
		if !hasT || !hasF {
			continue
		}
		mb := fn.Blocks[M]
		phiIdx := -1
		otherPhi := false
		for i := range mb.Instrs {
			if mb.Instrs[i].Op == OpPhi {
				if phiIdx >= 0 {
					otherPhi = true
				}
				phiIdx = i
			}
		}
		if phiIdx < 0 || otherPhi {
			continue
		}
		phi := &mb.Instrs[phiIdx]
		if len(phi.PhiArgs) != 2 {
			continue
		}
		var tv, fv Operand
		haveT, haveF := false, false
		for _, a := range phi.PhiArgs {
			if a.Block == tb.ID {
				tv, haveT = a.Value, true
			} else if a.Block == fb.ID {
				fv, haveF = a.Value, true
			}
		}
		if !haveT || !haveF || tv.Kind != OpndImm || fv.Kind != OpndImm ||
			tv.Imm != 1 || fv.Imm != 0 {
			continue
		}
		matches = append(matches, match{bIdx: bi, mIdx: M, phiIdx: phiIdx, cond: br.X.Reg})
	}
	if len(matches) == 0 {
		// Also collapse a 1/0 phi even when the arms compute other values or
		// contain side effects: for a boolean condition the phi is exactly
		// the condition itself whenever the true arm passes 1 and the false
		// arm passes 0. Removing just this phi leaves the other arm values
		// and side effects untouched.
		type partial struct {
			blk  *Block
			dst  int
			cond int
		}
		var parts []partial
		for bi, blk := range fn.Blocks {
			if len(blk.Instrs) == 0 {
				continue
			}
			br := &blk.Instrs[len(blk.Instrs)-1]
			if br.Op != OpBrCond || br.X.Kind != OpndReg || !isBool(br.X.Reg) {
				continue
			}
			T, F := br.Then, br.Else
			if T == F || T < 0 || T >= nb || F < 0 || F >= nb || T == bi || F == bi {
				continue
			}
			if len(preds[T]) != 1 || preds[T][0] != bi || len(preds[F]) != 1 || preds[F][0] != bi {
				continue
			}
			tTerm := blockTerm(fn, T)
			fTerm := blockTerm(fn, F)
			if tTerm == nil || fTerm == nil || tTerm.Op != OpJmp || fTerm.Op != OpJmp ||
				tTerm.Then != fTerm.Then {
				continue
			}
			M := tTerm.Then
			if M < 0 || M >= nb || M == T || M == F || M == bi {
				continue
			}
			if len(preds[M]) != 2 {
				continue
			}
			mb := fn.Blocks[M]
			for pi := range mb.Instrs {
				phi := &mb.Instrs[pi]
				if phi.Op != OpPhi || len(phi.PhiArgs) != 2 {
					continue
				}
				var tv, fv Operand
				haveT, haveF := false, false
				for _, a := range phi.PhiArgs {
					if a.Block == fn.Blocks[T].ID {
						tv, haveT = a.Value, true
					} else if a.Block == fn.Blocks[F].ID {
						fv, haveF = a.Value, true
					}
				}
				if !haveT || !haveF || tv.Kind != OpndImm || fv.Kind != OpndImm ||
					tv.Imm != 1 || fv.Imm != 0 {
					continue
				}
				parts = append(parts, partial{blk: mb, dst: phi.Dst, cond: br.X.Reg})
			}
		}
		if len(parts) == 0 {
			return false
		}
		for _, m := range parts {
			replaceUses(fn, m.dst, regOp(m.cond))
			idx := -1
			for i := range m.blk.Instrs {
				if m.blk.Instrs[i].Op == OpPhi && m.blk.Instrs[i].Dst == m.dst {
					idx = i
					break
				}
			}
			if idx >= 0 {
				m.blk.Instrs = append(m.blk.Instrs[:idx], m.blk.Instrs[idx+1:]...)
			}
		}
		return true
	}
	for _, m := range matches {
		mb := fn.Blocks[m.mIdx]
		if m.phiIdx >= len(mb.Instrs) || mb.Instrs[m.phiIdx].Op != OpPhi {
			continue
		}
		phi := mb.Instrs[m.phiIdx]
		replaceUses(fn, phi.Dst, regOp(m.cond))
		mb.Instrs = append(mb.Instrs[:m.phiIdx], mb.Instrs[m.phiIdx+1:]...)
		blk := fn.Blocks[m.bIdx]
		last := len(blk.Instrs) - 1
		line := blk.Instrs[last].Line
		blk.Instrs[last] = Instr{Op: OpJmp, Then: m.mIdx, Line: line}
	}
	return true
}

// threadPhiBranches redirects edges through a merge block that only selects a
// branch condition with one phi:
//
//	P1: ...; jmp M          P1: br v1, T, E   (or jmp T/E when v1 is const)
//	P2: ...; jmp M     =>   P2: br v2, T, E
//	M:  c = phi [P1:v1],[P2:v2]; br c, T, E
//
// Short-circuit && / || and ternaries produce this shape during lowering. It
// lets the backend fuse each compare with its branch and removes boolean
// materialization through the phi.
func threadPhiBranches(fn *Func) bool {
	preds, _ := buildCFG(fn)
	uses := map[int]int{}
	for _, blk := range fn.Blocks {
		for i := range blk.Instrs {
			blk.Instrs[i].eachUseRO(func(op Operand) {
				if op.Kind == OpndReg {
					uses[op.Reg]++
				}
			})
		}
	}
	changed := false
	for m := 0; m < len(fn.Blocks); m++ {
		if m == fn.Entry {
			continue
		}
		mb := fn.Blocks[m]
		if len(mb.Instrs) != 2 || mb.Instrs[0].Op != OpPhi || mb.Instrs[1].Op != OpBrCond {
			continue
		}
		phi := &mb.Instrs[0]
		br := &mb.Instrs[1]
		if br.X.Kind != OpndReg || br.X.Reg != phi.Dst || br.Then == br.Else || uses[phi.Dst] != 1 {
			continue
		}
		targets := [2]int{br.Then, br.Else}
		if targets[0] == m || targets[1] == m {
			continue
		}
		ps := preds[m]
		if len(ps) < 2 {
			continue
		}
		byPred := make(map[int]Operand, len(phi.PhiArgs))
		for _, a := range phi.PhiArgs {
			byPred[a.Block] = a.Value
		}
		type edgeFlow struct {
			pred int
			val  Operand
		}
		flows := [2][]edgeFlow{}
		ok := true
		for _, p := range ps {
			if p < 0 || p >= len(fn.Blocks) || p == m {
				ok = false
				break
			}
			pt := blockTerm(fn, p)
			if pt == nil || pt.Op != OpJmp || pt.Then != m {
				ok = false
				break
			}
			val, exists := byPred[fn.Blocks[p].ID]
			if !exists {
				ok = false
				break
			}
			if val.Kind == OpndImm {
				idx := 1
				if val.Imm != 0 {
					idx = 0
				}
				flows[idx] = append(flows[idx], edgeFlow{pred: fn.Blocks[p].ID, val: val})
			} else {
				flows[0] = append(flows[0], edgeFlow{pred: fn.Blocks[p].ID, val: val})
				flows[1] = append(flows[1], edgeFlow{pred: fn.Blocks[p].ID, val: val})
			}
		}
		if !ok {
			continue
		}
		// Rewrite the predecessor terminators.
		for _, p := range ps {
			pt := blockTerm(fn, p)
			val := byPred[fn.Blocks[p].ID]
			if val.Kind == OpndImm {
				dst := targets[1]
				if val.Imm != 0 {
					dst = targets[0]
				}
				pt.Then = dst
			} else {
				*pt = Instr{Op: OpBrCond, X: val, Then: targets[0], Else: targets[1], Line: pt.Line}
			}
		}
		// Replicate the merge block's phi arguments in each target.
		mid := mb.ID
		for ti, tgt := range targets {
			if tgt < 0 || tgt >= len(fn.Blocks) {
				continue
			}
			tb := fn.Blocks[tgt]
			for pi := range tb.Instrs {
				p2 := &tb.Instrs[pi]
				if p2.Op != OpPhi {
					break
				}
				var valM Operand
				found := false
				kept := p2.PhiArgs[:0]
				for _, a := range p2.PhiArgs {
					if a.Block == mid {
						valM = a.Value
						found = true
						continue
					}
					kept = append(kept, a)
				}
				if !found {
					p2.PhiArgs = kept
					continue
				}
				p2.PhiArgs = kept
				for _, f := range flows[ti] {
					p2.PhiArgs = append(p2.PhiArgs, PhiArg{Block: f.pred, Value: valM})
				}
			}
		}
		changed = true
		break // rebuild CFG before next rewrite
	}
	return changed
}

// canonicalReturnBlockKey builds a textual fingerprint of a block that ends
// in Ret/TailCall, replacing locally defined vregs with positional numbers.
// Returns ok=false for blocks with phis or other terminators.
func canonicalReturnBlockKey(fn *Func, blk *Block) (string, bool) {
	if len(blk.Instrs) == 0 || blk.Instrs[0].Op == OpPhi {
		return "", false
	}
	last := blk.Instrs[len(blk.Instrs)-1]
	if last.Op != OpRet && last.Op != OpTailCall && last.Op != OpJmp {
		return "", false
	}
	local := map[int]int{}
	next := 0
	var b strings.Builder
	opnd := func(o Operand, isImm bool) string {
		if o.Kind == OpndReg {
			if v, ok := local[o.Reg]; ok {
				return fmt.Sprintf("r%d", v)
			}
			return fmt.Sprintf("R%d", o.Reg)
		}
		if isImm {
			return fmt.Sprintf("#%d", o.Imm)
		}
		return fmt.Sprintf("#%d", o.Imm)
	}
	for i := range blk.Instrs {
		in := &blk.Instrs[i]
		if d, ok := in.writesVReg(); ok {
			if _, exists := local[d]; !exists {
				local[d] = next
				next++
			}
		}
		// Register whatever this instruction defines before formatting uses
		// so a self-referential source cannot be confused with an outer value.
		fmt.Fprintf(&b, "%d|%v|%v|%s|%s|%v|%d|%d|%d|%d|%s|%d|%s|%v|%d|",
			in.Op, in.Unsigned, in.Cond, opnd(in.X, false), opnd(in.Y, false),
			in.HasVal, in.Word, in.Len, in.Offset, in.Width, in.SymName, in.Len,
			in.FuncName, in.SwitchVals, in.Then)
		for _, a := range in.Args {
			b.WriteString(opnd(a, false))
			b.WriteByte(',')
		}
		b.WriteByte(';')
	}
	return b.String(), true
}

func blockLocalDefs(blk *Block) []int {
	var defs []int
	for i := range blk.Instrs {
		if d, ok := blk.Instrs[i].writesVReg(); ok {
			defs = append(defs, d)
		}
	}
	return defs
}

func remapDropBlockEdges(fn *Func, skip int, dropID, keepID int) {
	for pi, pb := range fn.Blocks {
		if pi == skip {
			continue
		}
		for ii := range pb.Instrs {
			in := &pb.Instrs[ii]
			switch in.Op {
			case OpJmp:
				if in.Then == dropID {
					in.Then = keepID
				}
			case OpBrCond, OpSwitch:
				if in.Then == dropID {
					in.Then = keepID
				}
				if in.Else == dropID {
					in.Else = keepID
				}
				for j := range in.SwitchTargets {
					if in.SwitchTargets[j] == dropID {
						in.SwitchTargets[j] = keepID
					}
				}
			}
		}
	}
}

// mergeIdenticalReturnBlocks merges duplicate return/tailcall/jump blocks
// (common in switch statements where many cases produce the same result).
// Return blocks have no successors so incoming edges are simply redirected.
// Jump blocks can merge when their common successor's phis agree after
// mapping each block's local SSA definitions positionally.
func mergeIdenticalReturnBlocks(fn *Func) bool {
	seen := map[string]int{}
	for bi, blk := range fn.Blocks {
		if bi == fn.Entry {
			continue
		}
		key, ok := canonicalReturnBlockKey(fn, blk)
		if !ok {
			continue
		}
		keep, exists := seen[key]
		if !exists {
			seen[key] = bi
			continue
		}
		keepBlk := fn.Blocks[keep]
		keepID, dropID := keepBlk.ID, blk.ID
		if keepID == dropID {
			continue
		}
		last := blk.Instrs[len(blk.Instrs)-1]
		if last.Op == OpJmp {
			target := last.Then
			if target == keepID || target == dropID || target < 0 {
				continue
			}
			var tb *Block
			for _, b := range fn.Blocks {
				if b.ID == target {
					tb = b
					break
				}
			}
			if tb == nil {
				continue
			}
			defsA, defsB := blockLocalDefs(keepBlk), blockLocalDefs(blk)
			if len(defsA) != len(defsB) {
				continue
			}
			remap := map[int]int{}
			for i := range defsA {
				remap[defsB[i]] = defsA[i]
			}
			mapOp := func(o Operand) Operand {
				if o.Kind == OpndReg {
					if v, ok := remap[o.Reg]; ok {
						return regOp(v)
					}
				}
				return o
			}
			phis := make([]*Instr, 0, 4)
			ok := true
			for i := range tb.Instrs {
				phi := &tb.Instrs[i]
				if phi.Op != OpPhi {
					break
				}
				var hasA, hasB bool
				var valA, valB Operand
				for _, a := range phi.PhiArgs {
					if a.Block == keepID {
						hasA, valA = true, a.Value
					}
					if a.Block == dropID {
						hasB, valB = true, a.Value
					}
				}
				if !hasB {
					continue
				}
				if !hasA || valA != mapOp(valB) {
					ok = false
					break
				}
				phis = append(phis, phi)
			}
			if !ok {
				continue
			}
			// Drop the duplicate predecessor's phi argument.
			for i := range tb.Instrs {
				phi := &tb.Instrs[i]
				if phi.Op != OpPhi {
					break
				}
				out := phi.PhiArgs[:0]
				for _, a := range phi.PhiArgs {
					if a.Block == dropID {
						continue
					}
					out = append(out, a)
				}
				phi.PhiArgs = out
			}
			remapDropBlockEdges(fn, bi, dropID, keepID)
			return true
		}
		remapDropBlockEdges(fn, bi, dropID, keepID)
		return true
	}
	return false
}

// cleanupCFG removes unreachable blocks, normalizes phi predecessor lists and
// merges linear blocks (A ends in Jmp B; B has exactly one predecessor A).
// Merging exposes straight-line code to constant/global forwarding and removes
// the jump chains created by branch folding and inlining.
func cleanupCFG(fn *Func) bool {
	changed := false
	for iter := 0; iter < 400; iter++ {
		iterChanged := false
		if removeUnreachable(fn) {
			iterChanged = true
		}
		if mergeIdenticalReturnBlocks(fn) {
			iterChanged = true
		}
		preds, _ := buildCFG(fn)
		// Drop stale phi arguments and detect changes in phi operand lists.
		for b, blk := range fn.Blocks {
			for i := range blk.Instrs {
				phi := &blk.Instrs[i]
				if phi.Op != OpPhi {
					break
				}
				byPred := make(map[int]Operand, len(phi.PhiArgs))
				for _, a := range phi.PhiArgs {
					byPred[a.Block] = a.Value
				}
				out := make([]PhiArg, 0, len(preds[b]))
				for _, p := range preds[b] {
					if v, ok := byPred[p]; ok {
						out = append(out, PhiArg{Block: p, Value: v})
					} else {
						out = append(out, PhiArg{Block: p, Value: immOp(0)})
						iterChanged = true
					}
				}
				if len(out) != len(phi.PhiArgs) {
					phi.PhiArgs = out
					iterChanged = true
				} else {
					for i2 := range out {
						if out[i2] != phi.PhiArgs[i2] {
							phi.PhiArgs = out
							iterChanged = true
							break
						}
					}
				}
			}
		}
		merged := false
		for a := 0; a < len(fn.Blocks) && !merged; a++ {
			blk := fn.Blocks[a]
			if len(blk.Instrs) == 0 {
				continue
			}
			term := blk.Instrs[len(blk.Instrs)-1]
			if term.Op != OpJmp {
				continue
			}
			b := term.Then
			if b == a || b == fn.Entry || b < 0 || b >= len(fn.Blocks) {
				continue
			}
			if len(preds[b]) != 1 || preds[b][0] != a {
				continue
			}
			bblk := fn.Blocks[b]
			nphi := 0
			for nphi < len(bblk.Instrs) && bblk.Instrs[nphi].Op == OpPhi {
				nphi++
			}
			// Single predecessor: every phi in b is just an alias of its one
			// incoming value.
			for i := 0; i < nphi; i++ {
				phi := &bblk.Instrs[i]
				var val Operand
				if len(phi.PhiArgs) > 0 {
					val = phi.PhiArgs[0].Value
				} else {
					val = immOp(0)
				}
				replaceUses(fn, phi.Dst, val)
			}
			// Successors of b now get their incoming edge from a.
			bt := blockTerm(fn, b)
			var bsucc []int
			if bt != nil {
				switch bt.Op {
				case OpJmp:
					bsucc = []int{bt.Then}
				case OpBrCond:
					bsucc = append(bsucc, bt.Then)
					if bt.Else != bt.Then {
						bsucc = append(bsucc, bt.Else)
					}
				}
			}
			for _, s := range bsucc {
				if s < 0 || s >= len(fn.Blocks) {
					continue
				}
				sb := fn.Blocks[s]
				for i := range sb.Instrs {
					phi := &sb.Instrs[i]
					if phi.Op != OpPhi {
						break
					}
					for j := range phi.PhiArgs {
						if phi.PhiArgs[j].Block == bblk.ID {
							phi.PhiArgs[j].Block = blk.ID
						}
					}
				}
			}
			head := make([]Instr, 0, len(blk.Instrs)-1+len(bblk.Instrs)-nphi)
			head = append(head, blk.Instrs[:len(blk.Instrs)-1]...)
			head = append(head, bblk.Instrs[nphi:]...)
			blk.Instrs = head
			merged = true
			iterChanged = true
		}
		if merged {
			changed = true
			continue
		}
		if iterChanged {
			changed = true
			continue
		}
		break
	}
	return changed
}

// stripDeadCallResults drops the destination of call instructions whose
// result has no uses. Calls with side effects stay, but the backend no longer
// emits a result move/spill into an unused register.
func stripDeadCallResults(fn *Func) bool {
	uses := map[int]int{}
	for _, blk := range fn.Blocks {
		for i := range blk.Instrs {
			blk.Instrs[i].eachUseRO(func(op Operand) {
				if op.Kind == OpndReg {
					uses[op.Reg]++
				}
			})
		}
	}
	changed := false
	for _, blk := range fn.Blocks {
		for i := range blk.Instrs {
			in := &blk.Instrs[i]
			if (in.Op == OpCall || in.Op == OpCallIndirect) && in.Dst >= 0 && uses[in.Dst] == 0 {
				in.Dst = -1
				changed = true
			}
		}
	}
	return changed
}

func dce(fn *Func) bool {
	defs := map[int]*Instr{}
	for _, blk := range fn.Blocks {
		for i := range blk.Instrs {
			in := &blk.Instrs[i]
			if d, ok := in.writesVReg(); ok && d >= 0 {
				defs[d] = in
			}
		}
	}
	// Mark pure instructions reachable backward from any non-pure
	// instruction (memory op, call, terminator, ...). A worklist on defining
	// instructions also drops dead cycles such as an unused loop induction
	// phi plus its self-feeding increment, which a use-count sweep cannot see.
	live := map[*Instr]bool{}
	var queue []int
	markUses := func(in *Instr) {
		in.eachUseRO(func(op Operand) {
			if op.Kind == OpndReg && op.Reg >= 0 {
				queue = append(queue, op.Reg)
			}
		})
	}
	for _, blk := range fn.Blocks {
		for i := range blk.Instrs {
			in := &blk.Instrs[i]
			if !isPureSSA(in) {
				markUses(in)
			}
		}
	}
	for len(queue) > 0 {
		r := queue[len(queue)-1]
		queue = queue[:len(queue)-1]
		in := defs[r]
		if in == nil || live[in] {
			continue
		}
		live[in] = true
		markUses(in)
	}
	changed := false
	for _, blk := range fn.Blocks {
		out := make([]Instr, 0, len(blk.Instrs))
		for i := range blk.Instrs {
			in := &blk.Instrs[i]
			if isPureSSA(in) {
				if d, ok := in.writesVReg(); ok && d >= 0 && !live[in] {
					changed = true
					continue
				}
			}
			out = append(out, *in)
		}
		blk.Instrs = out
	}
	return changed
}

// dseDeadLocalStores removes stores to non-escaping stack objects that have no
// remaining direct loads. This commonly cleans up local aggregate temporaries
// after all their field loads have been forwarded to the stored values.
func dseDeadLocalStores(fn *Func) bool {
	addrRegs := map[int]bool{}
	for _, blk := range fn.Blocks {
		for i := range blk.Instrs {
			in := &blk.Instrs[i]
			if in.Op == OpAddrLocal && in.Dst >= 0 {
				addrRegs[in.Dst] = true
			}
		}
	}
	if len(addrRegs) == 0 {
		return false
	}
	live := map[int]bool{}
	escaped := map[int]bool{}
	type storeSite struct{ reg int }
	var sites []storeSite
	for _, blk := range fn.Blocks {
		for i := range blk.Instrs {
			in := &blk.Instrs[i]
			switch in.Op {
			case OpLoad:
				if in.X.Kind == OpndReg && addrRegs[in.X.Reg] {
					live[in.X.Reg] = true
				}
			case OpStore:
				if in.X.Kind == OpndReg && addrRegs[in.X.Reg] {
					sites = append(sites, storeSite{in.X.Reg})
					if in.Y.Kind == OpndReg && addrRegs[in.Y.Reg] {
						escaped[in.Y.Reg] = true
					}
				} else {
					in.eachUseRO(func(op Operand) {
						if op.Kind == OpndReg && addrRegs[op.Reg] {
							escaped[op.Reg] = true
						}
					})
				}
			default:
				in.eachUseRO(func(op Operand) {
					if op.Kind == OpndReg && addrRegs[op.Reg] {
						escaped[op.Reg] = true
					}
				})
			}
		}
	}
	deadReg := map[int]bool{}
	for _, s := range sites {
		if !live[s.reg] && !escaped[s.reg] {
			deadReg[s.reg] = true
		}
	}
	if len(deadReg) == 0 {
		return false
	}
	for _, blk := range fn.Blocks {
		out := blk.Instrs[:0]
		for _, in := range blk.Instrs {
			if in.Op == OpStore && in.X.Kind == OpndReg && deadReg[in.X.Reg] {
				continue
			}
			out = append(out, in)
		}
		blk.Instrs = out
	}
	return true
}

// dseGlobals removes StoreGlobal instructions that are overwritten by a later
// store to the same scalar word in the same basic block, with no intervening
// read of that word, call, or tail call.
func dseGlobals(fn *Func) bool {
	changed := false
	for _, blk := range fn.Blocks {
		live := map[int]bool{}
		rev := make([]Instr, 0, len(blk.Instrs))
		for i := len(blk.Instrs) - 1; i >= 0; i-- {
			in := blk.Instrs[i]
			switch in.Op {
			case OpStoreGlobal:
				if live[in.Word] {
					changed = true
					continue
				}
				live[in.Word] = true
			case OpLoadGlobal:
				delete(live, in.Word)
			case OpCall, OpCallIndirect, OpTailCall, OpPrintInt, OpPrintFix, OpPrintStr, OpStrCpy, OpStrCat, OpInlineAsm, OpNative:
				live = map[int]bool{}
			}
			rev = append(rev, in)
		}
		for i, j := 0, len(rev)-1; i < j; i, j = i+1, j-1 {
			rev[i], rev[j] = rev[j], rev[i]
		}
		blk.Instrs = rev
	}
	return changed
}

func copyConstState(in map[int]int32) map[int]int32 {
	out := make(map[int]int32, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

// propagateGlobalConsts is a small forward must-constant dataflow over the
// CFG. If every path reaching a block gives a scalar global word the same
// immediate constant, LoadGlobal can be replaced by that immediate. Calls
// clear all knowledge; non-immediate stores forget that word.
func propagateGlobalConsts(fn *Func) bool {
	n := len(fn.Blocks)
	if n == 0 {
		return false
	}
	_, succs := buildCFG(fn)
	inSet := make([]bool, n)
	inMap := make([]map[int]int32, n)
	transfer := func(b int, st map[int]int32) map[int]int32 {
		out := copyConstState(st)
		for i := range fn.Blocks[b].Instrs {
			in := &fn.Blocks[b].Instrs[i]
			switch in.Op {
			case OpStoreGlobal:
				if in.X.Kind == OpndImm {
					out[in.Word] = in.X.Imm
				} else {
					delete(out, in.Word)
				}
			case OpCall, OpCallIndirect, OpTailCall, OpPrintInt, OpPrintFix, OpPrintStr, OpStrCpy, OpStrCat, OpInlineAsm, OpNative:
				out = map[int]int32{}
			}
		}
		return out
	}
	entry := fn.Entry
	if entry < 0 || entry >= n {
		return false
	}
	inSet[entry] = true
	inMap[entry] = map[int]int32{}
	queue := []int{entry}
	inQueue := make([]bool, n)
	inQueue[entry] = true
	for len(queue) > 0 {
		b := queue[0]
		queue = queue[1:]
		inQueue[b] = false
		out := transfer(b, inMap[b])
		for _, s := range succs[b] {
			if s < 0 || s >= n {
				continue
			}
			push := false
			if !inSet[s] {
				inSet[s] = true
				inMap[s] = copyConstState(out)
				push = true
			} else {
				nm := map[int]int32{}
				for w, v := range inMap[s] {
					if ov, ok := out[w]; ok && ov == v {
						nm[w] = v
					}
				}
				if len(nm) != len(inMap[s]) {
					inMap[s] = nm
					push = true
				}
			}
			if push && !inQueue[s] {
				inQueue[s] = true
				queue = append(queue, s)
			}
		}
	}
	changed := false
	for b := range fn.Blocks {
		st := map[int]int32{}
		if inSet[b] {
			st = copyConstState(inMap[b])
		}
		blk := fn.Blocks[b]
		out := make([]Instr, 0, len(blk.Instrs))
		for i := range blk.Instrs {
			in := blk.Instrs[i]
			switch in.Op {
			case OpLoadGlobal:
				if c, ok := st[in.Word]; ok {
					repl := immOp(c)
					replaceUses(fn, in.Dst, repl)
					replaceUsesInSlice(out, in.Dst, repl)
					changed = true
					continue
				}
			case OpStoreGlobal:
				if in.X.Kind == OpndImm {
					st[in.Word] = in.X.Imm
				} else {
					delete(st, in.Word)
				}
			case OpCall, OpCallIndirect, OpTailCall, OpPrintInt, OpPrintFix, OpPrintStr, OpStrCpy, OpStrCat, OpInlineAsm, OpNative:
				st = map[int]int32{}
			}
			out = append(out, in)
		}
		blk.Instrs = out
	}
	return changed
}

// tailCallOpt turns a final "call f(...); return result" block into a tail
// call terminator. It runs after all inlining (an inlined callee containing a
// tail call cannot simply return into the caller's continuation).
func tailCallOpt(fn *Func) {
	for _, blk := range fn.Blocks {
		n := len(blk.Instrs)
		if n < 2 {
			continue
		}
		call := &blk.Instrs[n-2]
		ret := &blk.Instrs[n-1]
		if call.Op != OpCall || ret.Op != OpRet {
			continue
		}
		tail := false
		if ret.HasVal && call.Dst >= 0 && ret.X.Kind == OpndReg && ret.X.Reg == call.Dst && fn.RetType.Kind == TypeInt {
			tail = true
		}
		if !ret.HasVal && call.Dst < 0 {
			tail = true
		}
		if !tail {
			continue
		}
		blk.Instrs = append(blk.Instrs[:n-2], Instr{
			Op: OpTailCall, FuncName: call.FuncName, Args: call.Args, Line: call.Line,
		})
	}
}

// markNoReturnCalls turns calls to noreturn functions (exit and helpers that
// unconditionally tail-call one) into terminal tail calls and drops the
// unreachable fallthrough. The frame is preserved so arguments that point at
// caller locals remain valid.
func markNoReturnCalls(m *Module) {
	noreturn := map[string]bool{"exit": true, "abort": true, "_exit": true, "__assert_fail": true}
	for pass := 0; pass < 8; pass++ {
		changed := false
		for _, fn := range m.Funcs {
			if noreturn[fn.Name] {
				continue
			}
			hasRet, hasTail, allNoReturn := false, false, true
			for _, blk := range fn.Blocks {
				for i := range blk.Instrs {
					in := &blk.Instrs[i]
					switch in.Op {
					case OpRet:
						hasRet = true
					case OpTailCall:
						hasTail = true
						if !noreturn[in.FuncName] {
							allNoReturn = false
						}
					}
				}
			}
			if !hasRet && hasTail && allNoReturn {
				noreturn[fn.Name] = true
				changed = true
			}
		}
		if !changed {
			break
		}
	}
	var touched []*Func
	for _, fn := range m.Funcs {
		mod := false
		for _, blk := range fn.Blocks {
			for i := range blk.Instrs {
				in := &blk.Instrs[i]
				if (in.Op == OpCall || in.Op == OpTailCall) && noreturn[in.FuncName] {
					blk.Instrs = append(blk.Instrs[:i], Instr{
						Op: OpTailCall, FuncName: in.FuncName, Args: in.Args, Line: in.Line, NoReturn: true,
					})
					mod = true
					break
				}
			}
		}
		if mod {
			touched = append(touched, fn)
		}
	}
	for _, fn := range touched {
		optimize(fn)
	}
}

// foldPureLoops evaluates deterministic pure loops to constants. Each
// successful fold is followed by optimization so loop-carried values become
// constants for later loops and surrounding code.
func foldPureLoops(m *Module) {
	for pass := 0; pass < 64; pass++ {
		changed := false
		for _, fn := range m.Funcs {
			if evalOnePureLoop(fn) {
				optimize(fn)
				changed = true
			}
		}
		if !changed {
			break
		}
	}
}

// optimizeModule runs SSA promotion, optimization and small-function inlining
// on all functions. Inlining is followed by another optimization sweep so
// constants exposed by inlining can fold away (including through scalar
// globals in a basic block).
// pruneUnreachableFunctions removes defined functions that are not reachable
// through direct calls, function-address references, or global relocations
// from main.
func pruneUnreachableFunctions(m *Module) {
	if m.Entry < 0 || m.Entry >= len(m.Funcs) {
		return
	}
	entryName := m.Funcs[m.Entry].Name
	reach := map[string]bool{}
	var visit func(name string)
	visit = func(name string) {
		if reach[name] {
			return
		}
		reach[name] = true
		idx, ok := m.FuncIndex[name]
		if !ok || idx < 0 || idx >= len(m.Funcs) {
			return
		}
		for _, blk := range m.Funcs[idx].Blocks {
			for i := range blk.Instrs {
				in := &blk.Instrs[i]
				if in.Op == OpCall || in.Op == OpTailCall {
					visit(in.FuncName)
				}
				if in.Op == OpAddrFunc {
					visit(in.SymName)
				}
			}
		}
	}
	// Functions referenced only from global pointer initializers are roots.
	for _, g := range m.Globals {
		for _, rel := range g.Relocs {
			if _, ok := m.FuncIndex[rel.Sym]; ok {
				visit(rel.Sym)
			}
		}
	}
	// Raw file-scope assembly may call C helpers by symbol name.
	for _, raw := range m.TopAsm {
		for name := range m.FuncIndex {
			if strings.Contains(raw, name) {
				visit(name)
			}
		}
	}
	visit(entryName)
	out := make([]*Func, 0, len(m.Funcs))
	newIndex := map[string]int{}
	for _, fn := range m.Funcs {
		if !reach[fn.Name] {
			continue
		}
		newIndex[fn.Name] = len(out)
		out = append(out, fn)
	}
	m.Funcs = out
	m.FuncIndex = newIndex
	m.Entry = newIndex[entryName]
}

// cacheGlobalBaseAddresses hoists the base address of the most heavily used
// non-fused global symbols into entry-block virtual registers. Direct scalar
// loads/stores are already fused to tp-relative/absolute accesses by the
// backend, so only address computations that feed arithmetic (arrays, structs)
// are counted.
func cacheGlobalBaseAddresses(fn *Func, maxCache, minUses int) {
	if len(fn.Blocks) == 0 || fn.Entry < 0 || fn.Entry >= len(fn.Blocks) {
		return
	}
	uses := map[int]int{}
	for _, blk := range fn.Blocks {
		for i := range blk.Instrs {
			blk.Instrs[i].eachUseRO(func(op Operand) {
				if op.Kind == OpndReg {
					uses[op.Reg]++
				}
			})
		}
	}
	type stats struct {
		count  int
		fused  int
		saving int
	}
	bySym := map[string]*stats{}
	type addrSite struct {
		b, i int
		sym  string
	}
	var sites []addrSite
	for bi, blk := range fn.Blocks {
		for ii := range blk.Instrs {
			in := &blk.Instrs[ii]
			if in.Op != OpAddrGlobal {
				continue
			}
			st := bySym[in.SymName]
			if st == nil {
				st = &stats{}
				bySym[in.SymName] = st
			}
			st.count++
			fused := false
			if ii+1 < len(blk.Instrs) {
				nxt := &blk.Instrs[ii+1]
				if (nxt.Op == OpLoad || nxt.Op == OpStore) &&
					nxt.X.Kind == OpndReg && nxt.X.Reg == in.Dst && uses[in.Dst] == 1 {
					fused = true
				}
			}
			if fused {
				st.fused++
			}
			sites = append(sites, addrSite{bi, ii, in.SymName})
		}
	}
	type cand struct {
		sym    string
		saving int
	}
	var cands []cand
	for sym, st := range bySym {
		non := st.count - st.fused
		if non >= minUses {
			cands = append(cands, cand{sym, non - 1})
		}
	}
	if len(cands) == 0 {
		return
	}
	sort.Slice(cands, func(i, j int) bool {
		if cands[i].saving != cands[j].saving {
			return cands[i].saving > cands[j].saving
		}
		return cands[i].sym < cands[j].sym
	})
	if len(cands) > maxCache {
		cands = cands[:maxCache]
	}
	chosen := map[string]bool{}
	for _, c := range cands {
		chosen[c.sym] = true
	}
	// Remove the old address instructions, remembering their result vregs.
	oldBySym := map[string][]int{}
	for _, blk := range fn.Blocks {
		out := blk.Instrs[:0]
		for _, in := range blk.Instrs {
			if in.Op == OpAddrGlobal && chosen[in.SymName] {
				oldBySym[in.SymName] = append(oldBySym[in.SymName], in.Dst)
				continue
			}
			out = append(out, in)
		}
		blk.Instrs = out
	}
	entry := fn.Blocks[fn.Entry]
	insert := 0
	for insert < len(entry.Instrs) && entry.Instrs[insert].Op == OpPhi {
		insert++
	}
	ptrType := Type{Kind: TypePtr, Elem: &Type{Kind: TypeChar}}
	var hoisted []Instr
	for _, c := range cands {
		nv := fn.newVReg(ptrType)
		hoisted = append(hoisted, Instr{Op: OpAddrGlobal, Dst: nv, SymName: c.sym})
		for _, old := range oldBySym[c.sym] {
			replaceUses(fn, old, regOp(nv))
		}
	}
	entry.Instrs = append(entry.Instrs[:insert], append(hoisted, entry.Instrs[insert:]...)...)
}

func optimizeModule(m *Module) {
	if m.FullC {
		// Every real-program translation unit so far is a single executable:
		// drop static/helper functions not reachable from main (for example
		// the unused half of rir8.h's inline helpers).
		pruneUnreachableFunctions(m)
	}
	for _, fn := range m.Funcs {
		promoteVars(fn)
		optimize(fn)
	}
	if m.FullC {
		// Inlining tiny helpers was measured to grow code for these
		// memory-heavy translation units (duplicated prologues/spills outweigh
		// the saved call sequence); keep the size-oriented subset passes off.
		// Affine reassociation is safe on 32-bit integer/pointer arithmetic and
		// still helps address/stride expressions.
		for _, fn := range m.Funcs {
			if linearizeFunc(fn) {
				optimize(fn)
			}
		}
		for pass := 0; pass < 4; pass++ {
			if !inlinePass(m) {
				break
			}
			for _, fn := range m.Funcs {
				optimize(fn)
			}
			pruneUnreachableFunctions(m)
		}
		// Re-run affine normalization over code exposed by inlining.
		for _, fn := range m.Funcs {
			if linearizeFunc(fn) {
				optimize(fn)
			}
		}
		// Hoist identical pure computations out of both arms of conditional
		// diamonds when they only depend on values available in the branch block.
		for _, fn := range m.Funcs {
			if hoistCommonBranchOps(fn) {
				optimize(fn)
			}
		}
		// Move loop-invariant arithmetic and address math into loop
		// preheaders before strength reduction; this exposes invariant bases
		// and removes repeated index calculations from hot loops.
		for pass := 0; pass < 8; pass++ {
			changed := false
			for _, fn := range m.Funcs {
				if licmFunc(fn) {
					optimize(fn)
					changed = true
				}
			}
			if !changed {
				break
			}
		}
		// Strength-reduce loop address expressions base + i*stride into
		// pointer induction variables, and re-run LICM between rounds so
		// nested loops can move newly exposed invariants outward.
		for pass := 0; pass < 12; pass++ {
			changed := false
			for _, fn := range m.Funcs {
				fnChanged := false
				if strengthReduceLoops(fn) {
					optimize(fn)
					fnChanged = true
				}
				if foldInvariantPointerOffsets(fn) {
					optimize(fn)
					fnChanged = true
				}
				if fnChanged {
					changed = true
				}
			}
			for _, fn := range m.Funcs {
				if licmFunc(fn) {
					optimize(fn)
					changed = true
				}
			}
			if !changed {
				break
			}
		}
		// Promote simple loop-carried load/update/store accumulators into a
		// register phi when TBAA proves the loop's other accesses are to
		// distinct scalar pointee types.
		for pass := 0; pass < 8; pass++ {
			changed := false
			for _, fn := range m.Funcs {
				if promoteLoopAccumulators(fn) {
					optimize(fn)
					changed = true
				}
			}
			if !changed {
				break
			}
		}
		if m.SpeedMode {
			for _, fn := range m.Funcs {
				if foldSignedPow2DivMod(fn) {
					optimize(fn)
				}
			}
		}
		// Repeated base addresses of global arrays/structs (nodes, ir, frames,
		// ...) are hoisted into entry-block values instead.
		for _, fn := range m.Funcs {
			minUses := 2
			if m.ARMCodeSize {
				minUses = 4
				n := 0
				for _, blk := range fn.Blocks {
					n += len(blk.Instrs)
				}
				if n >= 2000 {
					minUses = 3
				}
			}
			cacheGlobalBaseAddresses(fn, 8, minUses)
		}
		for _, fn := range m.Funcs {
			if len(fn.Objects) == 0 {
				tailCallOpt(fn)
			}
		}
		markNoReturnCalls(m)
		if m.ARMCodeSize {
			// Propagate noreturn through helper wrappers (e.g. die -> exit)
			// so ARM codegen can drop the dead return paths after them.
			for i := 0; i < 5; i++ {
				markNoReturnCalls(m)
			}
		}
		return
	}
	// Normalize affine integer expressions before inlining so helper
	// functions such as linear arithmetic clusters become small enough to
	// inline and constant-fold in callers.
	for _, fn := range m.Funcs {
		if linearizeFunc(fn) {
			optimize(fn)
		}
	}
	foldPureLoops(m)
	for pass := 0; pass < 6; pass++ {
		if !inlinePass(m) {
			break
		}
		for _, fn := range m.Funcs {
			optimize(fn)
		}
	}
	// Inlining can turn a loop that called a tiny helper into a pure loop;
	// evaluate those as well.
	foldPureLoops(m)
	if m.SpeedMode {
		for _, fn := range m.Funcs {
			if foldSignedPow2DivMod(fn) {
				optimize(fn)
			}
		}
	}
	for _, fn := range m.Funcs {
		tailCallOpt(fn)
	}
}
