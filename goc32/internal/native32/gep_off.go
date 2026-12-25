package native32

// foldGEPOffsets folds a single-use constant-offset getelementptr directly
// into the load/store that consumes it:
//
//	%p = getelementptr i8, ptr %base, i64 4
//	%v = load i32, ptr %p
//
// becomes a load from %base with byte offset 4.  The back end then emits the
// immediate form `lw r, 4(base)` / `ldr r, [base, #4]`, removing the address
// add and often a callee-saved register holding the pointer across a call.
// Only offsets that fit the target's load/store immediate are folded, and the
// GEP and its user must be in the same block so a loop-invariant address is
// not moved back inside a loop.

func foldGEPOffsets(m *Module, minOff, maxOff int) {
	for _, f := range m.Funcs {
		for iter := 0; iter < 16; iter++ {
			if !foldGEPOffsetsOnce(f, minOff, maxOff) {
				break
			}
		}
	}
}

func foldGEPOffsetsOnce(f *Func, minOff, maxOff int) bool {
	defInst := map[string]*Inst{}
	for _, blk := range f.Blocks {
		for _, in := range blk.Insts {
			if in.Dst != "" {
				defInst[in.Dst] = in
			}
		}
	}
	useCount := map[string]int{}
	useInst := map[string]*Inst{}
	useBlock := map[string]int{}
	for bi, blk := range f.Blocks {
		for _, in := range blk.Insts {
			for _, op := range in.Ops {
				if op.Kind == VLocal {
					useCount[op.Name]++
					if useCount[op.Name] == 1 {
						useInst[op.Name] = in
						useBlock[op.Name] = bi
					} else {
						useInst[op.Name] = nil
					}
				}
			}
			for _, c := range in.Cases {
				if c.Val.Kind == VLocal {
					useCount[c.Val.Name]++
					useInst[c.Val.Name] = nil
				}
			}
			if in.Indirect && in.Callee != "" {
				useCount[in.Callee]++
				useInst[in.Callee] = nil
			}
		}
	}
	drop := map[*Inst]bool{}
	changed := false
	for bi, blk := range f.Blocks {
		for _, in := range blk.Insts {
			if in.Op != "getelementptr" || in.Dst == "" || len(in.Ops) != 2 || in.Ty == nil {
				continue
			}
			if useCount[in.Dst] != 1 || useBlock[in.Dst] != bi {
				continue
			}
			idx := in.Ops[1]
			if idx.Kind != VInt {
				continue
			}
			base := in.Ops[0]
			off := int(idx.I) * in.Ty.Size()
			// Merge single-use constant GEP bases in the same block so a
			// chain like @global + 0 + 4 folds as one offset.  If the base is a
			// dynamic or shared GEP, stop merging and use it as the base; the
			// ARM emitter applies in.Off to its fused indexed access.
			var chain []*Inst
			for base.Kind == VLocal {
				d := defInst[base.Name]
				if d == nil || d.Op != "getelementptr" {
					break
				}
				if d == in || useCount[base.Name] != 1 || useBlock[base.Name] != bi ||
					len(d.Ops) != 2 || d.Ty == nil || d.Ops[1].Kind != VInt {
					break
				}
				off += int(d.Ops[1].I) * d.Ty.Size()
				chain = append(chain, d)
				base = d.Ops[0]
			}
			u := useInst[in.Dst]
			if u == nil {
				continue
			}
			pos := -1
			switch u.Op {
			case "load", "sextload":
				if len(u.Ops) > 0 && u.Ops[0].Kind == VLocal && u.Ops[0].Name == in.Dst {
					pos = 0
				}
			case "store":
				if len(u.Ops) > 1 && u.Ops[1].Kind == VLocal && u.Ops[1].Name == in.Dst {
					pos = 1
				}
			}
			if pos < 0 {
				continue
			}
			sz := 4
			if u.Ty != nil && u.Ty.Size() > 0 {
				sz = u.Ty.Size()
			}
			extra := 0
			if sz > 4 {
				extra = ((sz - 1) / 4) * 4
			}
			total := u.Off + off
			if total < minOff || total+extra > maxOff {
				continue
			}
			u.Ops[pos] = base
			u.Off = total
			drop[in] = true
			for _, d := range chain {
				drop[d] = true
			}
			changed = true
		}
	}
	if !changed {
		return false
	}
	for _, blk := range f.Blocks {
		kept := blk.Insts[:0]
		for _, in := range blk.Insts {
			if !drop[in] {
				kept = append(kept, in)
			}
		}
		blk.Insts = kept
	}
	return true
}
