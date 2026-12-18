package native32

import "fmt"

// Tail recursion modulo an associative operation.
//
// A pure self-recursive function such as
//
//	f(n) = base(n)                if cond
//	f(n) = op(f(a), f(b))        otherwise   (op associative + commutative)
//
// can turn the self-call in the second operand into a loop with an
// accumulator:
//
//	f(n): acc = identity(op); loop:
//	        if cond: return op(acc, base(n))
//	        acc = op(acc, f(a)); n = b; goto loop
//
// This halves the call count for divide-and-conquer recurrences like fib.  The
// pass is deliberately conservative: the function must be pure (only direct
// alloca loads/stores, no other calls and no escaping allocas), all parameters
// must be spilled to direct allocas at entry, and the returned operation must
// be add/mul/and/or/xor with a known identity.  When any of those conditions
// is not met the function is left untouched.

func tailRecModule(m *Module) {
	for _, f := range m.Funcs {
		tailRecFunc(f)
	}
}

type tailRecPlan struct {
	blk     *Block
	callIdx int
	op      *Inst
	v1      Value
	args    []Value
}

func tailRecSupportedOp(op string) bool {
	switch op {
	case "add", "mul", "and", "or", "xor":
		return true
	}
	return false
}

func tailRecIdentity(op string) uint32 {
	if op == "mul" {
		return 1
	}
	if op == "and" {
		return 0xffffffff
	}
	return 0
}

func irCountUses(f *Func, name string) int {
	n := 0
	for _, blk := range f.Blocks {
		for _, in := range blk.Insts {
			for _, op := range in.Ops {
				if op.Kind == VLocal && op.Name == name {
					n++
				}
			}
			for _, c := range in.Cases {
				if c.Val.Kind == VLocal && c.Val.Name == name {
					n++
				}
			}
			if in.Indirect && in.Callee == name {
				n++
			}
		}
	}
	return n
}

func tailRecFresh(used map[string]bool, base string) string {
	name := base
	for n := 1; used[name]; n++ {
		name = fmt.Sprintf("%s%d", base, n)
	}
	used[name] = true
	return name
}

func tailRecFreshLabel(f *Func, base string) string {
	used := map[string]bool{}
	for _, b := range f.Blocks {
		used[b.Label] = true
	}
	lab := base
	for n := 1; used[lab]; n++ {
		lab = fmt.Sprintf("%s%d", base, n)
	}
	return lab
}

func tailRecFunc(f *Func) bool {
	if f.Ret == nil || f.Ret.Size() != 4 || len(f.Blocks) == 0 {
		return false
	}
	direct := findDirectAllocas(f)
	isParam := map[string]bool{}
	for _, p := range f.Params {
		if p.Ty == nil || p.Ty.Size() != 4 {
			return false
		}
		isParam[p.Name] = true
	}
	// Validate purity and direct-alloca memory accesses.  Also reject phi
	// nodes: front-end IR uses allocas, and CFG rewriting with existing phis
	// would need dominance/predecessor updates.
	allocaCount := 0
	for _, blk := range f.Blocks {
		for _, in := range blk.Insts {
			switch in.Op {
			case "alloca":
				if in.Dst == "" || in.Ty == nil || !direct[in.Dst] {
					return false
				}
				allocaCount++
			case "load":
				if len(in.Ops) < 1 || in.Ops[0].Kind != VLocal || !direct[in.Ops[0].Name] {
					return false
				}
			case "store":
				if len(in.Ops) < 2 || in.Ops[1].Kind != VLocal || !direct[in.Ops[1].Name] {
					return false
				}
			case "call":
				if in.Indirect || in.Callee != f.Name || len(in.Ops) != len(f.Params) ||
					in.Ty == nil || in.Ty.Size() != 4 {
					return false
				}
			case "add", "sub", "mul", "sdiv", "udiv", "srem", "urem",
				"shl", "lshr", "ashr", "and", "or", "xor", "icmp", "select",
				"trunc", "zext", "sext", "bitcast", "ptrtoint", "inttoptr":
			case "br":
				if len(in.Labels) == 0 {
					return false
				}
			case "ret":
				if len(in.Ops) != 1 {
					return false
				}
			default:
				return false
			}
		}
	}
	if allocaCount == 0 {
		return false
	}
	// Every parameter must be written once to a direct alloca in the entry
	// prefix, and never used directly anywhere else.
	entry := f.Blocks[0]
	prefix := 0
	paramStore := map[string]*Inst{}
	paramAlloc := map[string]string{}
	for prefix < len(entry.Insts) {
		in := entry.Insts[prefix]
		if in.Op == "alloca" {
			prefix++
			continue
		}
		if in.Op == "store" && len(in.Ops) >= 2 &&
			in.Ops[0].Kind == VLocal && isParam[in.Ops[0].Name] &&
			in.Ops[1].Kind == VLocal && direct[in.Ops[1].Name] {
			name := in.Ops[0].Name
			if paramStore[name] != nil {
				return false
			}
			paramStore[name] = in
			paramAlloc[name] = in.Ops[1].Name
			prefix++
			continue
		}
		break
	}
	for _, p := range f.Params {
		if paramStore[p.Name] == nil {
			return false
		}
	}
	for _, blk := range f.Blocks {
		for _, in := range blk.Insts {
			for oi, op := range in.Ops {
				if op.Kind != VLocal || !isParam[op.Name] {
					continue
				}
				if in == paramStore[op.Name] && oi == 0 {
					continue
				}
				return false
			}
			for _, c := range in.Cases {
				if c.Val.Kind == VLocal && isParam[c.Val.Name] {
					return false
				}
			}
			if in.Indirect && isParam[in.Callee] {
				return false
			}
		}
	}
	// Allocas must stay in the entry prefix so the loop does not reallocate
	// frame slots on every iteration.
	for bi, blk := range f.Blocks {
		for ii, in := range blk.Insts {
			if in.Op == "alloca" && !(bi == 0 && ii < prefix) {
				return false
			}
		}
	}
	// Classify return blocks.
	plans := map[*Block]*tailRecPlan{}
	tailOp := ""
	baseCount := 0
	for _, blk := range f.Blocks {
		if len(blk.Insts) == 0 {
			continue
		}
		last := blk.Insts[len(blk.Insts)-1]
		if last.Op != "ret" {
			continue
		}
		retVal := last.Ops[0]
		n := len(blk.Insts)
		matched := false
		if n >= 3 && retVal.Kind == VLocal && blk.Insts[n-2].Dst == retVal.Name {
			op := blk.Insts[n-2]
			call := blk.Insts[n-3]
			if tailRecSupportedOp(op.Op) && len(op.Ops) == 2 && op.Ty != nil && op.Ty.Size() == 4 &&
				call.Op == "call" && !call.Indirect && call.Callee == f.Name &&
				len(call.Ops) == len(f.Params) && call.Ty != nil && call.Ty.Size() == 4 {
				tailIdx := -1
				for i, ov := range op.Ops {
					if ov.Kind == VLocal && ov.Name == call.Dst {
						if tailIdx >= 0 {
							tailIdx = -2
							break
						}
						tailIdx = i
					}
				}
				if tailIdx >= 0 && irCountUses(f, call.Dst) == 1 && irCountUses(f, op.Dst) == 1 {
					if tailOp == "" {
						tailOp = op.Op
					} else if tailOp != op.Op {
						return false
					}
					plans[blk] = &tailRecPlan{
						blk:     blk,
						callIdx: n - 3,
						op:      op,
						v1:      op.Ops[1-tailIdx],
						args:    call.Ops,
					}
					matched = true
				}
			}
		}
		if !matched {
			baseCount++
		}
	}
	if len(plans) == 0 || baseCount == 0 {
		return false
	}
	// Generate unique names for the accumulator, temporaries and loop label.
	used := map[string]bool{}
	for _, p := range f.Params {
		used[p.Name] = true
	}
	for _, blk := range f.Blocks {
		for _, in := range blk.Insts {
			if in.Dst != "" {
				used[in.Dst] = true
			}
		}
	}
	accName := tailRecFresh(used, "tailacc")
	loopLabel := tailRecFreshLabel(f, "tailopt_loop")
	i32 := &Type{Kind: KInt, Bits: 32}
	identity := irConstValue(tailRecIdentity(tailOp))
	// Rewrite tail blocks into loop updates and base returns to combine with
	// the accumulator.
	for _, blk := range f.Blocks {
		if plan, ok := plans[blk]; ok {
			prefixInsts := append([]*Inst{}, blk.Insts[:plan.callIdx]...)
			accLoad := &Inst{Op: "load", Dst: tailRecFresh(used, "tailaccld"), Ty: i32,
				Ops: []Value{{Kind: VLocal, Name: accName}}}
			opInst := &Inst{Op: plan.op.Op, Dst: tailRecFresh(used, "tailaccnew"), Ty: i32,
				Ops:   []Value{{Kind: VLocal, Name: accLoad.Dst}, plan.v1},
				OpTys: []*Type{i32, i32}}
			accStore := &Inst{Op: "store", Ty: i32,
				Ops: []Value{{Kind: VLocal, Name: opInst.Dst}, {Kind: VLocal, Name: accName}}}
			newInsts := append([]*Inst{}, prefixInsts...)
			// Store the next parameters before the accumulator update: the
			// call result in a0 stays live, and each argument can be written
			// straight into its callee-saved parameter alloca without a spill
			// around the accumulator arithmetic.
			for pi, p := range f.Params {
				newInsts = append(newInsts, &Inst{Op: "store", Ty: p.Ty,
					Ops: []Value{plan.args[pi], {Kind: VLocal, Name: paramAlloc[p.Name]}}})
			}
			newInsts = append(newInsts, accLoad, opInst, accStore)
			newInsts = append(newInsts, &Inst{Op: "br", Labels: []string{loopLabel}})
			blk.Insts = newInsts
			continue
		}
		// Base return: ret v -> acc' = op(acc, v); ret acc'.
		for idx := 0; idx < len(blk.Insts); idx++ {
			in := blk.Insts[idx]
			if in.Op != "ret" {
				continue
			}
			v := in.Ops[0]
			accLoad := &Inst{Op: "load", Dst: tailRecFresh(used, "tailaccld"), Ty: i32,
				Ops: []Value{{Kind: VLocal, Name: accName}}}
			comb := &Inst{Op: tailOp, Dst: tailRecFresh(used, "tailret"), Ty: i32,
				Ops:   []Value{{Kind: VLocal, Name: accLoad.Dst}, v},
				OpTys: []*Type{i32, i32}}
			in.Ops[0] = Value{Kind: VLocal, Name: comb.Dst}
			newInsts := make([]*Inst, 0, len(blk.Insts)+2)
			newInsts = append(newInsts, blk.Insts[:idx]...)
			newInsts = append(newInsts, accLoad, comb)
			newInsts = append(newInsts, blk.Insts[idx:]...)
			blk.Insts = newInsts
			break
		}
	}
	// Split the entry block after its initialisation prefix and create the
	// loop header block from the remainder of the original entry.
	entryInsts := f.Blocks[0].Insts
	rest := append([]*Inst{}, entryInsts[prefix:]...)
	entryPre := append([]*Inst{}, entryInsts[:prefix]...)
	accAlloca := &Inst{Op: "alloca", Dst: accName, Ty: i32, Align: 4}
	accInit := &Inst{Op: "store", Ty: i32,
		Ops: []Value{identity, {Kind: VLocal, Name: accName}}}
	entryPre = append(entryPre, accAlloca, accInit, &Inst{Op: "br", Labels: []string{loopLabel}})
	f.Blocks[0].Insts = entryPre
	loopBlk := &Block{Label: loopLabel, Insts: rest}
	// Place the recursive tail blocks right after the loop header and the
	// base/exit blocks afterwards, so the common loop path can fall through
	// and the exit sits after the back edge.
	blocks := []*Block{f.Blocks[0], loopBlk}
	var tailBlocks, otherBlocks []*Block
	for _, b := range f.Blocks[1:] {
		if _, ok := plans[b]; ok {
			tailBlocks = append(tailBlocks, b)
		} else {
			otherBlocks = append(otherBlocks, b)
		}
	}
	blocks = append(blocks, tailBlocks...)
	blocks = append(blocks, otherBlocks...)
	f.Blocks = blocks
	return true
}
