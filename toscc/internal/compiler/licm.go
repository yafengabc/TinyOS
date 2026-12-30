package compiler

import "sort"

// Loop-invariant code motion at the typed SSA level.
//
// Pure arithmetic (address/index math, shifts, masks, comparisons, address
// materialization of stack/global symbols) whose operands do not change in a
// natural loop is moved to the loop's unique preheader. Moving it out of the
// loop removes repeated work from every iteration and exposes simpler
// address expressions to strength reduction; code size is normally unchanged
// or smaller because the instruction is merely relocated.
//
// Only side-effect-free, non-trapping operations are moved, and only when
// the loop has a single outside predecessor that branches/jumps directly to
// the header, so the hoisted instructions execute on every path that enters
// the loop. Speculating them into the preheader when the loop runs zero
// times is safe for these pure RISC-V ALU operations.

type licmLoop struct {
	header int
	body   map[int]bool
	pre    int
}

func licmIsHoistable(in *Instr) bool {
	if in.Dst < 0 {
		return false
	}
	switch in.Op {
	case OpMov, OpAdd, OpSub, OpMul, OpMulHigh, OpAnd, OpOr, OpXor,
		OpShl, OpShr, OpAshr, OpMin, OpMax, OpClz, OpCtz, OpCpop,
		OpRev8, OpOrcB, OpRol, OpRor, OpCmp:
		return true
	}
	// Address materialization (OpAddrLocal/Global/Func) is intentionally not
	// hoisted here: keeping an address live across a large function adds
	// register pressure and spills, while foldAddressOffsets and the LSR
	// passes already fold or strength-reduce hot address expressions.
	return false
}

// findLICMLoops returns natural loops with a unique outside predecessor whose
// terminator directly targets the loop header. Innermost loops come first so
// nested hoists cascade toward the outer preheader over repeated passes.
func findLICMLoops(fn *Func) []licmLoop {
	n := len(fn.Blocks)
	if n < 3 {
		return nil
	}
	_, succs := buildCFG(fn)
	color := make([]int, n)
	type backEdge struct{ from, to int }
	var backedges []backEdge
	seenEdge := map[[2]int]bool{}
	var dfs func(int)
	dfs = func(b int) {
		color[b] = 1
		for _, s := range succs[b] {
			if s < 0 || s >= n {
				continue
			}
			if color[s] == 1 {
				key := [2]int{b, s}
				if !seenEdge[key] {
					seenEdge[key] = true
					backedges = append(backedges, backEdge{b, s})
				}
			} else if color[s] == 0 {
				dfs(s)
			}
		}
		color[b] = 2
	}
	dfs(fn.Entry)
	if len(backedges) == 0 {
		return nil
	}
	// We need predecessors too, so build CFG once with both directions.
	preds, _ := buildCFG(fn)
	// Group backedges by header and build natural loop bodies.
	byHeader := map[int]map[int]bool{}
	var order []int
	for _, be := range backedges {
		body := byHeader[be.to]
		if body == nil {
			body = map[int]bool{be.to: true}
			byHeader[be.to] = body
			order = append(order, be.to)
		}
		if be.from != be.to && !body[be.from] {
			body[be.from] = true
			stack := []int{be.from}
			for len(stack) > 0 {
				x := stack[len(stack)-1]
				stack = stack[:len(stack)-1]
				for _, p := range preds[x] {
					if !body[p] {
						body[p] = true
						stack = append(stack, p)
					}
				}
			}
		}
	}
	loops := make([]licmLoop, 0, len(order))
	for _, h := range order {
		body := byHeader[h]
		pre := -1
		outside := 0
		for _, p := range preds[h] {
			if !body[p] {
				outside++
				pre = p
			}
		}
		if outside != 1 || pre < 0 || pre >= n {
			continue
		}
		pt := blockTerm(fn, pre)
		if pt == nil {
			continue
		}
		if !((pt.Op == OpJmp && pt.Then == h) ||
			(pt.Op == OpBrCond && (pt.Then == h || pt.Else == h))) {
			continue
		}
		loops = append(loops, licmLoop{header: h, body: body, pre: pre})
	}
	sort.SliceStable(loops, func(i, j int) bool {
		if len(loops[i].body) != len(loops[j].body) {
			return len(loops[i].body) < len(loops[j].body)
		}
		return loops[i].header < loops[j].header
	})
	return loops
}

// reuseReadOnlyLoopLoads replaces a loop-invariant load with an already
// available identical load from a block dominating the loop header when the
// entire function performs no memory writes or calls. Keeping the function
// read-only avoids any clobber analysis, and requiring a dominating earlier
// load preserves fault behavior (the load already executes before the loop).
func reuseReadOnlyLoopLoads(fn *Func) bool {
	if len(fn.Blocks) < 3 {
		return false
	}
	for _, blk := range fn.Blocks {
		for i := range blk.Instrs {
			in := &blk.Instrs[i]
			switch in.Op {
			case OpMov, OpAdd, OpSub, OpMul, OpMulHigh, OpDiv, OpMod, OpAnd, OpOr, OpXor,
				OpShl, OpShr, OpAshr, OpMin, OpMax, OpClz, OpCtz, OpCpop, OpRev8, OpOrcB,
				OpRol, OpRor, OpCmp, OpLoad, OpLoadGlobal, OpArrayLoad, OpLoadIndexed,
				OpPhi, OpAddrGlobal, OpAddrLocal, OpAddrFunc, OpJmp, OpBrCond, OpSwitch,
				OpLookup, OpFMul, OpFDiv, OpRet:
				// Read-only or pure.
			default:
				return false
			}
		}
	}
	loops := findLICMLoops(fn)
	if len(loops) == 0 {
		return false
	}
	defBlock := make([]int, len(fn.VTypes))
	for i := range defBlock {
		defBlock[i] = -1
	}
	for bi, blk := range fn.Blocks {
		for i := range blk.Instrs {
			if d, ok := blk.Instrs[i].writesVReg(); ok && d >= 0 && d < len(defBlock) {
				defBlock[d] = bi
			}
		}
	}
	_, succs := buildCFG(fn)
	entry := fn.Entry
	if entry < 0 || entry >= len(fn.Blocks) {
		return false
	}
	dominates := func(d, target int) bool {
		if target == entry {
			return d == entry
		}
		if d == target || d == entry {
			return true
		}
		seen := make([]bool, len(fn.Blocks))
		stack := []int{entry}
		seen[entry] = true
		for len(stack) > 0 {
			b := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			for _, s := range succs[b] {
				if s < 0 || s >= len(fn.Blocks) || s == d || seen[s] {
					continue
				}
				if s == target {
					return false
				}
				seen[s] = true
				stack = append(stack, s)
			}
		}
		return true
	}
	for _, li := range loops {
		if li.header < 0 || li.header >= len(fn.Blocks) {
			continue
		}
		for bi := range fn.Blocks {
			if !li.body[bi] {
				continue
			}
			blk := fn.Blocks[bi]
			for ii := range blk.Instrs {
				ld := &blk.Instrs[ii]
				if ld.Op != OpLoad || ld.Dst < 0 || ld.X.Kind != OpndReg {
					continue
				}
				base := ld.X.Reg
				if base >= 0 && base < len(defBlock) {
					db := defBlock[base]
					if db >= 0 && li.body[db] {
						continue
					}
				}
				key, ok := pureCSEKey(ld, nil)
				if !ok {
					continue
				}
				for dj, dblk := range fn.Blocks {
					if li.body[dj] || !dominates(dj, li.header) {
						continue
					}
					for jj := range dblk.Instrs {
						prev := &dblk.Instrs[jj]
						if prev.Op != OpLoad || prev.Dst < 0 {
							continue
						}
						pk, pok := pureCSEKey(prev, nil)
						if pok && pk == key {
							replaceUses(fn, ld.Dst, regOp(prev.Dst))
							blk.Instrs = append(blk.Instrs[:ii], blk.Instrs[ii+1:]...)
							return true
						}
					}
				}
			}
		}
	}
	return false
}

// licmFunc hoists loop-invariant pure instructions in fn. It returns true
// when at least one instruction moved.
func licmFunc(fn *Func) bool {
	loops := findLICMLoops(fn)
	if len(loops) == 0 {
		return false
	}
	defBlock := make([]int, len(fn.VTypes))
	for i := range defBlock {
		defBlock[i] = -1
	}
	for bi, blk := range fn.Blocks {
		for i := range blk.Instrs {
			if d, ok := blk.Instrs[i].writesVReg(); ok && d >= 0 && d < len(defBlock) {
				defBlock[d] = bi
			}
		}
	}
	changed := false
	for _, li := range loops {
		if len(li.body) == 0 {
			continue
		}
		bodyBlocks := make([]int, 0, len(li.body))
		for bi := range li.body {
			bodyBlocks = append(bodyBlocks, bi)
		}
		sort.Ints(bodyBlocks)

		hoisted := map[int]bool{}
		removed := map[*Block]map[int]bool{}
		var moveList []Instr
		operandInvariant := func(op Operand) bool {
			if op.Kind != OpndReg {
				return true
			}
			if hoisted[op.Reg] {
				return true
			}
			db := defBlock[op.Reg]
			if db < 0 {
				// Function parameters (and other externally supplied values)
				// have no defining instruction and are always invariant.
				return true
			}
			return !li.body[db]
		}
		// Repeatedly scan until no more instructions become invariant. Each
		// newly marked definition is placed in the preheader in discovery
		// order, so operands hoisted earlier precede their consumers.
		for progress := true; progress; {
			progress = false
			for _, bi := range bodyBlocks {
				blk := fn.Blocks[bi]
				for idx := range blk.Instrs {
					in := &blk.Instrs[idx]
					if in.Op == OpPhi || !licmIsHoistable(in) {
						continue
					}
					d, ok := in.writesVReg()
					if !ok || d < 0 || hoisted[d] {
						continue
					}
					okInv := true
					in.eachUseRO(func(op Operand) {
						if !operandInvariant(op) {
							okInv = false
						}
					})
					if !okInv {
						continue
					}
					hoisted[d] = true
					defBlock[d] = li.pre
					if removed[blk] == nil {
						removed[blk] = map[int]bool{}
					}
					removed[blk][idx] = true
					moveList = append(moveList, *in)
					progress = true
					changed = true
				}
			}
		}
		if len(moveList) == 0 {
			continue
		}
		// Remove hoisted instructions from the loop blocks.
		for blk, set := range removed {
			out := blk.Instrs[:0]
			for idx, in := range blk.Instrs {
				if set[idx] {
					continue
				}
				out = append(out, in)
			}
			blk.Instrs = out
		}
		// Insert before the preheader terminator.
		pb := fn.Blocks[li.pre]
		if len(pb.Instrs) == 0 {
			pb.Instrs = append(pb.Instrs, moveList...)
		} else {
			t := pb.Instrs[len(pb.Instrs)-1]
			pb.Instrs = append(pb.Instrs[:len(pb.Instrs)-1], moveList...)
			pb.Instrs = append(pb.Instrs, t)
		}
	}
	return changed
}
