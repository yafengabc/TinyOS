package native32

import "strings"

// rv32TailCallModule marks direct calls whose result is returned immediately
// (or ignored by a void return) as tail calls.  The RV32 emitter restores the
// current frame and jumps to the callee instead of emitting call + epilogue.
//
// A tail call is only legal if no argument points into the current stack frame:
// restoring sp before the jump would move that memory.  The escape analysis is
// deliberately conservative: any value derived from a local alloca is tainted,
// stored stack pointers are tracked through local pointer slots, and passing a
// tainted value to any call disables tail calls in the whole function.
func rv32TailCallModule(m *Module) {
	for _, f := range m.Funcs {
		rv32TailCallFunc(f)
	}
}

func rv32TailCallFunc(f *Func) {
	if f.Variadic {
		return
	}
	allocas := map[string]bool{}
	for _, blk := range f.Blocks {
		for _, in := range blk.Insts {
			if in.Op == "alloca" && in.Dst != "" {
				allocas[in.Dst] = true
			}
		}
	}
	mayStack := map[string]bool{}
	slotStack := map[string]bool{}
	escaped := false
	mark := func(name string) bool {
		if name == "" || mayStack[name] {
			return false
		}
		mayStack[name] = true
		return true
	}
	usesStack := func(v Value) bool {
		return v.Kind == VLocal && mayStack[v.Name]
	}
	for changed := true; changed && !escaped; {
		changed = false
		for _, blk := range f.Blocks {
			for _, in := range blk.Insts {
				switch in.Op {
				case "alloca":
					if mark(in.Dst) {
						changed = true
					}
				case "store":
					if len(in.Ops) < 2 || !usesStack(in.Ops[0]) {
						continue
					}
					ptr := in.Ops[1]
					if ptr.Kind == VLocal && allocas[ptr.Name] {
						if !slotStack[ptr.Name] {
							slotStack[ptr.Name] = true
							changed = true
						}
					} else {
						escaped = true
					}
				case "load":
					if len(in.Ops) == 0 || in.Dst == "" {
						continue
					}
					ptr := in.Ops[0]
					if ptr.Kind != VLocal {
						continue
					}
					if allocas[ptr.Name] {
						if slotStack[ptr.Name] && mark(in.Dst) {
							changed = true
						}
					} else if mayStack[ptr.Name] && mark(in.Dst) {
						// Loading through a pointer into local memory (e.g. a
						// local array) might return a frame address.
						changed = true
					}
				case "call":
					for _, op := range in.Ops {
						if usesStack(op) {
							escaped = true
						}
					}
					if in.Indirect && usesStack(Value{Kind: VLocal, Name: in.Callee}) {
						escaped = true
					}
				default:
					if in.Dst == "" {
						continue
					}
					for _, op := range in.Ops {
						if usesStack(op) {
							if mark(in.Dst) {
								changed = true
							}
							break
						}
					}
					for _, c := range in.Cases {
						if usesStack(c.Val) {
							if mark(in.Dst) {
								changed = true
							}
							break
						}
					}
				}
			}
		}
	}
	if escaped {
		return
	}
	for _, blk := range f.Blocks {
		if len(blk.Insts) < 2 {
			continue
		}
		ret := blk.Insts[len(blk.Insts)-1]
		call := blk.Insts[len(blk.Insts)-2]
		if ret.Op != "ret" || call.Op != "call" || call.Indirect || call.Callee == "" ||
			strings.HasPrefix(call.Callee, "llvm.") || callStackWords(call) != 0 ||
			sretType(call.Ty) {
			continue
		}
		callNonVoid := call.Ty != nil && call.Ty.Kind != KVoid
		retNonVoid := ret.Ty != nil && ret.Ty.Kind != KVoid
		if retNonVoid {
			if !callNonVoid || len(ret.Ops) != 1 || ret.Ops[0].Kind != VLocal ||
				ret.Ops[0].Name != call.Dst || irCountUses(f, call.Dst) != 1 {
				continue
			}
		} else if callNonVoid && call.Dst != "" && irCountUses(f, call.Dst) != 0 {
			continue
		}
		bad := false
		for _, op := range call.Ops {
			if usesStack(op) {
				bad = true
				break
			}
		}
		if bad {
			continue
		}
		call.Tail = true
		call.Dst = ""
		// The callee returns directly to our caller; the now unreachable ret
		// must not load a non-existent result or emit an epilogue jump.
		blk.Insts = blk.Insts[:len(blk.Insts)-1]
	}
}
