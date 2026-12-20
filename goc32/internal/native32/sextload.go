package native32

// foldSextLoadsRV32 merges a zero-extending subword load followed by a single
// sign-extending cast into one signed load instruction.  The C front end emits
//
//	%l = load i16, ptr %p
//	%s = sext i16 %l to i32
//
// which the RV32 back end renders as lhu + a two-instruction shift pair.  A
// single lh/lb produces the same 32-bit value in one instruction.  Only loads
// with exactly one use (the sext) are rewritten, so no zero-extended consumer
// can observe the signed load.

func foldSextLoadsRV32(m *Module) {
	for _, f := range m.Funcs {
		direct := findDirectAllocas(f)
		uses := map[string]int{}
		for _, blk := range f.Blocks {
			for _, in := range blk.Insts {
				for _, op := range in.Ops {
					if op.Kind == VLocal {
						uses[op.Name]++
					}
				}
				for _, c := range in.Cases {
					if c.Val.Kind == VLocal {
						uses[c.Val.Name]++
					}
				}
			}
		}
		sextOf := map[string]*Inst{}
		for _, blk := range f.Blocks {
			for _, in := range blk.Insts {
				if in.Op != "sext" || len(in.Ops) != 1 || in.Ops[0].Kind != VLocal {
					continue
				}
				if in.Ty == nil || in.Ty.Size() != 4 {
					continue
				}
				name := in.Ops[0].Name
				if uses[name] != 1 {
					continue
				}
				sextOf[name] = in
			}
		}
		if len(sextOf) == 0 {
			continue
		}
		drop := map[*Inst]bool{}
		for _, blk := range f.Blocks {
			kept := blk.Insts[:0]
			for _, in := range blk.Insts {
				if drop[in] {
					continue
				}
				if in.Op == "load" && in.Dst != "" && in.Ty != nil && len(in.Ops) == 1 {
					sz := in.Ty.Size()
					sext := sextOf[in.Dst]
					if sext != nil && (sz == 1 || sz == 2) &&
						(sext.SrcTy == nil || sext.SrcTy.Size() == sz) {
						p := in.Ops[0]
						if p.Kind == VLocal && direct[p.Name] {
							kept = append(kept, in)
							continue
						}
						n := *in
						n.Op = "sextload"
						n.Dst = sext.Dst
						n.SrcTy = in.Ty
						n.Ty = sext.Ty
						drop[sext] = true
						kept = append(kept, &n)
						continue
					}
				}
				kept = append(kept, in)
			}
			blk.Insts = kept
		}
	}
}
