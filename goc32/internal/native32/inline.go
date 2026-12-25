package native32

import (
	"fmt"
	"os"
	"strings"
)

// Small-helper inlining.
//
// The front end emits every static helper as a real function, while clang -O2
// inlines small ones.  A single-call-site helper moves without duplicating
// code; a multi-call-site helper is inlined only when it is tiny and the total
// estimated instruction budget still fits in limit.  The out-of-line copy is
// dropped once it has no callers and its address is never taken.  Static
// functions carry internal linkage, so no other translation unit can reference
// the symbol and removal is safe.
//
// Only direct calls to translation-unit-local definitions inside the same
// module are considered.  gocl marks C `static` functions `internal`, and that
// linkage is what makes removal safe: no other object can reference the symbol.
// Recursive functions are skipped, as are variadic functions and helpers the
// backend emits calls to directly (`__aeabi_*`, `memcpy`, ...).

func InlineSmall(m *Module, limit int) {
	if limit <= 0 {
		return
	}
	in := &irInliner{
		m:       m,
		fmap:    map[string]*Func{},
		inlined: map[string]bool{},
		limit:   limit,
	}
	for _, f := range m.Funcs {
		in.fmap[f.Name] = f
	}
	// Both analyses are whole-module and were previously recomputed on every
	// pass, i.e. once per inlined call site.  On a large translation unit
	// (user/edit.c: ~200 functions) that is quadratic enough to turn a
	// one-second compile into minutes.  Recursion is monotone here -- inlining
	// only removes call edges -- and the call counts are kept up to date below.
	in.recursive = in.recursiveSet()
	in.counts = in.callCounts()
	in.hot = map[*Func][]bool{}
	for pass := 0; pass < 512; pass++ {
		if !in.step() {
			break
		}
	}
	if want := os.Getenv("TOSCC_DBG_INLINE_CALLER"); want != "" {
		for _, f := range m.Funcs {
			if f.Name == want {
				dumpFunc(f)
			}
		}
	}
	in.removeInlinedAway()
	threadBoolPhis(m)
	dseModule(m)
	dceModule(m)
}

// InlineSmallSize inlines a small single-call-site helper at -Oz.  Moving the
// only call site into its caller removes the call, the callee's frame and its
// return, which is a net size win up to roughly this many IR instructions.
// Helpers with more than one call site are left alone: duplicating their body
// grows the object, and measurements on sh/rvm confirmed the regression.
func InlineSmallSize(m *Module) {
	const limit = 16
	in := &irInliner{
		m:        m,
		fmap:     map[string]*Func{},
		inlined:  map[string]bool{},
		limit:    limit,
		sizeOnly: true,
	}
	for _, f := range m.Funcs {
		in.fmap[f.Name] = f
	}
	in.recursive = in.recursiveSet()
	in.counts = in.callCounts()
	in.hot = map[*Func][]bool{}
	for pass := 0; pass < 512; pass++ {
		if !in.step() {
			break
		}
	}
	in.removeInlinedAway()
	threadBoolPhis(m)
	dseModule(m)
	dceModule(m)
}

type irInliner struct {
	m         *Module
	fmap      map[string]*Func
	seq       int
	inlined   map[string]bool
	limit     int
	sizeOnly  bool
	counts    map[string]int
	recursive map[string]bool
	hot       map[*Func][]bool
	addr      map[string]bool
}

// loopBlocks returns the loop-membership map of f, cached until f itself is
// rewritten.
func (in *irInliner) loopBlocks(f *Func) []bool {
	if h, ok := in.hot[f]; ok {
		return h
	}
	h := inLoopBlocks(f)
	in.hot[f] = h
	return h
}

// hotInlineLimit is the size cap for a callee inlined at a call site that sits
// inside a loop.  The ordinary size budget bounds code growth, which is the
// right trade for a cold call; in a loop the same call is paid per iteration,
// so the trade flips and a helper of a couple of hundred instructions is still
// worth duplicating at every hot site.
const hotInlineLimit = 240

func hotInlineSite(hot []bool, bi int) bool {
	return bi >= 0 && bi < len(hot) && hot[bi]
}

// inLoopBlocks marks the blocks that lie on a cycle of the control-flow graph:
// those run more than once per call of the enclosing function.  A block whose
// terminator is not a branch (a return) cannot be on a cycle.
func inLoopBlocks(f *Func) []bool {
	idx := map[string]int{}
	for i, b := range f.Blocks {
		idx[b.Label] = i
	}
	succ := make([][]int, len(f.Blocks))
	for i, b := range f.Blocks {
		if len(b.Insts) == 0 {
			continue
		}
		last := b.Insts[len(b.Insts)-1]
		if last.Op != "br" {
			continue
		}
		for _, l := range last.Labels {
			if j, ok := idx[l]; ok {
				succ[i] = append(succ[i], j)
			}
		}
	}
	out := make([]bool, len(f.Blocks))
	seen := make([]bool, len(f.Blocks))
	for i := range f.Blocks {
		for j := range seen {
			seen[j] = false
		}
		stack := append([]int{}, succ[i]...)
		for len(stack) > 0 {
			j := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			if j == i {
				out[i] = true
				break
			}
			if seen[j] {
				continue
			}
			seen[j] = true
			stack = append(stack, succ[j]...)
		}
	}
	return out
}

// noteInline records the effect of one inline on the cached analyses: the call
// site is gone, and the caller's block list was rewritten.
func (in *irInliner) noteInline(caller *Func, callee *Func) {
	in.inlined[callee.Name] = true
	if in.counts[callee.Name] > 0 {
		in.counts[callee.Name]--
	}
	delete(in.hot, caller)
}

// dumpFunc prints one function's IR; TOSCC_DBG_INLINE_CALLER=<name> asks for it
// after inlining, which is how the missing-definition bug of §94 was found.
func dumpFunc(f *Func) {
	fmt.Fprintf(os.Stderr, "func %s {\n", f.Name)
	for _, b := range f.Blocks {
		fmt.Fprintf(os.Stderr, "%s:\n", b.Label)
		for _, i := range b.Insts {
			s := ""
			if i.Dst != "" {
				s += i.Dst + " = "
			}
			s += i.Op
			if i.Callee != "" {
				s += " " + i.Callee
			}
			for _, v := range i.Ops {
				s += " " + v.String()
			}
			if len(i.Labels) > 0 {
				s += " -> " + strings.Join(i.Labels, ", ")
			}
			fmt.Fprintf(os.Stderr, "  %s\n", s)
		}
	}
	fmt.Fprintln(os.Stderr, "}")
}

func (in *irInliner) step() bool {
	counts := in.counts
	recursive := in.recursive
	for _, caller := range in.m.Funcs {
		hot := in.loopBlocks(caller)
		for bi, blk := range caller.Blocks {
			for ii, call := range blk.Insts {
				if call.Op != "call" || call.Indirect {
					continue
				}
				callee := in.fmap[call.Callee]
				if callee == nil || len(callee.Blocks) == 0 || callee == caller {
					continue
				}
				dbg := os.Getenv("TOSCC_DBG_INLINE") == callee.Name
				if dbg {
					fmt.Fprintf(os.Stderr, "inline %s in %s: private=%v variadic=%v n=%d size=%d hot=%v recursion=%v ret=%v ops=%d params=%d\n",
						callee.Name, caller.Name, callee.Private, callee.Variadic, counts[callee.Name],
						funcInsts(callee), hotInlineSite(hot, bi), recursive[callee.Name], callee.Ret, len(call.Ops), len(callee.Params))
				}
				// Only a translation-unit-local (C static) function can be
				// inlined and dropped safely: an external symbol may be
				// referenced from another object that this module never sees.
				// An external symbol can still be *copied* -- the out-of-line
				// definition stays -- under the narrow rule below.
				if !callee.Private && !in.externalCopyOK(callee) {
					if dbg {
						fmt.Fprintln(os.Stderr, "  refused: external symbol")
					}
					continue
				}
				if callee.Variadic || callee.Name == "main" || inlineProtected(callee.Name) || funcHasInlineAsm(callee) {
					continue
				}
				n := counts[callee.Name]
				if n <= 0 || recursive[callee.Name] {
					continue
				}
				size := funcInsts(callee)
				if in.sizeOnly {
					if !callee.Private || n != 1 || size > in.limit {
						continue
					}
					if in.inlineOne(caller, bi, ii, callee) {
						in.noteInline(caller, callee)
						return true
					}
					continue
				}
				// A call inside a loop pays its frame, its callee-saved
				// spills, its pool copy and its return address once per
				// iteration, so a callee that is far too big to duplicate at
				// a cold site is still worth inlining there.  This is how a
				// per-element helper (a state-machine step, a small
				// predicate) leaves the inner loop.
				if hotInlineSite(hot, bi) && n <= 4 && size <= hotInlineLimit && size*n <= 3*hotInlineLimit {
					if in.inlineOne(caller, bi, ii, callee) {
						in.noteInline(caller, callee)
						return true
					}
					continue
				}
				if n == 1 {
					if size > in.limit {
						continue
					}
				} else if n <= 4 {
					// Multi-call-site inlining: only tiny helpers and only
					// while the total duplicated instruction estimate fits
					// the same budget as a single call site.
					if size*n > in.limit {
						continue
					}
				} else {
					// A helper used 5-8 times (e.g. isdigit in a state
					// machine) may have a slightly larger total budget, but
					// must still be tiny per copy so code size stays bounded.
					// The per-copy cap is 32 instead of 16 because a 20-30
					// instruction predicate is what a per-element helper
					// usually compiles to, and inlining every copy of it is
					// also what makes its caller a leaf function - no frame,
					// no callee-saved spills, no save of ra per call.
					if n > 8 || size > 32 || size*n > 6*in.limit {
						continue
					}
				}
				if in.inlineOne(caller, bi, ii, callee) {
					in.noteInline(caller, callee)
					return true
				}
			}
		}
	}
	return false
}

// externalCopyLimit is the size cap for copying a non-static callee.  The
// out-of-line definition is kept, so the only cost is code size, and the only
// shapes worth taking are the ones a caller cannot do without: a two-store
// helper like coremark's copy_info, which is what keeps core_list_insert_new
// a leaf function (no ra save, no frame, no argument spills).
const externalCopyLimit = 12

// externalCopyOK reports whether an external symbol may be copied into its
// call site.  Single call site and a handful of instructions: a copy that
// cannot pay for itself is just code bloat, and the general case of letting
// arbitrary external calls inline was measured as a crash (§67 of
// docs/OPEN-ITEMS.md), so the rule stays narrow on purpose.
func (in *irInliner) externalCopyOK(callee *Func) bool {
	// Off by default: copying an external symbol is correct in principle (the
	// definition stays) and the copy of coremark's copy_info is correct and
	// board-neutral, but enabling it for every external together crashes the
	// board with the same signature as §67 (see §94 of docs/OPEN-ITEMS.md), so
	// the rule is a probe a developer turns on by name until that is fixed.
	only := os.Getenv("TOSCC_EXTINLINE_ONLY")
	if only == "" || (only != "*" && callee.Name != only) {
		return false
	}
	if in.counts[callee.Name] != 1 {
		return false
	}
	if funcInsts(callee) > externalCopyLimit {
		return false
	}
	return !in.addrTakenCache()[callee.Name]
}

func (in *irInliner) addrTakenCache() map[string]bool {
	if in.addr == nil {
		in.addr = in.addressTaken()
	}
	return in.addr
}

func funcInsts(f *Func) int {
	n := 0
	for _, b := range f.Blocks {
		n += len(b.Insts)
	}
	return n
}

func (in *irInliner) callCounts() map[string]int {
	out := map[string]int{}
	for _, f := range in.m.Funcs {
		for _, b := range f.Blocks {
			for _, i := range b.Insts {
				if i.Op == "call" && !i.Indirect {
					out[i.Callee]++
				}
			}
		}
	}
	return out
}

func (in *irInliner) recursiveSet() map[string]bool {
	edges := map[string][]string{}
	for _, f := range in.m.Funcs {
		for _, b := range f.Blocks {
			for _, i := range b.Insts {
				if i.Op == "call" && !i.Indirect {
					if _, ok := in.fmap[i.Callee]; ok {
						edges[f.Name] = append(edges[f.Name], i.Callee)
					}
				}
			}
		}
	}
	out := map[string]bool{}
	for name := range in.fmap {
		seen := map[string]bool{}
		var reaches func(string) bool
		reaches = func(n string) bool {
			for _, e := range edges[n] {
				if e == name {
					return true
				}
				if seen[e] {
					continue
				}
				seen[e] = true
				if reaches(e) {
					return true
				}
			}
			return false
		}
		if reaches(name) {
			out[name] = true
		}
	}
	return out
}

func (in *irInliner) addressTaken() map[string]bool {
	out := map[string]bool{}
	var mark func(Value)
	mark = func(v Value) {
		switch v.Kind {
		case VGlobal, VGlobalOff:
			if _, ok := in.fmap[v.Name]; ok {
				out[v.Name] = true
			}
		case VAgg:
			for _, e := range v.Elems {
				mark(e)
			}
		}
	}
	for _, f := range in.m.Funcs {
		for _, b := range f.Blocks {
			for _, i := range b.Insts {
				for _, v := range i.Ops {
					mark(v)
				}
				for _, c := range i.Cases {
					mark(c.Val)
				}
			}
		}
	}
	for _, g := range in.m.Globals {
		mark(g.Init)
	}
	return out
}

// removeInlinedAway drops the out-of-line copy of a function that was inlined
// and has no callers left.  A function whose address is taken stays, and so do
// helpers the emitter names directly (division helpers, memcpy).
func (in *irInliner) removeInlinedAway() {
	counts := in.callCounts()
	addr := in.addressTaken()
	keep := map[*Func]bool{}
	for _, f := range in.m.Funcs {
		if !in.inlined[f.Name] || !f.Private || f.Name == "main" || inlineProtected(f.Name) || addr[f.Name] || counts[f.Name] > 0 {
			keep[f] = true
		}
	}
	out := in.m.Funcs[:0]
	for _, f := range in.m.Funcs {
		if keep[f] {
			out = append(out, f)
		}
	}
	in.m.Funcs = out
}

func inlineProtected(name string) bool {
	switch name {
	case "main", "memcpy", "memmove", "memset":
		return true
	}
	if len(name) > len("__aeabi_") && name[:len("__aeabi_")] == "__aeabi_" {
		return true
	}
	return false
}

type inlineCtx struct {
	contLab  string
	valMap   map[string]string
	labMap   map[string]string
	paramMap map[string]Value
}

func (c *inlineCtx) label(l string) string {
	if n, ok := c.labMap[l]; ok {
		return n
	}
	return l
}

func (c *inlineCtx) value(v Value) (Value, bool) {
	if v.Kind != VLocal {
		return v, true
	}
	if pv, ok := c.paramMap[v.Name]; ok {
		return pv, true
	}
	if n, ok := c.valMap[v.Name]; ok {
		v.Name = n
		return v, true
	}
	return v, true
}

func (c *inlineCtx) inst(in *Inst) (*Inst, bool) {
	out := &Inst{
		Op:       in.Op,
		Dst:      in.Dst,
		Ty:       in.Ty,
		SrcTy:    in.SrcTy,
		Pred:     in.Pred,
		Indirect: in.Indirect,
		Callee:   in.Callee,
		Align:    in.Align,
		Off:      in.Off,
	}
	if in.Dst != "" {
		out.Dst = c.valMap[in.Dst]
	}
	for _, v := range in.Ops {
		nv, ok := c.value(v)
		if !ok {
			return nil, false
		}
		out.Ops = append(out.Ops, nv)
	}
	out.OpTys = append([]*Type{}, in.OpTys...)
	for _, cs := range in.Cases {
		nv, ok := c.value(cs.Val)
		if !ok {
			return nil, false
		}
		out.Cases = append(out.Cases, Case{Val: nv, Dest: c.label(cs.Dest)})
	}
	for _, l := range in.Labels {
		out.Labels = append(out.Labels, c.label(l))
	}
	if in.Indirect && in.Callee != "" {
		if pv, ok := c.paramMap[in.Callee]; ok {
			if pv.Kind != VLocal {
				return nil, false
			}
			out.Callee = pv.Name
		} else if n, ok := c.valMap[in.Callee]; ok {
			out.Callee = n
		}
	}
	return out, true
}

func (in *irInliner) inlineOne(caller *Func, bi, ii int, callee *Func) bool {
	blk := caller.Blocks[bi]
	call := blk.Insts[ii]
	if len(call.Ops) != len(callee.Params) {
		return false
	}
	hot := call.Dst != ""
	if hot && callee.Ret == nil {
		return false
	}
	if hot && callee.Ret.Kind == KVoid {
		return false
	}

	prefix := fmt.Sprintf("inl%d.", in.seq)
	in.seq++
	ctx := &inlineCtx{
		contLab:  prefix + "cont",
		valMap:   map[string]string{},
		labMap:   map[string]string{},
		paramMap: map[string]Value{},
	}
	for _, cb := range callee.Blocks {
		ctx.labMap[cb.Label] = prefix + cb.Label
	}
	for _, cb := range callee.Blocks {
		for _, ci := range cb.Insts {
			if ci.Dst != "" {
				ctx.valMap[ci.Dst] = prefix + ci.Dst
			}
		}
	}
	for i, p := range callee.Params {
		ctx.paramMap[p.Name] = call.Ops[i]
	}

	var cloned []*Block
	var retVals []Value
	var retLabs []string
	valueReturn := callee.Ret != nil && callee.Ret.Kind != KVoid
	for _, cb := range callee.Blocks {
		nb := &Block{Label: ctx.labMap[cb.Label]}
		for _, ci := range cb.Insts {
			if ci.Op == "ret" {
				if valueReturn {
					if len(ci.Ops) == 0 {
						return false
					}
					rv, ok := ctx.value(ci.Ops[0])
					if !ok {
						return false
					}
					retVals = append(retVals, rv)
				}
				retLabs = append(retLabs, nb.Label)
				nb.Insts = append(nb.Insts, &Inst{Op: "br", Labels: []string{ctx.contLab}})
				continue
			}
			ni, ok := ctx.inst(ci)
			if !ok {
				return false
			}
			nb.Insts = append(nb.Insts, ni)
		}
		cloned = append(cloned, nb)
	}
	if hot && len(retVals) == 0 {
		return false
	}

	pre := &Block{Label: blk.Label, Insts: append([]*Inst{}, blk.Insts[:ii]...)}
	pre.Insts = append(pre.Insts, &Inst{Op: "br", Labels: []string{ctx.labMap[callee.Blocks[0].Label]}})
	cont := &Block{Label: ctx.contLab, Insts: append([]*Inst{}, blk.Insts[ii+1:]...)}

	// A single return can be substituted directly into every use of the call
	// result.  More than one needs a phi in the continuation block.
	subst := false
	var repl Value
	if hot {
		if len(retVals) == 1 {
			repl = retVals[0]
			if repl.Kind != VLocal && hasIndirectUse(caller, call.Dst) {
				return false
			}
			subst = true
		} else {
			ty := call.Ty
			if ty == nil {
				ty = callee.Ret
			}
			phi := &Inst{Op: "phi", Dst: call.Dst, Ty: ty, Ops: retVals, Labels: retLabs}
			cont.Insts = append([]*Inst{phi}, cont.Insts...)
		}
	}

	newBlocks := make([]*Block, 0, len(caller.Blocks)+len(cloned)+1)
	newBlocks = append(newBlocks, caller.Blocks[:bi]...)
	newBlocks = append(newBlocks, pre)
	newBlocks = append(newBlocks, cloned...)
	newBlocks = append(newBlocks, cont)
	newBlocks = append(newBlocks, caller.Blocks[bi+1:]...)
	caller.Blocks = newBlocks
	// The terminator that used to leave blk now leaves the continuation
	// block (cont).  Phi nodes in successor blocks name their predecessor
	// block, so rewrite the label for every edge that came from blk; without
	// this, the phi copies for the split edge ran in pre instead of cont and
	// read values before the inlined body had produced them.
	for _, b := range caller.Blocks {
		if b == pre {
			continue // its incoming edges still target the original label
		}
		for _, i := range b.Insts {
			if i.Op != "phi" {
				continue
			}
			for k, l := range i.Labels {
				if l == blk.Label {
					i.Labels[k] = ctx.contLab
				}
			}
		}
	}
	if subst {
		substituteLocal(caller, call.Dst, repl)
	}
	return true
}

func hasIndirectUse(f *Func, name string) bool {
	for _, b := range f.Blocks {
		for _, i := range b.Insts {
			if i.Indirect && i.Callee == name {
				return true
			}
		}
	}
	return false
}

// substituteLocal replaces every use of a local in f with repl.  The defining
// instructions and the call result itself are not uses.
func substituteLocal(f *Func, name string, repl Value) {
	replace := func(v Value) Value {
		if v.Kind == VLocal && v.Name == name {
			return repl
		}
		return v
	}
	for _, b := range f.Blocks {
		for _, i := range b.Insts {
			for k := range i.Ops {
				i.Ops[k] = replace(i.Ops[k])
			}
			for k := range i.Cases {
				i.Cases[k].Val = replace(i.Cases[k].Val)
			}
			if i.Indirect && i.Callee == name && repl.Kind == VLocal {
				i.Callee = repl.Name
			}
		}
	}
}
