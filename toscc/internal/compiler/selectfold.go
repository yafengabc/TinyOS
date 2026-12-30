package compiler

import "math/bits"

// foldBoolArithSelect turns a boolean-controlled diamond that selects between
// "x op C" and "x" into branchless arithmetic:
//
//	cond ? (x ^ C) : x   =>   x ^ (cond << ... or -cond & C)
//	cond ? (x | C) : x   =>   x | (cond << ... or -cond & C)
//	cond ? (x + C) : x   =>   x + mask
//	cond ? (x - C) : x   =>   x - mask
//
// Such diamonds are common in bit-twiddling loops and small protocol/state
// code. The condition must be provably 0/1, the two arms must be private and
// represent exactly those values, and the shared "x" must be one of the
// operation's operands. Only masks that are cheap to synthesize (one or two
// set bits, or a signed 12-bit immediate via neg+and) are converted, so the
// rewrite does not inflate code in size mode.

func foldBoolArithSelect(fn *Func) bool {
	nb := len(fn.Blocks)
	if nb < 4 {
		return false
	}
	preds, _ := buildCFG(fn)
	kz, _ := computeKnownBits(fn)
	isBool := func(op Operand) bool {
		if op.Kind == OpndImm {
			return op.Imm == 0 || op.Imm == 1
		}
		if op.Kind != OpndReg || op.Reg < 0 || op.Reg >= len(kz) {
			return false
		}
		return (kz[op.Reg] | 1) == ^uint32(0)
	}
	for bi, blk := range fn.Blocks {
		if len(blk.Instrs) == 0 {
			continue
		}
		br := blk.Instrs[len(blk.Instrs)-1]
		if br.Op != OpBrCond || !isBool(br.X) {
			continue
		}
		condOp := br.X
		if condOp.Kind != OpndReg {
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
		if len(tb.Instrs) != 2 || len(fb.Instrs) != 1 {
			continue
		}
		op := &tb.Instrs[0]
		tj := &tb.Instrs[1]
		fj := &fb.Instrs[0]
		if tj.Op != OpJmp || fj.Op != OpJmp || tj.Then != fj.Then || op.Dst < 0 {
			continue
		}
		M := tj.Then
		if M < 0 || M >= nb || M == T || M == F || M == bi || len(preds[M]) != 2 {
			continue
		}
		mb := fn.Blocks[M]
		phiIdx := -1
		for i := range mb.Instrs {
			if mb.Instrs[i].Op != OpPhi {
				break
			}
			if phiIdx >= 0 {
				phiIdx = -2
				break
			}
			phiIdx = i
		}
		if phiIdx < 0 {
			continue
		}
		phi := &mb.Instrs[phiIdx]
		if len(phi.PhiArgs) != 2 {
			continue
		}
		var tv, fv Operand
		haveT, haveF := false, false
		tID, fID := tb.ID, fb.ID
		for _, a := range phi.PhiArgs {
			if a.Block == tID {
				tv, haveT = a.Value, true
			} else if a.Block == fID {
				fv, haveF = a.Value, true
			}
		}
		if !haveT || !haveF || tv.Kind != OpndReg || tv.Reg != op.Dst || fv.Kind != OpndReg {
			continue
		}
		if vregUseCount(fn, op.Dst) != 1 {
			continue
		}
		// Find "x op C" with x == fv and C an immediate.
		var mask uint32
		var matched bool
		pick := func(a, b Operand) (Operand, Operand, bool) {
			if sameOperand(a, fv) && b.Kind == OpndImm {
				return a, b, true
			}
			if sameOperand(b, fv) && a.Kind == OpndImm {
				return b, a, true
			}
			return Operand{}, Operand{}, false
		}
		switch op.Op {
		case OpXor, OpOr, OpAdd:
			if _, imm, ok := pick(op.X, op.Y); ok {
				mask, matched = uint32(imm.Imm), true
			}
		case OpSub:
			if sameOperand(op.X, fv) && op.Y.Kind == OpndImm {
				mask, matched = uint32(op.Y.Imm), true
			}
		}
		if !matched || mask == 0 {
			continue
		}
		// Build a mask equal to C when cond is true and 0 otherwise.
		resTy := fn.VTypes[phi.Dst]
		intTy := Type{Kind: TypeInt}
		var newIns []Instr
		maskOp := Operand{}
		emit := func(dst int, in Instr) Operand {
			in.Dst = dst
			newIns = append(newIns, in)
			return regOp(dst)
		}
		switch {
		case bits.OnesCount32(mask) == 1:
			k := bits.TrailingZeros32(mask)
			d := fn.newVReg(intTy)
			maskOp = emit(d, Instr{Op: OpShl, X: condOp, Y: immOp(int32(k)), Line: op.Line})
		case bits.OnesCount32(mask) <= 2:
			var bitsOps []Operand
			for m := mask; m != 0; {
				k := bits.TrailingZeros32(m)
				m &= m - 1
				d := fn.newVReg(intTy)
				bitsOps = append(bitsOps, emit(d, Instr{Op: OpShl, X: condOp, Y: immOp(int32(k)), Line: op.Line}))
			}
			maskOp = bitsOps[0]
			for _, b := range bitsOps[1:] {
				d := fn.newVReg(intTy)
				maskOp = emit(d, Instr{Op: OpOr, X: maskOp, Y: b, Line: op.Line})
			}
		default:
			sc := int32(mask)
			sc64 := int64(sc)
			if sc64 < -2048 || sc64 > 2047 {
				continue
			}
			neg := fn.newVReg(intTy)
			maskOp = emit(neg, Instr{Op: OpSub, X: immOp(0), Y: condOp, Line: op.Line})
			and := fn.newVReg(intTy)
			maskOp = emit(and, Instr{Op: OpAnd, X: maskOp, Y: immOp(sc), Line: op.Line})
		}
		res := fn.newVReg(resTy)
		newOp := Instr{Op: op.Op, Dst: res, X: regOp(fv.Reg), Y: maskOp, Line: op.Line}
		newIns = append(newIns, newOp)

		term := blk.Instrs[len(blk.Instrs)-1]
		out := make([]Instr, 0, len(blk.Instrs)-1+len(newIns)+1)
		out = append(out, blk.Instrs[:len(blk.Instrs)-1]...)
		out = append(out, newIns...)
		out = append(out, Instr{Op: OpJmp, Then: M, Line: term.Line})
		blk.Instrs = out
		replaceUses(fn, phi.Dst, regOp(res))
		mb.Instrs = append(mb.Instrs[:phiIdx], mb.Instrs[phiIdx+1:]...)
		return true
	}
	return false
}
