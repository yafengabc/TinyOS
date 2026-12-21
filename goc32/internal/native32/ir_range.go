package native32

import "fmt"

// foldRangeChecks recognizes the C idiom
//
//	(x >= LO) & (x <= HI)        // or unsigned variants
//
// as produced for range predicates such as isdigit().  Both comparisons are
// widened to i32 with zext, combined with bitwise and, then compared against
// zero for a branch.  The equivalent single unsigned comparison
//
//	(uint32)(x - LO) <= (HI - LO)
//
// is valid for every 32-bit x when LO <= HI (the subtraction wraps), removes
// the two comparison materializations, the and, and the intermediate zexts,
// and gives the branch planner a direct comparison to lower.
func foldRangeChecks(m *Module) {
	for _, f := range m.Funcs {
		foldRangeFunc(f)
	}
}

type rangeCmp struct {
	base Value
	pred string
	val  Value
}

func rangeCmpAt(blk *Block, def map[string]int, z Value, limit int) (rangeCmp, bool) {
	if z.Kind != VLocal {
		return rangeCmp{}, false
	}
	zi, ok := def[z.Name]
	if !ok || zi >= limit {
		return rangeCmp{}, false
	}
	zin := blk.Insts[zi]
	if zin.Op != "zext" || len(zin.Ops) != 1 || zin.SrcTy == nil || zin.SrcTy.Bits != 1 {
		return rangeCmp{}, false
	}
	cv := zin.Ops[0]
	if cv.Kind != VLocal {
		return rangeCmp{}, false
	}
	ci, ok := def[cv.Name]
	if !ok || ci >= zi {
		return rangeCmp{}, false
	}
	cin := blk.Insts[ci]
	if cin.Op != "icmp" || len(cin.Ops) != 2 || cin.Ty == nil || cin.Ty.Size() != 4 {
		return rangeCmp{}, false
	}
	pred := cin.Pred
	var base, val Value
	switch {
	case cin.Ops[0].Kind == VLocal && cin.Ops[1].Kind == VInt:
		base, val = cin.Ops[0], cin.Ops[1]
	case cin.Ops[1].Kind == VLocal && cin.Ops[0].Kind == VInt:
		base, val = cin.Ops[1], cin.Ops[0]
		var ok bool
		pred, ok = swapRelPred(pred)
		if !ok {
			return rangeCmp{}, false
		}
	default:
		return rangeCmp{}, false
	}
	if !rangePredOK(pred) {
		return rangeCmp{}, false
	}
	return rangeCmp{base: base, pred: pred, val: val}, true
}

func swapRelPred(p string) (string, bool) {
	switch p {
	case "eq", "ne":
		return p, true
	case "slt":
		return "sgt", true
	case "sgt":
		return "slt", true
	case "sle":
		return "sge", true
	case "sge":
		return "sle", true
	case "ult":
		return "ugt", true
	case "ugt":
		return "ult", true
	case "ule":
		return "uge", true
	case "uge":
		return "ule", true
	}
	return "", false
}

func rangePredOK(p string) bool {
	switch p {
	case "sge", "sgt", "sle", "slt", "uge", "ugt", "ule", "ult":
		return true
	}
	return false
}

func rangeBound(c rangeCmp) (lower bool, val int64, signed, ok bool) {
	u, ok := irConstU32(c.val)
	if !ok {
		return false, 0, false, false
	}
	switch c.pred {
	case "sge", "sgt", "sle", "slt":
		v := int64(int32(u))
		switch c.pred {
		case "sge":
			return true, v, true, true
		case "sgt":
			if v == 0x7fffffff {
				return false, 0, true, false
			}
			return true, v + 1, true, true
		case "sle":
			return false, v, true, true
		case "slt":
			if v == -0x80000000 {
				return false, 0, true, false
			}
			return false, v - 1, true, true
		}
	case "uge", "ugt", "ule", "ult":
		v := int64(u)
		switch c.pred {
		case "uge":
			return true, v, false, true
		case "ugt":
			if v == 0xffffffff {
				return false, 0, false, false
			}
			return true, v + 1, false, true
		case "ule":
			return false, v, false, true
		case "ult":
			if v == 0 {
				return false, 0, false, false
			}
			return false, v - 1, false, true
		}
	}
	return false, 0, false, false
}

func combineRange(a, b rangeCmp) (lo, span uint32, ok bool) {
	al, av, as, aok := rangeBound(a)
	bl, bv, bs, bok := rangeBound(b)
	if !aok || !bok || as != bs {
		return 0, 0, false
	}
	if al == bl {
		return 0, 0, false
	}
	if al {
		// a is lower, b upper: lo=av, hi=bv
	} else {
		// b is lower, a upper: lo=bv, hi=av
		av, bv = bv, av
	}
	if av > bv {
		return 0, 0, false
	}
	diff := bv - av
	if diff > 0xffffffff {
		return 0, 0, false
	}
	return uint32(av), uint32(diff), true
}

func foldRangeFunc(f *Func) {
	used := map[string]bool{}
	globalUses := map[string]int{}
	for _, blk := range f.Blocks {
		for _, in := range blk.Insts {
			if in.Dst != "" {
				used[in.Dst] = true
			}
			for _, op := range in.Ops {
				if op.Kind == VLocal {
					globalUses[op.Name]++
				}
			}
			for _, c := range in.Cases {
				if c.Val.Kind == VLocal {
					globalUses[c.Val.Name]++
				}
			}
		}
	}
	seq := 0
	fresh := func() string {
		for {
			n := fmt.Sprintf("range%d", seq)
			seq++
			if !used[n] {
				used[n] = true
				return n
			}
		}
	}
	for _, blk := range f.Blocks {
		def := map[string]int{}
		for i, in := range blk.Insts {
			if in.Dst != "" {
				def[in.Dst] = i
			}
		}
		insert := map[*Inst]*Inst{}
		for i, in := range blk.Insts {
			if in.Op != "icmp" || len(in.Ops) != 2 || (in.Pred != "ne" && in.Pred != "eq") ||
				in.Ty == nil || in.Ty.Size() != 4 {
				continue
			}
			var andName string
			var c Value
			switch {
			case in.Ops[0].Kind == VLocal:
				andName, c = in.Ops[0].Name, in.Ops[1]
			case in.Ops[1].Kind == VLocal:
				andName, c = in.Ops[1].Name, in.Ops[0]
			default:
				continue
			}
			if u, ok := irConstU32(c); !ok || u != 0 || globalUses[andName] != 1 {
				continue
			}
			ai, ok := def[andName]
			if !ok || ai >= i {
				continue
			}
			andIn := blk.Insts[ai]
			if andIn.Op != "and" || len(andIn.Ops) != 2 ||
				andIn.Ty == nil || andIn.Ty.Size() != 4 ||
				andIn.Ops[0].Kind != VLocal || andIn.Ops[1].Kind != VLocal {
				continue
			}
			cmp1, ok1 := rangeCmpAt(blk, def, andIn.Ops[0], ai)
			cmp2, ok2 := rangeCmpAt(blk, def, andIn.Ops[1], ai)
			if !ok1 || !ok2 || cmp1.base.Kind != VLocal || cmp2.base.Kind != VLocal ||
				cmp1.base.Name != cmp2.base.Name {
				continue
			}
			lo, span, ok := combineRange(cmp1, cmp2)
			if !ok {
				continue
			}
			origPred := in.Pred
			sub := &Inst{
				Op:    "sub",
				Dst:   fresh(),
				Ty:    in.Ty,
				Ops:   []Value{cmp1.base, irConstValue(lo)},
				OpTys: []*Type{in.Ty, in.Ty},
			}
			insert[in] = sub
			in.Ops = []Value{{Kind: VLocal, Name: sub.Dst}, irConstValue(span)}
			in.OpTys = []*Type{in.Ty, in.Ty}
			if origPred == "ne" {
				in.Pred = "ule"
			} else {
				in.Pred = "ugt"
			}
		}
		if len(insert) == 0 {
			continue
		}
		kept := make([]*Inst, 0, len(blk.Insts)+len(insert))
		for _, in := range blk.Insts {
			if sub := insert[in]; sub != nil {
				kept = append(kept, sub)
			}
			kept = append(kept, in)
		}
		blk.Insts = kept
	}
}
