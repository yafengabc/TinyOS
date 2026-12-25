package native32

// Loop-invariant large-constant residence.
//
// The front end keeps no SSA constant in a register across a back edge: a
// 32-bit compare bound such as 6_000_000 is rematerialised with MOVW/MOVT on
// every iteration.  On wide cores two callee-saved high registers (r10/r11)
// are often unused by planRegVars, so a constant that appears in a cyclic block
// can be built once in the prologue and copied into the instruction's scratch
// register with a single MOV instead.
//
// Correctness is deliberately decoupled from the rough loop detection here.
// The selected registers are saved/restored in the prologue/epilogue and obey
// AAPCS, so they survive calls and back edges; the prologue initialisation
// dominates every block.  The cycle analysis only decides which constants are
// worth a reserved register.  A missed or misdetected loop therefore only
// loses an optimisation, it cannot change semantics.

import "sort"

// hoistMinConst is the smallest value that needs a MOVW+MOVT pair.  Values
// encodable in one MOVW are already a single instruction and gain nothing.
const (
	hoistMinConst uint64 = 0xffff
	hoistMaxConst uint64 = 0xffffffff
)

// hoistableConst reports a positive 32-bit value that needs MOVW+MOVT.
// Sign-extended negatives and wider constants are left alone: the 32-bit
// materialisation path is not the right representation for them.
func hoistableConst(v Value) (uint64, bool) {
	if v.Kind != VInt || v.U <= hoistMinConst || v.U > hoistMaxConst {
		return 0, false
	}
	return v.U, true
}

// hoistSel names the residence register and the constant value or global
// symbol address kept in it.
type hoistSel struct {
	reg string
	val uint64
	// sym is set instead of val when the hoisted value is the address of a
	// global symbol (loaded once in the prologue into the reserved register).
	sym string
}

// armCyclicBlocks returns the blocks that can reach themselves through their
// successors.
func armCyclicBlocks(f *Func) []*Block {
	index := map[string]*Block{}
	for _, b := range f.Blocks {
		index[b.Label] = b
	}
	reachesSelf := func(start *Block) bool {
		seen := map[string]bool{}
		queue := append([]string{}, blockSuccessors(start)...)
		for len(queue) > 0 {
			label := queue[0]
			queue = queue[1:]
			if label == start.Label {
				return true
			}
			if seen[label] {
				continue
			}
			seen[label] = true
			if b := index[label]; b != nil {
				queue = append(queue, blockSuccessors(b)...)
			}
		}
		return false
	}
	var out []*Block
	for _, b := range f.Blocks {
		if reachesSelf(b) {
			out = append(out, b)
		}
	}
	return out
}

// armLoopHotConsts counts large integer constants referenced from blocks that
// lie on a CFG cycle (a block reaches itself through its successors).  This is
// intentionally simpler than building natural-loop forests: for choosing a
// residence candidate, "executed repeatedly" is the only signal needed.
func armLoopHotConsts(f *Func) map[uint64]int {
	counts := map[uint64]int{}
	for _, b := range armCyclicBlocks(f) {
		for _, in := range b.Insts {
			for _, op := range in.Ops {
				if v, ok := hoistableConst(op); ok {
					counts[v]++
				}
			}
			for _, c := range in.Cases {
				if v, ok := hoistableConst(c.Val); ok {
					counts[v]++
				}
			}
		}
	}
	return counts
}

// armLoopHotSyms counts global symbol addresses referenced from cyclic blocks.
// Materialising a symbol address costs an inline literal load plus a taken
// branch, so keeping it resident pays off quickly in an inner loop.
func armLoopHotSyms(f *Func) map[string]int {
	counts := map[string]int{}
	for _, b := range armCyclicBlocks(f) {
		for _, in := range b.Insts {
			for _, op := range in.Ops {
				if op.Kind == VGlobal {
					counts[op.Name]++
				}
			}
		}
	}
	return counts
}

// armLoopHotMagic counts the magic multipliers that constant signed division
// in cyclic blocks will materialise.  They are loop-invariant like any other
// large constant, but exist only after the division lowering, so the ordinary
// IR constant scan cannot see them.
func armLoopHotMagic(f *Func) map[uint64]int {
	counts := map[uint64]int{}
	for _, b := range armCyclicBlocks(f) {
		for _, in := range b.Insts {
			if in.Op != "sdiv" && in.Op != "srem" || len(in.Ops) != 2 {
				continue
			}
			c, ok := armConst(in.Ops[1])
			if !ok || c > 0x7fffffff {
				continue
			}
			m, _, ok := armSignedDivMagic(uint32(c))
			if !ok || uint64(m) <= hoistMinConst || uint64(m) > hoistMaxConst {
				continue
			}
			counts[uint64(m)]++
		}
	}
	return counts
}

type hoistCand struct {
	sym   string
	val   uint64
	count int
}

// armHoistCands collects every value worth a residence register, hottest
// first.  Ties prefer constants over symbol addresses so that a symbol and a
// constant seen equally often do not depend on map iteration order.
func armHoistCands(f *Func, extra map[uint64]int) []hoistCand {
	var cands []hoistCand
	for v, c := range armLoopHotConsts(f) {
		cands = append(cands, hoistCand{val: v, count: c})
	}
	addConst := func(v uint64, c int) {
		for i := range cands {
			if cands[i].sym == "" && cands[i].val == v {
				if c > cands[i].count {
					cands[i].count = c
				}
				return
			}
		}
		cands = append(cands, hoistCand{val: v, count: c})
	}
	for v, c := range armLoopHotMagic(f) {
		addConst(v, c)
	}
	for v, c := range extra {
		addConst(v, c)
	}
	for s, c := range armLoopHotSyms(f) {
		cands = append(cands, hoistCand{sym: s, count: c})
	}
	sort.Slice(cands, func(i, j int) bool {
		if cands[i].count != cands[j].count {
			return cands[i].count > cands[j].count
		}
		if (cands[i].sym == "") != (cands[j].sym == "") {
			return cands[i].sym == ""
		}
		if cands[i].sym != "" {
			return cands[i].sym < cands[j].sym
		}
		return cands[i].val < cands[j].val
	})
	return cands
}

// selectHoist picks up to one distinct hot constant per free reserved high
// register.  used is the set of registers the function already saves
// (planRegVars' sRegs); r10/r11 are only usable on Thumb-2 and must not collide.
func selectHoist(f *Func, wide bool, used map[string]bool) []hoistSel {
	return selectHoistWith(f, wide, used, false)
}

// selectHoistWith also admits hot global symbol addresses and, when allowR4 is
// set (small Thumb-2 frames where r4 is not needed as an address scratch), r4
// as a third residence register.
func selectHoistWith(f *Func, wide bool, used map[string]bool, allowR4 bool) []hoistSel {
	if !wide {
		return nil
	}
	var regs []string
	for _, r := range []string{"r10", "r11"} {
		if !used[r] {
			regs = append(regs, r)
		}
	}
	if allowR4 && !used["r4"] {
		regs = append(regs, "r4")
	}
	out, _ := hoistInto(f, regs, nil, nil)
	return out
}

// hoistInto assigns the hottest candidates to regs.  evictable lists the
// register variables (reg -> variable name) whose variable is never referenced
// from a cyclic block; those registers are used only after the genuinely free
// ones, and the returned evicted set tells the caller to demote the variables
// back to stack slots.
func hoistInto(f *Func, regs []string, evictable []hoistSel, extra map[uint64]int) ([]hoistSel, []string) {
	cands := armHoistCands(f, extra)
	if len(cands) == 0 {
		return nil, nil
	}
	type slot struct {
		reg      string
		evictVar string
	}
	var slots []slot
	for _, r := range regs {
		slots = append(slots, slot{reg: r})
	}
	for _, e := range evictable {
		slots = append(slots, slot{reg: e.reg, evictVar: e.sym})
	}
	if len(slots) == 0 {
		return nil, nil
	}
	n := len(cands)
	if n > len(slots) {
		n = len(slots)
	}
	out := make([]hoistSel, 0, n)
	var evicted []string
	si := 0
	for i := 0; i < n && si < len(slots); i++ {
		// Cold candidates (count 0) may only use genuinely free registers:
		// demoting a loop-only-outside variable just to hold a small divisor
		// hurts other loops in the same function.  Skip evictable slots when a
		// genuinely free slot (such as caller-saved r12) follows them.
		if cands[i].count <= 0 {
			for si < len(slots) && slots[si].evictVar != "" {
				si++
			}
			if si >= len(slots) {
				break
			}
		}
		out = append(out, hoistSel{reg: slots[si].reg, val: cands[i].val, sym: cands[i].sym})
		if slots[si].evictVar != "" {
			evicted = append(evicted, slots[si].evictVar)
		}
		si++
	}
	return out, evicted
}

// armVarUseCounts tallies VLocal references per alloca in cyclic blocks and in
// the whole function.
func armVarUseCounts(f *Func) (map[string]int, map[string]int) {
	cyc := map[string]int{}
	total := map[string]int{}
	isCyc := map[*Block]bool{}
	for _, b := range armCyclicBlocks(f) {
		isCyc[b] = true
	}
	for _, b := range f.Blocks {
		for _, in := range b.Insts {
			note := func(name string) {
				total[name]++
				if isCyc[b] {
					cyc[name]++
				}
			}
			for _, op := range in.Ops {
				if op.Kind == VLocal {
					note(op.Name)
				}
			}
			for _, c := range in.Cases {
				if c.Val.Kind == VLocal {
					note(c.Val.Name)
				}
			}
		}
	}
	return cyc, total
}

// selectHoistAlloc is the allocation-aware entry used by emitFunc.  Besides
// the free high registers (and r4 on small frames) it may reclaim registers
// held by regVars that are only used outside loops: a measurement timestamp
// living in r7 costs one loop-invariant constant its residence slot, while
// spilling the timestamp costs only a handful of loads in straight-line code.
// It returns the chosen residences and the names of demoted regVars.
// armFuncHasCall reports whether emitting the function can call another
// function (including the soft helpers for 64-bit multiply).
func armFuncHasCall(f *Func) bool {
	for _, b := range f.Blocks {
		for _, in := range b.Insts {
			if in.Op == "call" || (in.Op == "mul" && in.Ty != nil && in.Ty.Size() > 4) {
				return true
			}
		}
	}
	return false
}

func selectHoistAlloc(f *Func, wide bool, regVar map[string]string, regOrder []string, used map[string]bool, allowR4 bool, extra map[uint64]int, sizeLevel int) ([]hoistSel, []string) {
	if !wide {
		return nil, nil
	}
	var free []string
	seen := map[string]bool{}
	addFree := func(r string) {
		if !used[r] && !seen[r] {
			seen[r] = true
			free = append(free, r)
		}
	}
	for _, r := range []string{"r10", "r11"} {
		addFree(r)
	}
	if allowR4 {
		addFree("r4")
	}
	// Registers that planRegVars did not need are callee-saved and free too.
	for _, r := range regOrder {
		addFree(r)
	}
	cyc, total := armVarUseCounts(f)
	type ev struct {
		reg  string
		name string
		n    int
	}
	var evs []ev
	for name, reg := range regVar {
		if cyc[name] == 0 {
			evs = append(evs, ev{reg, name, total[name]})
		}
	}
	sort.Slice(evs, func(i, j int) bool {
		if evs[i].n != evs[j].n {
			return evs[i].n < evs[j].n
		}
		return evs[i].name < evs[j].name
	})
	var evict []hoistSel
	for _, e := range evs {
		evict = append(evict, hoistSel{reg: e.reg, sym: e.name})
	}
	// r12 is caller-saved, so it is only handed out as the very last slot,
	// after the normal callee-saved choices and their regVar eviction.  Calls
	// reload a resident r12 value.  This lets a cold candidate (such as the
	// divisor for a fused remainder) use it without perturbing the baseline
	// allocation of the hot candidates.  In a function that contains calls,
	// however, a resident r12 has to be reloaded after every call even when
	// that edge never reads it (run_pipeline materialised -1 after 24 calls
	// but only consumed it on four paths), so leave r12 out there.
	if !used["r12"] && !(sizeLevel > 0 && armFuncHasCall(f)) {
		evict = append(evict, hoistSel{reg: "r12"})
	}
	sel, evicted := hoistInto(f, free, evict, extra)
	return sel, evicted
}
