package native32

// threadBoolPhis cleans up the boolean materialisation diamond that an
// inlined helper returning 0/1 leaves in the caller.  The front end lowers
//
//	if (isdigit(c)) ...
//
// as a call whose i8 result is compared with zero.  After inlining, the
// helper's two return paths converge at a phi selecting 1 or 0, and the
// caller truncates that value and compares it with zero again.  This pass
// redirects each edge entering the phi to the final branch target selected
// by the phi's incoming constant, then threads empty trampoline blocks out
// of the CFG.  The result is a branch on the original range comparison with
// no materialised boolean, no extra labels and no scratch slot for the phi.
//
// The rewrite is deliberately conservative: the phi must be the only live
// value of a two-way constant diamond, every consumer in the chain must have
// a single use, and the final branch targets must not have phis of their own.

func threadBoolPhis(m *Module) {
	for _, f := range m.Funcs {
		threadBoolPhisFunc(f)
	}
}

func threadBoolPhisFunc(f *Func) {
	did := false
	for pass := 0; pass < 128; pass++ {
		if simplifyBoolPhiBranch(f) {
			did = true
			continue
		}
		if !did {
			return
		}
		if threadEmptyBlock(f) {
			continue
		}
		if removeUnreachableBlocks(f) {
			continue
		}
		if mergeSinglePredBlock(f) {
			continue
		}
		return
	}
}

// mergeSinglePredBlock merges a block B into its unique predecessor A when A
// ends in an unconditional branch to B and B has no phis.  Inlining leaves
// such split blocks around each cloned entry and return path; merging them
// gives the vendor allocator one basic block and drops the extra label/jump.
func mergeSinglePredBlock(f *Func) bool {
	if len(f.Blocks) < 2 {
		return false
	}
	idx := map[string]int{}
	for i, blk := range f.Blocks {
		idx[blk.Label] = i
	}
	preds := make([][]int, len(f.Blocks))
	for i, blk := range f.Blocks {
		seen := map[int]bool{}
		for _, s := range blockSuccessors(blk) {
			j, ok := idx[s]
			if !ok || seen[j] {
				continue
			}
			seen[j] = true
			preds[j] = append(preds[j], i)
		}
	}
	for ai, a := range f.Blocks {
		if len(a.Insts) == 0 {
			continue
		}
		last := a.Insts[len(a.Insts)-1]
		if last.Op != "br" || len(last.Labels) != 1 {
			continue
		}
		bi, ok := idx[last.Labels[0]]
		if !ok || bi == ai || bi == 0 {
			continue
		}
		if len(preds[bi]) != 1 || preds[bi][0] != ai {
			continue
		}
		b := f.Blocks[bi]
		hasPhi := false
		for _, in := range b.Insts {
			if in.Op == "phi" {
				hasPhi = true
				break
			}
		}
		if hasPhi {
			continue
		}
		// B's label is no longer a predecessor name after the merge.
		for _, blk := range f.Blocks {
			for _, in := range blk.Insts {
				if in.Op != "phi" {
					continue
				}
				for k, l := range in.Labels {
					if l == b.Label {
						in.Labels[k] = a.Label
					}
				}
			}
		}
		merged := append([]*Inst{}, a.Insts[:len(a.Insts)-1]...)
		merged = append(merged, b.Insts...)
		a.Insts = merged
		out := f.Blocks[:bi]
		out = append(out, f.Blocks[bi+1:]...)
		f.Blocks = out
		return true
	}
	return false
}

// boolCondChain describes a branch condition derived from a phi whose arms
// are boolean constants.
type boolCondChain struct {
	phi    *Inst
	phiBlk *Block
	insts  map[*Inst]bool
	inv    bool
}

// traceBoolCond follows casts, a comparison with zero and an optional xor
// with true back to a constant boolean phi.  Every value on the chain must
// have a single use so dropping the chain cannot strand another consumer.
func traceBoolCond(f *Func, cond Value, def map[string]*Inst, blockOf map[string]*Block, uses map[string]int) (*boolCondChain, bool) {
	if cond.Kind != VLocal {
		return nil, false
	}
	chain := &boolCondChain{insts: map[*Inst]bool{}}
	name := cond.Name
	seen := map[string]bool{}
	for step := 0; step < 16; step++ {
		if seen[name] || uses[name] != 1 {
			return nil, false
		}
		seen[name] = true
		d := def[name]
		if d == nil {
			return nil, false
		}
		switch d.Op {
		case "phi":
			if d.Ty == nil || d.Ty.Size() > 4 || len(d.Ops) != len(d.Labels) || len(d.Ops) < 2 {
				return nil, false
			}
			for _, op := range d.Ops {
				c, ok := irConstU32(op)
				if !ok || c > 1 {
					return nil, false
				}
			}
			chain.phi = d
			chain.phiBlk = blockOf[name]
			return chain, true
		case "trunc", "zext", "sext", "bitcast":
			if len(d.Ops) != 1 || d.Ops[0].Kind != VLocal {
				return nil, false
			}
			chain.insts[d] = true
			name = d.Ops[0].Name
		case "icmp":
			if len(d.Ops) != 2 {
				return nil, false
			}
			a, b := d.Ops[0], d.Ops[1]
			var other Value
			switch {
			case isZeroConst(a) && b.Kind == VLocal:
				other = b
			case isZeroConst(b) && a.Kind == VLocal:
				other = a
			default:
				return nil, false
			}
			switch d.Pred {
			case "ne":
			case "eq":
				chain.inv = !chain.inv
			default:
				return nil, false
			}
			chain.insts[d] = true
			name = other.Name
		case "xor":
			if len(d.Ops) != 2 {
				return nil, false
			}
			var other Value
			switch {
			case isOddConst(d.Ops[0]) && d.Ops[1].Kind == VLocal:
				other = d.Ops[1]
			case isOddConst(d.Ops[1]) && d.Ops[0].Kind == VLocal:
				other = d.Ops[0]
			default:
				return nil, false
			}
			chain.inv = !chain.inv
			chain.insts[d] = true
			name = other.Name
		default:
			return nil, false
		}
	}
	return nil, false
}

func isZeroConst(v Value) bool {
	c, ok := irConstU32(v)
	return ok && c == 0
}

func isOddConst(v Value) bool {
	if v.Kind == VBool {
		return v.U&1 != 0
	}
	c, ok := irConstU32(v)
	return ok && c == 1
}

func simplifyBoolPhiBranch(f *Func) bool {
	if len(f.Blocks) < 2 {
		return false
	}
	idx := map[string]int{}
	def := map[string]*Inst{}
	blockOf := map[string]*Block{}
	uses := map[string]int{}
	for i, blk := range f.Blocks {
		idx[blk.Label] = i
		for _, in := range blk.Insts {
			if in.Dst != "" {
				def[in.Dst] = in
				blockOf[in.Dst] = blk
			}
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
	preds := make([][]int, len(f.Blocks))
	for i, blk := range f.Blocks {
		seen := map[int]bool{}
		for _, s := range blockSuccessors(blk) {
			j, ok := idx[s]
			if !ok || seen[j] {
				continue
			}
			seen[j] = true
			preds[j] = append(preds[j], i)
		}
	}

	for ci, cblk := range f.Blocks {
		if len(cblk.Insts) == 0 {
			continue
		}
		br := cblk.Insts[len(cblk.Insts)-1]
		if br.Op != "br" || len(br.Labels) != 2 || len(br.Ops) != 1 {
			continue
		}
		chain, ok := traceBoolCond(f, br.Ops[0], def, blockOf, uses)
		if !ok {
			continue
		}
		phi := chain.phi
		pblk := chain.phiBlk
		if pblk == nil {
			continue
		}
		if pblk != cblk {
			if preds[ci] == nil || len(preds[ci]) != 1 || f.Blocks[preds[ci][0]] != pblk {
				continue
			}
			if len(pblk.Insts) == 0 {
				continue
			}
			last := pblk.Insts[len(pblk.Insts)-1]
			if last.Op != "br" || len(last.Labels) != 1 || last.Labels[0] != cblk.Label {
				continue
			}
		}
		// Both blocks are consumed by the materialisation; every instruction
		// there must be the phi/chain or the block's own terminator.  This
		// keeps the pass away from blocks carrying real work or side effects.
		allowed := func(blk *Block) bool {
			for k, in := range blk.Insts {
				if in == phi || chain.insts[in] {
					continue
				}
				if k == len(blk.Insts)-1 && in.Op == "br" {
					continue
				}
				return false
			}
			return true
		}
		if !allowed(pblk) || !allowed(cblk) {
			continue
		}
		// Only one phi lives in the block: any other phi would be dropped
		// along with it and could still have live consumers.
		phiCount := 0
		for _, in := range pblk.Insts {
			if in.Op == "phi" {
				phiCount++
			}
		}
		if phiCount != 1 {
			continue
		}
		pi := idx[pblk.Label]
		if len(preds[pi]) != len(phi.Labels) || len(preds[pi]) == 0 {
			continue
		}
		// Every predecessor edge must be an empty trampoline branching to the
		// phi block, and the phi label must match it.
		incoming := map[string]Value{}
		labelsOK := true
		for k, l := range phi.Labels {
			if _, dup := incoming[l]; dup {
				labelsOK = false
				break
			}
			incoming[l] = phi.Ops[k]
		}
		if !labelsOK {
			continue
		}
		qs := make([]*Block, 0, len(preds[pi]))
		bad := false
		for _, qi := range preds[pi] {
			q := f.Blocks[qi]
			if len(q.Insts) != 1 {
				bad = true
				break
			}
			qt := q.Insts[0]
			if qt.Op != "br" || len(qt.Labels) != 1 || qt.Labels[0] != pblk.Label {
				bad = true
				break
			}
			if _, ok := incoming[q.Label]; !ok {
				bad = true
				break
			}
			qs = append(qs, q)
		}
		if bad {
			continue
		}
		// Final branch targets must be simple enough to receive the threaded
		// edges directly.  In particular they must not expect a phi value from
		// the block we are about to delete.
		tTrue, tFalse := br.Labels[0], br.Labels[1]
		if chain.inv {
			tTrue, tFalse = tFalse, tTrue
		}
		mustSkip := false
		for _, lbl := range []string{tTrue, tFalse} {
			tb := f.Blocks[idx[lbl]]
			if tb == pblk || tb == cblk {
				mustSkip = true
				break
			}
			for _, in := range tb.Insts {
				if in.Op == "phi" {
					mustSkip = true
					break
				}
			}
			if mustSkip {
				break
			}
			for _, q := range qs {
				if q.Label == lbl {
					mustSkip = true
					break
				}
			}
			if mustSkip {
				break
			}
		}
		if mustSkip {
			continue
		}
		// Redirect each trampoline to the outcome chosen by its incoming
		// boolean.  The old phi/chain blocks become unreachable afterwards.
		for _, q := range qs {
			c, _ := irConstU32(incoming[q.Label])
			target := tFalse
			if c&1 != 0 {
				target = tTrue
			}
			q.Insts[0].Labels = []string{target}
		}
		return true
	}
	return false
}

// threadEmptyBlock removes one block that only branches to another and has no
// phis of its own, redirecting every predecessor edge to the target.  Phis in
// the target are rewritten so the new edges keep their incoming values.
func threadEmptyBlock(f *Func) bool {
	if len(f.Blocks) < 2 {
		return false
	}
	idx := map[string]int{}
	for i, blk := range f.Blocks {
		idx[blk.Label] = i
	}
	preds := make([][]int, len(f.Blocks))
	for i, blk := range f.Blocks {
		seen := map[int]bool{}
		for _, s := range blockSuccessors(blk) {
			j, ok := idx[s]
			if !ok || seen[j] {
				continue
			}
			seen[j] = true
			preds[j] = append(preds[j], i)
		}
	}
	for qi := 1; qi < len(f.Blocks); qi++ {
		q := f.Blocks[qi]
		if len(q.Insts) != 1 {
			continue
		}
		qt := q.Insts[0]
		if qt.Op != "br" || len(qt.Labels) != 1 {
			continue
		}
		ri, ok := idx[qt.Labels[0]]
		if !ok || ri == qi || f.Blocks[ri] == q {
			continue
		}
		qp := preds[qi]
		if len(qp) == 0 {
			continue
		}
		r := f.Blocks[ri]
		// Only unconditional branch predecessors are threaded.  A switch or a
		// predecessor that already targets R would create duplicate edges and
		// ambiguous phi entries.
		okThread := true
		for _, pi := range qp {
			p := f.Blocks[pi]
			if len(p.Insts) == 0 {
				okThread = false
				break
			}
			pt := p.Insts[len(p.Insts)-1]
			if pt.Op != "br" || p == r {
				okThread = false
				break
			}
			for _, l := range pt.Labels {
				if l == r.Label {
					okThread = false
					break
				}
			}
			if !okThread {
				break
			}
		}
		if !okThread {
			continue
		}
		var phis []*Inst
		for _, in := range r.Insts {
			if in.Op == "phi" {
				phis = append(phis, in)
			}
		}
		validPhis := true
		for _, phi := range phis {
			found := false
			for _, l := range phi.Labels {
				if l == q.Label {
					found = true
					break
				}
			}
			if !found {
				validPhis = false
				break
			}
			for _, pi := range qp {
				pl := f.Blocks[pi].Label
				for _, l := range phi.Labels {
					if l == pl {
						validPhis = false
						break
					}
				}
				if !validPhis {
					break
				}
			}
			if !validPhis {
				break
			}
		}
		if !validPhis {
			continue
		}
		// Expand the incoming entry from Q into one entry per predecessor of Q.
		for _, phi := range phis {
			nl := make([]string, 0, len(phi.Labels)-1+len(qp))
			no := make([]Value, 0, len(phi.Ops)-1+len(qp))
			for k, l := range phi.Labels {
				if l != q.Label {
					nl = append(nl, l)
					no = append(no, phi.Ops[k])
					continue
				}
				for _, pi := range qp {
					nl = append(nl, f.Blocks[pi].Label)
					no = append(no, phi.Ops[k])
				}
			}
			phi.Labels = nl
			phi.Ops = no
		}
		for _, pi := range qp {
			p := f.Blocks[pi]
			pt := p.Insts[len(p.Insts)-1]
			replaced := false
			for k, l := range pt.Labels {
				if l == q.Label {
					pt.Labels[k] = r.Label
					replaced = true
				}
			}
			if !replaced {
				panic("threadEmptyBlock: predecessor edge vanished")
			}
			if len(pt.Labels) == 2 && pt.Labels[0] == pt.Labels[1] {
				pt.Ops = nil
				pt.Labels = []string{r.Label}
			}
		}
		out := f.Blocks[:qi]
		out = append(out, f.Blocks[qi+1:]...)
		f.Blocks = out
		return true
	}
	return false
}

func removeUnreachableBlocks(f *Func) bool {
	if len(f.Blocks) == 0 {
		return false
	}
	idx := map[string]int{}
	for i, b := range f.Blocks {
		idx[b.Label] = i
	}
	seen := make([]bool, len(f.Blocks))
	seen[0] = true
	work := []int{0}
	for len(work) > 0 {
		i := work[len(work)-1]
		work = work[:len(work)-1]
		for _, s := range blockSuccessors(f.Blocks[i]) {
			j, ok := idx[s]
			if !ok || seen[j] {
				continue
			}
			seen[j] = true
			work = append(work, j)
		}
	}
	removed := false
	out := f.Blocks[:0]
	for i, b := range f.Blocks {
		if seen[i] {
			out = append(out, b)
		} else {
			removed = true
		}
	}
	f.Blocks = out
	return removed
}
