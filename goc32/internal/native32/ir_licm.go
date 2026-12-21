package native32

import "sort"

// Loop-invariant code motion (P1-3).
//
// Nested loops in the front-end IR keep all locals in allocas and recompute
// index expressions in the inner body.  This pass finds natural loops from the
// CFG dominators and hoists two classes of instructions to a dedicated
// preheader:
//
//   - pure scalar/address operations (integer ALU, compares, casts, GEP) whose
//     operands are all defined outside the loop or have already been hoisted;
//   - loads from a non-escaping scalar alloca that no store in the loop writes.
//
// Divisions are not hoisted (they lower to helpers with possible side effects
// on some targets), and loads through computed pointers stay put because a
// store in the loop may alias them.  The pass repeats until no instruction
// moves, so values hoisted out of an inner loop can continue out of an
// enclosing one when their operands allow it.

type irLoop struct {
	header    int
	preheader int
	body      map[int]bool
}

func irPredecessors(f *Func) [][]int {
	n := len(f.Blocks)
	idx := map[string]int{}
	for i, b := range f.Blocks {
		idx[b.Label] = i
	}
	preds := make([][]int, n)
	for i, b := range f.Blocks {
		for _, s := range blockSuccessors(b) {
			if j, ok := idx[s]; ok {
				preds[j] = append(preds[j], i)
			}
		}
	}
	return preds
}

func irDominators(f *Func, preds [][]int) []map[int]bool {
	n := len(f.Blocks)
	dom := make([]map[int]bool, n)
	for i := range dom {
		dom[i] = map[int]bool{}
		if i == 0 {
			dom[i][0] = true
			continue
		}
		for k := 0; k < n; k++ {
			dom[i][k] = true
		}
	}
	for changed := true; changed; {
		changed = false
		for i := 1; i < n; i++ {
			if len(preds[i]) == 0 {
				continue
			}
			next := make(map[int]bool, len(dom[preds[i][0]]))
			for k := range dom[preds[i][0]] {
				next[k] = true
			}
			for _, p := range preds[i][1:] {
				for k := range next {
					if !dom[p][k] {
						delete(next, k)
					}
				}
			}
			next[i] = true
			same := len(next) == len(dom[i])
			if same {
				for k := range next {
					if !dom[i][k] {
						same = false
						break
					}
				}
			}
			if !same {
				dom[i] = next
				changed = true
			}
		}
	}
	return dom
}

func irNaturalLoops(f *Func) []irLoop {
	preds := irPredecessors(f)
	dom := irDominators(f, preds)
	idx := map[string]int{}
	for i, b := range f.Blocks {
		idx[b.Label] = i
	}
	// Group backedges by header so a continue/early latch shares one body.
	byHeader := map[int][]int{}
	for u, b := range f.Blocks {
		for _, s := range blockSuccessors(b) {
			h, ok := idx[s]
			if !ok || !dom[u][h] {
				continue
			}
			byHeader[h] = append(byHeader[h], u)
		}
	}
	var loops []irLoop
	for h, latches := range byHeader {
		body := map[int]bool{h: true}
		stack := append([]int{}, latches...)
		for _, u := range latches {
			body[u] = true
		}
		for len(stack) > 0 {
			b := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			for _, p := range preds[b] {
				if !body[p] {
					body[p] = true
					stack = append(stack, p)
				}
			}
		}
		var outside []int
		for _, p := range preds[h] {
			if !body[p] {
				outside = append(outside, p)
			}
		}
		if len(outside) != 1 {
			continue
		}
		pre := outside[0]
		pb := f.Blocks[pre]
		if len(pb.Insts) == 0 {
			continue
		}
		last := pb.Insts[len(pb.Insts)-1]
		if last.Op != "br" || len(last.Labels) != 1 || last.Labels[0] != f.Blocks[h].Label {
			continue
		}
		// A header that is also reached by a fall-through from outside the
		// loop through another path (already checked: one outside pred) is
		// fine; phi updates remain in the header.
		loops = append(loops, irLoop{header: h, preheader: pre, body: body})
	}
	sort.Slice(loops, func(i, j int) bool {
		if len(loops[i].body) != len(loops[j].body) {
			return len(loops[i].body) < len(loops[j].body)
		}
		return loops[i].header < loops[j].header
	})
	return loops
}

func licmPureOp(op string) bool {
	switch op {
	case "add", "sub", "mul",
		"shl", "lshr", "ashr",
		"and", "or", "xor",
		"icmp", "fcmp", "select",
		"trunc", "zext", "sext", "bitcast", "ptrtoint", "inttoptr",
		"getelementptr":
		return true
	}
	return false
}

// licmInvariant reports whether every local operand of in is defined outside
// the loop body.  loc maps an SSA name to its current defining block index;
// parameters and globals have no entry and are loop-invariant.
func licmInvariant(in *Inst, body map[int]bool, loc map[string]int) bool {
	for _, op := range in.Ops {
		if op.Kind != VLocal {
			continue
		}
		b, ok := loc[op.Name]
		if ok && body[b] {
			return false
		}
	}
	for _, c := range in.Cases {
		if c.Val.Kind == VLocal {
			if b, ok := loc[c.Val.Name]; ok && body[b] {
				return false
			}
		}
	}
	return true
}

func licmLocations(f *Func) map[string]int {
	loc := map[string]int{}
	for bi, b := range f.Blocks {
		for _, in := range b.Insts {
			if in.Dst != "" {
				loc[in.Dst] = bi
			}
		}
	}
	return loc
}

func hoistLoop(f *Func, lp irLoop, direct map[string]bool, hoistAllocaLoads bool) bool {
	// Huge switch-dispatch loops (the rvm VM's main loop) have hundreds of
	// case-local invariants.  Hoisting them all makes every one live across
	// the whole loop and grows the frame by a kilobyte; keep LICM for compact
	// numeric loops where the hoisted values amortise real work.
	if len(lp.body) > 24 {
		return false
	}
	// Walk the loop body in block order, not in map order: the hoisted
	// instructions are appended to the preheader in discovery order, and a
	// random walk would emit a different (still correct) program on every run.
	blocks := make([]int, 0, len(lp.body))
	for bi := range lp.body {
		blocks = append(blocks, bi)
	}
	sort.Ints(blocks)
	insts := 0
	for _, bi := range blocks {
		insts += len(f.Blocks[bi].Insts)
	}
	if insts > 192 {
		return false
	}
	pre := f.Blocks[lp.preheader]
	// Cells the loop writes cannot have their loads hoisted.
	stored := map[string]bool{}
	for _, bi := range blocks {
		for _, in := range f.Blocks[bi].Insts {
			if in.Op == "store" && len(in.Ops) >= 2 && in.Ops[1].Kind == VLocal {
				stored[in.Ops[1].Name] = true
			}
		}
	}
	loc := licmLocations(f)
	var moved []*Inst
	any := false
	for {
		changed := false
		for _, bi := range blocks {
			blk := f.Blocks[bi]
			kept := blk.Insts[:0]
			for _, in := range blk.Insts {
				hoist := false
				if in.Dst != "" && licmPureOp(in.Op) && licmInvariant(in, lp.body, loc) {
					hoist = true
				} else if hoistAllocaLoads && in.Op == "load" && in.Dst != "" && len(in.Ops) == 1 &&
					in.Ops[0].Kind == VLocal && direct[in.Ops[0].Name] &&
					!stored[in.Ops[0].Name] {
					// Reading an unescaped local cell that the loop never
					// writes is invariant; no call can reach the cell.
					hoist = true
				}
				if hoist {
					loc[in.Dst] = lp.preheader
					moved = append(moved, in)
					changed = true
					any = true
					continue
				}
				kept = append(kept, in)
			}
			blk.Insts = kept
		}
		if !changed {
			break
		}
	}
	if !any {
		return false
	}
	// Insert in original discovery order before the preheader terminator.
	moved = orderByDeps(moved)
	term := pre.Insts[len(pre.Insts)-1]
	head := append([]*Inst{}, pre.Insts[:len(pre.Insts)-1]...)
	head = append(head, moved...)
	pre.Insts = append(head, term)
	return true
}

// orderByDeps restores a definition-before-use order inside the hoisted list.
// A hoisted instruction can consume a value produced by another hoisted
// instruction (a load and the casts that narrow it, or an address and the GEP
// on it); the preheader must not read such a value before its producer runs.
// The original order is kept as far as the dependencies allow.
func orderByDeps(moved []*Inst) []*Inst {
	if len(moved) < 2 {
		return moved
	}
	pos := make(map[string]int, len(moved))
	for i, in := range moved {
		if in.Dst != "" {
			pos[in.Dst] = i
		}
	}
	out := make([]*Inst, 0, len(moved))
	done := make([]bool, len(moved))
	for len(out) < len(moved) {
		progress := false
		for i, in := range moved {
			if done[i] {
				continue
			}
			ready := true
			for _, op := range in.Ops {
				if op.Kind != VLocal {
					continue
				}
				if j, ok := pos[op.Name]; ok && !done[j] {
					ready = false
					break
				}
			}
			if !ready {
				continue
			}
			out = append(out, in)
			done[i] = true
			progress = true
		}
		if !progress {
			// A cycle cannot be ordered; keep the rest as it came.
			for i, in := range moved {
				if !done[i] {
					out = append(out, in)
				}
			}
			break
		}
	}
	return out
}

func licmFunc(f *Func) {
	licmFuncOpts(f, true)
}

func licmFuncOpts(f *Func, hoistAllocaLoads bool) {
	if len(f.Blocks) < 2 {
		return
	}
	direct := findDirectAllocas(f)
	for pass := 0; pass < 32; pass++ {
		loops := irNaturalLoops(f)
		if len(loops) == 0 {
			return
		}
		moved := false
		for _, lp := range loops {
			if hoistLoop(f, lp, direct, hoistAllocaLoads) {
				moved = true
			}
		}
		if !moved {
			return
		}
	}
}

func licmModule(m *Module) {
	licmModuleOpts(m, true)
}

func licmModuleOpts(m *Module, hoistAllocaLoads bool) {
	for _, f := range m.Funcs {
		licmFuncOpts(f, hoistAllocaLoads)
	}
}
