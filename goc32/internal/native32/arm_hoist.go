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

type hoistSel struct {
	reg string
	val uint64
}

// armLoopHotConsts counts large integer constants referenced from blocks that
// lie on a CFG cycle (a block reaches itself through its successors).  This is
// intentionally simpler than building natural-loop forests: for choosing a
// residence candidate, "executed repeatedly" is the only signal needed.
func armLoopHotConsts(f *Func) map[uint64]int {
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

	counts := map[uint64]int{}
	for _, b := range f.Blocks {
		if !reachesSelf(b) {
			continue
		}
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

// selectHoist picks up to one distinct hot constant per free reserved high
// register.  used is the set of registers the function already saves
// (planRegVars' sRegs); r10/r11 are only usable on Thumb-2 and must not collide.
func selectHoist(f *Func, wide bool, used map[string]bool) []hoistSel {
	if !wide {
		return nil
	}
	var regs []string
	for _, r := range []string{"r10", "r11"} {
		if !used[r] {
			regs = append(regs, r)
		}
	}
	if len(regs) == 0 {
		return nil
	}

	counts := armLoopHotConsts(f)
	if len(counts) == 0 {
		return nil
	}
	vals := make([]uint64, 0, len(counts))
	for v := range counts {
		vals = append(vals, v)
	}
	sort.Slice(vals, func(i, j int) bool {
		if counts[vals[i]] != counts[vals[j]] {
			return counts[vals[i]] > counts[vals[j]]
		}
		return vals[i] < vals[j]
	})

	out := make([]hoistSel, 0, len(regs))
	for i := 0; i < len(vals) && i < len(regs); i++ {
		out = append(out, hoistSel{reg: regs[i], val: vals[i]})
	}
	return out
}
