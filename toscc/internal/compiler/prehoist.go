package compiler

// hoistCommonBranchOps moves identical pure instructions from both arms of a
// conditional branch above the branch. This removes a duplicate computation
// and shortens both arms without changing control flow.
func hoistCommonBranchOps(fn *Func) bool {
	nb := len(fn.Blocks)
	// In very large dispatch functions (e.g. rvm's main) extending more live
	// ranges across branches costs more in register pressure than the hoisted
	// instruction saves.
	if nb < 3 || nb > 500 {
		return false
	}
	preds, _ := buildCFG(fn)
	defBlk := make([]int, len(fn.VTypes))
	for i := range defBlk {
		defBlk[i] = -1
	}
	for bi, blk := range fn.Blocks {
		for i := range blk.Instrs {
			if d, ok := blk.Instrs[i].writesVReg(); ok && d >= 0 && d < len(defBlk) {
				defBlk[d] = bi
			}
		}
	}
	isHoistable := func(in *Instr) bool {
		switch in.Op {
		case OpAdd, OpSub, OpMul, OpDiv, OpMod, OpAnd, OpOr, OpXor, OpShl, OpShr, OpAshr, OpCmp, OpMov:
			return in.Dst >= 0
		}
		return false
	}
	opndAvail := func(op Operand, arms map[int]bool) bool {
		if op.Kind != OpndReg {
			return true
		}
		db := defBlk[op.Reg]
		return db < 0 || !arms[db]
	}
	sameKey := func(a, b *Instr) bool {
		return a.Op == b.Op && a.Unsigned == b.Unsigned && a.Cond == b.Cond &&
			a.X == b.X && a.Y == b.Y && a.Width == b.Width && a.Offset == b.Offset && a.Word == b.Word
	}
	changed := false
	for _, bblk := range fn.Blocks {
		if len(bblk.Instrs) == 0 {
			continue
		}
		br := &bblk.Instrs[len(bblk.Instrs)-1]
		if br.Op != OpBrCond || br.Then == br.Else {
			continue
		}
		T, F := br.Then, br.Else
		if T < 0 || T >= nb || F < 0 || F >= nb || T == F {
			continue
		}
		if len(preds[T]) != 1 || preds[T][0] != bblk.ID || len(preds[F]) != 1 || preds[F][0] != bblk.ID {
			continue
		}
		arms := map[int]bool{T: true, F: true}
		var insert []Instr
		tUsed := make([]bool, len(fn.Blocks[T].Instrs))
		fUsed := make([]bool, len(fn.Blocks[F].Instrs))
		for ti, tin := range fn.Blocks[T].Instrs {
			in := &tin
			if tUsed[ti] || !isHoistable(in) || !opndAvail(in.X, arms) || !opndAvail(in.Y, arms) {
				continue
			}
			for fi := range fn.Blocks[F].Instrs {
				if fUsed[fi] {
					continue
				}
				fin := &fn.Blocks[F].Instrs[fi]
				if !isHoistable(fin) || !opndAvail(fin.X, arms) || !opndAvail(fin.Y, arms) {
					continue
				}
				if !sameKey(in, fin) {
					continue
				}
				nv := fn.newVReg(fn.VTypes[in.Dst])
				for len(defBlk) <= nv {
					defBlk = append(defBlk, bblk.ID)
				}
				defBlk[nv] = bblk.ID
				cp := *in
				cp.Dst = nv
				insert = append(insert, cp)
				replaceUses(fn, in.Dst, regOp(nv))
				replaceUses(fn, fin.Dst, regOp(nv))
				tUsed[ti] = true
				fUsed[fi] = true
				changed = true
				break
			}
		}
		if len(insert) > 0 {
			// Rebuild B with hoisted instructions before its terminator.
			last := len(bblk.Instrs) - 1
			out := make([]Instr, 0, len(bblk.Instrs)+len(insert))
			out = append(out, bblk.Instrs[:last]...)
			out = append(out, insert...)
			out = append(out, bblk.Instrs[last])
			bblk.Instrs = out
			// Remove the hoisted originals from the arms so DCE does not need
			// to rediscover them (and use pointers/indices shifted by rebuild).
			tb := fn.Blocks[T]
			outT := tb.Instrs[:0]
			for i, in := range tb.Instrs {
				if i < len(tUsed) && tUsed[i] {
					continue
				}
				outT = append(outT, in)
			}
			tb.Instrs = outT
			fb := fn.Blocks[F]
			outF := fb.Instrs[:0]
			for i, in := range fb.Instrs {
				if i < len(fUsed) && fUsed[i] {
					continue
				}
				outF = append(outF, in)
			}
			fb.Instrs = outF
		}
	}
	return changed
}
