package compiler

// foldLoopCountdown rewrites simple counted loops from "compare the induction
// variable against a bound" into a decrement-to-zero test. A zero test lets the
// RV32 backend emit a compressed c.beqz/c.bnez and, for constant bounds, also
// eliminates the bound materialization. The pass is intentionally conservative:
// it only applies when the induction variable is used nowhere except the loop
// compare and its single latch increment, and when the initial count can be
// formed without adding a new instruction in the preheader.
func foldLoopCountdown(fn *Func) bool {
	changed := false
	for i := 0; i < 64; i++ {
		if !foldOneLoopCountdown(fn) {
			break
		}
		changed = true
	}
	return changed
}

func foldOneLoopCountdown(fn *Func) bool {
	n := len(fn.Blocks)
	if n < 2 || fn.Entry < 0 || fn.Entry >= n {
		return false
	}
	preds, succs := buildCFG(fn)
	// Collect backedges by DFS from entry, matching strengthReduceLoops.
	color := make([]int, n)
	type backEdge struct{ from, to int }
	var backedges []backEdge
	seen := map[[2]int]bool{}
	var dfs func(int)
	dfs = func(b int) {
		color[b] = 1
		for _, s := range succs[b] {
			if s < 0 || s >= n {
				continue
			}
			if color[s] == 1 {
				k := [2]int{b, s}
				if !seen[k] {
					seen[k] = true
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
		return false
	}
	// Use counts and defining blocks for the current SSA form.
	uses := make([]int, len(fn.VTypes))
	defBlock := make([]int, len(fn.VTypes))
	for i := range defBlock {
		defBlock[i] = -1
	}
	for bi, blk := range fn.Blocks {
		for i := range blk.Instrs {
			in := &blk.Instrs[i]
			if d, ok := in.writesVReg(); ok && d >= 0 && d < len(defBlock) {
				defBlock[d] = bi
			}
			in.eachUseRO(func(op Operand) {
				if op.Kind == OpndReg && op.Reg >= 0 && op.Reg < len(uses) {
					uses[op.Reg]++
				}
			})
		}
	}
	backedgeSrc := map[int][]int{}
	for _, be := range backedges {
		backedgeSrc[be.to] = append(backedgeSrc[be.to], be.from)
	}
	for _, be := range backedges {
		h, latch := be.to, be.from
		if h < 0 || h >= n || latch < 0 || latch >= n {
			continue
		}
		// Require a single backedge into h, from a latch whose terminator
		// jumps back to h. (Testing reachability from h instead would
		// misclassify an outer loop's preheader as a second backedge in
		// nested loops.)
		if len(backedgeSrc[h]) != 1 {
			continue
		}
		lt := blockTerm(fn, latch)
		if lt == nil || lt.Op != OpJmp || lt.Then != h {
			continue
		}
		// Natural loop body: h plus all nodes that can reach latch without
		// passing through h again.
		body := map[int]bool{h: true}
		stack := []int{latch}
		for len(stack) > 0 {
			q := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			if q < 0 || q >= n || body[q] {
				continue
			}
			body[q] = true
			for _, p := range preds[q] {
				if p != h && !body[p] {
					stack = append(stack, p)
				}
			}
		}
		// Unique preheader predecessor outside the loop.
		pre := -1
		outside := 0
		for _, p := range preds[h] {
			if !body[p] {
				outside++
				pre = p
			}
		}
		if outside != 1 || pre < 0 {
			continue
		}
		hb := fn.Blocks[h]
		if len(hb.Instrs) == 0 {
			continue
		}
		br := hb.Instrs[len(hb.Instrs)-1]
		if br.Op != OpBrCond || br.X.Kind != OpndReg {
			continue
		}
		// Header must branch on a compare defined in the same header, and the
		// compare result must have no other uses.
		cmpIdx := -1
		var cmp Instr
		for i := range hb.Instrs {
			in := &hb.Instrs[i]
			if in.Op == OpCmp && in.Dst == br.X.Reg {
				cmpIdx = i
				cmp = *in
				break
			}
		}
		if cmpIdx < 0 || uses[cmp.Dst] != 1 {
			continue
		}
		thenInBody := body[br.Then]
		elseInBody := body[br.Else]
		if thenInBody == elseInBody {
			continue
		}
		// Exactly one successor is the loop body; the other exits.
		if !thenInBody && !elseInBody {
			continue
		}
		// Compare must mention one header phi as an operand and a loop-
		// invariant bound as the other.
		for pi := range hb.Instrs {
			phi := &hb.Instrs[pi]
			if phi.Op != OpPhi {
				break
			}
			if phi.Dst < 0 {
				continue
			}
			var ivIsX bool
			if cmp.X.Kind == OpndReg && cmp.X.Reg == phi.Dst {
				ivIsX = true
			} else if cmp.Y.Kind == OpndReg && cmp.Y.Reg == phi.Dst {
				ivIsX = false
			} else {
				continue
			}
			// Find preheader and latch phi arguments.
			preArgIdx, latchArgIdx := -1, -1
			preID, latchID := fn.Blocks[pre].ID, fn.Blocks[latch].ID
			for ai := range phi.PhiArgs {
				if phi.PhiArgs[ai].Block == preID {
					preArgIdx = ai
				}
				if phi.PhiArgs[ai].Block == latchID {
					latchArgIdx = ai
				}
			}
			if preArgIdx < 0 || latchArgIdx < 0 || len(phi.PhiArgs) != 2 {
				continue
			}
			initOp := phi.PhiArgs[preArgIdx].Value
			updVal := phi.PhiArgs[latchArgIdx].Value
			if updVal.Kind != OpndReg {
				continue
			}
			if uses[phi.Dst] != 2 {
				continue
			}
			// Latch update must be "iv +/- 1" (optionally followed by a
			// redundant unsigned-width mask such as byte i++) and its result
			// used only by this phi edge.
			updIdx := -1
			var upd Instr
			rawUpd := updVal.Reg
			lb := fn.Blocks[latch]
			// The narrow counter pattern is: raw = add iv, 1; masked = raw & M;
			// phi gets masked. Recognize it first, then prove the mask never
			// changes a value the loop can observe below.
			masked := false
			var maskImm int32
			for i := range lb.Instrs {
				in := &lb.Instrs[i]
				if in.Op == OpAnd && in.Dst == updVal.Reg {
					var src Operand
					if in.X.Kind == OpndReg && in.Y.Kind == OpndImm {
						src, maskImm = in.X, in.Y.Imm
					} else if in.Y.Kind == OpndReg && in.X.Kind == OpndImm {
						src, maskImm = in.Y, in.X.Imm
					}
					if src.Kind == OpndReg && uses[updVal.Reg] == 1 && uses[src.Reg] == 1 {
						rawUpd = src.Reg
						masked = true
					}
					break
				}
			}
			for i := range lb.Instrs {
				in := &lb.Instrs[i]
				if in.Op == OpAdd || in.Op == OpSub {
					if d, ok := in.writesVReg(); ok && d == rawUpd {
						updIdx = i
						upd = *in
						break
					}
				}
			}
			if updIdx < 0 || uses[updVal.Reg] != 1 {
				continue
			}
			step := int32(0)
			switch upd.Op {
			case OpAdd:
				if upd.X.Kind == OpndReg && upd.X.Reg == phi.Dst && upd.Y.Kind == OpndImm {
					step = upd.Y.Imm
				} else if upd.Y.Kind == OpndReg && upd.Y.Reg == phi.Dst && upd.X.Kind == OpndImm {
					step = upd.X.Imm
				}
			case OpSub:
				if upd.X.Kind == OpndReg && upd.X.Reg == phi.Dst && upd.Y.Kind == OpndImm {
					step = -upd.Y.Imm
				}
			}
			if step != 1 && step != -1 {
				continue
			}
			cond := cmp.Cond
			unsigned := cmp.Unsigned
			limitOp := cmp.Y
			if !ivIsX {
				limitOp = cmp.X
				cond = flipCmp(cond)
			}
			// If the loop is already a zero test, leave it alone (also avoids
			// re-transforming the countdown loop we create below).
			if (cond == CmpNe || cond == CmpEq) && limitOp.Kind == OpndImm && limitOp.Imm == 0 {
				continue
			}
			if limitOp.Kind == OpndReg {
				db := defBlock[limitOp.Reg]
				if db >= 0 && db < n && body[db] {
					continue
				}
			}
			// Compute the initial remaining-iteration count. Only reuse an
			// existing operand or a folded constant, never inserting new code.
			var countInit Operand
			okPlan := false
			if initOp.Kind == OpndImm && limitOp.Kind == OpndImm {
				if foldCmpIR(cond, initOp.Imm, limitOp.Imm, unsigned) {
					var cnt uint32
					switch {
					case step == 1 && (cond == CmpNe || cond == CmpLt || cond == CmpLe):
						cnt = uint32(limitOp.Imm) - uint32(initOp.Imm)
						if cond == CmpLe {
							cnt++
						}
					case step == -1 && (cond == CmpNe || cond == CmpGt || cond == CmpGe):
						cnt = uint32(initOp.Imm) - uint32(limitOp.Imm)
						if cond == CmpGe {
							cnt++
						}
					default:
						cnt = 0
					}
					if cnt != 0 {
						countInit = immOp(int32(cnt))
						okPlan = true
					}
				}
			} else if step == 1 && cond == CmpNe && initOp.Kind == OpndImm && initOp.Imm == 0 {
				// i starts at 0 and steps +1 while i != limit: count starts
				// at limit and wraps down to zero after exactly the same steps.
				countInit = limitOp
				okPlan = true
			} else if step == -1 && cond == CmpNe && limitOp.Kind == OpndImm && limitOp.Imm == 0 {
				// Mirror image: count down from init to zero while i != 0.
				countInit = initOp
				okPlan = true
			} else if step == 1 && unsigned && cond == CmpLt &&
				initOp.Kind == OpndImm && initOp.Imm == 0 && limitOp.Kind == OpndReg {
				// Unsigned 0 < limit: count equals limit and bnez is exact.
				countInit = limitOp
				okPlan = true
			}
			if !okPlan {
				continue
			}
			if masked {
				// A mask of 2^k-1 is redundant when every raw update value
				// produced before loop exit still fits below it. The loop
				// only has a constant signed/unsigned bound and unit step.
				m := uint32(maskImm)
				powerMinusOne := m != 0 && m != ^uint32(0) && (m+1)&m == 0
				if !powerMinusOne || initOp.Kind != OpndImm || limitOp.Kind != OpndImm ||
					initOp.Imm < 0 || limitOp.Imm < 0 || step != 1 {
					continue
				}
				var top int64
				switch cond {
				case CmpLt:
					top = int64(limitOp.Imm)
				case CmpLe:
					top = int64(limitOp.Imm) + 1
				default:
					continue
				}
				if top > int64(m) || int64(initOp.Imm) > top {
					continue
				}
			}
			// Apply the transformation: phi preheader arg becomes countInit,
			// compare becomes count != 0 (or == 0 if body is the false edge),
			// and the latch update becomes count--.
			phi.PhiArgs[preArgIdx].Value = countInit
			if masked {
				phi.PhiArgs[latchArgIdx].Value = regOp(rawUpd)
			}
			newCmp := &hb.Instrs[cmpIdx]
			if thenInBody {
				newCmp.Cond = CmpNe
			} else {
				newCmp.Cond = CmpEq
			}
			newCmp.X = regOp(phi.Dst)
			newCmp.Y = immOp(0)
			newCmp.Unsigned = false
			newUpd := &lb.Instrs[updIdx]
			newUpd.Op = OpAdd
			newUpd.X = regOp(phi.Dst)
			newUpd.Y = immOp(-1)
			newUpd.Unsigned = false
			return true
		}
	}
	return false
}
