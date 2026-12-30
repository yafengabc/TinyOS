package compiler

// Known-bits simplification.
//
// A small forward must-analysis tracks bits that are always zero or always
// one in each SSA value. It powers cheap, size-reducing folds such as
// dropping a redundant & 0xffff after a zero-extending 16-bit operation,
// recognizing that a value is boolean after x & 1, and turning a comparison
// of a known 0/1 value against 1 into the value itself.
//
// The analysis is intentionally conservative: unsupported operations yield
// no known bits, phis intersect facts from their non-self incoming values
// with an optimistic loop fixed point, and every rewrite only removes bits
// that are provably unchanged. Unsigned char/short/bool vregs also carry
// their type's zero-extended high-bit facts. The transfer functions are
// monotone, so the fixed-point iteration terminates quickly on loops and
// nested phis.

func computeKnownBits(fn *Func) (knownZero, knownOne []uint32) {
	n := len(fn.VTypes)
	knownZero = make([]uint32, n)
	knownOne = make([]uint32, n)
	// SSA keeps char/short/bool values sign/zero-extended in 32 bits. Unsigned
	// narrow types therefore have fixed zero high bits even at function entry,
	// where there is no defining instruction to derive them from.
	seedZ := make([]uint32, n)
	seedO := make([]uint32, n)
	for r, ty := range fn.VTypes {
		switch ty.Kind {
		case TypeBool:
			seedZ[r] = ^uint32(1)
		case TypeChar:
			if ty.Unsigned {
				seedZ[r] = 0xffffff00
			}
		case TypeShort:
			if ty.Unsigned {
				seedZ[r] = 0xffff0000
			}
		}
	}
	knownZero = append(knownZero[:0], seedZ...)
	knownOne = append(knownOne[:0], seedO...)
	// top marks phis not yet reached by a non-top incoming value during the
	// optimistic fixed point. A real all-ones/zero conflict must remain
	// "unknown", so it is kept distinct from this merge identity.
	top := make([]bool, n)
	for _, blk := range fn.Blocks {
		for i := range blk.Instrs {
			in := &blk.Instrs[i]
			if in.Op == OpPhi {
				if d, ok := in.writesVReg(); ok && d >= 0 && d < n {
					top[d] = true
				}
			}
		}
	}
	clean := func(z, o uint32) (uint32, uint32) {
		conflict := z & o
		return z &^ conflict, o &^ conflict
	}
	for iter := 0; iter < 32; iter++ {
		nz := make([]uint32, n)
		no := make([]uint32, n)
		copy(nz, seedZ)
		copy(no, seedO)
		ntop := make([]bool, n)
		opBits := func(op Operand) (uint32, uint32) {
			if op.Kind == OpndImm {
				v := uint32(op.Imm)
				return ^v, v
			}
			if op.Kind == OpndReg && op.Reg >= 0 && op.Reg < n {
				if top[op.Reg] {
					return seedZ[op.Reg], seedO[op.Reg]
				}
				return knownZero[op.Reg], knownOne[op.Reg]
			}
			return 0, 0
		}
		changed := false
		for _, blk := range fn.Blocks {
			for i := range blk.Instrs {
				in := &blk.Instrs[i]
				d, ok := in.writesVReg()
				if !ok || d < 0 || d >= n {
					continue
				}
				var vz, vo uint32
				vtop := false
				switch in.Op {
				case OpMov:
					if in.X.Kind == OpndReg && in.X.Reg >= 0 && in.X.Reg < n && top[in.X.Reg] {
						vtop = true
					} else {
						vz, vo = opBits(in.X)
					}
				case OpLoad:
					if in.Unsigned {
						switch in.Width {
						case 1:
							vz = 0xffffff00
						case 2:
							vz = 0xffff0000
						}
					}
				case OpCmp:
					// Comparisons produce exactly 0 or 1.
					vz = ^uint32(1)
				case OpAnd:
					xz, xo := opBits(in.X)
					yz, yo := opBits(in.Y)
					vz, vo = xz|yz, xo&yo
				case OpOr:
					xz, xo := opBits(in.X)
					yz, yo := opBits(in.Y)
					vz, vo = xz&yz, xo|yo
				case OpXor:
					xz, xo := opBits(in.X)
					yz, yo := opBits(in.Y)
					vz = (xz & yz) | (xo & yo)
					vo = (xz & yo) | (xo & yz)
				case OpShl:
					if in.Y.Kind == OpndImm {
						k := uint32(in.Y.Imm) & 31
						if k == 0 {
							vz, vo = opBits(in.X)
						} else {
							xz, xo := opBits(in.X)
							low := (uint32(1) << k) - 1
							vz = (xz << k) | low
							vo = xo << k
						}
					}
				case OpShr:
					if in.Y.Kind == OpndImm {
						k := uint32(in.Y.Imm) & 31
						if k == 0 {
							vz, vo = opBits(in.X)
						} else {
							xz, xo := opBits(in.X)
							topMask := ^((uint32(1) << (32 - k)) - 1)
							vz = (xz >> k) | topMask
							vo = xo >> k
						}
					}
				case OpAshr:
					if in.Y.Kind == OpndImm {
						k := uint32(in.Y.Imm) & 31
						if k == 0 {
							vz, vo = opBits(in.X)
						} else {
							xz, xo := opBits(in.X)
							topMask := ^((uint32(1) << (32 - k)) - 1)
							vz, vo = xz>>k, xo>>k
							if xz&0x80000000 != 0 {
								// Sign bit known zero: logical shift.
								vz |= topMask
							} else if xo&0x80000000 != 0 {
								// Sign bit known one: top bits all one.
								vo |= topMask
							}
						}
					}
				case OpPhi:
					allZ, allO := ^uint32(0), ^uint32(0)
					nargs := 0
					for _, a := range in.PhiArgs {
						if a.Value.Kind == OpndReg && a.Value.Reg == d {
							continue
						}
						if a.Value.Kind == OpndReg && a.Value.Reg >= 0 && a.Value.Reg < n && top[a.Value.Reg] {
							continue
						}
						az, ao := opBits(a.Value)
						allZ &= az
						allO &= ao
						nargs++
					}
					if nargs == 0 {
						vtop = true
					} else {
						vz, vo = allZ, allO
					}
				default:
					// Unsupported op: no known bits.
				}
				vz |= seedZ[d]
				vo |= seedO[d]
				vz, vo = clean(vz, vo)
				if ntop[d] != vtop || nz[d] != vz || no[d] != vo {
					changed = true
				}
				ntop[d] = vtop
				nz[d], no[d] = vz, vo
			}
		}
		knownZero, knownOne, top = nz, no, ntop
		if !changed {
			break
		}
	}
	return knownZero, knownOne
}

// foldKnownBits rewrites operations using the known-bits analysis. It
// returns true when at least one instruction became simpler.
func foldKnownBits(fn *Func) bool {
	kz, ko := computeKnownBits(fn)
	n := len(fn.VTypes)
	opBits := func(op Operand) (uint32, uint32) {
		if op.Kind == OpndImm {
			v := uint32(op.Imm)
			return ^v, v
		}
		if op.Kind == OpndReg && op.Reg >= 0 && op.Reg < n {
			return kz[op.Reg], ko[op.Reg]
		}
		return 0, 0
	}
	changed := false
	for _, blk := range fn.Blocks {
		for i := range blk.Instrs {
			in := &blk.Instrs[i]
			switch in.Op {
			case OpAnd:
				if in.X.Kind == OpndReg && in.Y.Kind == OpndImm {
					imm := uint32(in.Y.Imm)
					xz, xo := opBits(in.X)
					// All potentially-one bits of x are allowed by the mask:
					// x & mask == x.
					if (^xz)&^imm == 0 {
						*in = Instr{Op: OpMov, Dst: in.Dst, X: in.X, Line: in.Line}
						changed = true
						continue
					}
					// Every bit selected by mask is known one in x.
					if imm&^xo == 0 {
						*in = Instr{Op: OpMov, Dst: in.Dst, X: immOp(int32(imm)), Line: in.Line}
						changed = true
						continue
					}
					// Every bit selected by mask is known zero in x.
					if imm&^xz == 0 {
						*in = Instr{Op: OpMov, Dst: in.Dst, X: immOp(0), Line: in.Line}
						changed = true
						continue
					}
				} else if in.X.Kind == OpndImm && in.Y.Kind == OpndReg {
					// Canonicalize immediate-on-left to the right so the
					// simplifier sees it on the next round.
					in.X, in.Y = in.Y, in.X
					changed = true
					continue
				} else if in.X.Kind == OpndReg && in.Y.Kind == OpndReg {
					xz, xo := opBits(in.X)
					yz, yo := opBits(in.Y)
					if (^xz)&^yo == 0 {
						*in = Instr{Op: OpMov, Dst: in.Dst, X: in.X, Line: in.Line}
						changed = true
						continue
					}
					if (^yz)&^xo == 0 {
						*in = Instr{Op: OpMov, Dst: in.Dst, X: in.Y, Line: in.Line}
						changed = true
						continue
					}
					if (^xz)&(^yz) == 0 {
						*in = Instr{Op: OpMov, Dst: in.Dst, X: immOp(0), Line: in.Line}
						changed = true
						continue
					}
				}
			case OpOr:
				if in.X.Kind == OpndReg && in.Y.Kind == OpndImm {
					imm := uint32(in.Y.Imm)
					xz, xo := opBits(in.X)
					if imm&^xo == 0 {
						*in = Instr{Op: OpMov, Dst: in.Dst, X: in.X, Line: in.Line}
						changed = true
						continue
					}
					if (^xz)&^imm == 0 {
						*in = Instr{Op: OpMov, Dst: in.Dst, X: immOp(int32(imm)), Line: in.Line}
						changed = true
						continue
					}
				} else if in.X.Kind == OpndImm && in.Y.Kind == OpndReg {
					in.X, in.Y = in.Y, in.X
					changed = true
					continue
				} else if in.X.Kind == OpndReg && in.Y.Kind == OpndReg {
					xz, xo := opBits(in.X)
					yz, yo := opBits(in.Y)
					if (^yz)&^xo == 0 {
						*in = Instr{Op: OpMov, Dst: in.Dst, X: in.X, Line: in.Line}
						changed = true
						continue
					}
					if (^xz)&^yo == 0 {
						*in = Instr{Op: OpMov, Dst: in.Dst, X: in.Y, Line: in.Line}
						changed = true
						continue
					}
				}
			case OpCmp:
				if in.X.Kind == OpndReg && in.Y.Kind == OpndImm {
					xz, _ := opBits(in.X)
					// x is known to be 0 or 1.
					isBool := (xz | 1) == ^uint32(0)
					if isBool && (in.Cond == CmpEq || in.Cond == CmpNe) {
						if in.Y.Imm == 0 {
							if in.Cond == CmpNe {
								*in = Instr{Op: OpMov, Dst: in.Dst, X: in.X, Line: in.Line}
							} else {
								*in = Instr{Op: OpXor, Dst: in.Dst, X: in.X, Y: immOp(1), Line: in.Line}
							}
							changed = true
							continue
						}
						if in.Y.Imm == 1 {
							if in.Cond == CmpEq {
								*in = Instr{Op: OpMov, Dst: in.Dst, X: in.X, Line: in.Line}
							} else {
								*in = Instr{Op: OpXor, Dst: in.Dst, X: in.X, Y: immOp(1), Line: in.Line}
							}
							changed = true
							continue
						}
					}
				}
			case OpAshr:
				if in.X.Kind == OpndReg && in.Y.Kind == OpndImm {
					xz, _ := opBits(in.X)
					if xz&0x80000000 != 0 {
						// Arithmetic shift of a known-nonnegative value is
						// a logical shift; this keeps later shr/sra choices
						// and range facts consistent.
						in.Op = OpShr
						changed = true
					}
				}
			}
		}
	}
	return changed
}
