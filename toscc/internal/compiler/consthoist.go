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

// constSlotOpts describes the RV32 ISA extensions that can consume an
// immediate directly instead of materializing it with li.
type constSlotOpts struct {
	zbb bool
	zbs bool
}

// constSlotCost estimates how many bytes the backend spends materializing an
// immediate value in this particular operand slot. Several ALU/shift forms
// consume small immediates directly and emit no li at all.
func constSlotCost(in *Instr, isY bool, imm int32, opts constSlotOpts) int {
	cost := liMaterializeBytes(imm)
	if cost == 0 {
		return 0
	}
	switch in.Op {
	case OpAdd, OpAnd, OpOr, OpXor:
		if isY && in.X.Kind == OpndReg {
			// Zbb/Zbs immediate forms already consume the constant inside
			// one instruction. Hoisting it into a register would replace a
			// 2/4-byte zext.h/bseti/bclri/binvi with a register ALU op and
			// add an entry li, so treat those slots as zero materialization
			// cost just like fits12 immediates.
			if opts.zbb && in.Op == OpAnd && imm == 0xffff {
				return 0
			}
			if opts.zbs {
				v := uint32(imm)
				switch in.Op {
				case OpOr, OpXor:
					if v != 0 && v&(v-1) == 0 {
						return 0
					}
				case OpAnd:
					clearBit := ^v
					if clearBit != 0 && clearBit&(clearBit-1) == 0 &&
						(imm < -32 || imm > 31) {
						return 0
					}
				}
			}
			if fits12(int64(imm)) {
				return 0
			}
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
	visitConstSlotsWeighted(fn, nil, constSlotOpts{}, func(op *Operand, cost, _ int) { fnop(op, cost) })
}

func visitConstSlotsWeighted(fn *Func, weights []int, opts constSlotOpts, fnop func(op *Operand, cost, weight int)) {
	visit := func(weight int, op *Operand, isY bool, in *Instr) {
		if op.Kind == OpndImm {
			if c := constSlotCost(in, isY, op.Imm, opts); c > 0 {
				fnop(op, c, weight)
			}
		}
	}
	for bi, blk := range fn.Blocks {
		weight := 1
		if weights != nil && bi < len(weights) {
			weight = weights[bi]
		}
		for i := range blk.Instrs {
			in := &blk.Instrs[i]
			switch in.Op {
			case OpMov:
				visit(weight, &in.X, false, in)
			case OpAdd, OpSub, OpMul, OpDiv, OpMod, OpAnd, OpOr, OpXor, OpShl, OpShr, OpAshr, OpCmp:
				visit(weight, &in.X, false, in)
				visit(weight, &in.Y, true, in)
			case OpStoreGlobal:
				visit(weight, &in.X, false, in)
			case OpStore:
				visit(weight, &in.Y, true, in)
			case OpArrayStore:
				visit(weight, &in.Y, true, in)
			case OpMemset:
				visit(weight, &in.Y, true, in)
			case OpCall, OpTailCall:
				for j := range in.Args {
					visit(weight, &in.Args[j], false, in)
				}
			case OpCallIndirect:
				visit(weight, &in.X, false, in)
				for j := range in.Args {
					visit(weight, &in.Args[j], false, in)
				}
			case OpFMul, OpFDiv, OpStrCmp:
				visit(weight, &in.X, false, in)
				visit(weight, &in.Y, true, in)
			case OpPrintInt, OpPrintFix, OpPrintStr, OpStrLen, OpAtoi:
				visit(weight, &in.X, false, in)
			case OpStrCpy, OpStrCat, OpNative:
				for j := range in.Args {
					visit(weight, &in.Args[j], false, in)
				}
			case OpRet:
				if in.HasVal {
					visit(weight, &in.X, false, in)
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
	hoistRepeatedConstantsMode(fn, 8, false, constSlotOpts{})
}

// hoistRepeatedConstantsSpeed additionally weights constant uses by natural
// loop nesting: a single use inside a hot loop is worth hoisting even when
// its compressed materialization is only 2 bytes (e.g. a loop bound loaded
// every iteration), because the hoisted register removes one instruction
// from every iteration.
func hoistRepeatedConstantsSpeed(fn *Func, speed bool, zbb, zbs bool) {
	hoistRepeatedConstantsMode(fn, 8, speed, constSlotOpts{zbb: zbb, zbs: zbs})
}

// hoistRepeatedConstantsARM uses a higher threshold for ARM, where a
// literal-pool load is only 2-4 bytes, so only very frequently reused
// constants are worth occupying a live register or spill slot.
func hoistRepeatedConstantsARM(fn *Func, thumb1 bool) {
	if thumb1 {
		hoistRepeatedConstantsMode(fn, 64, false, constSlotOpts{})
		return
	}
	hoistRepeatedConstantsMode(fn, 128, false, constSlotOpts{})
}

func hoistRepeatedConstantsMode(fn *Func, minNet int, speed bool, opts constSlotOpts) {
	type info struct {
		count int
		raw   int
		total int
	}
	var weights []int
	if speed {
		weights = callFreeLoopBlockWeights(fn)
	}
	stats := map[int32]*info{}
	allowTiny := speed && len(fn.Blocks) <= 64 && inlineInstrCount(fn) <= 256
	visitConstSlotsWeighted(fn, weights, opts, func(op *Operand, cost, weight int) {
		if !speed && cost < 4 {
			return
		}
		if speed && cost < 4 && !allowTiny {
			// In very large functions (interpreters/compilers), hoisting
			// many tiny constants into registers mostly causes spills and
			// bloats the prologue; leave c.li values rematerialized there.
			return
		}
		st := stats[op.Imm]
		if st == nil {
			st = &info{}
			stats[op.Imm] = st
		}
		st.raw++
		st.count += weight
		st.total += cost * weight
	})
	var chosen []int32
	for imm, st := range stats {
		cost := liMaterializeBytes(imm)
		if speed && cost < 4 && st.raw < 2 {
			// Tiny c.li constants need at least two static uses to pay for a
			// dedicated register without increasing register pressure for a
			// single hot use.
			continue
		}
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
	// compact immediate form. In speed mode the weighted visit selected only
	// hot-enough constants.
	visitConstSlotsWeighted(fn, nil, opts, func(op *Operand, _ int, _ int) {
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
