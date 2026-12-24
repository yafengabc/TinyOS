package native32

// An indirect call records its target as a local name in Inst.Callee rather
// than as an operand Value.  A pass that removes the instruction defining that
// local must keep it representable: either leave a local (or direct global)
// value there, or keep the defining instruction.  A constant cannot be named
// as a callee, so replacing the local with one would leave a dangling callee.

// indirectCalleeNames returns the local names used as indirect-call targets.
func indirectCalleeNames(f *Func) map[string]bool {
	names := map[string]bool{}
	for _, blk := range f.Blocks {
		for _, in := range blk.Insts {
			if in.Indirect && in.Callee != "" {
				names[in.Callee] = true
			}
		}
	}
	return names
}

// protectIndirectCallees keeps the defining instruction of any local that an
// indirect call names when substituting its value would leave a non-local
// (constant, global, ...) in place of the callee name.  def maps a substituted
// local to the instruction that defined it, and subst/drop are the pass's
// pending replacements.  Passing nil for def is allowed when only the callee
// chain itself needs inspection (it then only checks subst).
func protectIndirectCallees(f *Func, subst map[string]Value, drop map[*Inst]bool, def map[string]*Inst) {
	for name := range indirectCalleeNames(f) {
		cur := name
		for steps := 0; steps < 64; steps++ {
			v, ok := subst[cur]
			if !ok {
				break
			}
			if v.Kind != VLocal {
				// Keep cur as a defined local; calls then resolve to it
				// instead of to a constant that has no callee name.
				if in := def[cur]; in != nil && drop != nil {
					delete(drop, in)
				}
				delete(subst, cur)
				break
			}
			cur = v.Name
		}
	}
}
