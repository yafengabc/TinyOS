package native32

import "sort"

// Block-local register allocation for the ARM/Thumb emitter.
//
// The ARM back end is a stack machine: r0/r1 are expression scratch and r4 is
// the frame-address scratch on small Thumb-2 frames, so block-local values can
// use the caller-saved r2, r12 and (when no GEP needs its address scratch) r3.
// The stack machine already keeps a single-use result in r0 when the very next
// instruction consumes it, so allocation targets values whose live range
// spans intervening instructions, has multiple uses, or is read as a second
// operand/store address.
//
// r2/r3 are clobbered by 64-bit arithmetic, aggregate/8-byte memory
// operations, division helpers and calls, so blocks containing those keep
// their slots.  r12 is additionally reserved when it holds a hoisted constant.
func planARMBlockAlloc(f *Func, cross map[string]bool, regVar map[string]string) map[string]string {
	return planARMBlockAllocOpts(f, cross, regVar, nil, nil, nil)
}

// planARMBlockAllocOpts is planARMBlockAlloc with extra caller-saved block
// registers (r12, and r3 when the block has no GEP fusion that uses r3 as a
// base scratch) and a reserved set for registers held by hoisted constants.
func planARMBlockAllocOpts(f *Func, cross map[string]bool, regVar, paramReg, hoistSym map[string]string, reserved map[string]bool) map[string]string {
	globalUses := map[string]int{}
	for _, b := range f.Blocks {
		for _, in := range b.Insts {
			for _, op := range in.Ops {
				if op.Kind == VLocal {
					globalUses[op.Name]++
				}
			}
			for _, c := range in.Cases {
				if c.Val.Kind == VLocal {
					globalUses[c.Val.Name]++
				}
			}
			if in.Indirect && in.Callee != "" {
				globalUses[in.Callee]++
			}
		}
	}
	alloc := map[string]string{}
	for _, blk := range f.Blocks {
		if armBlockClobbersR2(blk) {
			continue
		}
		regs := []string{"r2"}
		if !reserved["r12"] {
			regs = append(regs, "r12")
		}
		gepClobbersR3 := false
		regAliasSafe := map[string]bool{}
		for _, in := range blk.Insts {
			if in.Op == "load" && in.Dst != "" && len(in.Ops) == 1 && globalUses[in.Dst] == 1 &&
				in.Ops[0].Kind == VLocal && regVar[in.Ops[0].Name] != "" {
				regAliasSafe[in.Dst] = true
			}
		}
		for _, in := range blk.Insts {
			if in.Op != "getelementptr" || len(in.Ops) == 0 {
				continue
			}
			base := in.Ops[0]
			safe := false
			switch base.Kind {
			case VGlobal:
				_, safe = hoistSym[base.Name]
			case VLocal:
				safe = regVar[base.Name] != "" || paramReg[base.Name] != "" || regAliasSafe[base.Name]
			}
			if !safe {
				gepClobbersR3 = true
				break
			}
		}
		if !gepClobbersR3 && !reserved["r3"] {
			regs = append(regs, "r3")
		}
		defIdx := map[string]int{}
		def := map[string]*Inst{}
		last := map[string]int{}
		moveUses := map[string]int{}
		useCount := map[string]int{}
		for i, in := range blk.Insts {
			for oi, op := range in.Ops {
				if op.Kind != VLocal {
					continue
				}
				last[op.Name] = i
				useCount[op.Name]++
				if armOperandCostsMove(in.Op, oi) {
					moveUses[op.Name]++
				}
			}
			for _, c := range in.Cases {
				if c.Val.Kind == VLocal {
					last[c.Val.Name] = i
					useCount[c.Val.Name]++
				}
			}
			if in.Indirect && in.Callee != "" {
				last[in.Callee] = i
				useCount[in.Callee]++
			}
			if in.Dst != "" {
				defIdx[in.Dst] = i
				def[in.Dst] = in
			}
		}
		// A fused GEP is skipped and its operands are read at the using
		// load/store, so extend their live ranges to that single user.  A GEP
		// with several users (or a non-memory user) is emitted normally and
		// its operands die at the GEP instruction.
		for i, in := range blk.Insts {
			if in.Op != "getelementptr" || in.Dst == "" {
				continue
			}
			useCount := 0
			userIdx := -1
			userOK := true
			for j, u := range blk.Insts {
				used := false
				for _, op := range u.Ops {
					if op.Kind == VLocal && op.Name == in.Dst {
						used = true
					}
				}
				for _, c := range u.Cases {
					if c.Val.Kind == VLocal && c.Val.Name == in.Dst {
						used = true
					}
				}
				if u.Indirect && u.Callee == in.Dst {
					used = true
				}
				if !used {
					continue
				}
				useCount++
				if u.Op == "load" || u.Op == "sextload" || u.Op == "store" {
					userIdx = j
				} else {
					userOK = false
				}
			}
			if useCount == 1 && userOK && userIdx > i {
				for _, op := range in.Ops {
					if op.Kind == VLocal && last[op.Name] < userIdx {
						last[op.Name] = userIdx
					}
				}
			}
		}
		type iv struct {
			name       string
			start, end int
		}
		var ivs []iv
		for name, in := range def {
			if cross[name] || regVar[name] != "" {
				continue
			}
			ty := instResultType(in)
			if ty.Size() != 4 || ty.Align() > 4 {
				continue
			}
			end, ok := last[name]
			if !ok {
				continue
			}
			// The stack machine keeps a single-use result in r0 only while it
			// is consumed by the very next instruction.  A second use, a
			// costly use (second operand/store address), or any intervening
			// instruction that overwrites r0 requires a register or a slot.
			needsReg := moveUses[name] > 0 || useCount[name] >= 2 || end > defIdx[name]+1
			if !needsReg {
				continue
			}
			switch in.Op {
			case "alloca", "phi", "call",
				"select", "unreachable",
				"trunc", "zext", "sext", "bitcast", "ptrtoint", "inttoptr":
				continue
			case "load":
				// The reg-var alias path is free.
				if in.Ops[0].Kind == VLocal && regVar[in.Ops[0].Name] != "" {
					continue
				}
			}
			ivs = append(ivs, iv{name, defIdx[name], end})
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
		type activeIv struct {
			end int
			reg string
		}
		var active []activeIv
		for _, v := range ivs {
			kept := active[:0]
			for _, a := range active {
				if a.end >= v.start {
					kept = append(kept, a)
				}
			}
			active = kept
			used := map[string]bool{}
			for _, a := range active {
				used[a.reg] = true
			}
			chosen := ""
			for _, r := range regs {
				if !used[r] {
					chosen = r
					break
				}
			}
			if chosen == "" {
				continue
			}
			alloc[v.name] = chosen
			active = append(active, activeIv{v.end, chosen})
		}
	}
	return alloc
}

// armBlockClobbersR2 reports a block whose instruction selection uses r2 as a
// scratch register.
func armBlockClobbersR2(blk *Block) bool {
	for _, in := range blk.Insts {
		switch in.Op {
		case "call", "sdiv", "udiv", "srem", "urem":
			return true
		case "add", "sub", "mul", "shl", "lshr", "ashr", "and", "or", "xor",
			"icmp", "select",
			"trunc", "zext", "sext", "bitcast", "ptrtoint", "inttoptr":
			if in.Ty != nil && in.Ty.Size() > 4 {
				return true
			}
		case "load":
			// An 8-byte load takes the high word in r2; larger aggregates
			// only use r1.
			if in.Ty.Size() == 8 {
				return true
			}
		case "store":
			if in.Ty.Size() > 4 {
				return true
			}
		case "switch":
			if in.Ty != nil && in.Ty.Size() > 4 {
				return true
			}
		case "ret":
			if in.Ty != nil && in.Ty.Size() > 4 {
				return true
			}
		case "getelementptr":
			// A non-power-of-two element size is scaled through r2.
			if sz := in.Ty.Size(); sz > 0 && sz&(sz-1) != 0 {
				for _, op := range in.Ops[1:] {
					if op.Kind == VLocal {
						return true
					}
				}
			}
		}
	}
	return false
}

// armOperandCostsMove mirrors rv32OperandCostsMove for the ARM emitter.  A
// return value is read from r0, so it costs nothing; only second operands and
// store addresses need a copy.
func armOperandCostsMove(op string, i int) bool {
	switch op {
	case "add", "sub", "mul", "sdiv", "udiv", "srem", "urem",
		"shl", "lshr", "ashr", "and", "or", "xor", "icmp", "getelementptr":
		return i >= 1
	case "store":
		return i == 1
	case "load", "sextload", "br", "switch", "select", "ret", "unreachable",
		"trunc", "zext", "sext", "bitcast", "ptrtoint", "inttoptr",
		"alloca", "phi", "call":
		return false
	}
	return true
}
