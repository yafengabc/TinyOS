package native32

// Constant folding and algebraic identities for the typed IR (P1-3).
//
// Only 32-bit scalar operations are folded: the front end already truncates
// narrow values on load/store/cast, and the back ends model one 32-bit
// register class.  Division and shift edge cases follow the RISC-V hardware
// result (divide by zero, INT_MIN / -1, shift amount masked to 5 bits) so the
// optimisation never changes what the unoptimised sequence would compute.

func foldModule(m *Module) {
	for _, f := range m.Funcs {
		foldFunc(f)
	}
}

func foldFunc(f *Func) {
	subst := map[string]Value{}
	drop := map[*Inst]bool{}
	calleeUse := map[string]bool{}
	for _, blk := range f.Blocks {
		for _, in := range blk.Insts {
			if in.Indirect && in.Callee != "" {
				calleeUse[in.Callee] = true
			}
		}
	}
	for _, blk := range f.Blocks {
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
			if in.Dst == "" {
				continue
			}
			repl, ok := foldInst(in)
			if !ok {
				continue
			}
			if calleeUse[in.Dst] && repl.Kind != VLocal {
				continue
			}
			subst[in.Dst] = repl
			drop[in] = true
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

func foldResolve(v Value, subst map[string]Value) Value {
	for i := 0; i < 64 && v.Kind == VLocal; i++ {
		n, ok := subst[v.Name]
		if !ok {
			break
		}
		v = n
	}
	return v
}

func irConstU32(v Value) (uint32, bool) {
	switch v.Kind {
	case VInt:
		if v.I != 0 || v.U == 0 {
			return uint32(uint64(v.I)), true
		}
		return uint32(v.U), true
	case VBool:
		return uint32(v.U & 1), true
	case VNull:
		return 0, true
	}
	return 0, false
}

func irConstValue(u uint32) Value {
	return Value{Kind: VInt, I: int64(int32(u)), U: uint64(u)}
}

func irSameValue(a, b Value) bool {
	if a.Kind != b.Kind {
		return false
	}
	switch a.Kind {
	case VLocal:
		return a.Name == b.Name
	case VGlobal:
		return a.Name == b.Name
	case VGlobalOff:
		return a.Name == b.Name && a.I == b.I
	case VInt:
		ua, oka := irConstU32(a)
		ub, okb := irConstU32(b)
		return oka && okb && ua == ub
	case VBool:
		return (a.U & 1) == (b.U & 1)
	case VNull, VUndef:
		return true
	}
	return a.String() == b.String()
}

func foldInst(in *Inst) (Value, bool) {
	if in.Ty == nil || in.Ty.Size() > 4 {
		return Value{}, false
	}
	ops := in.Ops
	switch in.Op {
	case "add", "sub", "mul", "sdiv", "udiv", "srem", "urem",
		"shl", "lshr", "ashr", "and", "or", "xor":
		if len(ops) < 2 {
			return Value{}, false
		}
		a, b := ops[0], ops[1]
		ca, oka := irConstU32(a)
		cb, okb := irConstU32(b)
		if oka && okb {
			return irConstValue(foldBin32(in.Op, ca, cb)), true
		}
		// x op identity / idempotence.
		switch in.Op {
		case "add":
			if okb && cb == 0 {
				return a, true
			}
			if oka && ca == 0 {
				return b, true
			}
		case "sub":
			if okb && cb == 0 {
				return a, true
			}
			if irSameValue(a, b) {
				return irConstValue(0), true
			}
		case "mul":
			if (okb && cb == 0) || (oka && ca == 0) {
				return irConstValue(0), true
			}
			if okb && cb == 1 {
				return a, true
			}
			if oka && ca == 1 {
				return b, true
			}
		case "udiv", "sdiv":
			if okb && cb == 1 {
				return a, true
			}
		case "urem", "srem":
			if okb && cb == 1 {
				return irConstValue(0), true
			}
		case "and":
			if (okb && cb == 0) || (oka && ca == 0) {
				return irConstValue(0), true
			}
			if okb && cb == 0xffffffff {
				return a, true
			}
			if oka && ca == 0xffffffff {
				return b, true
			}
			if irSameValue(a, b) {
				return a, true
			}
		case "or":
			if okb && cb == 0 {
				return a, true
			}
			if oka && ca == 0 {
				return b, true
			}
			if (okb && cb == 0xffffffff) || (oka && ca == 0xffffffff) {
				return irConstValue(0xffffffff), true
			}
			if irSameValue(a, b) {
				return a, true
			}
		case "xor":
			if okb && cb == 0 {
				return a, true
			}
			if oka && ca == 0 {
				return b, true
			}
			if irSameValue(a, b) {
				return irConstValue(0), true
			}
		case "shl", "lshr", "ashr":
			if okb && cb&31 == 0 {
				return a, true
			}
		}
	case "icmp":
		if len(ops) < 2 {
			return Value{}, false
		}
		a, b := ops[0], ops[1]
		ca, oka := irConstU32(a)
		cb, okb := irConstU32(b)
		if oka && okb {
			if foldCmp32(in.Pred, ca, cb) {
				return irConstValue(1), true
			}
			return irConstValue(0), true
		}
		if irSameValue(a, b) {
			switch in.Pred {
			case "eq", "sle", "sge", "ule", "uge":
				return irConstValue(1), true
			case "ne", "slt", "sgt", "ult", "ugt":
				return irConstValue(0), true
			}
		}
	case "select":
		if len(ops) < 3 {
			return Value{}, false
		}
		if c, ok := irConstU32(ops[0]); ok {
			if c&1 != 0 {
				return ops[1], true
			}
			return ops[2], true
		}
		if irSameValue(ops[1], ops[2]) {
			return ops[1], true
		}
	case "trunc", "zext", "sext", "bitcast", "ptrtoint", "inttoptr":
		if in.Op == "bitcast" && (in.Ty.Kind == KFloat || in.Ty.Kind == KDouble ||
			(in.SrcTy != nil && (in.SrcTy.Kind == KFloat || in.SrcTy.Kind == KDouble))) {
			// Float constants use the LLVM textual double-hex spelling;
			// folding a bitcast through a 32-bit integer constant would
			// keep only the wrong half. Leave it for emitCast's binary32
			// conversion.
			return Value{}, false
		}
		if len(ops) < 1 || in.SrcTy == nil || in.SrcTy.Size() > 4 {
			return Value{}, false
		}
		u, ok := irConstU32(ops[0])
		if !ok {
			return Value{}, false
		}
		srcBits, dstBits := 32, 32
		if in.SrcTy.Kind == KInt && in.SrcTy.Bits > 0 && in.SrcTy.Bits < 32 {
			srcBits = in.SrcTy.Bits
		}
		if in.Ty.Kind == KInt && in.Ty.Bits > 0 && in.Ty.Bits < 32 {
			dstBits = in.Ty.Bits
		}
		switch in.Op {
		case "trunc":
			if dstBits < 32 {
				u &= (uint32(1) << uint(dstBits)) - 1
			}
		case "zext":
			if srcBits < 32 {
				u &= (uint32(1) << uint(srcBits)) - 1
			}
		case "sext":
			if srcBits < 32 {
				mask := (uint32(1) << uint(srcBits)) - 1
				u &= mask
				if u&(uint32(1)<<uint(srcBits-1)) != 0 {
					u |= ^mask
				}
			}
		}
		return irConstValue(u), true
	}
	return Value{}, false
}

func foldBin32(op string, a, b uint32) uint32 {
	switch op {
	case "add":
		return a + b
	case "sub":
		return a - b
	case "mul":
		return a * b
	case "sdiv":
		sa, sb := int32(a), int32(b)
		switch {
		case sb == 0:
			return 0xffffffff
		case sa == -0x80000000 && sb == -1:
			return uint32(sa)
		default:
			return uint32(sa / sb)
		}
	case "udiv":
		if b == 0 {
			return 0xffffffff
		}
		return a / b
	case "srem":
		sa, sb := int32(a), int32(b)
		switch {
		case sb == 0:
			return a
		case sa == -0x80000000 && sb == -1:
			return 0
		default:
			return uint32(sa % sb)
		}
	case "urem":
		if b == 0 {
			return a
		}
		return a % b
	case "shl":
		return a << (b & 31)
	case "lshr":
		return a >> (b & 31)
	case "ashr":
		return uint32(int32(a) >> (b & 31))
	case "and":
		return a & b
	case "or":
		return a | b
	case "xor":
		return a ^ b
	}
	return a
}

func foldCmp32(pred string, a, b uint32) bool {
	switch pred {
	case "eq":
		return a == b
	case "ne":
		return a != b
	case "slt":
		return int32(a) < int32(b)
	case "sgt":
		return int32(a) > int32(b)
	case "sle":
		return int32(a) <= int32(b)
	case "sge":
		return int32(a) >= int32(b)
	case "ult":
		return a < b
	case "ugt":
		return a > b
	case "ule":
		return a <= b
	case "uge":
		return a >= b
	}
	return false
}
