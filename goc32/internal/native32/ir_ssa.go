package native32

import "sort"

// Full mem2reg with phi nodes (P1-2, the part the block-local pass left out).
//
// The front end puts every local variable in an alloca and reads it back
// through loads, so the RV32 emitter has to give each one a frame slot: on
// CoreMark that is the difference between clang's 61 instructions in
// `calc_func` and the 136 this compiler emitted, because every use of
// `s->x` reloads it and re-extends it.
//
// This pass promotes a non-escaping scalar alloca to SSA values across blocks.
// It places a phi at the iterated dominance frontier of the alloca's store
// blocks, renames with a dominator-tree walk, and deletes the alloca with its
// loads and stores.  A cell that might be read before it is written on some
// path is left alone, as is one whose address escapes (the address is used by
// anything other than a direct load or store: a GEP, a call argument, an
// inline asm template).
//
// The IR already carries phis (function inlining and the boolean threading
// pass create them), and the backends copy phi values on the incoming edges,
// so nothing downstream needs to learn a new instruction.

type ssaCell struct {
	name  string
	ty    *Type
	defs  map[int]bool   // blocks with a store to the cell
	phis  map[int]string // block -> phi destination name
	instr map[int]*Inst  // block -> the phi instruction
}

func ssaPromoteModule(m *Module) {
	for _, f := range m.Funcs {
		ssaPromoteFunc(f)
	}
}

func ssaPromoteFunc(f *Func) {
	n := len(f.Blocks)
	if n == 0 {
		return
	}
	idx := map[string]int{}
	for i, b := range f.Blocks {
		idx[b.Label] = i
	}
	preds := irPredecessors(f)
	// Blocks the entry can reach.  Anything outside this set is dead code that
	// a later pass may or may not remove; the promotion below must treat it as
	// untouched rather than as part of the dominator tree.
	reach := make([]bool, n)
	reach[0] = true
	for queue := []int{0}; len(queue) > 0; {
		b := queue[0]
		queue = queue[1:]
		for _, s := range blockSuccessors(f.Blocks[b]) {
			if j, ok := idx[s]; ok && !reach[j] {
				reach[j] = true
				queue = append(queue, j)
			}
		}
	}

	cells := map[string]*ssaCell{}
	for _, b := range f.Blocks {
		for _, in := range b.Insts {
			if in.Op == "alloca" && in.Dst != "" && in.Ty != nil {
				cells[in.Dst] = &ssaCell{
					name:  in.Dst,
					defs:  map[int]bool{},
					phis:  map[int]string{},
					instr: map[int]*Inst{},
				}
			}
		}
	}
	if len(cells) == 0 {
		return
	}
	bad := map[string]bool{}
	calleeUse := indirectCalleeNames(f)
	// Element type comes from the loads and stores; a cell read through two
	// different types is not promoted.
	for bi, b := range f.Blocks {
		for _, in := range b.Insts {
			switch in.Op {
			case "load":
				if len(in.Ops) != 1 || in.Ops[0].Kind != VLocal {
					continue
				}
				c := cells[in.Ops[0].Name]
				if c == nil {
					continue
				}
				// Promoting this load could replace its local with a constant
				// or global, which cannot be spelled as an indirect-call callee.
				if calleeUse[in.Dst] {
					bad[c.name] = true
				}
				if in.Ty == nil || (c.ty != nil && !sameType(c.ty, in.Ty)) {
					bad[c.name] = true
					continue
				}
				c.ty = in.Ty
			case "store":
				if len(in.Ops) != 2 || in.Ops[1].Kind != VLocal {
					continue
				}
				c := cells[in.Ops[1].Name]
				if c == nil {
					continue
				}
				if in.Ty == nil || (c.ty != nil && !sameType(c.ty, in.Ty)) {
					bad[c.name] = true
					continue
				}
				c.ty = in.Ty
				c.defs[bi] = true
			}
		}
	}
	// Every other mention of the name means the address escapes.
	for _, b := range f.Blocks {
		for _, in := range b.Insts {
			if in.Indirect && cells[in.Callee] != nil {
				bad[in.Callee] = true
			}
			for oi, op := range in.Ops {
				if op.Kind != VLocal || cells[op.Name] == nil {
					continue
				}
				if in.Op == "load" && oi == 0 && len(in.Ops) == 1 {
					continue
				}
				if in.Op == "store" && oi == 1 && len(in.Ops) == 2 {
					continue
				}
				bad[op.Name] = true
			}
			for _, c := range in.Cases {
				if c.Val.Kind == VLocal && cells[c.Val.Name] != nil {
					bad[c.Val.Name] = true
				}
			}
		}
	}

	// A cell mentioned in a block that the entry cannot reach cannot be
	// promoted: the rename walks the dominator tree, so it never visits that
	// block, and deleting the alloca would leave the mention dangling.
	for bi, b := range f.Blocks {
		if reach[bi] {
			continue
		}
		for _, in := range b.Insts {
			for _, op := range in.Ops {
				if op.Kind == VLocal && cells[op.Name] != nil {
					bad[op.Name] = true
				}
			}
		}
	}

	// Drop cells with no store, an escaped address, or a read that a path can
	// reach before the first store.
	for name, c := range cells {
		if bad[name] || len(c.defs) == 0 || c.ty == nil || !ssaDefinitelyAssigned(f, preds, idx, name) {
			delete(cells, name)
		}
	}
	if len(cells) == 0 {
		return
	}

	// Dominators, immediate dominators and dominance frontiers.  Only blocks
	// the entry reaches take part: irDominators leaves a dead block with the
	// optimistic "dominated by everything" set, which is harmless for the
	// intersections of live blocks but would give the dead block an arbitrary
	// immediate dominator, and with it a cycle of immediate dominators that the
	// frontier walk below follows forever.
	dom := irDominators(f, preds)
	idom := make([]int, n)
	for i := 0; i < n; i++ {
		idom[i] = -1
		if i == 0 || !reach[i] {
			continue
		}
		best, bestSize := -1, 0
		for d := range dom[i] {
			if d == i || !reach[d] {
				continue
			}
			if sz := len(dom[d]); sz > bestSize {
				best, bestSize = d, sz
			}
		}
		idom[i] = best
	}
	df := make([]map[int]bool, n)
	for b := 0; b < n; b++ {
		if !reach[b] || len(preds[b]) < 2 {
			continue
		}
		for _, p := range preds[b] {
			if !reach[p] {
				continue
			}
			steps := 0
			for r := p; r != -1 && r != idom[b]; r = idom[r] {
				if r < 0 || r >= n {
					break
				}
				if df[r] == nil {
					df[r] = map[int]bool{}
				}
				df[r][b] = true
				if steps++; steps > n {
					break // a cycle in idom would otherwise spin forever
				}
			}
		}
	}
	children := make([][]int, n)
	for i := 0; i < n; i++ {
		if idom[i] >= 0 {
			children[idom[i]] = append(children[idom[i]], i)
		}
	}

	// Phi placement at the iterated dominance frontier.
	names := make([]string, 0, len(cells))
	for name := range cells {
		names = append(names, name)
	}
	sort.Strings(names)
	// Without a register allocator every SSA value lives in a frame slot, so a
	// phi costs a store on each incoming edge plus a reload at each use -- more
	// than the load it replaced (core_list_mergesort went 110 -> 271
	// instructions when loop phis were allowed).  For now promote only cells
	// whose single definition dominates every use, i.e. the cells that need no
	// phi at all; the phi path below stays for when phi results get registers.
	kept := names[:0]
	for _, name := range names {
		c := cells[name]
		work := make([]int, 0, len(c.defs))
		for b := range c.defs {
			work = append(work, b)
		}
		placed := map[int]bool{}
		for len(work) > 0 {
			x := work[len(work)-1]
			work = work[:len(work)-1]
			for y := range df[x] {
				if placed[y] {
					continue
				}
				placed[y] = true
				work = append(work, y)
			}
		}
		if len(placed) != 0 {
			delete(cells, name)
			continue
		}
		kept = append(kept, name)
	}
	names = kept
	if len(names) == 0 {
		return
	}
	// Insert the phi instructions at the head of their blocks, in a stable
	// order so a rebuild produces byte-identical output.
	for bi := 0; bi < n; bi++ {
		var phis []*Inst
		for _, name := range names {
			if in := cells[name].instr[bi]; in != nil {
				phis = append(phis, in)
			}
		}
		if len(phis) == 0 {
			continue
		}
		b := f.Blocks[bi]
		b.Insts = append(phis, b.Insts...)
	}

	// Rename along the dominator tree.
	stacks := map[string][]Value{}
	cur := func(cell string) (Value, bool) {
		s := stacks[cell]
		if len(s) == 0 {
			return Value{}, false
		}
		return s[len(s)-1], true
	}
	push := func(cell string, v Value) { stacks[cell] = append(stacks[cell], v) }
	pop := func(cell string) {
		s := stacks[cell]
		if len(s) <= 1 {
			delete(stacks, cell)
			return
		}
		stacks[cell] = s[:len(s)-1]
	}
	subst := map[string]Value{}
	drop := map[*Inst]bool{}

	var rename func(b int)
	rename = func(b int) {
		blk := f.Blocks[b]
		var touched []string
		for _, name := range names {
			c := cells[name]
			if dst, ok := c.phis[b]; ok {
				push(name, Value{Kind: VLocal, Name: dst})
				touched = append(touched, name)
			}
		}
		for _, in := range blk.Insts {
			switch in.Op {
			case "store":
				if len(in.Ops) == 2 && in.Ops[1].Kind == VLocal && cells[in.Ops[1].Name] != nil {
					cell := in.Ops[1].Name
					push(cell, in.Ops[0])
					touched = append(touched, cell)
					drop[in] = true
				}
			case "load":
				if len(in.Ops) == 1 && in.Ops[0].Kind == VLocal && cells[in.Ops[0].Name] != nil {
					cell := in.Ops[0].Name
					if v, ok := cur(cell); ok {
						subst[in.Dst] = v
						drop[in] = true
					} else {
						// ssaDefinitelyAssigned should have excluded this.
						bad[cell] = true
					}
				}
			}
		}
		// Fill the phis of every successor with the value flowing on this edge.
		for _, s := range blockSuccessors(blk) {
			si, ok := idx[s]
			if !ok {
				continue
			}
			for _, name := range names {
				c := cells[name]
				phi := c.instr[si]
				if phi == nil {
					continue
				}
				if v, ok := cur(name); ok {
					phi.Ops = append(phi.Ops, v)
				} else {
					phi.Ops = append(phi.Ops, Value{Kind: VUndef})
				}
				phi.Labels = append(phi.Labels, blk.Label)
			}
		}
		for _, c := range children[b] {
			rename(c)
		}
		for _, name := range touched {
			pop(name)
		}
	}
	rename(0)

	for c := range bad {
		if cells[c] != nil && len(cells[c].phis) > 0 {
			// A cell that turned out unsafe after phis were placed cannot be
			// undone cheaply; report loudly rather than emit wrong code.
			panic("native32: mem2reg alias on " + c)
		}
	}

	// Delete the promoted allocas together with the killed loads and stores,
	// and rewrite every remaining use of a killed load.
	for _, b := range f.Blocks {
		kept := b.Insts[:0]
		for _, in := range b.Insts {
			if drop[in] {
				continue
			}
			if in.Op == "alloca" && cells[in.Dst] != nil {
				continue
			}
			for i := range in.Ops {
				in.Ops[i] = foldResolve(in.Ops[i], subst)
			}
			for i := range in.Cases {
				in.Cases[i].Val = foldResolve(in.Cases[i].Val, subst)
			}
			if in.Indirect && in.Callee != "" {
				if v, ok := subst[in.Callee]; ok && v.Kind == VLocal {
					in.Callee = v.Name
				}
			}
			kept = append(kept, in)
		}
		b.Insts = kept
	}
}

// ssaDefinitelyAssigned reports whether every load of the cell is preceded on
// every path by a store, using a forward must-analysis over the CFG.
func ssaDefinitelyAssigned(f *Func, preds [][]int, idx map[string]int, name string) bool {
	n := len(f.Blocks)
	in := make([]bool, n)
	out := make([]bool, n)
	for i := range in {
		in[i] = true
	}
	for changed := true; changed; {
		changed = false
		for b := 0; b < n; b++ {
			next := true
			if b == 0 || len(preds[b]) == 0 {
				next = false
			} else {
				for _, p := range preds[b] {
					if !out[p] {
						next = false
						break
					}
				}
			}
			if next != in[b] {
				in[b] = next
				changed = true
			}
			state := in[b]
			for _, ins := range f.Blocks[b].Insts {
				if ins.Op == "store" && len(ins.Ops) == 2 && ins.Ops[1].Kind == VLocal && ins.Ops[1].Name == name {
					state = true
				}
			}
			if state != out[b] {
				out[b] = state
				changed = true
			}
		}
	}
	for b := 0; b < n; b++ {
		state := in[b]
		for _, in := range f.Blocks[b].Insts {
			if in.Op == "store" && len(in.Ops) == 2 && in.Ops[1].Kind == VLocal && in.Ops[1].Name == name {
				state = true
			}
			if in.Op == "load" && len(in.Ops) == 1 && in.Ops[0].Kind == VLocal && in.Ops[0].Name == name && !state {
				return false
			}
		}
	}
	return true
}

func sameType(a, b *Type) bool {
	if a == b {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return a.Size() == b.Size() && a.String() == b.String()
}
