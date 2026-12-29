package compiler

import (
	"fmt"
	"sort"
)

// scalarReplaceSmallLocals scalarizes small non-escaping stack objects whose
// every access is an aligned 4-byte load/store at a constant offset. The
// object's 32-bit words become synthetic front-end scalar variables, which are
// then promoted to SSA by promoteVars. This is the missing SROA step for local
// structs and aggregate temporaries (for example struct returns and
// assignments), letting later passes propagate values and eliminate the stack
// copies altogether.
func scalarReplaceSmallLocals(fn *Func) bool {
	if len(fn.Objects) == 0 || len(fn.Blocks) == 0 {
		return false
	}
	type addrInfo struct {
		obj int
		off int32
	}
	addr := map[int]addrInfo{}
	for _, blk := range fn.Blocks {
		for i := range blk.Instrs {
			in := &blk.Instrs[i]
			if in.Op == OpAddrLocal && in.Dst >= 0 && in.Var >= 0 && in.Var < len(fn.Objects) {
				addr[in.Dst] = addrInfo{obj: in.Var}
			}
		}
	}
	if len(addr) == 0 {
		return false
	}
	// Propagate constant offsets through simple address arithmetic.
	for iter := 0; iter < 16; iter++ {
		changed := false
		for _, blk := range fn.Blocks {
			for i := range blk.Instrs {
				in := &blk.Instrs[i]
				dst, hasDst := in.writesVReg()
				if !hasDst || dst < 0 {
					continue
				}
				if _, exists := addr[dst]; exists {
					continue
				}
				var ai addrInfo
				ok := false
				switch in.Op {
				case OpMov:
					if in.X.Kind == OpndReg {
						ai, ok = addr[in.X.Reg]
					}
				case OpAdd:
					if in.X.Kind == OpndReg && in.Y.Kind == OpndImm {
						if a, found := addr[in.X.Reg]; found {
							ai, ok = a, true
							ai.off += in.Y.Imm
						}
					} else if in.Y.Kind == OpndReg && in.X.Kind == OpndImm {
						if a, found := addr[in.Y.Reg]; found {
							ai, ok = a, true
							ai.off += in.X.Imm
						}
					}
				case OpSub:
					if in.X.Kind == OpndReg && in.Y.Kind == OpndImm {
						if a, found := addr[in.X.Reg]; found {
							ai, ok = a, true
							ai.off -= in.Y.Imm
						}
					}
				}
				if ok {
					addr[dst] = ai
					changed = true
				}
			}
		}
		if !changed {
			break
		}
	}
	// Address-defining instructions are allowed; every other use of an
	// object-derived pointer must be a compatible 4-byte memory access.
	addrDef := map[int]bool{}
	bad := map[int]bool{}
	for _, blk := range fn.Blocks {
		for i := range blk.Instrs {
			in := &blk.Instrs[i]
			if dst, ok := in.writesVReg(); ok && dst >= 0 {
				if _, isAddr := addr[dst]; isAddr {
					addrDef[dst] = true
				}
			}
		}
	}
	useBad := func(op Operand) {
		if op.Kind == OpndReg {
			if a, ok := addr[op.Reg]; ok {
				bad[a.obj] = true
			}
		}
	}
	checkAccess := func(base Operand, offset int32, width int, objIndex int) (int, bool) {
		if width != 4 {
			return 0, false
		}
		if base.Kind != OpndReg {
			return 0, false
		}
		a, ok := addr[base.Reg]
		if !ok {
			return 0, false
		}
		total := int64(a.off) + int64(offset)
		if total < 0 || total%4 != 0 {
			return 0, false
		}
		obj := fn.Objects[a.obj]
		if obj.Size <= 0 || obj.Size%4 != 0 || obj.Size > 64 || int(total)+4 > obj.Size {
			return 0, false
		}
		if a.obj != objIndex {
			return 0, false
		}
		return int(total) / 4, true
	}
	for _, blk := range fn.Blocks {
		for i := range blk.Instrs {
			in := &blk.Instrs[i]
			if dst, ok := in.writesVReg(); ok && dst >= 0 && addrDef[dst] {
				// This instruction only builds an address from another
				// address and an immediate (validated during propagation).
				continue
			}
			switch in.Op {
			case OpAddrLocal:
				// Defining instruction for an object address.
			case OpLoad:
				if in.X.Kind == OpndReg {
					if a, ok := addr[in.X.Reg]; ok {
						if _, good := checkAccess(in.X, in.Offset, in.Width, a.obj); !good {
							bad[a.obj] = true
						}
					}
				} else {
					useBad(in.X)
				}
			case OpStore:
				if in.X.Kind == OpndReg {
					if a, ok := addr[in.X.Reg]; ok {
						if _, good := checkAccess(in.X, in.Offset, in.Width, a.obj); !good {
							bad[a.obj] = true
						}
					}
				} else {
					useBad(in.X)
				}
				// An object's address must never be stored as a value.
				useBad(in.Y)
			default:
				in.eachUseRO(useBad)
			}
		}
	}
	// Determine which objects are eligible and have at least one access.
	// Multi-word objects whose loads are spread over many blocks are skipped:
	// extending their live ranges through large switches/loops can cost more
	// in register pressure than the eliminated stack traffic (e.g. rvm's
	// main dispatch struct). One-word scalar temporaries are always eligible.
	hasAccess := map[int]bool{}
	loadBlocks := map[int]map[int]bool{}
	for _, blk := range fn.Blocks {
		for i := range blk.Instrs {
			in := &blk.Instrs[i]
			if in.Op == OpLoad || in.Op == OpStore {
				if in.X.Kind == OpndReg {
					if a, ok := addr[in.X.Reg]; ok && !bad[a.obj] {
						hasAccess[a.obj] = true
						if in.Op == OpLoad {
							if loadBlocks[a.obj] == nil {
								loadBlocks[a.obj] = map[int]bool{}
							}
							loadBlocks[a.obj][blk.ID] = true
						}
					}
				}
			}
		}
	}
	for obj := range hasAccess {
		if len(loadBlocks[obj]) > 2 && fn.Objects[obj].Size > 4 {
			delete(hasAccess, obj)
		}
	}
	if len(hasAccess) == 0 {
		return false
	}
	// Allocate synthetic word variables lazily and rewrite eligible accesses.
	type wordVar struct {
		base int // index of word 0 in fn.Vars
		obj  int
	}
	vars := map[int]wordVar{}
	firstType := map[[2]int]Type{}
	for _, blk := range fn.Blocks {
		for i := range blk.Instrs {
			in := &blk.Instrs[i]
			if in.Op == OpLoad && in.Dst >= 0 && in.X.Kind == OpndReg {
				if a, ok := addr[in.X.Reg]; ok && hasAccess[a.obj] && !bad[a.obj] {
					total := int(a.off) + int(in.Offset)
					key := [2]int{a.obj, total / 4}
					if _, exists := firstType[key]; !exists && in.Dst < len(fn.VTypes) {
						firstType[key] = fn.VTypes[in.Dst]
					}
				}
			}
		}
	}
	objs := make([]int, 0, len(hasAccess))
	for obj := range hasAccess {
		if !bad[obj] {
			objs = append(objs, obj)
		}
	}
	sort.Ints(objs)
	if len(objs) == 0 {
		return false
	}
	for _, obj := range objs {
		words := fn.Objects[obj].Size / 4
		base := len(fn.Vars)
		for w := 0; w < words; w++ {
			t, ok := firstType[[2]int{obj, w}]
			if !ok {
				t = Type{Kind: TypeInt}
			}
			fn.newVar(fmt.Sprintf("sroa.%s.%d", fn.Objects[obj].Name, w), t)
		}
		vars[obj] = wordVar{base: base, obj: obj}
	}
	changed := false
	for _, blk := range fn.Blocks {
		out := make([]Instr, 0, len(blk.Instrs))
		for i := range blk.Instrs {
			in := blk.Instrs[i]
			switch in.Op {
			case OpLoad:
				if in.X.Kind == OpndReg {
					if a, ok := addr[in.X.Reg]; ok {
						if wv, eligible := vars[a.obj]; eligible && !bad[a.obj] {
							total := int(a.off) + int(in.Offset)
							vid := wv.base + total/4
							out = append(out, Instr{Op: OpVarGet, Dst: in.Dst, Var: vid, Line: in.Line})
							changed = true
							continue
						}
					}
				}
			case OpStore:
				if in.X.Kind == OpndReg {
					if a, ok := addr[in.X.Reg]; ok {
						if wv, eligible := vars[a.obj]; eligible && !bad[a.obj] {
							total := int(a.off) + int(in.Offset)
							vid := wv.base + total/4
							out = append(out, Instr{Op: OpVarSet, Var: vid, X: in.Y, Line: in.Line})
							changed = true
							continue
						}
					}
				}
			}
			out = append(out, in)
		}
		blk.Instrs = out
	}
	if changed {
		// Existing SSA phis may carry a stale frontend Var index. Clear it so
		// promoteVars only rewrites phis for the newly introduced variables.
		for _, blk := range fn.Blocks {
			for i := range blk.Instrs {
				if blk.Instrs[i].Op == OpPhi {
					blk.Instrs[i].Var = -1
				}
			}
		}
		promoteVars(fn)
	}
	return changed
}

// compactStackObjects drops stack objects whose address is no longer
// referenced and remaps OpAddrLocal indices accordingly.
func compactStackObjects(fn *Func) bool {
	if len(fn.Objects) == 0 {
		return false
	}
	used := make([]bool, len(fn.Objects))
	for _, blk := range fn.Blocks {
		for i := range blk.Instrs {
			in := &blk.Instrs[i]
			if in.Op == OpAddrLocal && in.Var >= 0 && in.Var < len(used) {
				used[in.Var] = true
			}
		}
	}
	all := true
	for _, u := range used {
		if !u {
			all = false
			break
		}
	}
	if all {
		return false
	}
	remap := make([]int, len(fn.Objects))
	var objs []StackObject
	for i, obj := range fn.Objects {
		if used[i] {
			remap[i] = len(objs)
			objs = append(objs, obj)
		} else {
			remap[i] = -1
		}
	}
	for _, blk := range fn.Blocks {
		for i := range blk.Instrs {
			in := &blk.Instrs[i]
			if in.Op == OpAddrLocal && in.Var >= 0 && in.Var < len(remap) {
				in.Var = remap[in.Var]
			}
		}
	}
	fn.Objects = objs
	return true
}
