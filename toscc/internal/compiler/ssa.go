package compiler

import "sort"

// This file implements the SSA half of the typed IR:
//   - promoteVars: classic Cytron-style mem2reg for scalar local variables
//     (from OpVarGet/OpVarSet to SSA values + OpPhi)
//   - CFG helpers used by the optimizer (dominance, reachability)
//   - eliminatePhis: out-of-SSA pass that inserts edge copies and removes phis
//
// Locals never have their address taken in the current subset, so every
// scalar local is safely promotable. Globals and arrays remain explicit
// memory operations and are not part of SSA.

func blockTerm(fn *Func, b int) *Instr {
	blk := fn.Blocks[b]
	if len(blk.Instrs) == 0 {
		return nil
	}
	return &blk.Instrs[len(blk.Instrs)-1]
}

// buildCFG computes unique predecessor and successor lists from terminators.
func buildCFG(fn *Func) (preds, succs [][]int) {
	n := len(fn.Blocks)
	preds = make([][]int, n)
	succs = make([][]int, n)
	addEdge := func(from, to int) {
		if to < 0 || to >= n {
			return
		}
		for _, s := range succs[from] {
			if s == to {
				return
			}
		}
		succs[from] = append(succs[from], to)
		preds[to] = append(preds[to], from)
	}
	for b := 0; b < n; b++ {
		t := blockTerm(fn, b)
		if t == nil {
			continue
		}
		switch t.Op {
		case OpJmp:
			addEdge(b, t.Then)
		case OpBrCond:
			addEdge(b, t.Then)
			addEdge(b, t.Else)
		case OpSwitch:
			for _, tg := range t.SwitchTargets {
				addEdge(b, tg)
			}
			addEdge(b, t.Else)
		}
	}
	return preds, succs
}

// removeUnreachable deletes blocks not reachable from entry and remaps all
// block ids (branch targets and phi predecessor ids). Returns true if it
// removed or remapped anything.
func removeUnreachable(fn *Func) bool {
	n := len(fn.Blocks)
	if n == 0 {
		return false
	}
	reach := make([]bool, n)
	stack := []int{fn.Entry}
	if fn.Entry < 0 || fn.Entry >= n {
		return false
	}
	reach[fn.Entry] = true
	for len(stack) > 0 {
		b := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		t := blockTerm(fn, b)
		if t == nil {
			continue
		}
		push := func(to int) {
			if to >= 0 && to < n && !reach[to] {
				reach[to] = true
				stack = append(stack, to)
			}
		}
		switch t.Op {
		case OpJmp:
			push(t.Then)
		case OpBrCond:
			push(t.Then)
			push(t.Else)
		case OpSwitch:
			for _, tg := range t.SwitchTargets {
				push(tg)
			}
			push(t.Else)
		}
	}
	// Check whether every reachable block exists in the current order and
	// whether any unreachable block is dropped; if nothing changes, avoid
	// rebuilding.
	changed := false
	count := 0
	for i := 0; i < n; i++ {
		if reach[i] {
			count++
		} else {
			changed = true
		}
	}
	remap := make([]int, n)
	for i := range remap {
		remap[i] = -1
	}
	newBlocks := make([]*Block, 0, count)
	for i, blk := range fn.Blocks {
		if !reach[i] {
			continue
		}
		remap[i] = len(newBlocks)
		newBlocks = append(newBlocks, blk)
	}
	if !changed && remap[fn.Entry] == fn.Entry {
		// still ensure IDs are contiguous from 0
		same := true
		for i, blk := range newBlocks {
			if blk.ID != i {
				same = false
				break
			}
		}
		if same {
			return false
		}
	}
	for i, blk := range newBlocks {
		blk.ID = i
		for k := range blk.Instrs {
			in := &blk.Instrs[k]
			switch in.Op {
			case OpJmp:
				if in.Then >= 0 && in.Then < n && remap[in.Then] >= 0 {
					in.Then = remap[in.Then]
				}
			case OpBrCond:
				if in.Then >= 0 && in.Then < n && remap[in.Then] >= 0 {
					in.Then = remap[in.Then]
				}
				if in.Else >= 0 && in.Else < n && remap[in.Else] >= 0 {
					in.Else = remap[in.Else]
				}
			case OpSwitch:
				if in.Else >= 0 && in.Else < n && remap[in.Else] >= 0 {
					in.Else = remap[in.Else]
				}
				for i := range in.SwitchTargets {
					t := in.SwitchTargets[i]
					if t >= 0 && t < n && remap[t] >= 0 {
						in.SwitchTargets[i] = remap[t]
					}
				}
			case OpPhi:
				out := in.PhiArgs[:0]
				for _, a := range in.PhiArgs {
					if a.Block >= 0 && a.Block < n && remap[a.Block] >= 0 {
						out = append(out, PhiArg{Block: remap[a.Block], Value: a.Value})
					}
				}
				in.PhiArgs = out
			}
		}
	}
	_ = remap
	fn.Blocks = newBlocks
	fn.Entry = remap[fn.Entry]
	return true
}

// computeDominators returns immediate dominators, dominance frontiers and
// dominator-tree children for all blocks. The CFG is assumed reachable and
// trimmed.
func computeDominators(fn *Func, preds [][]int) (idom []int, df []map[int]bool, children [][]int) {
	n := len(fn.Blocks)
	dom := make([]map[int]bool, n)
	all := func() map[int]bool {
		m := make(map[int]bool, n)
		for i := 0; i < n; i++ {
			m[i] = true
		}
		return m
	}
	for b := 0; b < n; b++ {
		if b == fn.Entry {
			dom[b] = map[int]bool{b: true}
		} else {
			dom[b] = all()
		}
	}
	for {
		changed := false
		for b := 0; b < n; b++ {
			if b == fn.Entry {
				continue
			}
			predsB := preds[b]
			if len(predsB) == 0 {
				continue
			}
			nd := make(map[int]bool, n)
			for p := range dom[predsB[0]] {
				nd[p] = true
			}
			for _, p := range predsB[1:] {
				for q := range nd {
					if !dom[p][q] {
						delete(nd, q)
					}
				}
			}
			nd[b] = true
			if len(nd) != len(dom[b]) {
				changed = true
				dom[b] = nd
			} else {
				for k := range nd {
					if !dom[b][k] {
						changed = true
						dom[b] = nd
						break
					}
				}
			}
		}
		if !changed {
			break
		}
	}
	idom = make([]int, n)
	for i := range idom {
		idom[i] = -1
	}
	children = make([][]int, n)
	for b := 0; b < n; b++ {
		if b == fn.Entry {
			continue
		}
		// the immediate dominator is the strict dominator dominated by every
		// other strict dominator
		var cand []int
		for d := range dom[b] {
			if d != b {
				cand = append(cand, d)
			}
		}
		best := -1
		for _, d := range cand {
			ok := true
			for _, o := range cand {
				if o != d && !dom[d][o] {
					ok = false
					break
				}
			}
			if ok {
				best = d
				break
			}
		}
		if best < 0 {
			continue
		}
		idom[b] = best
		children[best] = append(children[best], b)
	}
	df = make([]map[int]bool, n)
	for i := range df {
		df[i] = map[int]bool{}
	}
	for b := 0; b < n; b++ {
		if len(preds[b]) < 2 {
			continue
		}
		for _, p := range preds[b] {
			runner := p
			for runner >= 0 && runner != idom[b] {
				df[runner][b] = true
				runner = idom[runner]
			}
		}
	}
	return idom, df, children
}

// promoteVars replaces local variable reads/writes with SSA values and phis.
func promoteVars(fn *Func) {
	removeUnreachable(fn)
	if len(fn.Vars) == 0 {
		return
	}
	preds, succs := buildCFG(fn)
	_, df, domChildren := computeDominators(fn, preds)
	n := len(fn.Blocks)
	nvars := len(fn.Vars)

	defBlocks := make([][]bool, nvars)
	useBefore := make([][]bool, nvars)
	hasSet := make([]bool, nvars)
	for v := 0; v < nvars; v++ {
		defBlocks[v] = make([]bool, n)
		useBefore[v] = make([]bool, n)
	}
	for b, blk := range fn.Blocks {
		seenDef := make([]bool, nvars)
		for i := range blk.Instrs {
			in := &blk.Instrs[i]
			if in.Op == OpVarGet && in.Var >= 0 && in.Var < nvars {
				if !seenDef[in.Var] {
					useBefore[in.Var][b] = true
				}
			}
			if in.Op == OpVarSet && in.Var >= 0 && in.Var < nvars {
				seenDef[in.Var] = true
				defBlocks[in.Var][b] = true
				hasSet[in.Var] = true
			}
		}
	}

	// Insert phis at iterated dominance frontiers of definition blocks, but
	// only where the variable is live-in (pruned SSA). Without the liveness
	// test, a switch-case local declared inside a loop gets a phi at the loop
	// header; such phis form use cycles that ordinary DCE cannot see through.
	for v := 0; v < nvars; v++ {
		if !hasSet[v] {
			continue
		}
		liveIn := make([]bool, n)
		liveOut := make([]bool, n)
		for {
			lch := false
			for b := n - 1; b >= 0; b-- {
				out := false
				for _, s := range succs[b] {
					if liveIn[s] {
						out = true
						break
					}
				}
				if out != liveOut[b] {
					liveOut[b] = out
					lch = true
				}
				in := useBefore[v][b] || (out && !defBlocks[v][b])
				if in != liveIn[b] {
					liveIn[b] = in
					lch = true
				}
			}
			if !lch {
				break
			}
		}
		hasPhi := make([]bool, n)
		inQueue := make([]bool, n)
		var work []int
		for b := 0; b < n; b++ {
			if defBlocks[v][b] {
				work = append(work, b)
				inQueue[b] = true
			}
		}
		for len(work) > 0 {
			b := work[len(work)-1]
			work = work[:len(work)-1]
			dfKeys := make([]int, 0, len(df[b]))
			for d := range df[b] {
				dfKeys = append(dfKeys, d)
			}
			sort.Ints(dfKeys)
			for _, d := range dfKeys {
				if hasPhi[d] || !liveIn[d] {
					continue
				}
				hasPhi[d] = true
				typ := fn.Vars[v].Type
				dst := fn.newVReg(typ)
				phi := Instr{Op: OpPhi, Var: v, Dst: dst}
				// insert at block start; all phis stay in a contiguous prefix
				blk := fn.Blocks[d]
				blk.Instrs = append([]Instr{phi}, blk.Instrs...)
				if !defBlocks[v][d] && !inQueue[d] {
					work = append(work, d)
					inQueue[d] = true
				}
			}
		}
	}

	stacks := make([][]Operand, nvars)
	subst := map[int]Operand{}
	var rename func(b int)
	rename = func(b int) {
		blk := fn.Blocks[b]
		pushed := make([]int, 0, 4)
		// Push phi destinations at block entry.
		nphi := 0
		for nphi < len(blk.Instrs) && blk.Instrs[nphi].Op == OpPhi {
			phi := &blk.Instrs[nphi]
			if phi.Var >= 0 && phi.Var < nvars {
				stacks[phi.Var] = append(stacks[phi.Var], regOp(phi.Dst))
				pushed = append(pushed, phi.Var)
			}
			nphi++
		}
		newIns := make([]Instr, 0, len(blk.Instrs)-nphi)
		for i := nphi; i < len(blk.Instrs); i++ {
			in := blk.Instrs[i]
			switch in.Op {
			case OpVarGet:
				var val Operand
				if len(stacks[in.Var]) > 0 {
					val = stacks[in.Var][len(stacks[in.Var])-1]
				} else {
					val = immOp(0)
				}
				subst[in.Dst] = val
			case OpVarSet:
				val := resolveOpnd(in.X, subst)
				if len(stacks[in.Var]) > 0 {
					stacks[in.Var] = append(stacks[in.Var], val)
				} else {
					stacks[in.Var] = append(stacks[in.Var], val)
				}
				pushed = append(pushed, in.Var)
			default:
				in.eachUse(func(op *Operand) {
					*op = resolveOpnd(*op, subst)
				})
				newIns = append(newIns, in)
			}
		}
		// Preserve the phi prefix and install the rewritten instructions.
		blk.Instrs = append(blk.Instrs[:nphi], newIns...)

		// Fill phi operands in each successor for the edge b -> s.
		for _, s := range succs[b] {
			sb := fn.Blocks[s]
			for i := range sb.Instrs {
				if sb.Instrs[i].Op != OpPhi {
					break
				}
				phi := &sb.Instrs[i]
				// Phis already in SSA form (created by an earlier
				// promoteVars run) have Var < 0 and keep their operands.
				if phi.Var < 0 || phi.Var >= nvars {
					continue
				}
				var val Operand
				if len(stacks[phi.Var]) > 0 {
					val = stacks[phi.Var][len(stacks[phi.Var])-1]
				} else {
					val = immOp(0)
				}
				phi.PhiArgs = append(phi.PhiArgs, PhiArg{Block: b, Value: val})
			}
		}
		for _, c := range domChildren[b] {
			rename(c)
		}
		for i := len(pushed) - 1; i >= 0; i-- {
			v := pushed[i]
			stacks[v] = stacks[v][:len(stacks[v])-1]
		}
	}
	rename(fn.Entry)
	// Phi arguments are skipped by the per-block instruction rewrite above,
	// so existing SSA phis may still reference a VarGet destination that was
	// eliminated (e.g. when promoteVars runs again after SROA). Resolve all
	// uses against the accumulated substitution map.
	if len(subst) > 0 {
		for _, blk := range fn.Blocks {
			for i := range blk.Instrs {
				blk.Instrs[i].eachUse(func(op *Operand) {
					*op = resolveOpnd(*op, subst)
				})
			}
		}
	}
	// And ensure all phis have arguments in predecessor order (in case a phi
	// was created in a block with no incoming edge processed somehow).
	normalizePhis(fn, preds)
}

// normalizePhis orders each phi's arguments by the block's predecessor list,
// dropping stale arguments and substituting zero for missing ones.
func normalizePhis(fn *Func, preds [][]int) {
	for b, blk := range fn.Blocks {
		for i := range blk.Instrs {
			phi := &blk.Instrs[i]
			if phi.Op != OpPhi {
				break
			}
			byPred := make(map[int]Operand, len(phi.PhiArgs))
			for _, a := range phi.PhiArgs {
				byPred[a.Block] = a.Value
			}
			out := make([]PhiArg, 0, len(preds[b]))
			for _, p := range preds[b] {
				val, ok := byPred[p]
				if !ok {
					val = immOp(0)
				}
				out = append(out, PhiArg{Block: p, Value: val})
			}
			phi.PhiArgs = out
		}
	}
}

type edgeCopy struct {
	dst int
	src Operand
	typ Type
}

// elimParallelCopy converts a set of simultaneous copies on one edge into a
// sequential instruction list. Cycles are broken with a fresh temporary.
func elimParallelCopy(fn *Func, copies []edgeCopy) []Instr {
	type pcopy struct {
		dst int
		src Operand
	}
	pending := make([]pcopy, 0, len(copies))
	for _, c := range copies {
		if c.src.Kind == OpndReg && c.src.Reg == c.dst {
			continue
		}
		pending = append(pending, pcopy{dst: c.dst, src: c.src})
	}
	var out []Instr
	for len(pending) > 0 {
		progress := false
		for i := 0; i < len(pending); i++ {
			c := pending[i]
			// A copy is safe to emit when no remaining copy still needs the
			// old value of its destination as a source.
			dstStillNeeded := false
			for j := range pending {
				if j != i && pending[j].src.Kind == OpndReg && pending[j].src.Reg == c.dst {
					dstStillNeeded = true
					break
				}
			}
			if !dstStillNeeded {
				out = append(out, Instr{Op: OpMov, Dst: c.dst, X: c.src})
				pending = append(pending[:i], pending[i+1:]...)
				progress = true
				break
			}
		}
		if progress {
			continue
		}
		// Every remaining destination is still needed as a source: a cycle.
		// Save one destination's old value into a fresh temporary, rewrite
		// remaining sources to use it, and let the chain unwind.
		c := pending[0]
		typ := Type{Kind: TypeInt}
		for _, oc := range copies {
			if oc.dst == c.dst {
				typ = oc.typ
				break
			}
		}
		tmp := fn.newVReg(typ)
		out = append(out, Instr{Op: OpMov, Dst: tmp, X: regOp(c.dst)})
		for j := range pending {
			if pending[j].src.Kind == OpndReg && pending[j].src.Reg == c.dst {
				pending[j].src = regOp(tmp)
			}
		}
	}
	return out
}

// eliminatePhis replaces phi nodes with copies on incoming edges (splitting
// critical edges where necessary). After this pass the IR is in conventional
// non-SSA form for register allocation and code generation.
func eliminatePhis(fn *Func) {
	hasPhi := false
	for _, blk := range fn.Blocks {
		for i := range blk.Instrs {
			if blk.Instrs[i].Op == OpPhi {
				hasPhi = true
			}
		}
	}
	if !hasPhi {
		return
	}
	preds, _ := buildCFG(fn)
	normalizePhis(fn, preds)

	type phiInfo struct {
		dst int
		typ Type
		val map[int]Operand
	}
	nOrig := len(fn.Blocks)
	phiByBlock := make([][]phiInfo, nOrig)
	for b := 0; b < nOrig; b++ {
		blk := fn.Blocks[b]
		for i := range blk.Instrs {
			phi := &blk.Instrs[i]
			if phi.Op != OpPhi {
				break
			}
			m := make(map[int]Operand, len(phi.PhiArgs))
			for _, a := range phi.PhiArgs {
				m[a.Block] = a.Value
			}
			phiByBlock[b] = append(phiByBlock[b], phiInfo{dst: phi.Dst, typ: fn.VTypes[phi.Dst], val: m})
		}
	}

	// Create copies on every incoming edge of every block that has phis.
	for s := 0; s < nOrig; s++ {
		if len(phiByBlock[s]) == 0 {
			continue
		}
		for _, p := range preds[s] {
			pb := fn.Blocks[p]
			if len(pb.Instrs) == 0 {
				continue
			}
			t := &pb.Instrs[len(pb.Instrs)-1]
			// Build the parallel copy for edge p -> s.
			var copies []edgeCopy
			for _, phi := range phiByBlock[s] {
				val, ok := phi.val[p]
				if !ok {
					val = immOp(0)
				}
				copies = append(copies, edgeCopy{dst: phi.dst, src: val, typ: phi.typ})
			}
			moves := elimParallelCopy(fn, copies)
			if len(moves) == 0 {
				continue
			}
			if t.Op == OpBrCond && t.Then != t.Else {
				// Critical edge: split it with a dedicated edge block.
				eb := fn.addBlock()
				eb.Instrs = append(eb.Instrs, moves...)
				eb.Instrs = append(eb.Instrs, Instr{Op: OpJmp, Then: s})
				if t.Then == s {
					t.Then = eb.ID
				}
				if t.Else == s {
					t.Else = eb.ID
				}
			} else {
				// Unique edge target: place copies immediately before the
				// terminator (OpJmp, or a degenerate BrCond with both targets
				// equal to s).
				term := pb.Instrs[len(pb.Instrs)-1]
				head := pb.Instrs[:len(pb.Instrs)-1]
				out := make([]Instr, 0, len(head)+len(moves)+1)
				out = append(out, head...)
				out = append(out, moves...)
				out = append(out, term)
				pb.Instrs = out
			}
		}
	}

	// Drop phi nodes from all original blocks.
	for b := 0; b < nOrig; b++ {
		blk := fn.Blocks[b]
		i := 0
		for i < len(blk.Instrs) && blk.Instrs[i].Op == OpPhi {
			i++
		}
		if i > 0 {
			blk.Instrs = blk.Instrs[i:]
		}
	}
}

// simplifyCFGPostSSA cleans up the non-SSA CFG after phi elimination:
// it threads jumps through empty trampoline blocks and merges blocks whose
// only predecessor falls through via an unconditional jump. This removes
// many phi-elimination edge blocks and jump-only blocks before codegen,
// which is a direct code-size win for both backends.
func simplifyCFGPostSSA(fn *Func) {
	for iter := 0; iter < 200; iter++ {
		removeUnreachable(fn)
		n := len(fn.Blocks)
		if n == 0 {
			return
		}
		// 1. Thread branch targets through empty Jmp-only blocks.
		redirect := make([]int, n)
		for i := range redirect {
			redirect[i] = -1
		}
		for b := 0; b < n; b++ {
			if b == fn.Entry {
				continue
			}
			blk := fn.Blocks[b]
			if len(blk.Instrs) != 1 || blk.Instrs[0].Op != OpJmp {
				continue
			}
			t := blk.Instrs[0].Then
			seen := map[int]bool{}
			for t != b && t != fn.Entry && t >= 0 && t < n && !seen[t] {
				tb := fn.Blocks[t]
				if len(tb.Instrs) != 1 || tb.Instrs[0].Op != OpJmp {
					break
				}
				seen[t] = true
				t = tb.Instrs[0].Then
			}
			if t != b && t >= 0 && t < n {
				redirect[b] = t
			}
		}
		changed := false
		for _, blk := range fn.Blocks {
			if len(blk.Instrs) == 0 {
				continue
			}
			term := &blk.Instrs[len(blk.Instrs)-1]
			switch term.Op {
			case OpJmp:
				if term.Then >= 0 && term.Then < n && redirect[term.Then] >= 0 {
					term.Then = redirect[term.Then]
					changed = true
				}
			case OpBrCond:
				if term.Then >= 0 && term.Then < n && redirect[term.Then] >= 0 {
					term.Then = redirect[term.Then]
					changed = true
				}
				if term.Else >= 0 && term.Else < n && redirect[term.Else] >= 0 {
					term.Else = redirect[term.Else]
					changed = true
				}
			}
		}
		if changed {
			continue
		}
		// 2. Merge a block ending in Jmp with a single-predecessor target.
		preds, _ := buildCFG(fn)
		merged := false
		for a := 0; a < n && !merged; a++ {
			blk := fn.Blocks[a]
			if len(blk.Instrs) == 0 {
				continue
			}
			term := blk.Instrs[len(blk.Instrs)-1]
			if term.Op != OpJmp {
				continue
			}
			b := term.Then
			if b == a || b == fn.Entry || b < 0 || b >= n {
				continue
			}
			if len(preds[b]) != 1 || preds[b][0] != a {
				continue
			}
			head := make([]Instr, 0, len(blk.Instrs)-1+len(fn.Blocks[b].Instrs))
			head = append(head, blk.Instrs[:len(blk.Instrs)-1]...)
			head = append(head, fn.Blocks[b].Instrs...)
			blk.Instrs = head
			merged = true
		}
		if merged {
			continue
		}
		if !changed && !merged {
			// Nothing else to do.
			break
		}
	}
	removeUnreachable(fn)
}
