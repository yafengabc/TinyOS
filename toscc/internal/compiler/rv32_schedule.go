package compiler

// sinkPureALU moves copy-fed side-effect-free ALU instructions later in their
// basic block by crossing independent full-C loads/stores. Postfix pointer
// increments in loops are often emitted before the load/store that uses the
// old pointer; sinking the increment past that memory op lets the old pointer
// die before the incremented value is defined, which lets register allocation
// coalesce the loop-carried phi copy instead of emitting extra moves every
// iteration.
//
// Only values consumed exclusively by copy instructions are moved: sinking
// other ALU instructions closer to distant uses lengthens their operand live
// ranges and can increase pressure in large functions. Instructions are
// visited from the end of each block so relative order among sinkable ALU
// instructions is preserved; they never cross calls, inline asm,
// print/string builtins, movs, terminators, or other ALU ops. Register
// dependencies are checked before each swap, and the pass stops at the first
// instruction that reads or writes the result, or writes an operand.
func sinkPureALU(fn *Func) {
	// Values consumed exclusively by copy instructions or phi backedge copies
	// can unlock phi coalescing. Other ALU ops are left in order; only these
	// coalescing candidates are sunk across independent pure ALU ops and
	// completed loads/stores in the same block.
	uses := map[int]int{}
	copyUses := map[int]int{}
	for _, blk := range fn.Blocks {
		for i := range blk.Instrs {
			in := &blk.Instrs[i]
			in.eachUseRO(func(op Operand) {
				if op.Kind == OpndReg {
					uses[op.Reg]++
					if in.Op == OpMov || in.Op == OpPhi {
						copyUses[op.Reg]++
					}
				}
			})
		}
	}
	for _, blk := range fn.Blocks {
		instrs := blk.Instrs
		for i := len(instrs) - 1; i >= 0; i-- {
			cur := &instrs[i]
			if !sinkableALU(cur.Op) || cur.Dst < 0 {
				continue
			}
			if uses[cur.Dst] == 0 || copyUses[cur.Dst] != uses[cur.Dst] {
				continue
			}
			j := i
			for j+1 < len(instrs) && canSinkPast(&instrs[i], &instrs[j+1]) {
				j++
			}
			if j == i {
				continue
			}
			moved := instrs[i]
			copy(instrs[i:j], instrs[i+1:j+1])
			instrs[j] = moved
		}
	}
}

func sinkableALU(op OpKind) bool {
	switch op {
	case OpAdd, OpSub, OpMul, OpMulHigh, OpDiv, OpMod, OpAnd, OpOr, OpXor,
		OpShl, OpShr, OpAshr, OpMin, OpMax, OpClz, OpCtz, OpCpop, OpRev8,
		OpOrcB, OpRol, OpRor, OpCmp:
		return true
	}
	return false
}

// canSinkPast allows an ALU instruction to cross an independent pure ALU
// operation or a full-C load/store. SSA operands are already defined before
// the instruction, so only a use of the sunk result or the same destination
// blocks movement.
func canSinkPast(in, nxt *Instr) bool {
	if nxt.Op != OpLoad && nxt.Op != OpStore && !sinkableALU(nxt.Op) {
		return false
	}
	if d, ok := nxt.writesVReg(); ok && d >= 0 {
		if d == in.Dst {
			return false
		}
		source := false
		in.eachUseRO(func(op Operand) {
			if op.Kind == OpndReg && op.Reg == d {
				source = true
			}
		})
		if source {
			return false
		}
	}
	usesResult := false
	nxt.eachUseRO(func(op Operand) {
		if op.Kind == OpndReg && op.Reg == in.Dst {
			usesResult = true
		}
	})
	return !usesResult
}
