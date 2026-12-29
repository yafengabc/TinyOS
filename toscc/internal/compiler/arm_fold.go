package compiler

// foldARMIndexedOps fuses base+index address arithmetic into ARM indexed
// load/store operations before register allocation, removing the temporary
// address vregs and letting the ARM codegen use register-offset addressing.
func foldARMIndexedOps(fn *Func, thumb1 bool) {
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
	for _, blk := range fn.Blocks {
		src := blk.Instrs
		out := make([]Instr, 0, len(src))
		for i := 0; i < len(src); {
			// shift + add + load/store
			if i+2 < len(src) {
				sh, add, mem := &src[i], &src[i+1], &src[i+2]
				if sh.Op == OpShl && sh.Dst >= 0 && sh.X.Kind == OpndReg &&
					sh.Y.Kind == OpndImm && sh.Y.Imm >= 0 && sh.Y.Imm <= 3 &&
					add.Op == OpAdd && add.Dst >= 0 &&
					(add.X.Kind == OpndReg && add.X.Reg == sh.Dst ||
						add.Y.Kind == OpndReg && add.Y.Reg == sh.Dst) &&
					(mem.Op == OpLoad || mem.Op == OpStore) &&
					mem.X.Kind == OpndReg && mem.X.Reg == add.Dst && mem.Offset == 0 &&
					(mem.Width == 1 || mem.Width == 2 || mem.Width == 4) &&
					uses[sh.Dst] == 1 && uses[add.Dst] == 1 {
					base := add.X
					if add.X.Kind == OpndReg && add.X.Reg == sh.Dst {
						base = add.Y
					}
					if base.Kind == OpndReg && !(thumb1 && mem.Op == OpStore) {
						ni := Instr{
							X: base, Y: sh.X, Width: mem.Width,
							Unsigned: mem.Unsigned, IndexScale: int(sh.Y.Imm),
							Line: mem.Line,
						}
						if mem.Op == OpLoad {
							ni.Op = OpLoadIndexed
							ni.Dst = mem.Dst
						} else {
							ni.Op = OpStoreIndexed
							ni.Z = mem.Y
						}
						out = append(out, ni)
						i += 3
						continue
					}
				}
			}
			// add + load/store
			if i+1 < len(src) {
				add, mem := &src[i], &src[i+1]
				if add.Op == OpAdd && add.Dst >= 0 &&
					add.X.Kind == OpndReg && add.Y.Kind == OpndReg &&
					(mem.Op == OpLoad || mem.Op == OpStore) &&
					mem.X.Kind == OpndReg && mem.X.Reg == add.Dst && mem.Offset == 0 &&
					(mem.Width == 1 || mem.Width == 2 || mem.Width == 4) &&
					uses[add.Dst] == 1 {
					if thumb1 && mem.Op == OpStore {
						out = append(out, src[i])
						i++
						continue
					}
					ni := Instr{
						X: add.X, Y: add.Y, Width: mem.Width,
						Unsigned: mem.Unsigned, Line: mem.Line,
					}
					if mem.Op == OpLoad {
						ni.Op = OpLoadIndexed
						ni.Dst = mem.Dst
					} else {
						ni.Op = OpStoreIndexed
						ni.Z = mem.Y
					}
					out = append(out, ni)
					i += 2
					continue
				}
			}
			out = append(out, src[i])
			i++
		}
		blk.Instrs = out
	}
}
