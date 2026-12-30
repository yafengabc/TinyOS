package compiler

import (
	"math/bits"
	"sort"
)

type bitset []uint64

func newBitset(n int) bitset { return make(bitset, (n+63)/64) }

func (b bitset) set(i int) {
	if i < 0 {
		return
	}
	b[i>>6] |= 1 << uint(i&63)
}
func (b bitset) clear(i int) { b[i>>6] &^= 1 << uint(i&63) }
func (b bitset) has(i int) bool {
	if i < 0 || i>>6 >= len(b) {
		return false
	}
	return b[i>>6]&(1<<uint(i&63)) != 0
}
func (b bitset) clone() bitset {
	c := make(bitset, len(b))
	copy(c, b)
	return c
}
func (b bitset) or(o bitset) {
	for i := range b {
		b[i] |= o[i]
	}
}
func (b bitset) andNot(o bitset) {
	for i := range b {
		b[i] &^= o[i]
	}
}
func (b bitset) equal(o bitset) bool {
	if len(b) != len(o) {
		return false
	}
	for i := range b {
		if b[i] != o[i] {
			return false
		}
	}
	return true
}
func (b bitset) forEach(fn func(int)) {
	for wi, word := range b {
		for word != 0 {
			t := bits.TrailingZeros64(word)
			fn(wi*64 + t)
			word &^= 1 << uint(t)
		}
	}
}

func instrUseRegs(in *Instr) []int {
	var uses []int
	in.eachUseRO(func(op Operand) {
		if op.Kind == OpndReg {
			uses = append(uses, op.Reg)
		}
	})
	return uses
}

type RegAllocConfig struct {
	// Palette is the ordered list of allocatable physical register ids.
	// For RIR8 these are RIR register numbers; for RV32 they are indices into
	// the s-register list.
	Palette []int
	// Fixed precolors a vreg. Fixed colors are removed from Palette for all
	// other vregs when ReserveFixed is true.
	Fixed         map[int]int
	ReserveFixed  bool
	CoalesceMoves bool
	// Pref suggests a preferred color id for a vreg (e.g. a0 for call
	// results / return values, aN for call arguments). Ignored if the color
	// is unavailable or disallowed by the call-crossing constraint.
	Pref map[int]int
	// CalleeColors > 0 enables a mixed caller/callee-saved palette: colors
	// below CalleeColors are callee-saved and survive calls. Values live
	// across a call are restricted to those colors; other values prefer
	// caller-saved colors (>= CalleeColors) to avoid save/restore traffic.
	CalleeColors int
	// CompressBenefit scores vregs that benefit from a compressed base/operand
	// register (s0/s1 in the mixed RV32 palette). Cross-call values with the
	// highest scores are swapped into those registers after coloring.
	CompressBenefit map[int]int
	// ReuseSpills shares spill slots between non-interfering spilled values
	// (and move-related values with no interference edge), shrinking frames
	// and eliminating spill-to-spill copies.
	ReuseSpills bool
	// SpillUseWeight weights uses more than definitions in the spill cost;
	// zero/one keeps the original equal weighting.
	SpillUseWeight int
	// SpillDegreeSquared selects cost/degree^2 instead of cost/degree as the
	// spill priority, favoring high-degree low-cost spill candidates.
	SpillDegreeSquared bool
	// SpillLoopWeight multiplies spill costs by a natural-loop nesting
	// weight, keeping hot loop values in registers at the expense of cold
	// code outside loops (-O2).
	SpillLoopWeight bool
}

type RegAllocResult struct {
	Color     map[int]int // vreg -> physical color id (from Palette or Fixed)
	SpillSlot map[int]int // vreg -> spill slot index
	NumSpills int
	Active    map[int]bool
	UsedColor map[int]bool // colors actually needed by active vregs
}

// analyzeLiveness computes per-block use/def, live-in/live-out and an
// interference graph for non-SSA IR (after phi elimination).
type livenessInfo struct {
	n        int
	preds    [][]int
	succs    [][]int
	use, def []bitset
	liveIn   []bitset
	liveOut  []bitset
}

func analyzeLiveness(fn *Func) *livenessInfo {
	nreg := len(fn.VTypes)
	nb := len(fn.Blocks)
	li := &livenessInfo{
		n:       nreg,
		use:     make([]bitset, nb),
		def:     make([]bitset, nb),
		liveIn:  make([]bitset, nb),
		liveOut: make([]bitset, nb),
	}
	li.preds, li.succs = buildCFG(fn)
	for b := 0; b < nb; b++ {
		li.use[b] = newBitset(nreg)
		li.def[b] = newBitset(nreg)
		li.liveIn[b] = newBitset(nreg)
		li.liveOut[b] = newBitset(nreg)
		// Block-level use/def: a register is in use if read before any write
		// in the block; in def if written anywhere.
		for i := range fn.Blocks[b].Instrs {
			in := &fn.Blocks[b].Instrs[i]
			for _, u := range instrUseRegs(in) {
				if !li.def[b].has(u) {
					li.use[b].set(u)
				}
			}
			if d, ok := in.writesVReg(); ok {
				li.def[b].set(d)
			}
		}
	}
	// Iterative backward dataflow.
	for {
		changed := false
		for b := nb - 1; b >= 0; b-- {
			lo := newBitset(nreg)
			for _, s := range li.succs[b] {
				lo.or(li.liveIn[s])
			}
			if !lo.equal(li.liveOut[b]) {
				li.liveOut[b] = lo
				changed = true
			}
			in := lo.clone()
			in.andNot(li.def[b])
			in.or(li.use[b])
			if !in.equal(li.liveIn[b]) {
				li.liveIn[b] = in
				changed = true
			}
		}
		if !changed {
			break
		}
	}
	return li
}

// loopBlockWeights returns a natural-loop nesting weight per block: 1 outside
// loops, 8 for one level, 64 for two, 512 for three or more.
func loopBlockWeights(fn *Func) []int {
	return loopBlockWeightsMode(fn, false)
}

// callFreeLoopBlockWeights is loopBlockWeights restricted to natural loops
// whose body contains no calls. Hoisting a constant in a call-containing loop
// would force it into a callee-saved register and pay a frame save/restore on
// every call, which usually loses to simply rematerializing the constant.
func callFreeLoopBlockWeights(fn *Func) []int {
	return loopBlockWeightsMode(fn, true)
}

func loopBlockWeightsMode(fn *Func, callFreeOnly bool) []int {
	nb := len(fn.Blocks)
	weights := make([]int, nb)
	for i := range weights {
		weights[i] = 1
	}
	if nb == 0 {
		return weights
	}
	preds, succs := buildCFG(fn)
	depth := make([]int, nb)
	color := make([]int, nb)
	seenEdge := map[[2]int]bool{}
	var walk func(int)
	walk = func(b int) {
		color[b] = 1
		for _, s := range succs[b] {
			if s < 0 || s >= nb {
				continue
			}
			if color[s] == 1 {
				key := [2]int{b, s}
				if seenEdge[key] {
					continue
				}
				seenEdge[key] = true
				body := map[int]bool{s: true}
				stack := []int{b}
				for len(stack) > 0 {
					q := stack[len(stack)-1]
					stack = stack[:len(stack)-1]
					if q < 0 || q >= nb || body[q] {
						continue
					}
					body[q] = true
					for _, p := range preds[q] {
						if p >= 0 && p < nb && !body[p] {
							stack = append(stack, p)
						}
					}
				}
				if callFreeOnly {
					hasCall := false
					for q := range body {
						for i := range fn.Blocks[q].Instrs {
							switch fn.Blocks[q].Instrs[i].Op {
							case OpCall, OpCallIndirect, OpTailCall, OpInlineAsm:
								hasCall = true
							}
						}
						if hasCall {
							break
						}
					}
					if hasCall {
						continue
					}
				}
				for q := range body {
					depth[q]++
				}
			} else if color[s] == 0 {
				walk(s)
			}
		}
		color[b] = 2
	}
	if fn.Entry >= 0 && fn.Entry < nb {
		walk(fn.Entry)
	}
	for b, d := range depth {
		if d > 3 {
			d = 3
		}
		if d > 0 {
			weights[b] = 1 << uint(3*d)
		}
	}
	return weights
}

// allocRegisters runs graph coloring with move coalescing hints and spills.
func allocRegisters(fn *Func, cfg RegAllocConfig) *RegAllocResult {
	li := analyzeLiveness(fn)
	n := li.n
	active := make([]bool, n)
	spillCost := make([]int, n)
	blockSpillWeight := make([]int, len(fn.Blocks))
	for i := range blockSpillWeight {
		blockSpillWeight[i] = 1
	}
	if cfg.SpillLoopWeight {
		blockSpillWeight = loopBlockWeights(fn)
	}
	for bi, blk := range fn.Blocks {
		bw := blockSpillWeight[bi]
		for i := range blk.Instrs {
			in := &blk.Instrs[i]
			useWeight := cfg.SpillUseWeight
			if useWeight < 1 {
				useWeight = 1
			}
			useWeight *= bw
			for _, u := range instrUseRegs(in) {
				if u >= 0 && u < n {
					active[u] = true
					spillCost[u] += useWeight
				}
			}
			if d, ok := in.writesVReg(); ok && d >= 0 && d < n {
				active[d] = true
				spillCost[d] += bw
			}
		}
	}
	for _, p := range fn.Params {
		if p >= 0 && p < n {
			active[p] = true
		}
	}
	// Remove reserved fixed colors from palette.
	fixedColors := map[int]bool{}
	if cfg.ReserveFixed {
		for _, c := range cfg.Fixed {
			fixedColors[c] = true
		}
	}
	var palette []int
	for _, c := range cfg.Palette {
		if !fixedColors[c] {
			palette = append(palette, c)
		}
	}
	k := len(palette)

	// For a mixed palette, find vregs that must survive across a call.
	var crossCall map[int]bool
	var palCallee, palCaller []int
	var paramPref map[int]int
	if cfg.CalleeColors > 0 {
		crossCall = map[int]bool{}
		for b, blk := range fn.Blocks {
			live := li.liveOut[b].clone()
			for i := len(blk.Instrs) - 1; i >= 0; i-- {
				in := &blk.Instrs[i]
				def, hasDef := in.writesVReg()
				if in.Op == OpCall || in.Op == OpCallIndirect || in.Op == OpTailCall {
					live.forEach(func(v int) {
						if v != def {
							crossCall[v] = true
						}
					})
				}
				if hasDef {
					live.clear(def)
				}
				for _, u := range instrUseRegs(in) {
					live.set(u)
				}
			}
		}
		for _, c := range palette {
			if c < cfg.CalleeColors {
				palCallee = append(palCallee, c)
			} else {
				palCaller = append(palCaller, c)
			}
		}
		// Prefer incoming argument registers for parameters that do not need
		// to survive a call, avoiding prologue parameter copies.
		paramPref = map[int]int{}
		for i, p := range fn.Params {
			if i < 8 && !crossCall[p] {
				paramPref[p] = cfg.CalleeColors + i
			}
		}
	}

	// Build interference graph over active, non-fixed registers.
	adj := make([]bitset, n)
	for i := range adj {
		adj[i] = newBitset(n)
	}
	addEdge := func(a, b int) {
		if a < 0 || b < 0 || a >= n || b >= n || a == b {
			return
		}
		adj[a].set(b)
		adj[b].set(a)
	}
	// Parameters are all defined simultaneously at entry, so they mutually
	// interfere even if one is only used after another dies.
	for i := 0; i < len(fn.Params); i++ {
		for j := i + 1; j < len(fn.Params); j++ {
			addEdge(fn.Params[i], fn.Params[j])
		}
	}
	for b := 0; b < len(fn.Blocks); b++ {
		live := li.liveOut[b].clone()
		instrs := fn.Blocks[b].Instrs
		for i := len(instrs) - 1; i >= 0; i-- {
			in := &instrs[i]
			uses := instrUseRegs(in)
			def, hasDef := in.writesVReg()
			if hasDef {
				// Def interferes with everything live after it.
				live.forEach(func(v int) {
					if v == def {
						return
					}
					if cfg.CoalesceMoves && in.Op == OpMov && in.X.Kind == OpndReg && in.X.Reg == v {
						return
					}
					addEdge(def, v)
				})
			}
			// Two live source operands of one instruction must occupy
			// different registers. A destination may share a register with a
			// dead source because RV32 reads all sources before writing the
			// destination (this is what lets loop-carried values coalesce).
			for a := 0; a < len(uses); a++ {
				for c := a + 1; c < len(uses); c++ {
					if uses[a] != uses[c] {
						addEdge(uses[a], uses[c])
					}
				}
			}
			if hasDef {
				live.clear(def)
			}
			for _, u := range uses {
				live.set(u)
			}
		}
	}

	// Move hints: partner vregs related by copy instructions.
	movePartners := make([][]int, n)
	if cfg.CoalesceMoves {
		for _, blk := range fn.Blocks {
			for i := range blk.Instrs {
				in := &blk.Instrs[i]
				if in.Op == OpMov && in.X.Kind == OpndReg && in.Dst >= 0 && in.Dst < n && in.X.Reg >= 0 && in.X.Reg < n && in.Dst != in.X.Reg {
					movePartners[in.Dst] = append(movePartners[in.Dst], in.X.Reg)
					movePartners[in.X.Reg] = append(movePartners[in.X.Reg], in.Dst)
				}
			}
		}
	}

	// Nodes to color: active, non-fixed registers.
	remaining := map[int]bool{}
	for v := 0; v < n; v++ {
		if active[v] {
			if _, fixed := cfg.Fixed[v]; !fixed {
				remaining[v] = true
			}
		}
	}
	degree := func(v int, rem map[int]bool) int {
		d := 0
		adj[v].forEach(func(u int) {
			if rem[u] {
				d++
			}
		})
		return d
	}
	var stack []int
	removed := make([]bool, n)
	// Simplify: repeatedly remove nodes with degree < k; if none, spill the
	// highest-degree node (optimistic coloring may still assign it a color).
	avail := func(v int) int {
		if crossCall != nil && crossCall[v] && len(palCallee) > 0 {
			return len(palCallee)
		}
		return k
	}
	for len(remaining) > 0 {
		pick := -1
		lowest := 1 << 30
		for v := range remaining {
			d := degree(v, remaining)
			if d < avail(v) {
				if d < lowest || (d == lowest && (pick < 0 || v < pick)) {
					lowest = d
					pick = v
				}
			}
		}
		if pick < 0 {
			// Spill candidate: classical cost/degree heuristic using static
			// use+def counts. Spilling a rarely used value minimizes reload
			// stores around the remaining hot values.
			bestC, bestD := 1, 1
			for v := range remaining {
				d := degree(v, remaining)
				if d < 1 {
					d = 1
				}
				c := spillCost[v]
				if c < 1 {
					c = 1
				}
				better := pick < 0
				if !better {
					var lhs, rhs int64
					if cfg.SpillDegreeSquared {
						lhs = int64(c) * int64(bestD) * int64(bestD)
						rhs = int64(bestC) * int64(d) * int64(d)
					} else {
						lhs = int64(c) * int64(bestD)
						rhs = int64(bestC) * int64(d)
					}
					better = lhs < rhs || (lhs == rhs && v < pick)
				}
				if better {
					pick = v
					bestC, bestD = c, d
				}
			}
		}
		delete(remaining, pick)
		stack = append(stack, pick)
		removed[pick] = true
	}
	// Ensure deterministic push order? stack built from picks; popping gives
	// reverse. Assignment result does not depend on push order for validity.

	color := map[int]int{}
	fixed := map[int]int{}
	for v, c := range cfg.Fixed {
		fixed[v] = c
		// Fixed (precolored) vregs are allocated too; expose them through
		// Color so code generators can read their physical register directly.
		color[v] = c
	}
	spillSlot := map[int]int{}
	numSpills := 0
	for i := len(stack) - 1; i >= 0; i-- {
		v := stack[i]
		used := map[int]bool{}
		adj[v].forEach(func(u int) {
			if c, ok := color[u]; ok {
				used[c] = true
			}
			if c, ok := fixed[u]; ok {
				used[c] = true
			}
		})
		// Ordered candidate colors for this vreg. With a mixed palette,
		// call-crossing values may only use callee-saved colors, while other
		// values prefer caller-saved colors to avoid save/restore traffic.
		var opts []int
		if crossCall != nil {
			if crossCall[v] {
				opts = palCallee
			} else {
				opts = append(append([]int(nil), palCaller...), palCallee...)
			}
		} else {
			opts = palette
		}
		// Prefer colors of move partners (coalescing) when available.
		chosen := -1
		seenHint := map[int]bool{}
		for _, p := range movePartners[v] {
			var pc int
			var ok bool
			if pc, ok = color[p]; !ok {
				pc, ok = fixed[p]
			}
			if ok && !used[pc] && !seenHint[pc] {
				seenHint[pc] = true
				allowed := false
				for _, c := range opts {
					if c == pc {
						allowed = true
						break
					}
				}
				if allowed {
					chosen = pc
					break
				}
			}
		}
		if chosen < 0 {
			if pc, ok := paramPref[v]; ok && !used[pc] {
				for _, c := range opts {
					if c == pc {
						chosen = pc
						break
					}
				}
			}
		}
		if chosen < 0 && cfg.Pref != nil {
			if pc, ok := cfg.Pref[v]; ok && !used[pc] {
				for _, c := range opts {
					if c == pc {
						chosen = pc
						break
					}
				}
			}
		}
		if chosen < 0 {
			for _, c := range opts {
				if !used[c] {
					chosen = c
					break
				}
			}
		}
		if chosen < 0 {
			spillSlot[v] = numSpills
			numSpills++
		} else {
			color[v] = chosen
		}
	}
	if len(cfg.CompressBenefit) > 0 && cfg.CalleeColors >= 2 {
		// Greedily put high-benefit cross-call values into the compressed
		// callee-saved colors s0/s1. Colors may be shared by non-interfering
		// vregs, so a candidate can take s0/s1 directly when no neighbour uses
		// it, or displace lower-benefit neighbours to other free colors.
		benefit := cfg.CompressBenefit
		var cands []int
		for v := range benefit {
			if active[v] && benefit[v] > 0 {
				cands = append(cands, v)
			}
		}
		sort.Slice(cands, func(i, j int) bool {
			bi, bj := benefit[cands[i]], benefit[cands[j]]
			if bi != bj {
				return bi > bj
			}
			return cands[i] < cands[j]
		})
		neighborsWithColor := func(v, c int, skip int) []int {
			var out []int
			adj[v].forEach(func(w int) {
				if w == skip {
					return
				}
				if cw, ok := color[w]; ok && cw == c {
					out = append(out, w)
				}
			})
			return out
		}
		colorAllowedFor := func(v, c int) bool {
			inPalette := false
			for _, pc := range palette {
				if pc == c {
					inPalette = true
					break
				}
			}
			if !inPalette {
				return false
			}
			if crossCall != nil && crossCall[v] && c >= cfg.CalleeColors {
				return false
			}
			return true
		}
		for _, v := range cands {
			cv, ok := color[v]
			if !ok || cv < 2 || cv >= cfg.CalleeColors {
				continue
			}
			if crossCall != nil && !crossCall[v] {
				continue
			}
			if _, isFixed := cfg.Fixed[v]; isFixed {
				continue
			}
			for t := 0; t < 2; t++ {
				// A reserved color (for example s0 as a compressed global
				// base) must stay unavailable to ordinary values.
				if !colorAllowedFor(v, t) {
					continue
				}
				nb := neighborsWithColor(v, t, -1)
				if len(nb) == 0 {
					color[v] = t
					break
				}
				plan := make(map[int]int, len(nb))
				ok := true
				for _, u := range nb {
					if _, isFixed := cfg.Fixed[u]; isFixed {
						ok = false
						break
					}
					if benefit[u] >= benefit[v] {
						ok = false
						break
					}
					alt := -1
					if len(neighborsWithColor(u, cv, v)) == 0 && colorAllowedFor(u, cv) {
						alt = cv
					} else {
						for _, cand := range palette {
							if cand == t || !colorAllowedFor(u, cand) {
								continue
							}
							if len(neighborsWithColor(u, cand, v)) == 0 {
								alt = cand
								break
							}
						}
					}
					if alt < 0 {
						ok = false
						break
					}
					plan[u] = alt
				}
				if !ok {
					continue
				}
				color[v] = t
				for u, alt := range plan {
					color[u] = alt
				}
				break
			}
		}
	}
	if cfg.CoalesceMoves {
		// Post-coloring biased coalescing: when a copy instruction connects
		// two vregs that ended up in different registers, try to recolor one
		// of them to the partner's register if that does not conflict with any
		// interfering neighbor. Unlike the greedy hint during coloring this
		// also works when the source is colored after the destination (phi
		// copies, loop-carried values, etc.).
		type movePair struct{ a, b int }
		var moves []movePair
		for _, blk := range fn.Blocks {
			for i := range blk.Instrs {
				in := &blk.Instrs[i]
				if in.Op == OpMov && in.X.Kind == OpndReg && in.Dst >= 0 && in.X.Reg >= 0 && in.Dst != in.X.Reg {
					if _, ok := color[in.Dst]; ok {
						if _, ok2 := color[in.X.Reg]; ok2 {
							moves = append(moves, movePair{in.Dst, in.X.Reg})
						}
					}
				}
			}
		}
		colorAllowed := func(v, target int) bool {
			if _, isFixed := cfg.Fixed[v]; isFixed {
				return false
			}
			// Do not give up an ABI-preferred color (call argument, result or
			// parameter register): the move saved by coalescing would just
			// reappear at the call boundary.
			if cur, ok := color[v]; ok {
				if p, ok := cfg.Pref[v]; ok && cur == p && target != p {
					return false
				}
				if paramPref != nil {
					if p, ok := paramPref[v]; ok && cur == p && target != p {
						return false
					}
				}
			}
			if crossCall != nil && crossCall[v] && len(palCallee) > 0 && target >= cfg.CalleeColors {
				return false
			}
			found := false
			for _, c := range palette {
				if c == target {
					found = true
					break
				}
			}
			return found
		}
		colorFreeAt := func(v, target int) bool {
			blocked := false
			adj[v].forEach(func(u int) {
				if !blocked {
					if cu, ok := color[u]; ok && cu == target {
						blocked = true
					}
				}
			})
			return !blocked
		}
		satCount := func(v, col int) int {
			n := 0
			for _, p := range movePartners[v] {
				if pc, ok := color[p]; ok && pc == col {
					n++
				}
			}
			return n
		}
		for pass := 0; pass < 4; pass++ {
			changed := false
			for _, mp := range moves {
				ca, oka := color[mp.a]
				cb, okb := color[mp.b]
				if !oka || !okb || ca == cb {
					continue
				}
				// Try moving b onto a, then a onto b. Skip fixed endpoints,
				// and only recolor when this strictly increases the number of
				// copy instructions whose endpoints share a register (so we
				// do not break another already-coalesced copy).
				if satCount(mp.b, ca) > satCount(mp.b, cb) &&
					colorAllowed(mp.b, ca) && colorFreeAt(mp.b, ca) {
					color[mp.b] = ca
					changed = true
					continue
				}
				if satCount(mp.a, cb) > satCount(mp.a, ca) &&
					colorAllowed(mp.a, cb) && colorFreeAt(mp.a, cb) {
					color[mp.a] = cb
					changed = true
				}
			}
			if !changed {
				break
			}
		}
	}
	res := &RegAllocResult{
		Color:     color,
		SpillSlot: spillSlot,
		NumSpills: numSpills,
		Active:    map[int]bool{},
		UsedColor: map[int]bool{},
	}
	for v := 0; v < n; v++ {
		if active[v] {
			res.Active[v] = true
		}
	}
	for v, c := range color {
		if active[v] {
			res.UsedColor[c] = true
		}
	}
	// Deterministic spill slot ordering by vreg id (helpful for stable output).
	if numSpills > 0 {
		var vs []int
		for v := range spillSlot {
			vs = append(vs, v)
		}
		sort.Ints(vs)
		if cfg.ReuseSpills {
			slotOf := map[int]int{}
			nextSlot := 0
			for _, v := range vs {
				used := map[int]bool{}
				adj[v].forEach(func(u int) {
					if s, ok := slotOf[u]; ok {
						used[s] = true
					}
				})
				slot := 0
				for used[slot] {
					slot++
				}
				slotOf[v] = slot
				spillSlot[v] = slot
				if slot+1 > nextSlot {
					nextSlot = slot + 1
				}
			}
			numSpills = nextSlot
		} else {
			for i, v := range vs {
				spillSlot[v] = i
			}
		}
		res.SpillSlot = spillSlot
	}
	return res
}

// layoutBlocks orders blocks for code generation. It follows CFG successors
// to maximize fallthrough and avoid unconditional jumps, and prefers blocks
// whose predecessors are already placed when starting a new trace.
func layoutBlocks(fn *Func) []*Block {
	return layoutBlocksMode(fn, 0)
}

func layoutBlocksMode(fn *Func, mode int) []*Block {
	n := len(fn.Blocks)
	if n == 0 {
		return nil
	}
	preds, succs := buildCFG(fn)
	placed := make([]bool, n)
	order := make([]*Block, 0, n)
	cur := fn.Entry
	for len(order) < n {
		if cur >= 0 && cur < n && !placed[cur] {
			placed[cur] = true
			order = append(order, fn.Blocks[cur])
		}
		next := -1
		if cur >= 0 && cur < n {
			var cand []int
			for _, s := range succs[cur] {
				if s >= 0 && s < n && !placed[s] {
					cand = append(cand, s)
				}
			}
			if len(cand) > 0 {
				next = cand[0]
				inCand := map[int]bool{}
				for _, s := range cand {
					inCand[s] = true
				}
				countUnplacedPreds := func(s int) int {
					u := 0
					for _, p := range preds[s] {
						if !placed[p] {
							u++
						}
					}
					return u
				}
				hasJmpToCand := func(s int) bool {
					t := blockTerm(fn, s)
					return t != nil && t.Op == OpJmp && t.Then != s && inCand[t.Then]
				}
				switch mode {
				case 1, 9:
					// Prefer the successor with the fewest unplaced
					// predecessors: this finishes side arms before placing
					// their join block, avoiding a jump back to the join.
					best := 1 << 30
					tie := -1
					for _, s := range cand {
						u := countUnplacedPreds(s)
						if u < best {
							best, next, tie = u, s, -1
						} else if mode == 9 && u == best && tie < 0 && hasJmpToCand(s) {
							tie = s
						}
					}
					if mode == 9 && tie >= 0 {
						next = tie
					}
				case 2:
					// Fewest total predecessors.
					best := 1 << 30
					for _, s := range cand {
						if len(preds[s]) < best {
							best, next = len(preds[s]), s
						}
					}
				case 3:
					// Prefer a side arm whose only jump is another candidate.
					for _, s := range cand {
						if hasJmpToCand(s) {
							next = s
							break
						}
					}
				case 6:
					// Prefer the successor with more instructions.
					best := -1
					for _, s := range cand {
						ni := len(fn.Blocks[s].Instrs)
						if ni > best {
							best, next = ni, s
						}
					}
				case 7:
					// Fewest unplaced predecessors, then fewer total preds.
					best, bestT := 1<<30, 1<<30
					for _, s := range cand {
						u, t := countUnplacedPreds(s), len(preds[s])
						if u < best || (u == best && t < bestT) {
							best, bestT, next = u, t, s
						}
					}
				case 8:
					// Fewest unplaced predecessors, tie prefer more
					// instructions (keeps a larger arm before its join).
					best, bestI := 1<<30, -1
					for _, s := range cand {
						u, ni := countUnplacedPreds(s), len(fn.Blocks[s].Instrs)
						if u < best || (u == best && ni > bestI) {
							best, bestI, next = u, ni, s
						}
					}
				case 10:
					// Only divert to a successor with zero unplaced preds.
					for _, s := range cand {
						if countUnplacedPreds(s) == 0 {
							next = s
							break
						}
					}
				case 11:
					// Prefer the last successor (often the false arm of an
					// if/else, or the loop exit).
					next = cand[len(cand)-1]
				case 12:
					// Fewest total predecessors, tie prefer last.
					best := 1 << 30
					for _, s := range cand {
						if len(preds[s]) <= best {
							best, next = len(preds[s]), s
						}
					}
				}
			}
		}
		if next < 0 {
			// Prefer a block whose predecessors are all placed; this exposes
			// more fallthrough opportunities for subsequent traces.
			for i := 0; i < n; i++ {
				if placed[i] {
					continue
				}
				ok := true
				for _, p := range preds[i] {
					if !placed[p] {
						ok = false
						break
					}
				}
				if ok {
					next = i
					break
				}
			}
		}
		if next < 0 {
			for i := 0; i < n; i++ {
				if !placed[i] {
					next = i
					break
				}
			}
		}
		cur = next
	}
	return order
}

// pruneNoopMoves removes copy instructions that became no-ops after register
// allocation decided source and destination share the same physical register.
func pruneNoopMoves(fn *Func, alloc *RegAllocResult) {
	for _, blk := range fn.Blocks {
		out := blk.Instrs[:0]
		for _, in := range blk.Instrs {
			if in.Op == OpMov && in.X.Kind == OpndReg {
				if in.X.Reg == in.Dst {
					continue
				}
				dc, dok := alloc.Color[in.Dst]
				sc, sok := alloc.Color[in.X.Reg]
				if dok && sok && dc == sc {
					continue
				}
				ds, dsok := alloc.SpillSlot[in.Dst]
				ss, ssok := alloc.SpillSlot[in.X.Reg]
				if dsok && ssok && ds == ss {
					continue
				}
			}
			out = append(out, in)
		}
		blk.Instrs = out
	}
}
