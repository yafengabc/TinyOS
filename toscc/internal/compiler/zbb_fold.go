package compiler

// foldZbbRotates recognizes `(x << k) | (x >> (32-k))` and the opposite
// orientation in a block and emits a single Zbb rori (via OpRor with an
// immediate operand). Both shift results must be single-use and from the same
// source register.
func foldZbbRotates(fn *Func) {
	for _, blk := range fn.Blocks {
		for iter := 0; iter < 64; iter++ {
			defs := map[int]int{}
			found := false
			for i := range blk.Instrs {
				in := blk.Instrs[i]
				if in.Op == OpOr && in.X.Kind == OpndReg && in.Y.Kind == OpndReg {
					ix, okx := defs[in.X.Reg]
					iy, oky := defs[in.Y.Reg]
					if okx && oky && ix != iy {
						sx := blk.Instrs[ix]
						sy := blk.Instrs[iy]
						opposite := (sx.Op == OpShl && sy.Op == OpShr) || (sx.Op == OpShr && sy.Op == OpShl)
						if opposite && sx.X.Kind == OpndReg && sy.X.Kind == OpndReg && sx.X.Reg == sy.X.Reg &&
							sx.Y.Kind == OpndImm && sy.Y.Kind == OpndImm {
							kx := int(u32(sx.Y.Imm) & 31)
							ky := int(u32(sy.Y.Imm) & 31)
							if kx > 0 && ky > 0 && kx+ky == 32 &&
								vregUseCount(fn, sx.Dst) == 1 && vregUseCount(fn, sy.Dst) == 1 {
								ror := kx
								if sy.Op == OpShr {
									ror = ky
								}
								rot := Instr{Op: OpRor, Dst: in.Dst, X: sx.X, Y: immOp(int32(ror)), Line: in.Line}
								out := make([]Instr, 0, len(blk.Instrs)-1)
								for idx, cur := range blk.Instrs {
									if idx == ix || idx == iy {
										continue
									}
									if idx == i {
										out = append(out, rot)
									} else {
										out = append(out, cur)
									}
								}
								blk.Instrs = out
								found = true
								break
							}
						}
					}
				}
				if in.Dst >= 0 {
					defs[in.Dst] = i
				}
			}
			if !found {
				break
			}
		}
	}
}

func sameOperand(a, b Operand) bool {
	if a.Kind != b.Kind {
		return false
	}
	if a.Kind == OpndReg {
		return a.Reg == b.Reg
	}
	return a.Imm == b.Imm
}

func simpleMoveJoinBlock(blk *Block) (dst int, src Operand, join int, ok bool) {
	if blk == nil || len(blk.Instrs) != 2 {
		return 0, Operand{}, 0, false
	}
	m := blk.Instrs[0]
	j := blk.Instrs[1]
	if m.Op != OpMov || m.Dst < 0 || j.Op != OpJmp {
		return 0, Operand{}, 0, false
	}
	return m.Dst, m.X, j.Then, true
}

func vregUseCount(fn *Func, reg int) int {
	n := 0
	for _, blk := range fn.Blocks {
		for i := range blk.Instrs {
			blk.Instrs[i].eachUseRO(func(op Operand) {
				if op.Kind == OpndReg && op.Reg == reg {
					n++
				}
			})
		}
	}
	return n
}

// foldZbbMinMax recognizes post-phi-elimination diamonds emitted for C
// conditional expressions such as `a < b ? a : b` and replaces them with
// OpMin/OpMax, which the RV32 backend lowers to Zbb min/max/minu/maxu.
func foldZbbMinMax(fn *Func) {
	if len(fn.Blocks) == 0 {
		return
	}
	for iter := 0; iter < 256; iter++ {
		preds, _ := buildCFG(fn)
		changed := false
		for bi, blk := range fn.Blocks {
			n := len(blk.Instrs)
			if n < 2 {
				continue
			}
			br := &blk.Instrs[n-1]
			if br.Op != OpBrCond || br.X.Kind != OpndReg {
				continue
			}
			cmp := blk.Instrs[n-2]
			if cmp.Op != OpCmp || cmp.Dst != br.X.Reg {
				continue
			}
			tIdx, eIdx := br.Then, br.Else
			if tIdx < 0 || tIdx >= len(fn.Blocks) || eIdx < 0 || eIdx >= len(fn.Blocks) || tIdx == eIdx {
				continue
			}
			if len(preds[tIdx]) != 1 || preds[tIdx][0] != bi || len(preds[eIdx]) != 1 || preds[eIdx][0] != bi {
				continue
			}
			tDst, tSrc, tJoin, okT := simpleMoveJoinBlock(fn.Blocks[tIdx])
			eDst, eSrc, eJoin, okE := simpleMoveJoinBlock(fn.Blocks[eIdx])
			if !okT || !okE || tDst != eDst || tJoin != eJoin {
				continue
			}
			isMax := false
			matched := false
			if sameOperand(tSrc, cmp.X) && sameOperand(eSrc, cmp.Y) {
				switch cmp.Cond {
				case CmpLt, CmpLe:
					matched = true
				case CmpGt, CmpGe:
					matched, isMax = true, true
				}
			} else if sameOperand(tSrc, cmp.Y) && sameOperand(eSrc, cmp.X) {
				switch cmp.Cond {
				case CmpLt, CmpLe:
					matched, isMax = true, true
				case CmpGt, CmpGe:
					matched = true
				}
			}
			if !matched {
				continue
			}
			op := OpMin
			if isMax {
				op = OpMax
			}
			keepCmp := vregUseCount(fn, cmp.Dst) > 1
			prefix := make([]Instr, 0, n+1)
			prefix = append(prefix, blk.Instrs[:n-2]...)
			if keepCmp {
				prefix = append(prefix, cmp)
			}
			prefix = append(prefix, Instr{
				Op: op, Dst: tDst, X: cmp.X, Y: cmp.Y,
				Unsigned: cmp.Unsigned, Line: cmp.Line,
			})
			prefix = append(prefix, Instr{Op: OpJmp, Then: tJoin, Line: br.Line})
			blk.Instrs = prefix
			changed = true
			break
		}
		if !changed {
			return
		}
		removeUnreachable(fn)
	}
}
