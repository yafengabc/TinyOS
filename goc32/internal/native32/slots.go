package native32

import (
	"sort"
)

// Frame slot planning.  Every SSA value needs a slot, but most are short-lived
// temporaries inside one basic block.  Giving each a unique slot made frames
// huge (and on Thumb, large offsets cost an address calculation per access).
//
// Values that cross a block boundary (or are used by a phi, or are wider than
// one word) keep permanent slots.  A 4-byte value defined and used only in one
// block gets a slot from a per-block pool: the slot is returned as soon as the
// value's last use has been emitted, so the pool is only as large as the
// maximum number of simultaneously live block-local values.

func isAggregateAlloca(t *Type) bool {
	if t == nil {
		return false
	}
	switch t.Kind {
	case KArray, KStruct:
		return true
	}
	return t.Size() > 8
}

// isLargeAlloca marks an object too big to keep near the bottom of the frame.
// Its accesses go through a rematerialised address rather than a short
// sp-relative load/store, so moving it above the permanent slots keeps the
// hot scalar values in range on frames with several KiB of local arrays.
func isLargeAlloca(t *Type) bool {
	return t != nil && t.Size() > 128
}

func blockLastUses(blk *Block) map[string]int {
	m := map[string]int{}
	for i, in := range blk.Insts {
		for _, op := range in.Ops {
			if op.Kind == VLocal {
				m[op.Name] = i
			}
		}
		for _, c := range in.Cases {
			if c.Val.Kind == VLocal {
				m[c.Val.Name] = i
			}
		}
		if in.Indirect && in.Callee != "" {
			m[in.Callee] = i
		}
	}
	return m
}

// extendGEPOperandLastUses lengthens the live range of a GEP's operands to the
// last use of the GEP result in the same block.  Thumb-2 fuses a single-use
// GEP into the indexed load/store that consumes it and reads the base/index
// operands at that later instruction, so a slot or scratch register cannot be
// reused between the GEP and its user.
func extendGEPOperandLastUses(blk *Block, last map[string]int) {
	for i, in := range blk.Insts {
		if in.Op != "getelementptr" || in.Dst == "" || len(in.Ops) == 0 {
			continue
		}
		end, ok := last[in.Dst]
		if !ok || end <= i {
			continue
		}
		for _, op := range in.Ops {
			if op.Kind == VLocal && last[op.Name] < end {
				last[op.Name] = end
			}
		}
	}
}

// blockLastUsesGEP is blockLastUses with fused-GEP operand lifetimes extended.
func blockLastUsesGEP(blk *Block) map[string]int {
	m := blockLastUses(blk)
	extendGEPOperandLastUses(blk, m)
	return m
}

type slotLayout struct {
	slots   map[string]int
	allocas map[string]int
	phiTmp  map[string]int
	slotTy  map[string]*Type
	cross   map[string]bool
	end     int
	// poolLo/poolHi bound the per-block temporary pool.  Only block-local,
	// scalar, non-phi values live there: anything crossing a block, a phi, a
	// parameter or an alloca gets a permanent slot outside this range, so a
	// pool word is dead at a block boundary and its stores need no memory
	// backing when no load follows within the block.  In unique-slot mode the
	// range is empty (poolHi == poolLo).
	poolLo int
	poolHi int
}

// instResultType is the type of the value an instruction writes to Dst.
// A GEP's in.Ty is the pointee/element type used to scale its indices; the
// GEP result itself is always a 32-bit pointer.  Treating the element type as
// the result type gave every GEP result a slot as large as the whole struct
// or array it indexed (tens to hundreds of bytes per expression).
func instResultType(in *Inst) *Type {
	if in.Op == "getelementptr" {
		return &Type{Kind: KPtr}
	}
	if in.Ty == nil {
		return &Type{Kind: KPtr}
	}
	return in.Ty
}

// planPermanentSlots colors non-alloca, non-phi scalar SSA values that cross
// block boundaries so their frame slots can be reused when their live ranges
// do not overlap.  Values used by a phi are left alone (the edge copies stage
// sources through phiTmp, and keeping phi operands out avoids coupling this
// local liveness graph to edge semantics).  Returns value -> colour, colour
// count, and value -> type.
func planPermanentSlots(f *Func, permanent map[string]bool, skipSet map[string]string, phiUses map[string]bool) (map[string]int, int, map[string]*Type) {
	type cand struct {
		name string
		ty   *Type
	}
	var cs []cand
	idx := map[string]int{}
	for _, blk := range f.Blocks {
		for _, in := range blk.Insts {
			if in.Dst == "" || in.Op == "alloca" || in.Op == "phi" ||
				skipSet[in.Dst] != "" || !permanent[in.Dst] || phiUses[in.Dst] {
				continue
			}
			ty := instResultType(in)
			if ty.Size() > 4 || ty.Align() > 4 {
				continue
			}
			idx[in.Dst] = len(cs)
			cs = append(cs, cand{in.Dst, ty})
		}
	}
	n := len(cs)
	if n < 2 {
		return nil, 0, nil
	}
	words := (n + 63) / 64
	newBS := func() []uint64 { return make([]uint64, words) }
	has := func(b []uint64, i int) bool { return b[i>>6]&(uint64(1)<<uint(i&63)) != 0 }
	set := func(b []uint64, i int) { b[i>>6] |= uint64(1) << uint(i&63) }
	clr := func(b []uint64, i int) { b[i>>6] &^= uint64(1) << uint(i&63) }

	labelIdx := map[string]int{}
	for bi, blk := range f.Blocks {
		labelIdx[blk.Label] = bi
	}
	succ := make([][]int, len(f.Blocks))
	for bi, blk := range f.Blocks {
		seen := map[int]bool{}
		for _, l := range blockSuccessors(blk) {
			if j, ok := labelIdx[l]; ok && !seen[j] {
				seen[j] = true
				succ[bi] = append(succ[bi], j)
			}
		}
	}

	useB := make([][]uint64, len(f.Blocks))
	defB := make([][]uint64, len(f.Blocks))
	visitUses := func(in *Inst, fn func(int)) {
		for _, op := range in.Ops {
			if op.Kind == VLocal {
				if i, ok := idx[op.Name]; ok {
					fn(i)
				}
			}
		}
		for _, c := range in.Cases {
			if c.Val.Kind == VLocal {
				if i, ok := idx[c.Val.Name]; ok {
					fn(i)
				}
			}
		}
		if in.Indirect && in.Callee != "" {
			if i, ok := idx[in.Callee]; ok {
				fn(i)
			}
		}
	}
	for bi, blk := range f.Blocks {
		u, d := newBS(), newBS()
		for _, in := range blk.Insts {
			visitUses(in, func(i int) {
				if !has(d, i) {
					set(u, i)
				}
			})
			if i, ok := idx[in.Dst]; ok {
				set(d, i)
			}
		}
		useB[bi], defB[bi] = u, d
	}

	liveIn := make([][]uint64, len(f.Blocks))
	liveOut := make([][]uint64, len(f.Blocks))
	for i := range liveIn {
		liveIn[i], liveOut[i] = newBS(), newBS()
	}
	for pass := 0; pass <= len(f.Blocks); pass++ {
		changed := false
		for bi := len(f.Blocks) - 1; bi >= 0; bi-- {
			out := newBS()
			for _, s := range succ[bi] {
				for w := range out {
					out[w] |= liveIn[s][w]
				}
			}
			in := newBS()
			for w := range in {
				in[w] = useB[bi][w] | (out[w] &^ defB[bi][w])
			}
			same := true
			for w := range in {
				if in[w] != liveIn[bi][w] || out[w] != liveOut[bi][w] {
					same = false
					break
				}
			}
			if !same {
				liveIn[bi], liveOut[bi] = in, out
				changed = true
			}
		}
		if !changed {
			break
		}
	}

	adj := make([][]bool, n)
	for i := range adj {
		adj[i] = make([]bool, n)
	}
	addEdge := func(a, b int) {
		if a == b {
			return
		}
		adj[a][b], adj[b][a] = true, true
	}
	addClique := func(b []uint64) {
		var live []int
		for i := 0; i < n; i++ {
			if has(b, i) {
				live = append(live, i)
			}
		}
		for i := 0; i < len(live); i++ {
			for j := i + 1; j < len(live); j++ {
				addEdge(live[i], live[j])
			}
		}
	}
	for bi := range f.Blocks {
		addClique(liveIn[bi])
		addClique(liveOut[bi])
	}
	for bi, blk := range f.Blocks {
		live := append([]uint64(nil), liveOut[bi]...)
		for k := len(blk.Insts) - 1; k >= 0; k-- {
			in := blk.Insts[k]
			var uses []int
			visitUses(in, func(i int) { uses = append(uses, i) })
			if di, ok := idx[in.Dst]; ok {
				for v := 0; v < n; v++ {
					if has(live, v) {
						addEdge(di, v)
					}
				}
				for _, u := range uses {
					addEdge(di, u)
				}
			}
			if di, ok := idx[in.Dst]; ok {
				clr(live, di)
			}
			for _, u := range uses {
				set(live, u)
			}
		}
	}

	// DSATUR keeps the colour count small on the small permanent set.
	color := make([]int, n)
	for i := range color {
		color[i] = -1
	}
	numColors := 0
	for step := 0; step < n; step++ {
		best, bestSat, bestDeg := -1, -1, -1
		for i := 0; i < n; i++ {
			if color[i] >= 0 {
				continue
			}
			sat := map[int]bool{}
			deg := 0
			for j := 0; j < n; j++ {
				if !adj[i][j] {
					continue
				}
				deg++
				if color[j] >= 0 {
					sat[color[j]] = true
				}
			}
			if len(sat) > bestSat || (len(sat) == bestSat &&
				(deg > bestDeg || (deg == bestDeg && (best < 0 || i < best)))) {
				best, bestSat, bestDeg = i, len(sat), deg
			}
		}
		used := map[int]bool{}
		for j := 0; j < n; j++ {
			if adj[best][j] && color[j] >= 0 {
				used[color[j]] = true
			}
		}
		c := 0
		for used[c] {
			c++
		}
		color[best] = c
		if c+1 > numColors {
			numColors = c + 1
		}
	}
	res := map[string]int{}
	ty := map[string]*Type{}
	for i, c := range cs {
		res[c.name] = color[i]
		ty[c.name] = c.ty
	}
	return res, numColors, ty
}

func layoutSlots(f *Func, base, reserve int, skipSet map[string]string, thumb bool) *slotLayout {
	L := &slotLayout{
		slots:   map[string]int{},
		allocas: map[string]int{},
		phiTmp:  map[string]int{},
		slotTy:  map[string]*Type{},
	}

	dstTy := func(in *Inst) *Type {
		return instResultType(in)
	}

	// Collect definitions and uses per block.  A value used in another block
	// (or by a phi, whose copies run in the predecessor) must not live in the
	// per-block pool.
	defBlock := map[string]int{}
	cross := map[string]bool{}
	useBlocks := map[string]map[int]bool{}
	uses := map[string]int{}
	phiUses := map[string]bool{}
	addUse := func(v Value, bi int) {
		if v.Kind != VLocal {
			return
		}
		uses[v.Name]++
		if useBlocks[v.Name] == nil {
			useBlocks[v.Name] = map[int]bool{}
		}
		useBlocks[v.Name][bi] = true
	}
	for bi, blk := range f.Blocks {
		for _, in := range blk.Insts {
			if in.Dst != "" {
				defBlock[in.Dst] = bi
			}
			for _, op := range in.Ops {
				addUse(op, bi)
			}
			for _, c := range in.Cases {
				addUse(c.Val, bi)
			}
			if in.Indirect && in.Callee != "" {
				addUse(Value{Kind: VLocal, Name: in.Callee}, bi)
			}
			if in.Op == "phi" {
				for _, op := range in.Ops {
					if op.Kind == VLocal {
						phiUses[op.Name] = true
					}
				}
			}
		}
	}
	for name, bs := range useBlocks {
		db := defBlock[name]
		for b := range bs {
			if b != db {
				cross[name] = true
			}
		}
	}
	L.cross = cross
	// A direct alloca's pointer is always rematerialised as sp+offset; it is
	// never stored in or reloaded from an SSA slot.  Do not reserve a dead
	// pointer word when such a scalar alloca is accessed from multiple blocks
	// (short-circuit booleans, for example, are entry allocas used on both
	// arms).
	directAlloca := findDirectAllocas(f)

	cur := base + reserve

	// Mark the values that need permanent slots: values crossing blocks,
	// used by a phi, or wider/over-aligned than one word.  Everything else
	// stays in the per-block liveness pool below.
	permanent := map[string]bool{}
	for _, blk := range f.Blocks {
		for _, in := range blk.Insts {
			if in.Dst == "" || in.Op == "alloca" || skipSet[in.Dst] != "" {
				continue
			}
			ty := dstTy(in)
			if ty.Size() > 4 || ty.Align() > 4 || cross[in.Dst] || phiUses[in.Dst] || in.Op == "phi" {
				permanent[in.Dst] = true
			}
		}
	}

	// Simulate the per-block pool first, before placing anything else.  The
	// pool is the hot set, so it goes at the bottom of the frame where Thumb
	// and RVC have a short load/store offset.  Permanent slots move above it.
	poolIdx := map[string]int{}
	maxNext := 0
	for _, blk := range f.Blocks {
		lastUse := blockLastUses(blk)
		if thumb {
			extendGEPOperandLastUses(blk, lastUse)
		}
		free := []int{}
		next := 0
		pool := map[string]int{}
		freeName := func(name string) {
			if idx, ok := pool[name]; ok {
				free = append(free, idx)
				delete(pool, name)
			}
		}
		for i, in := range blk.Insts {
			if in.Dst != "" && !permanent[in.Dst] && in.Op != "alloca" && skipSet[in.Dst] == "" {
				ty := dstTy(in)
				if ty.Size() <= 4 && ty.Align() <= 4 {
					var idx int
					if len(free) > 0 {
						idx = free[len(free)-1]
						free = free[:len(free)-1]
					} else {
						idx = next
						next++
					}
					pool[in.Dst] = idx
					poolIdx[in.Dst] = idx
					L.slotTy[in.Dst] = ty
				}
			}
			for _, op := range in.Ops {
				if op.Kind == VLocal && lastUse[op.Name] == i {
					freeName(op.Name)
				}
			}
			for _, c := range in.Cases {
				if c.Val.Kind == VLocal && lastUse[c.Val.Name] == i {
					freeName(c.Val.Name)
				}
			}
			if in.Indirect && in.Callee != "" && lastUse[in.Callee] == i {
				freeName(in.Callee)
			}
			if in.Dst != "" && lastUse[in.Dst] == i {
				freeName(in.Dst)
			}
		}
		if next > maxNext {
			maxNext = next
		}
	}
	putAlloca := func(in *Inst) {
		if skipSet[in.Dst] != "" {
			return
		}
		cur = align(cur, in.Ty.Align())
		L.allocas[in.Dst] = cur
		// Word-rounded objects need whole words so aggregate copies cannot
		// overwrite the next object.  Scalar byte and halfword allocas are
		// only reached by sized byte/halfword accesses, so pack them at their
		// real size; a function with many _Bool short-circuit slots otherwise
		// pays four bytes for every flag.
		sz := in.Ty.Size()
		if in.Ty.Kind != KInt || sz >= 4 {
			sz = align(sz, 4)
		}
		if sz < 1 {
			sz = 1
		}
		cur += sz
		if cur < 4 {
			cur = 4
		}
		if (phiUses[in.Dst] || cross[in.Dst]) && !directAlloca[in.Dst] {
			cur = align(cur, 4)
			L.slots[in.Dst] = cur
			L.slotTy[in.Dst] = dstTy(in)
			cur += 4
		}
	}

	// Thumb needs short sp-relative offsets for hot scalar locals, so there
	// the scalar allocas sit at the bottom and the pool right above them.
	// RV32 keeps the pool first, then its scalar allocas.  Small aggregates
	// follow the permanent slots; only truly large objects go to the top,
	// where a rematerialised address is cheap because they are rare.
	if thumb {
		for _, blk := range f.Blocks {
			for _, in := range blk.Insts {
				if in.Op == "alloca" && in.Dst != "" && !isAggregateAlloca(in.Ty) {
					putAlloca(in)
				}
			}
		}
	}

	// The pool is the hot set, so it goes near the bottom of the frame where
	// Thumb and RVC have a short load/store offset.
	poolBase := align(cur, 4)
	L.poolLo = poolBase
	cur = poolBase + maxNext*4
	L.poolHi = cur

	if !thumb {
		for _, blk := range f.Blocks {
			for _, in := range blk.Insts {
				if in.Op == "alloca" && in.Dst != "" && !isAggregateAlloca(in.Ty) {
					putAlloca(in)
				}
			}
		}
	}

	// Parameters and permanent slots, hottest first.  This keeps the most
	// frequently read values at the short-offset end of the frame.
	type permItem struct {
		name string
		ty   *Type
		freq int
	}
	var items []permItem
	for _, p := range f.Params {
		ty := p.Ty
		if ty == nil {
			ty = &Type{Kind: KPtr}
		}
		items = append(items, permItem{p.Name, ty, uses[p.Name] + 1})
	}
	for _, blk := range f.Blocks {
		for _, in := range blk.Insts {
			if in.Dst == "" || in.Op == "alloca" || skipSet[in.Dst] != "" || !permanent[in.Dst] {
				continue
			}
			items = append(items, permItem{in.Dst, dstTy(in), uses[in.Dst] + 1})
		}
	}
	reuseColor, reuseColors, reuseTy := planPermanentSlots(f, permanent, skipSet, phiUses)
	sort.Slice(items, func(i, j int) bool {
		if items[i].freq != items[j].freq {
			return items[i].freq > items[j].freq
		}
		return items[i].name < items[j].name
	})
	for _, it := range items {
		if _, ok := reuseColor[it.name]; ok {
			continue
		}
		sz := align(it.ty.Size(), 4)
		if sz < 4 {
			sz = 4
		}
		cur = align(cur, max(4, min(8, it.ty.Align())))
		L.slots[it.name] = cur
		L.slotTy[it.name] = it.ty
		cur += sz
	}
	if reuseColors > 0 {
		cur = align(cur, 4)
		reuseBase := cur
		for name, c := range reuseColor {
			L.slots[name] = reuseBase + c*4
			L.slotTy[name] = reuseTy[name]
		}
		cur += reuseColors * 4
	}

	for _, blk := range f.Blocks {
		for _, in := range blk.Insts {
			if in.Op != "phi" {
				continue
			}
			sz := align(dstTy(in).Size(), 4)
			if sz < 4 {
				sz = 4
			}
			cur = align(cur, 4)
			L.phiTmp[in.Dst] = cur
			cur += sz
		}
	}

	// Small aggregates (a local struct or small array) still live near the
	// scalar slots; only objects larger than the short-offset window go to
	// the top of the frame, after the permanent slots and phi temporaries.
	for _, large := range []bool{false, true} {
		for _, blk := range f.Blocks {
			for _, in := range blk.Insts {
				if in.Op == "alloca" && in.Dst != "" && isAggregateAlloca(in.Ty) &&
					isLargeAlloca(in.Ty) == large {
					putAlloca(in)
				}
			}
		}
	}

	// Assign the pool slots at the bottom of the frame.  Hot block-local
	// values get the lowest indices: the pool can reuse an index over time,
	// so rank each index by the total number of accesses to its values.
	freq := map[int]int{}
	for name, idx := range poolIdx {
		freq[idx] += uses[name] + 1
	}
	order := make([]int, maxNext)
	for i := range order {
		order[i] = i
	}
	sort.Slice(order, func(a, b int) bool {
		if freq[order[a]] != freq[order[b]] {
			return freq[order[a]] > freq[order[b]]
		}
		return order[a] < order[b]
	})
	rank := make([]int, maxNext)
	for r, idx := range order {
		rank[idx] = r
	}
	for name, idx := range poolIdx {
		L.slots[name] = poolBase + rank[idx]*4
	}
	L.end = cur
	return L
}
