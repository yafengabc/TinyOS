package compiler

// threadImpliedCompareBranches redirects a conditional edge that enters a
// two-instruction compare/branch block when the source edge already proves
// which way the second comparison must go.
//
// Example (common in merge loops and nested guards):
//
//	P: c1 = cmp x, 0 (gt); br c1, H, E
//	H: c2 = cmp x, 0 (eq); br c2, Z, N
//
// On P's true edge x > 0 implies x != 0, so P can branch directly to N
// instead of entering H and testing x == 0 again. Phis in the new target get
// the value that previously flowed through H. This removes a redundant
// compare/branch on the hot path and lets cleanup drop H if it becomes
// unreachable.

type cmpSet struct {
	kind int // 0 empty, 1 range [lo,hi], 2 all except val
	lo   int64
	hi   int64
	val  int64
}

const (
	cmpSetEmpty = iota
	cmpSetRange
	cmpSetExcept
)

func cmpDomain(unsigned bool) (min, max int64) {
	if unsigned {
		return 0, int64(^uint32(0))
	}
	return -1 << 31, 1<<31 - 1
}

func cmpValue(imm int32, unsigned bool) int64 {
	if unsigned {
		return int64(uint32(imm))
	}
	return int64(imm)
}

func cmpSetFor(cond CmpCond, imm int32, unsigned bool, result bool) cmpSet {
	lo, hi := cmpDomain(unsigned)
	v := cmpValue(imm, unsigned)
	mkRange := func(a, b int64) cmpSet {
		if a < lo {
			a = lo
		}
		if b > hi {
			b = hi
		}
		if a > b {
			return cmpSet{kind: cmpSetEmpty}
		}
		return cmpSet{kind: cmpSetRange, lo: a, hi: b}
	}
	if cond == CmpEq {
		if result {
			return mkRange(v, v)
		}
		return cmpSet{kind: cmpSetExcept, val: v}
	}
	if cond == CmpNe {
		if result {
			return cmpSet{kind: cmpSetExcept, val: v}
		}
		return mkRange(v, v)
	}
	if !result {
		cond = negateCmp(cond)
	}
	switch cond {
	case CmpLt:
		return mkRange(lo, v-1)
	case CmpLe:
		return mkRange(lo, v)
	case CmpGt:
		return mkRange(v+1, hi)
	case CmpGe:
		return mkRange(v, hi)
	}
	return cmpSet{kind: cmpSetEmpty}
}

func cmpHolds(cond CmpCond, v int64, imm int32, unsigned bool) bool {
	w := cmpValue(imm, unsigned)
	switch cond {
	case CmpEq:
		return v == w
	case CmpNe:
		return v != w
	case CmpLt:
		return v < w
	case CmpLe:
		return v <= w
	case CmpGt:
		return v > w
	case CmpGe:
		return v >= w
	}
	return false
}

// cmpSetImplies returns (value, ok) when the set forces cond to a single
// result.
func cmpSetImplies(set cmpSet, cond CmpCond, imm int32, unsigned bool) (bool, bool) {
	switch set.kind {
	case cmpSetEmpty:
		return false, false
	case cmpSetRange:
		if cond == CmpEq || cond == CmpNe {
			w := cmpValue(imm, unsigned)
			in := set.lo <= w && w <= set.hi
			if set.lo == set.hi {
				eq := set.lo == w
				if cond == CmpNe {
					eq = !eq
				}
				return eq, true
			}
			if !in {
				return cond == CmpNe, true
			}
			return false, false
		}
		a := cmpHolds(cond, set.lo, imm, unsigned)
		b := cmpHolds(cond, set.hi, imm, unsigned)
		if a == b {
			return a, true
		}
		return false, false
	case cmpSetExcept:
		if set.val == cmpValue(imm, unsigned) {
			if cond == CmpEq {
				return false, true
			}
			if cond == CmpNe {
				return true, true
			}
		}
		return false, false
	}
	return false, false
}

func normCmpImm(in *Instr) (x Operand, imm int32, cond CmpCond, ok bool) {
	if in.Op != OpCmp {
		return Operand{}, 0, 0, false
	}
	cond = in.Cond
	x, y := in.X, in.Y
	if x.Kind == OpndImm && y.Kind == OpndReg {
		x, y = y, x
		cond = flipCmp(cond)
	}
	if x.Kind != OpndReg || y.Kind != OpndImm {
		return Operand{}, 0, 0, false
	}
	return x, y.Imm, cond, true
}

func threadImpliedCompareBranches(fn *Func) bool {
	for pi, pblk := range fn.Blocks {
		n := len(pblk.Instrs)
		if n < 2 {
			continue
		}
		br := &pblk.Instrs[n-1]
		cmp := &pblk.Instrs[n-2]
		if br.Op != OpBrCond || br.X.Kind != OpndReg || cmp.Dst != br.X.Reg {
			continue
		}
		px, pimm, pcond, pok := normCmpImm(cmp)
		if !pok {
			continue
		}
		for edge := 0; edge < 2; edge++ {
			var target int
			var edgeResult bool
			if edge == 0 {
				target, edgeResult = br.Then, true
			} else {
				target, edgeResult = br.Else, false
			}
			if target == pi || target < 0 || target >= len(fn.Blocks) || br.Then == br.Else {
				continue
			}
			hblk := fn.Blocks[target]
			if hblk == nil || len(hblk.Instrs) != 2 {
				continue
			}
			hbr := &hblk.Instrs[1]
			hcmp := &hblk.Instrs[0]
			if hbr.Op != OpBrCond || hbr.X.Kind != OpndReg || hcmp.Dst != hbr.X.Reg {
				continue
			}
			hx, himm, hcond, hok := normCmpImm(hcmp)
			if !hok || hx.Reg != px.Reg || hcmp.Unsigned != cmp.Unsigned {
				continue
			}
			set := cmpSetFor(pcond, pimm, cmp.Unsigned, edgeResult)
			res, known := cmpSetImplies(set, hcond, himm, hcmp.Unsigned)
			if !known {
				continue
			}
			newTarget := hbr.Else
			if res {
				newTarget = hbr.Then
			}
			if newTarget < 0 || newTarget >= len(fn.Blocks) || newTarget == target || newTarget == pi {
				continue
			}
			other := br.Else
			if edge == 1 {
				other = br.Then
			}
			if other == newTarget {
				continue
			}
			// Redirect this edge directly to newTarget and copy the phi value
			// that used to arrive through H.
			if edge == 0 {
				br.Then = newTarget
			} else {
				br.Else = newTarget
			}
			nb := fn.Blocks[newTarget]
			for i := range nb.Instrs {
				phi := &nb.Instrs[i]
				if phi.Op != OpPhi {
					break
				}
				var val Operand
				found := false
				for _, a := range phi.PhiArgs {
					if a.Block == hblk.ID {
						val, found = a.Value, true
						break
					}
				}
				if !found {
					continue
				}
				phi.PhiArgs = append(phi.PhiArgs, PhiArg{Block: fn.Blocks[pi].ID, Value: val})
			}
			return true
		}
	}
	return false
}
