package native32

import (
	"fmt"
	"strings"
)

// Block-local value numbering (P1-3).
//
// Within one basic block this removes:
//   - duplicate pure computations (same op, operands and type; commutative
//     operands are canonicalised);
//   - repeated loads of a non-escaping scalar alloca in the same block with no
//     intervening store to that alloca.  A direct alloca's address never
//     leaves load/store pointer operands, so no call or store through another
//     pointer can change it.  Store-to-load forwarding is deliberately left to
//     the back end's reg-var path: forwarding a stored SSA value in IR can
//     detach the value from the local's callee-saved register and add a move.
//
// Pure values defined earlier in the block dominate all later uses, so the
// substitution is safe for uses in successor blocks too.

func localCSEModule(m *Module) {
	for _, f := range m.Funcs {
		localCSEFunc(f)
	}
}

func localCSEFunc(f *Func) {
	direct := findDirectAllocas(f)
	allocaSize := map[string]int{}
	for _, blk := range f.Blocks {
		for _, in := range blk.Insts {
			if in.Op == "alloca" && in.Dst != "" && in.Ty != nil {
				allocaSize[in.Dst] = in.Ty.Size()
			}
		}
	}
	subst := map[string]Value{}
	drop := map[*Inst]bool{}
	for _, blk := range f.Blocks {
		pure := map[string]string{}
		avail := map[string]Value{} // direct alloca -> current SSA value (4-byte words only)
		for _, in := range blk.Insts {
			for i := range in.Ops {
				in.Ops[i] = foldResolve(in.Ops[i], subst)
			}
			for i := range in.Cases {
				in.Cases[i].Val = foldResolve(in.Cases[i].Val, subst)
			}
			if in.Indirect && in.Callee != "" {
				if v, ok := subst[in.Callee]; ok && v.Kind == VLocal {
					in.Callee = v.Name
				}
			}
			if in.Op == "store" && len(in.Ops) >= 2 && in.Ty != nil && in.Ty.Size() == 4 {
				if p := in.Ops[1]; p.Kind == VLocal && direct[p.Name] && allocaSize[p.Name] == 4 {
					delete(avail, p.Name)
				}
				continue
			}
			if in.Op == "load" && len(in.Ops) >= 1 && in.Ty != nil && in.Ty.Size() == 4 && in.Dst != "" {
				if p := in.Ops[0]; p.Kind == VLocal && direct[p.Name] && allocaSize[p.Name] == 4 {
					if v, ok := avail[p.Name]; ok {
						subst[in.Dst] = v
						drop[in] = true
						continue
					}
					avail[p.Name] = Value{Kind: VLocal, Name: in.Dst}
				}
				continue
			}
			if !csePureInst(in) {
				continue
			}
			key := cseKey(in)
			if prev, ok := pure[key]; ok {
				subst[in.Dst] = Value{Kind: VLocal, Name: prev}
				drop[in] = true
				continue
			}
			pure[key] = in.Dst
		}
	}
	if len(drop) == 0 {
		return
	}
	for _, blk := range f.Blocks {
		kept := blk.Insts[:0]
		for _, in := range blk.Insts {
			if drop[in] {
				continue
			}
			for i := range in.Ops {
				in.Ops[i] = foldResolve(in.Ops[i], subst)
			}
			for i := range in.Cases {
				in.Cases[i].Val = foldResolve(in.Cases[i].Val, subst)
			}
			if in.Indirect && in.Callee != "" {
				if v, ok := subst[in.Callee]; ok && v.Kind == VLocal {
					in.Callee = v.Name
				}
			}
			kept = append(kept, in)
		}
		blk.Insts = kept
	}
}

func csePureInst(in *Inst) bool {
	if in.Dst == "" || in.Ty == nil {
		return false
	}
	switch in.Op {
	case "add", "sub", "mul", "sdiv", "udiv", "srem", "urem",
		"shl", "lshr", "ashr", "and", "or", "xor",
		"icmp", "fcmp", "select",
		"trunc", "zext", "sext", "bitcast", "ptrtoint", "inttoptr":
		return true
	}
	return false
}

func cseValueKey(v Value, size int) string {
	switch v.Kind {
	case VLocal:
		return "%" + v.Name
	case VInt, VBool, VNull:
		// A float literal's 64-bit double-hex encoding can have the same low
		// 32 bits as another value (1.5f and 2.25f are both ...00000000);
		// keep the full pattern in the key so CSE does not merge them.
		if size <= 4 && v.U <= 0xffffffff {
			return fmt.Sprintf("c%d", uint32(v.U))
		}
		return fmt.Sprintf("k%d:%x", int(v.Kind), v.U)
	case VGlobal:
		return "@" + v.Name
	case VGlobalOff:
		return fmt.Sprintf("@%s%+d", v.Name, v.I)
	}
	return v.String()
}

func cseKey(in *Inst) string {
	size := 0
	if in.Ty != nil {
		size = in.Ty.Size()
	}
	var parts []string
	for _, op := range in.Ops {
		parts = append(parts, cseValueKey(op, size))
	}
	comm := false
	switch in.Op {
	case "add", "mul", "and", "or", "xor":
		comm = true
	case "icmp":
		comm = in.Pred == "eq" || in.Pred == "ne"
	}
	if comm && len(parts) == 2 && parts[0] > parts[1] {
		parts[0], parts[1] = parts[1], parts[0]
	}
	srcSize := 0
	if in.SrcTy != nil {
		srcSize = in.SrcTy.Size()
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s|%d|%s|%d|", in.Op, size, in.Pred, srcSize)
	b.WriteString(strings.Join(parts, "|"))
	return b.String()
}
