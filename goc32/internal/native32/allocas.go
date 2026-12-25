package native32

import "sort"

// findDirectAllocas reports the scalar allocas whose address never escapes.
// Such a local is only ever the pointer operand of a load or a store, so the
// back end can address its storage directly as sp+offset instead of
// materialising the pointer at every access.  This is the low-risk half of
// mem2reg: values still live in memory across blocks, but the address
// computation and the pointer load/store pair disappear.

func findDirectAllocas(f *Func) map[string]bool {
	direct, _, _ := analyzeAllocas(f)
	out := map[string]bool{}
	for name, ok := range direct {
		if ok {
			out[name] = true
		}
	}
	return out
}

// allocaCandidates lists the non-escaping scalar allocas that are worth a
// callee-saved register: four bytes and at least minCount loads/stores, hottest
// first.  planRegVars and the load-forwarding pass share it so that forwarding
// never takes a load away from an object that is about to live in a register.
func allocaCandidates(f *Func, minCount int) []allocaCand {
	direct, count, size := analyzeAllocas(f)
	weights := blockLoopWeights(f)
	wcount := make(map[string]int, len(count))
	for bi, blk := range f.Blocks {
		w := weights[bi]
		for _, in := range blk.Insts {
			switch in.Op {
			case "load":
				if len(in.Ops) > 0 && in.Ops[0].Kind == VLocal && direct[in.Ops[0].Name] {
					wcount[in.Ops[0].Name] += w
				}
			case "store":
				if len(in.Ops) >= 2 && in.Ops[1].Kind == VLocal && direct[in.Ops[1].Name] {
					wcount[in.Ops[1].Name] += w
				}
			}
		}
	}
	var cs []allocaCand
	for name, ok := range direct {
		if !ok {
			continue
		}
		switch size[name] {
		case 1, 2, 4:
		default:
			continue
		}
		n := count[name]
		if wcount[name] > 0 {
			n = wcount[name]
		}
		if n < minCount {
			continue
		}
		cs = append(cs, allocaCand{name, n})
	}
	sort.Slice(cs, func(i, j int) bool {
		if cs[i].n != cs[j].n {
			return cs[i].n > cs[j].n
		}
		return cs[i].name < cs[j].name
	})
	return cs
}

// blockLoopWeights gives each basic block a rough execution-frequency weight.
// A block on a CFG cycle (a loop body, header or latch) is eight times hotter
// than straight-line code.  Static use counts alone rank a cold local loaded
// five times above a pointer parameter loaded once inside a nested loop; the
// weighted count puts the loop-resident object first.
func blockLoopWeights(f *Func) []int {
	idx := make(map[string]int, len(f.Blocks))
	for i, b := range f.Blocks {
		idx[b.Label] = i
	}
	succ := make([][]int, len(f.Blocks))
	for i, b := range f.Blocks {
		for _, s := range blockSuccessors(b) {
			if j, ok := idx[s]; ok {
				succ[i] = append(succ[i], j)
			}
		}
	}
	w := make([]int, len(f.Blocks))
	for i := range w {
		w[i] = 1
		if blockCanReach(i, succ) {
			w[i] = 8
		}
	}
	return w
}

type allocaCand struct {
	name string
	n    int
}

// isCalleeSavedReg reports whether reg must be preserved across a call.  Only
// s0-s11 are; the caller-saved pool a leaf function draws its variables from
// costs nothing to use.
func isCalleeSavedReg(reg string) bool {
	return len(reg) >= 2 && reg[0] == 's' && reg[1] >= '0' && reg[1] <= '9'
}

func calleeSavedOnly(regs []string) []string {
	var out []string
	for _, r := range regs {
		if isCalleeSavedReg(r) {
			out = append(out, r)
		}
	}
	return out
}

// planRegVars picks the hottest non-escaping scalar locals and gives each a
// register for the whole function.  Because the address never escapes, every
// load and store of that object is visible here, so a register is a faithful
// replacement for its memory cell across calls and blocks.
func planRegVars(f *Func, regs []string, minCount int) (map[string]string, []string) {
	cs := allocaCandidates(f, minCount)
	vars := map[string]string{}
	var used []string
	for i, c := range cs {
		if i >= len(regs) {
			break
		}
		vars[c.name] = regs[i]
		used = append(used, regs[i])
	}
	return vars, used
}

func remainingRegs(all, used []string) []string {
	taken := map[string]bool{}
	for _, r := range used {
		taken[r] = true
	}
	var out []string
	for _, r := range all {
		if !taken[r] {
			out = append(out, r)
		}
	}
	return out
}

// planSSARegs keeps the hottest cross-block scalar SSA values in unused
// registers for the whole function.  LICM hoists loop-invariant arithmetic
// and addresses into a preheader, which produces exactly such values: without
// a register they live in a frame slot and are reloaded on every inner-loop
// iteration.  In size mode phi destinations are eligible too (allowPhi): the
// edge copy can load the incoming value straight into the register instead of
// storing it to a slot.
func planSSARegs(f *Func, cross map[string]bool, regVar, paramReg map[string]string, free []string, allowPhi bool) map[string]string {
	if len(free) == 0 {
		return nil
	}
	weights := blockLoopWeights(f)
	score := map[string]int{}
	for bi, blk := range f.Blocks {
		w := weights[bi]
		for _, in := range blk.Insts {
			for _, op := range in.Ops {
				if op.Kind == VLocal {
					score[op.Name] += w
				}
			}
			for _, c := range in.Cases {
				if c.Val.Kind == VLocal {
					score[c.Val.Name] += w
				}
			}
			if in.Indirect && in.Callee != "" {
				score[in.Callee] += w
			}
		}
	}
	type cand struct {
		name  string
		score int
	}
	var cs []cand
	for _, blk := range f.Blocks {
		for _, in := range blk.Insts {
			name := in.Dst
			if name == "" || regVar[name] != "" || paramReg[name] != "" {
				continue
			}
			isPhi := in.Op == "phi"
			if isPhi && !allowPhi {
				continue
			}
			if !cross[name] && !isPhi {
				continue
			}
			if score[name] < 4 {
				continue
			}
			ty := instResultType(in)
			if ty.Kind == KArray || ty.Kind == KStruct || ty.Size() > 4 || ty.Align() > 4 {
				continue
			}
			switch in.Op {
			case "alloca", "call":
				continue
			}
			cs = append(cs, cand{name, score[name]})
		}
	}
	sort.Slice(cs, func(i, j int) bool {
		if cs[i].score != cs[j].score {
			return cs[i].score > cs[j].score
		}
		return cs[i].name < cs[j].name
	})
	out := map[string]string{}
	for i, c := range cs {
		if i >= len(free) {
			break
		}
		out[c.name] = free[i]
	}
	return out
}

// planParamRegs gives immutable parameters with a high use count a
// callee-saved register too.  A parameter used as a phi source is skipped:
// the phi copy reads its memory slot directly.
func planParamRegs(f *Func, regs []string, minCount int) (map[string]string, []string) {
	uses := map[string]int{}
	phiUse := map[string]bool{}
	weights := blockLoopWeights(f)
	for bi, blk := range f.Blocks {
		w := weights[bi]
		for _, in := range blk.Insts {
			for _, op := range in.Ops {
				if op.Kind == VLocal {
					uses[op.Name] += w
				}
			}
			for _, c := range in.Cases {
				if c.Val.Kind == VLocal {
					uses[c.Val.Name] += w
				}
			}
			if in.Indirect && in.Callee != "" {
				uses[in.Callee] += w
			}
			if in.Op == "phi" {
				for _, op := range in.Ops {
					if op.Kind == VLocal {
						phiUse[op.Name] = true
					}
				}
			}
		}
	}
	type cand struct {
		name string
		n    int
	}
	var cs []cand
	for _, p := range f.Params {
		if p.Ty == nil || p.Ty.Size() != 4 || phiUse[p.Name] || uses[p.Name] < minCount {
			continue
		}
		cs = append(cs, cand{p.Name, uses[p.Name]})
	}
	sort.Slice(cs, func(i, j int) bool {
		if cs[i].n != cs[j].n {
			return cs[i].n > cs[j].n
		}
		return cs[i].name < cs[j].name
	})
	out := map[string]string{}
	var used []string
	for i, c := range cs {
		if i >= len(regs) {
			break
		}
		out[c.name] = regs[i]
		used = append(used, regs[i])
	}
	return out, used
}

// findParamStores spots the common front-end shape
//
//	store i32 %param, ptr %local
//
// at the top of the entry block, where %local is a direct scalar alloca.  The
// incoming argument register is still live there, so the prologue can write
// it straight to the local and the store instruction can be dropped.
func findParamStores(f *Func, direct map[string]bool, regVar map[string]string) (map[string]string, map[*Inst]bool) {
	uses := map[string]int{}
	for _, blk := range f.Blocks {
		for _, in := range blk.Insts {
			for _, op := range in.Ops {
				if op.Kind == VLocal {
					uses[op.Name]++
				}
			}
			for _, c := range in.Cases {
				if c.Val.Kind == VLocal {
					uses[c.Val.Name]++
				}
			}
			if in.Indirect && in.Callee != "" {
				uses[in.Callee]++
			}
		}
	}
	isParam := map[string]bool{}
	for _, p := range f.Params {
		isParam[p.Name] = true
	}
	out := map[string]string{}
	skip := map[*Inst]bool{}
	if len(f.Blocks) == 0 {
		return out, skip
	}
	for _, p := range f.Params {
		if p.Ty == nil || p.Ty.Size() != 4 || uses[p.Name] != 1 {
			continue
		}
		okPrefix := true
		for _, in := range f.Blocks[0].Insts {
			if in.Op == "store" && len(in.Ops) >= 2 &&
				in.Ops[0].Kind == VLocal && in.Ops[0].Name == p.Name &&
				in.Ops[1].Kind == VLocal && in.Ty != nil && in.Ty.Size() == 4 &&
				(direct[in.Ops[1].Name] || regVar[in.Ops[1].Name] != "") && okPrefix {
				out[p.Name] = in.Ops[1].Name
				skip[in] = true
				break
			}
			if in.Op == "alloca" || in.Op == "phi" {
				continue
			}
			if in.Op == "store" && len(in.Ops) >= 2 && in.Ops[0].Kind == VLocal && isParam[in.Ops[0].Name] {
				continue
			}
			okPrefix = false
		}
	}
	return out, skip
}

// wordAllocas reports the allocas that hold a single 4-byte scalar.  Only those
// can be given a caller-saved register: a byte or half local is written through
// a truncating store and a two-word local is a pair, and neither shape is what
// the register-var path emits for a plain word.
func wordAllocas(f *Func) map[string]bool {
	out := map[string]bool{}
	for _, b := range f.Blocks {
		for _, in := range b.Insts {
			if in.Op != "alloca" || in.Ty == nil || in.Dst == "" {
				continue
			}
			if in.Ty.Kind == KInt || in.Ty.Kind == KPtr || in.Ty.Kind == KFunc || in.Ty.Kind == KFloat {
				if in.Ty.Size() == 4 {
					out[in.Dst] = true
				}
			}
		}
	}
	return out
}

// paramReceivingLocals is the set of locals that a word parameter is stored
// into at function entry.  Those locals are written straight from the incoming
// argument register by the prologue (`mv reg, a<i>`), so they cannot be given a
// caller-saved register: with two such locals the copies would form a cycle or
// an overwrite of an argument that a later copy still has to read.
func paramReceivingLocals(f *Func) map[string]bool {
	out := map[string]bool{}
	if len(f.Blocks) == 0 {
		return out
	}
	isParam := map[string]bool{}
	uses := map[string]int{}
	for _, p := range f.Params {
		isParam[p.Name] = true
	}
	for _, b := range f.Blocks {
		for _, in := range b.Insts {
			for _, op := range in.Ops {
				if op.Kind == VLocal {
					uses[op.Name]++
				}
			}
		}
	}
	for _, in := range f.Blocks[0].Insts {
		if in.Op != "store" || len(in.Ops) < 2 || in.Ops[0].Kind != VLocal || in.Ops[1].Kind != VLocal {
			continue
		}
		name := in.Ops[0].Name
		if !isParam[name] || uses[name] != 1 {
			continue
		}
		if in.Ty != nil && in.Ty.Size() == 4 {
			out[in.Ops[1].Name] = true
		}
	}
	return out
}

func analyzeAllocas(f *Func) (map[string]bool, map[string]int, map[string]int) {
	type info struct {
		direct bool
		count  int
		size   int
	}
	allocas := map[string]*info{}
	for _, blk := range f.Blocks {
		for _, in := range blk.Insts {
			if in.Op != "alloca" || in.Dst == "" || in.Ty == nil {
				continue
			}
			// Direct sp-relative loads/stores handle the scalar sizes the
			// back end can address without a pointer: byte, half, word and
			// the two-word pair.  Aggregates and arrays keep the pointer path
			// even when they happen to be 1-3 bytes long (struct A1/A2/A3).
			scalar := in.Ty.Kind == KInt || in.Ty.Kind == KPtr ||
				in.Ty.Kind == KFunc || in.Ty.Kind == KFloat || in.Ty.Kind == KDouble
			sz := in.Ty.Size()
			allocas[in.Dst] = &info{
				direct: scalar && (sz == 1 || sz == 2 || sz == 4 || sz == 8),
				size:   sz,
			}
		}
	}
	if len(allocas) == 0 {
		return nil, nil, nil
	}
	escape := func(v Value) {
		if v.Kind != VLocal {
			return
		}
		if inf := allocas[v.Name]; inf != nil {
			inf.direct = false
		}
	}
	for _, blk := range f.Blocks {
		for _, in := range blk.Insts {
			for i, op := range in.Ops {
				if op.Kind != VLocal {
					continue
				}
				inf := allocas[op.Name]
				if inf == nil {
					continue
				}
				switch {
				case in.Op == "load" && i == 0:
					inf.count++
				case in.Op == "store" && i == 1:
					inf.count++
				default:
					inf.direct = false
				}
			}
			for _, c := range in.Cases {
				escape(c.Val)
			}
			if in.Indirect && in.Callee != "" {
				escape(Value{Kind: VLocal, Name: in.Callee})
			}
		}
	}
	direct := map[string]bool{}
	count := map[string]int{}
	size := map[string]int{}
	for name, inf := range allocas {
		direct[name] = inf.direct
		count[name] = inf.count
		size[name] = inf.size
	}
	return direct, count, size
}
