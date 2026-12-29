package compiler

import "sort"

// liMaterializeBytes estimates the RV32C size of materializing an immediate
// with the "li" pseudo-instruction.
func liMaterializeBytes(imm int32) int {
	if imm == 0 {
		return 0
	}
	if imm >= -32 && imm <= 31 {
		return 2
	}
	if fits12(int64(imm)) {
		return 4
	}
	if imm&0xfff == 0 {
		// A single lui materializes the value.
		return 4
	}
	return 8
}

// constSlotCost estimates how many bytes the backend spends materializing an
// immediate value in this particular operand slot. Several ALU/shift forms
// consume small immediates directly and emit no li at all.
func constSlotCost(in *Instr, isY bool, imm int32) int {
	cost := liMaterializeBytes(imm)
	if cost == 0 {
		return 0
	}
	switch in.Op {
	case OpAdd, OpAnd, OpOr, OpXor:
		if isY && in.X.Kind == OpndReg && fits12(int64(imm)) {
			return 0
		}
	case OpSub:
		if isY && in.X.Kind == OpndReg && fits12(-int64(imm)) {
			return 0
		}
	case OpShl, OpShr, OpAshr:
		if isY {
			return 0
		}
	case OpCmp:
		if imm == 0 {
			return 0
		}
		if (in.Cond == CmpEq || in.Cond == CmpNe) && fits12(-int64(imm)) {
			// Folded to addi + zero branch when the left operand is dead.
			return 2
		}
	}
	return cost
}

// visitConstSlots calls fn for every immediate operand slot that the backend
// materializes as a value. For each slot it also reports the estimated
// materialization cost; zero-cost slots are skipped.
func visitConstSlots(fn *Func, fnop func(op *Operand, cost int)) {
	visit := func(op *Operand, isY bool, in *Instr) {
		if op.Kind == OpndImm {
			if c := constSlotCost(in, isY, op.Imm); c > 0 {
				fnop(op, c)
			}
		}
	}
	for _, blk := range fn.Blocks {
		for i := range blk.Instrs {
			in := &blk.Instrs[i]
			switch in.Op {
			case OpMov:
				visit(&in.X, false, in)
			case OpAdd, OpSub, OpMul, OpDiv, OpMod, OpAnd, OpOr, OpXor, OpShl, OpShr, OpAshr, OpCmp:
				visit(&in.X, false, in)
				visit(&in.Y, true, in)
			case OpStoreGlobal:
				visit(&in.X, false, in)
			case OpStore:
				visit(&in.Y, true, in)
			case OpArrayStore:
				visit(&in.Y, true, in)
			case OpMemset:
				visit(&in.Y, true, in)
			case OpCall, OpTailCall:
				for j := range in.Args {
					visit(&in.Args[j], false, in)
				}
			case OpCallIndirect:
				visit(&in.X, false, in)
				for j := range in.Args {
					visit(&in.Args[j], false, in)
				}
			case OpFMul, OpFDiv, OpStrCmp:
				visit(&in.X, false, in)
				visit(&in.Y, true, in)
			case OpPrintInt, OpPrintFix, OpPrintStr, OpStrLen, OpAtoi:
				visit(&in.X, false, in)
			case OpStrCpy, OpStrCat, OpNative:
				for j := range in.Args {
					visit(&in.Args[j], false, in)
				}
			case OpRet:
				if in.HasVal {
					visit(&in.X, false, in)
				}
			}
		}
	}
}

// hoistRepeatedConstants materializes frequently used non-trivial immediates
// once at function entry in a synthetic SSA vreg. This lets the register
// allocator keep the value in a register (preferably callee-saved across calls)
// instead of emitting lui/addi at every use. Only constants whose repeated
// materialization clearly exceeds the hoisting overhead are chosen.
func hoistRepeatedConstants(fn *Func) {
	hoistRepeatedConstantsMin(fn, 8)
}

// hoistRepeatedConstantsARM uses a higher threshold for ARM, where a
// literal-pool load is only 2-4 bytes, so only very frequently reused
// constants are worth occupying a live register or spill slot.
func hoistRepeatedConstantsARM(fn *Func, thumb1 bool) {
	if thumb1 {
		hoistRepeatedConstantsMin(fn, 64)
		return
	}
	hoistRepeatedConstantsMin(fn, 128)
}

func hoistRepeatedConstantsMin(fn *Func, minNet int) {
	type info struct {
		count int
		total int
	}
	stats := map[int32]*info{}
	visitConstSlots(fn, func(op *Operand, cost int) {
		if cost < 4 {
			return
		}
		st := stats[op.Imm]
		if st == nil {
			st = &info{}
			stats[op.Imm] = st
		}
		st.count++
		st.total += cost
	})
	var chosen []int32
	for imm, st := range stats {
		cost := liMaterializeBytes(imm)
		// Keep one materialization at entry (cost) and leave room for a
		// possible callee-saved spill slot pair; require a clear net saving.
		if st.count >= 2 && st.total-cost >= minNet {
			chosen = append(chosen, imm)
		}
	}
	if len(chosen) == 0 {
		return
	}
	sort.Slice(chosen, func(i, j int) bool { return chosen[i] < chosen[j] })
	constReg := map[int32]int{}
	for _, imm := range chosen {
		v := fn.newVReg(Type{Kind: TypeInt})
		constReg[imm] = v
	}
	// Replace only slots whose materialization cost is nonzero, so that an
	// immediate consumed directly by an ALU/shift instruction stays in that
	// compact immediate form.
	visitConstSlots(fn, func(op *Operand, _ int) {
		if v, ok := constReg[op.Imm]; ok {
			*op = regOp(v)
		}
	})
	// Also replace zero-cost slots for chosen constants only if the constant
	// was not already replaced? They remain immediate; that is fine and keeps
	// compact ALU immediates.
	entry := fn.Blocks[fn.Entry]
	head := make([]Instr, 0, len(chosen)+len(entry.Instrs))
	for _, imm := range chosen {
		head = append(head, Instr{Op: OpMov, Dst: constReg[imm], X: immOp(imm)})
	}
	head = append(head, entry.Instrs...)
	entry.Instrs = head
}
