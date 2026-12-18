package native32

import "math/bits"

// RV32 32-bit constant-divisor strength reduction.
//
// Signed division/remainder by a constant uses the same magic multiplier as
// the Thumb-2 backend, but on RV32 the high product comes from MULHSU
// (signed dividend * unsigned magic).  MULHSU(x, M) already equals the
// Thumb-2 SMMUL+SMMLA pair, so the quotient is:
//
//	t = mulhsu(x, M)
//	q = (t >> s) + (t >>> 31)
//
// Remainder is x - q*d, with a shift/add for divisors shaped like 2^a +/- 1
// and a plain multiply otherwise.  Power-of-two divisors use shifts and
// masks, including the signed rounding bias.  Unsigned non-power-of-two
// divisors use a full-range 32-bit MULHU magic; when the magic needs the
// 33rd bit, the "add" identity folds it with one subtract/shift/add pair
// (see rv32UnsignedDivMagic).

func (e *rv32) emitConstDiv(in *Inst, out string) (bool, error) {
	switch in.Op {
	case "sdiv", "srem", "udiv", "urem":
	default:
		return false, nil
	}
	if len(in.Ops) < 2 || in.Ops[1].Kind != VInt {
		return false, nil
	}
	op := in.Op
	if op == "urem" || op == "srem" {
		if q, ok := e.divQ[in]; ok {
			if handled, err := e.emitRemViaQuotient(in, out, q); handled || err != nil {
				return handled, err
			}
		}
	}

	if op == "udiv" || op == "urem" {
		d := uint32(in.Ops[1].U)
		if d == 0 {
			return false, nil
		}
		x, err := e.loadValTo(in.Ops[0], "q0")
		if err != nil {
			return false, err
		}
		if d&(d-1) == 0 {
			k := uint(bits.TrailingZeros32(d))
			if op == "udiv" {
				if k == 0 {
					e.line("mv t2, %s", x)
				} else {
					e.line("srli t2, %s, %d", x, k)
				}
			} else {
				if k == 0 {
					e.line("li t2, 0")
				} else {
					mask := d - 1
					if mask <= 2047 {
						e.line("andi t2, %s, %d", x, mask)
					} else {
						e.line("li q1, %d", mask)
						e.line("and t2, %s, q1", x)
					}
				}
			}
			return true, e.storeDst(in.Dst, "t2")
		}
		m, add, shift, ok := rv32UnsignedDivMagic(d)
		if !ok {
			return false, nil
		}
		e.line("li q1, %d", uint64(m))
		e.line("mulhu t2, %s, q1", x)
		if add {
			e.line("sub t3, %s, t2", x)
			e.line("srli t3, t3, 1")
			e.line("add t2, t2, t3")
			if shift > 1 {
				e.line("srli t2, t2, %d", shift-1)
			}
		} else if shift > 0 {
			e.line("srli t2, t2, %d", shift)
		}
		if op == "udiv" {
			return true, e.storeDst(in.Dst, "t2")
		}
		if rop, a, ok := armSignedDivRegOps(d); ok {
			e.line("slli q1, t2, %d", a)
			if rop == "rsb" {
				e.line("sub q1, q1, t2")
			} else {
				e.line("add q1, q1, t2")
			}
			e.line("sub t2, %s, q1", x)
		} else {
			e.line("li q1, %d", d)
			e.line("mul q1, t2, q1")
			e.line("sub t2, %s, q1", x)
		}
		return true, e.storeDst(in.Dst, "t2")
	}

	c := in.Ops[1].I
	negq := false
	var d uint32
	if c > 0 && c <= 0x7fffffff {
		d = uint32(c)
	} else if c < 0 && c > -0x80000000 {
		// x / -d = -(x / d), x % -d = x % d; INT_MIN / -1 is the one
		// overflow edge and negating the quotient has the same RISC-V
		// result (INT_MIN), so only INT_MIN as the divisor is left to DIV.
		d = uint32(-c)
		negq = true
	} else {
		return false, nil
	}
	x, err := e.loadValTo(in.Ops[0], "q0")
	if err != nil {
		return false, err
	}
	if d&(d-1) == 0 {
		k := uint(bits.TrailingZeros32(d))
		if k == 0 {
			if op == "sdiv" {
				if negq {
					e.line("sub t2, zero, %s", x)
				} else {
					e.line("mv t2, %s", x)
				}
			} else {
				e.line("li t2, 0")
			}
			return true, e.storeDst(in.Dst, "t2")
		}
		// Signed division by 2^k rounds toward zero: add the all-ones bias
		// for negative x before the arithmetic shift.
		e.line("srai q1, %s, 31", x)
		e.line("srli q1, q1, %d", 32-k)
		e.line("add t2, %s, q1", x)
		if op == "sdiv" {
			e.line("srai t2, t2, %d", k)
			if negq {
				e.line("sub t2, zero, t2")
			}
		} else {
			e.line("srai t2, t2, %d", k)
			e.line("slli t2, t2, %d", k)
			e.line("sub t2, %s, t2", x)
		}
		return true, e.storeDst(in.Dst, "t2")
	}

	m, shift, ok := armSignedDivMagic(d)
	if !ok {
		return false, nil
	}
	e.line("li q1, %d", uint64(m))
	e.line("mulhsu t2, %s, q1", x)
	e.line("srli q1, t2, 31")
	if shift > 0 {
		e.line("srai t3, t2, %d", shift)
	} else {
		e.line("mv t3, t2")
	}
	e.line("add t2, t3, q1")
	if op == "sdiv" {
		if negq {
			e.line("sub t2, zero, t2")
		}
		return true, e.storeDst(in.Dst, "t2")
	}
	if rop, a, ok := armSignedDivRegOps(d); ok {
		if rop == "rsb" {
			e.line("slli q1, t2, %d", a)
			e.line("sub q1, q1, t2")
		} else {
			e.line("slli q1, t2, %d", a)
			e.line("add q1, q1, t2")
		}
		e.line("sub t2, %s, q1", x)
	} else {
		e.line("li q1, %d", d)
		e.line("mul q1, t2, q1")
		e.line("sub t2, %s, q1", x)
	}
	return true, e.storeDst(in.Dst, "t2")
}
