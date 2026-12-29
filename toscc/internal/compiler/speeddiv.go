package compiler

// foldSignedPow2DivMod replaces signed division/remainder by a positive
// power-of-two constant with a short bias-and-shift sequence in -O2 speed
// mode. Hardware div/rem is multi-cycle on several TinyOS RV32 targets, while
// the shift sequence is three to five simple ALU shifts/adds. The unsigned
// forms are already simplified by simplifyBinary.
func foldSignedPow2DivMod(fn *Func) bool {
	changed := false
	for _, blk := range fn.Blocks {
		out := make([]Instr, 0, len(blk.Instrs))
		for _, in := range blk.Instrs {
			if (in.Op == OpDiv || in.Op == OpMod) && !in.Unsigned && in.Dst >= 0 &&
				in.X.Kind == OpndReg && in.Y.Kind == OpndImm {
				k, ok := isPowerOfTwo(in.Y.Imm)
				if ok && k >= 1 && k <= 30 {
					t1 := fn.newVReg(Type{Kind: TypeInt})
					t2 := fn.newVReg(Type{Kind: TypeInt})
					t3 := fn.newVReg(Type{Kind: TypeInt})
					out = append(out,
						Instr{Op: OpAshr, Dst: t1, X: in.X, Y: immOp(31), Line: in.Line},
						Instr{Op: OpShr, Dst: t2, X: regOp(t1), Y: immOp(int32(32 - k)), Line: in.Line},
						Instr{Op: OpAdd, Dst: t3, X: in.X, Y: regOp(t2), Line: in.Line},
					)
					if in.Op == OpDiv {
						out = append(out, Instr{Op: OpAshr, Dst: in.Dst, X: regOp(t3), Y: immOp(int32(k)), Line: in.Line})
					} else {
						t4 := fn.newVReg(Type{Kind: TypeInt})
						t5 := fn.newVReg(Type{Kind: TypeInt})
						out = append(out,
							Instr{Op: OpAshr, Dst: t4, X: regOp(t3), Y: immOp(int32(k)), Line: in.Line},
							Instr{Op: OpShl, Dst: t5, X: regOp(t4), Y: immOp(int32(k)), Line: in.Line},
							Instr{Op: OpSub, Dst: in.Dst, X: in.X, Y: regOp(t5), Line: in.Line},
						)
					}
					changed = true
					continue
				}
			}
			out = append(out, in)
		}
		blk.Instrs = out
	}
	return changed
}
