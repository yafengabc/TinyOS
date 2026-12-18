package native32

// RV32 constant-multiply strength reduction.
//
// A 32-bit multiply by 0, 1, a power of two, or a sum/difference of two
// powers of two is emitted as shifts and adds/subs.  Negative constants use
// the same decomposition on their 32-bit magnitude followed by a negation
// (mod 2^32 arithmetic is exact).  Other constants keep the hardware MUL.
// The shape tests and decomposition are shared with the ARM backend.

func rv32ConstU32(v Value) (uint32, bool) {
	switch v.Kind {
	case VInt:
		return uint32(v.U), true
	case VBool:
		return uint32(v.U & 1), true
	}
	return 0, false
}

func rv32MulConstOperand(in *Inst) (Value, uint32, bool) {
	if len(in.Ops) < 2 {
		return Value{}, 0, false
	}
	if c, ok := rv32ConstU32(in.Ops[1]); ok {
		return in.Ops[0], c, true
	}
	if c, ok := rv32ConstU32(in.Ops[0]); ok {
		return in.Ops[1], c, true
	}
	return Value{}, 0, false
}

// rv32MulShape classifies a non-negative magnitude:
// z = zero, o = one, p = 2^a, s = 2^a + 2^b, d = 2^a - 2^b.
func rv32MulShape(c uint32) (kind byte, a, b int, ok bool) {
	if c == 0 {
		return 'z', 0, 0, true
	}
	if c == 1 {
		return 'o', 0, 0, true
	}
	if k, isPow2 := armMulPow2(c); isPow2 {
		return 'p', k, 0, true
	}
	if x, y, isSum := armMulTwoPower(c, false); isSum {
		return 's', x, y, true
	}
	if x, y, isDiff := armMulTwoPower(c, true); isDiff {
		return 'd', x, y, true
	}
	return 0, 0, 0, false
}

func (e *rv32) emitMulByConst(in *Inst, out string, xop Value, c uint32) (bool, error) {
	neg := false
	kind, a, b, ok := rv32MulShape(c)
	if !ok {
		m := uint32(0) - c
		if k, aa, bb, ok2 := rv32MulShape(m); ok2 {
			kind, a, b, ok = k, aa, bb, true
			neg = true
		}
	}
	if !ok {
		return false, nil
	}
	// Inside a loop, the hoist pass puts a repeated constant in a register
	// once and MUL is a single instruction; only a positive 0/1/power-of-two
	// form stays at one instruction (or zero) after reduction.  Leave the
	// other shapes to MUL there instead of growing the loop body.
	if e.inLoop[e.cur] && (neg || (kind != 'z' && kind != 'o' && kind != 'p')) {
		return false, nil
	}
	x, err := e.loadValTo(xop, "q0")
	if err != nil {
		return true, err
	}
	if !neg && kind == 'o' {
		return true, e.storeDst(in.Dst, x)
	}
	res := ""
	for _, cand := range []string{"t2", "t3", "t4", "t5", "t6"} {
		if x != cand {
			res = cand
			break
		}
	}
	if res == "" {
		return false, nil
	}
	tmp := "q1"
	if x == tmp {
		tmp = "q0"
	}
	if res == tmp {
		// q0/q1 are a4/a5 and never overlap t2-t6, but keep this obvious.
		return false, nil
	}

	if neg && kind == 'o' {
		e.line("sub %s, zero, %s", res, x)
	} else {
		switch kind {
		case 'z':
			e.line("li %s, 0", res)
		case 'o':
			e.line("li %s, 1", res)
		case 'p':
			if a == 0 {
				e.line("mv %s, %s", res, x)
			} else {
				e.line("slli %s, %s, %d", res, x, a)
			}
		case 's':
			e.line("slli %s, %s, %d", res, x, a)
			if b == 0 {
				e.line("add %s, %s, %s", res, res, x)
			} else {
				e.line("slli %s, %s, %d", tmp, x, b)
				e.line("add %s, %s, %s", res, res, tmp)
			}
		case 'd':
			e.line("slli %s, %s, %d", res, x, a)
			if b == 0 {
				e.line("sub %s, %s, %s", res, res, x)
			} else {
				e.line("slli %s, %s, %d", tmp, x, b)
				e.line("sub %s, %s, %s", res, res, tmp)
			}
		}
		if neg {
			e.line("sub %s, zero, %s", res, res)
		}
	}
	_ = out
	return true, e.storeDst(in.Dst, res)
}
