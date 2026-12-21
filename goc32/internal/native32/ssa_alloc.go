package native32

import "sort"

// Block-local register allocation for RV32.
//
// The emitter is a stack machine: values are computed in q0/q1 and spilled to
// a frame slot, and the assembly peephole recovers some of that traffic by
// forwarding a store into later loads.  Forwarding is linear, though: it can
// only keep one register per slot and it cannot hold several values at once.
//
// A value whose whole live range stays inside one basic block does not need a
// slot at all.  Such a value gets a caller-saved argument register (a0-a3,
// a6, a7) from a linear scan.  The allocation is limited to blocks without a
// call, so nothing else clobbers those registers and the function pays no
// prologue save/restore.  The emitter then writes producers straight to the
// allocated register, which removes both the store at the definition and the
// reload/copy at every use.
//
// Values that cross a block boundary, phi destinations (copied on edges),
// allocas and values loaded from a register-promoted local keep their slots:
// the front end keeps C locals in allocas, and the existing reg-var and alias
// paths already handle them better than a register here.

func planBlockAlloc(f *Func, cross map[string]bool, regVar, paramReg map[string]string) map[string]string {
	return planBlockAllocCallSafe(f, cross, regVar, paramReg, nil)
}

// planBlockAllocCallSafe extends block-local allocation to blocks containing
// calls when unused callee-saved registers are available.  Only values whose
// live range spans a call in the block are placed there; the caller saves and
// restores the register once for the function.  Blocks without a call keep
// using caller-saved registers and need no prologue cost.
func planBlockAllocCallSafe(f *Func, cross map[string]bool, regVar, paramReg map[string]string, callSafe []string) map[string]string {
	// Phi inputs are read on the CFG edge, not at the phi's textual
	// position; layoutSlots keeps them in permanent slots.  Skip them here
	// too, including a value fed back into a phi in the same block (a
	// single-block loop), where the textual last use would precede the
	// definition and let the linear scan recycle the register early.
	phiUsed := map[string]bool{}
	for _, blk := range f.Blocks {
		for _, in := range blk.Insts {
			if in.Op != "phi" {
				continue
			}
			for _, op := range in.Ops {
				if op.Kind == VLocal {
					phiUsed[op.Name] = true
				}
			}
		}
	}
	alloc := map[string]string{}
	for _, blk := range f.Blocks {
		var callIdx []int
		for i, in := range blk.Insts {
			if in.Op == "call" {
				callIdx = append(callIdx, i)
			}
		}
		hasCall := len(callIdx) > 0
		// A call block without a spare callee-saved register still allocates
		// the values whose live range sits inside one call-free stretch: they
		// use caller-saved registers, which no call in that stretch touches.
		defIdx := map[string]int{}
		def := map[string]*Inst{}
		last := map[string]int{}
		moveUses := map[string]int{}
		for i, in := range blk.Insts {
			for oi, op := range in.Ops {
				if op.Kind != VLocal {
					continue
				}
				last[op.Name] = i
				if rv32OperandCostsMove(in.Op, oi) {
					moveUses[op.Name]++
				}
			}
			for _, c := range in.Cases {
				if c.Val.Kind == VLocal {
					last[c.Val.Name] = i
				}
			}
			if in.Indirect && in.Callee != "" {
				last[in.Callee] = i
			}
			if in.Dst != "" {
				defIdx[in.Dst] = i
				def[in.Dst] = in
			}
		}
		type iv struct {
			name       string
			start, end int
			span       bool
		}
		var ivs []iv
		span := map[string]bool{}
		for name, in := range def {
			if cross[name] || phiUsed[name] || regVar[name] != "" || paramReg[name] != "" {
				continue
			}
			ty := instResultType(in)
			if ty.Kind == KArray || ty.Kind == KStruct || ty.Size() > 4 || ty.Align() > 4 {
				continue
			}
			// Only values whose uses would need a copy out of q0 profit:
			// the stack machine already keeps a value in q0 for free when
			// every use reads that register.  A call block instead only
			// allocates values that must survive a call, where q0 is
			// clobbered regardless of how uses read it.
			if hasCall {
				start := defIdx[name]
				end, ok := last[name]
				if !ok {
					continue
				}
				// A value read *at* a call is an argument: the argument
				// setup writes a0-a7 in ascending order, so a home in one
				// of those registers could be clobbered before it is read.
				// Such a value takes a callee-saved register like one that
				// lives across the call.
				across := false
				for _, c := range callIdx {
					if start < c && c <= end {
						across = true
						break
					}
				}
				if !across && end == start {
					continue
				}
				span[name] = across
			} else if moveUses[name] == 0 {
				continue
			}
			switch in.Op {
			case "alloca", "phi", "call":
				continue
			case "load":
				// The reg-var alias path is free; a register would only add
				// a copy at the definition.
				if in.Ops[0].Kind == VLocal && regVar[in.Ops[0].Name] != "" {
					continue
				}
			}
			end, ok := last[name]
			if !ok {
				continue
			}
			ivs = append(ivs, iv{name, defIdx[name], end, span[name]})
		}
		if len(ivs) == 0 {
			continue
		}
		sort.Slice(ivs, func(i, j int) bool {
			if ivs[i].start != ivs[j].start {
				return ivs[i].start < ivs[j].start
			}
			return ivs[i].name < ivs[j].name
		})
		type active struct {
			end  int
			reg  string
			span bool
		}
		var act []active
		// availC holds caller-saved registers in pop order; availS holds the
		// unused callee-saved ones, saved once in the prologue.
		//
		// In a block with a call, a0 and a1 stay out of availC: they carry
		// call results (including the a0 alias the emitter keeps for a result
		// whose last use is in the same block), so handing them to a
		// block-local value would collide with that shortcut.  a2/a3/a6/a7
		// are plain argument registers and safe once the value's live range
		// stops short of any call.
		availC := []string{"a7", "a6", "a3", "a2", "a1", "a0"}
		if hasCall {
			availC = []string{"a7", "a6", "a3", "a2"}
		}
		// A register that already holds a variable for the whole function is
		// not free for a block-local value: a leaf function keeps its locals
		// in caller-saved registers, and writing one of them here would
		// destroy the variable across the rest of the function.
		busy := map[string]bool{}
		for _, r := range regVar {
			busy[r] = true
		}
		if len(busy) > 0 {
			var free []string
			for _, r := range availC {
				if !busy[r] {
					free = append(free, r)
				}
			}
			availC = free
		}
		availS := append([]string{}, callSafe...)
		for _, v := range ivs {
			kept := act[:0]
			for _, a := range act {
				if a.end < v.start {
					if a.span {
						availS = append(availS, a.reg)
					} else {
						availC = append(availC, a.reg)
					}
					continue
				}
				kept = append(kept, a)
			}
			act = kept
			var r string
			if v.span {
				if len(availS) == 0 {
					continue
				}
				r = availS[len(availS)-1]
				availS = availS[:len(availS)-1]
			} else if len(availC) > 0 {
				r = availC[len(availC)-1]
				availC = availC[:len(availC)-1]
			} else if len(availS) > 0 {
				r = availS[len(availS)-1]
				availS = availS[:len(availS)-1]
			} else {
				continue
			}
			alloc[v.name] = r
			act = append(act, active{v.end, r, v.span})
		}
	}
	return alloc
}

// rv32OperandCostsMove reports whether the stack machine would have to copy a
// value out of q0 for operand i.  The first operand of most instructions is
// already requested in q0, so keeping it there costs nothing; a second operand
// is loaded into q1 and becomes a move once the peephole forwards the store.
func rv32OperandCostsMove(op string, i int) bool {
	switch op {
	case "add", "sub", "mul", "sdiv", "udiv", "srem", "urem",
		"shl", "lshr", "ashr", "and", "or", "xor", "icmp", "getelementptr":
		return i >= 1
	case "store":
		return i == 1
	case "ret":
		return true
	case "load", "br", "switch", "select", "unreachable",
		"trunc", "zext", "sext", "bitcast", "ptrtoint", "inttoptr",
		"alloca", "phi", "call":
		return false
	}
	return true
}
