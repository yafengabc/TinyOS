package native32

import "fmt"

// GEP + load/store fusion for Thumb-2.
//
// A single-use `getelementptr` of the form `@global + index * scale` (or
// `base + index * scale`) that feeds a 1/2/4-byte load or store is folded into
// the addressing mode `[base, index, lsl #k]`, which removes the separate
// shift and add.  When the global symbol address is held in a hoisted
// residence register the load no longer materialises the address at all.

type armGEPAddr struct {
	base  Value
	idx   Value
	scale int
}

func armPow2Shift(scale int) (int, bool) {
	switch scale {
	case 1:
		return 0, true
	case 2:
		return 1, true
	case 4:
		return 2, true
	case 8:
		return 3, true
	}
	return 0, false
}

// findFusedGEPs returns the GEP instructions whose only use is a plain
// 1/2/4-byte load or store in the same block.
func (e *arm) findFusedGEPs(f *Func) map[*Inst]armGEPAddr {
	out := map[*Inst]armGEPAddr{}
	if !e.wide {
		return out
	}
	useCount := map[string]int{}
	for _, blk := range f.Blocks {
		for _, in := range blk.Insts {
			for _, op := range in.Ops {
				if op.Kind == VLocal {
					useCount[op.Name]++
				}
			}
			for _, c := range in.Cases {
				if c.Val.Kind == VLocal {
					useCount[c.Val.Name]++
				}
			}
			if in.Indirect && in.Callee != "" {
				useCount[in.Callee]++
			}
		}
	}
	for _, blk := range f.Blocks {
		for _, in := range blk.Insts {
			if in.Op != "getelementptr" || len(in.Ops) != 2 {
				continue
			}
			if in.Dst == "" || useCount[in.Dst] != 1 {
				continue
			}
			idx := in.Ops[1]
			if idx.Kind != VLocal {
				continue
			}
			if in.Ty == nil {
				continue
			}
			scale := in.Ty.Size()
			if _, ok := armPow2Shift(scale); !ok {
				continue
			}
			base := in.Ops[0]
			switch base.Kind {
			case VGlobal:
			case VLocal:
				// A stack alloca is fine: the base is `add rT, sp, #off`, which
				// still beats materialising base+index with a second add.
			default:
				continue
			}
			// The single user must be a load or store consuming the GEP as its
			// pointer operand, in this block, and not eliminated by another pass.
			var user *Inst
			valid := true
		scan:
			for _, u := range blk.Insts {
				if u == in {
					continue
				}
				uses := false
				for _, op := range u.Ops {
					if op.Kind == VLocal && op.Name == in.Dst {
						uses = true
						break
					}
				}
				for _, c := range u.Cases {
					if c.Val.Kind == VLocal && c.Val.Name == in.Dst {
						uses = true
					}
				}
				if u.Indirect && u.Callee == in.Dst {
					uses = true
				}
				if !uses {
					continue
				}
				switch u.Op {
				case "load", "sextload":
					if len(u.Ops) < 1 || u.Ops[0].Name != in.Dst {
						valid = false
						break scan
					}
					if u.Ty == nil {
						valid = false
						break scan
					}
					sz := u.Ty.Size()
					if u.Op == "sextload" {
						if u.SrcTy == nil {
							valid = false
							break scan
						}
						sz = u.SrcTy.Size()
						if sz != 1 && sz != 2 {
							valid = false
							break scan
						}
					} else if sz != 1 && sz != 2 && sz != 4 {
						valid = false
						break scan
					}
					user = u
					break scan
				case "store":
					if len(u.Ops) < 2 || u.Ops[1].Name != in.Dst {
						valid = false
						break scan
					}
					if e.skipInst[u] || u.Ty == nil {
						valid = false
						break scan
					}
					if sz := u.Ty.Size(); sz != 1 && sz != 2 && sz != 4 {
						valid = false
						break scan
					}
					user = u
					break scan
				default:
					valid = false
					break scan
				}
			}
			if !valid || user == nil {
				continue
			}
			out[in] = armGEPAddr{base: base, idx: idx, scale: scale}
		}
	}
	return out
}

// gepBaseReg materialises the GEP base into a register.  A hoisted global
// symbol residence register is used directly, with no instruction at all; a
// stack alloca comes out of loadValTo as `add rT, sp, #off`, which the indexed
// load/store then consumes as its base.
func (e *arm) gepBaseReg(g armGEPAddr, scratch string) (string, error) {
	if g.base.Kind == VGlobal {
		if hr, ok := e.hoistSym[g.base.Name]; ok {
			return hr, nil
		}
	}
	return e.loadValTo(g.base, scratch)
}

func (e *arm) emitGEPLoad(in *Inst, g armGEPAddr, dst string) error {
	shift, _ := armPow2Shift(g.scale)
	baseReg, err := e.gepBaseReg(g, "r3")
	if err != nil {
		return err
	}
	if in.Off != 0 {
		if baseReg != "r3" {
			e.line("mov r3, %s", baseReg)
			baseReg = "r3"
		}
		e.addImm(baseReg, in.Off)
	}
	idxReg, err := e.loadValTo(g.idx, "r1")
	if err != nil {
		return err
	}
	if dst == baseReg || dst == idxReg {
		chosen := ""
		for _, cand := range []string{"r0", "r1"} {
			if cand != baseReg && cand != idxReg {
				chosen = cand
				break
			}
		}
		if chosen == "" {
			return fmt.Errorf("no free destination register for indexed load %%%s", in.Dst)
		}
		dst = chosen
	}
	sz := in.Ty.Size()
	op := map[int]string{1: "ldrb", 2: "ldrh", 4: "ldr"}[sz]
	if in.Op == "sextload" {
		sz = 1
		if in.SrcTy != nil {
			sz = in.SrcTy.Size()
		}
		if sz == 2 {
			op = "ldrsh"
		} else {
			op = "ldrsb"
		}
	}
	if shift == 0 {
		e.line("%s %s, [%s, %s]", op, dst, baseReg, idxReg)
	} else {
		e.line("%s %s, [%s, %s, lsl #%d]", op, dst, baseReg, idxReg, shift)
	}
	return e.storeDst(in.Dst, dst)
}

func (e *arm) emitGEPStore(in *Inst, g armGEPAddr) error {
	shift, _ := armPow2Shift(g.scale)
	baseReg, err := e.gepBaseReg(g, "r3")
	if err != nil {
		return err
	}
	if in.Off != 0 {
		if baseReg != "r3" {
			e.line("mov r3, %s", baseReg)
			baseReg = "r3"
		}
		e.addImm(baseReg, in.Off)
	}
	idxReg, err := e.loadValTo(g.idx, "r1")
	if err != nil {
		return err
	}
	valReg, err := e.loadValTo(in.Ops[0], "r0")
	if err != nil {
		return err
	}
	sz := in.Ty.Size()
	op := map[int]string{1: "strb", 2: "strh", 4: "str"}[sz]
	if shift == 0 {
		e.line("%s %s, [%s, %s]", op, valReg, baseReg, idxReg)
	} else {
		e.line("%s %s, [%s, %s, lsl #%d]", op, valReg, baseReg, idxReg, shift)
	}
	return nil
}
