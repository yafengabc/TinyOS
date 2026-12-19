package native32

import "math/big"

// Constant-divisor magic numbers for Thumb-2 signed division.
//
// The algorithm is the classic Hacker's Delight "magics" search (rewritten in
// pure Go).  For a positive non-power-of-two 32-bit divisor d it returns a
// 32-bit magic multiplier M and shift s such that for every int32 x:
//
//	t = mulhs(x, M); if M < 0 { t += x }   // SMMUL or SMMLA with addend x
//	q = (t >> s) + (t < 0 ? 1 : 0)         // truncating x / d
//
// The signed high-word product comes from Thumb-2 SMMUL/SMMLA; the remainder
// is x - q*d.

// armSignedDivMagic returns M and s for positive d (1 < d < 2^31, not a power
// of two).  ok is false when the divisor should keep the hardware SDIV path.
func armSignedDivMagic(d uint32) (uint32, uint, bool) {
	if d < 2 || d > 0x7fffffff {
		return 0, 0, false
	}
	if d&(d-1) == 0 {
		return 0, 0, false
	}
	const two31 uint32 = 0x80000000
	ad := d
	t := two31
	anc := t - 1 - t%ad
	if anc == 0 {
		return 0, 0, false
	}
	p := uint(31)
	q1 := two31 / anc
	r1 := two31 - q1*anc
	q2 := two31 / ad
	r2 := two31 - q2*ad
	var delta uint32
	for iter := 0; ; iter++ {
		if iter > 40 {
			return 0, 0, false
		}
		p++
		q1 *= 2
		r1 *= 2
		if r1 >= anc {
			q1++
			r1 -= anc
		}
		q2 *= 2
		r2 *= 2
		if r2 >= ad {
			q2++
			r2 -= ad
		}
		delta = ad - r2
		if !(q1 < delta || (q1 == delta && r1 == 0)) {
			break
		}
	}
	return q2 + 1, p - 32, true
}

// armUnsignedDivMagic returns a magic multiplier and shift for positive d
// (1 < d < 2^31, not a power of two) such that for every non-negative int32
// x (0 <= x <= 2^31-1):
//
//	q = (uint64(x) * uint64(m)) >> (32 + s)
//
// is exactly floor(x/d).  This is the simple "round-up" magic used by rcc's
// Thumb-2 backend; restricting x to the signed non-negative range gives enough
// slack that the +1 rounding error in m never pushes a quotient over an
// integer boundary.
func armUnsignedDivMagic(d uint32) (uint32, uint, bool) {
	if d < 2 || d > 0x7fffffff || d&(d-1) == 0 {
		return 0, 0, false
	}
	s := uint(0)
	for uint64(1)<<(s+1) <= uint64(d) {
		s++
	}
	n := uint64(1) << (32 + s)
	q := (n + uint64(d) - 1) / uint64(d)
	if q > 0xffffffff {
		return 0, 0, false
	}
	return uint32(q), s, true
}

// armUnsignedDivMagicQuotient is the reference model for the unsigned magic
// sequence, used by tests.
func armUnsignedDivMagicQuotient(x uint32, m uint32, s uint) uint32 {
	return uint32((uint64(x) * uint64(m)) >> (32 + s))
}

// armSignedDivMagicQuotient is a reference model of the emitted sequence,
// used by tests to validate the magic numbers.
func armSignedDivMagicQuotient(x int32, m uint32, s uint) int32 {
	t := int32((int64(x) * int64(int32(m))) >> 32)
	if m&0x80000000 != 0 {
		t += x
	}
	q := t >> s
	if t < 0 {
		q++
	}
	return q
}

// rv32UnsignedDivMagic returns a magic multiplier valid for the full uint32
// dividend range (0..0xffffffff).  The effective multiplier is N = M (add
// false) or N = 2^32 + M (add true), with N = ceil(2^(32+shift) / d); the
// whole-range exactness bound (Hacker's Delight Figure 10-1) is checked with
// big integers so the caller can emit either
//
//	t = mulhu(x, M); q = t >> shift
//
// or the 33-bit "add" form
//
//	t = mulhu(x, M); q = (t + ((x - t) >> 1)) >> (shift - 1)
//
// (the latter identity is floor(x*(2^32 + M) / 2^(32+shift))).
func rv32UnsignedDivMagic(d uint32) (m uint32, add bool, shift uint, ok bool) {
	if d < 2 || d&(d-1) == 0 {
		return 0, false, 0, false
	}
	dd := new(big.Int).SetUint64(uint64(d))
	one := big.NewInt(1)
	two32 := new(big.Int).Lsh(big.NewInt(1), 32)
	maxX := new(big.Int).Sub(two32, one)
	dminus1 := new(big.Int).Sub(dd, one)

	for s := uint(0); s <= 32; s++ {
		n := new(big.Int).Lsh(big.NewInt(1), uint(32)+s)
		num := new(big.Int).Add(n, dminus1)
		N := new(big.Int).Quo(num, dd)
		if N.BitLen() > 33 {
			break
		}
		e := new(big.Int).Mul(N, dd)
		e.Sub(e, n) // N*d - 2^(32+s), in [0, d)

		// R(x) = x*N - floor(x/d)*2^(32+s) is linear between multiples of d;
		// its maximum is just before the largest multiple and at x=maxX.
		maxBefore := new(big.Int).Sub(maxX, dminus1)
		if maxBefore.Sign() >= 0 {
			qb := new(big.Int).Quo(maxBefore, dd)
			R := new(big.Int).Mul(qb, e)
			R.Add(R, new(big.Int).Mul(dminus1, N))
			if R.Cmp(n) >= 0 {
				continue
			}
		}
		qEnd := new(big.Int).Quo(maxX, dd)
		rEnd := new(big.Int).Sub(maxX, new(big.Int).Mul(qEnd, dd))
		R := new(big.Int).Mul(qEnd, e)
		R.Add(R, new(big.Int).Mul(rEnd, N))
		if R.Cmp(n) >= 0 {
			continue
		}

		if N.BitLen() <= 32 {
			return uint32(N.Uint64()), false, s, true
		}
		if s >= 1 && N.Cmp(two32) >= 0 {
			M := new(big.Int).Sub(N, two32)
			if M.BitLen() <= 32 {
				return uint32(M.Uint64()), true, s, true
			}
		}
	}
	return 0, false, 0, false
}

// rv32UnsignedDivMagicQuotient models the two RV32 sequences above.
func rv32UnsignedDivMagicQuotient(x uint32, m uint32, add bool, shift uint) uint32 {
	t := uint32((uint64(x) * uint64(m)) >> 32)
	if add {
		t += (x - t) >> 1
		return t >> (shift - 1)
	}
	return t >> shift
}

// armSignedDivRegOps returns a short shift/add sequence forming d*q from the
// quotient register.
func armSignedDivRegOps(d uint32) (op string, a int, ok bool) {
	if a, b, isDiff := armMulTwoPower(d, true); isDiff && b == 0 {
		return "rsb", a, true
	}
	if a, b, isSum := armMulTwoPower(d, false); isSum && b == 0 {
		return "add", a, true
	}
	return "", 0, false
}

// emitSignedConstDiv emits a constant-divisor signed division or remainder
// with a magic multiply.  It returns handled=false when the divisor is not
// eligible and the caller should keep the SDIV path.
// armNonnegValue reports whether v is a load from a direct alloca that the
// current block's induction analysis proved non-negative.
func (e *arm) armNonnegValue(v Value) bool {
	if v.Kind != VLocal {
		return false
	}
	d := e.defInst[v.Name]
	if d == nil || d.Op != "load" || len(d.Ops) != 1 {
		return false
	}
	p := d.Ops[0]
	if p.Kind != VLocal || !e.direct[p.Name] {
		return false
	}
	safe := e.nonneg[e.cur]
	return safe != nil && safe[p.Name]
}

// emitUnsignedConstDiv emits a constant-divisor sdiv/srem for a non-negative
// dividend using the unsigned magic multiply (no sign correction).
func (e *arm) emitUnsignedConstDiv(in *Inst, d, m uint32, shift uint) error {
	x, err := e.loadValTo(in.Ops[0], "r3")
	if err != nil {
		return err
	}
	if x == "r0" || x == "r1" || x == "r2" {
		e.line("mov r3, %s", x)
		x = "r3"
	}
	mReg := ""
	if hr, ok := e.hoistVal[uint64(m)]; ok && hr != "r0" && hr != "r1" && hr != "r2" && hr != x {
		mReg = hr
	}
	if in.Op == "sdiv" {
		if mReg != "" {
			e.line("umull r1, r0, %s, %s", mReg, x)
		} else {
			e.li("r1", uint64(m))
			e.line("umull r2, r0, r1, %s", x)
		}
		if shift > 0 {
			e.line("lsr r0, r0, #%d", shift)
		}
		return e.storeDst(in.Dst, "r0")
	}
	if mReg != "" {
		e.line("umull r0, r2, %s, %s", mReg, x)
	} else {
		e.li("r1", uint64(m))
		e.line("umull r0, r2, r1, %s", x)
	}
	if shift > 0 {
		e.line("lsr r2, r2, #%d", shift)
	}
	if dr, ok := e.hoistVal[uint64(d)]; ok && dr != "r0" && dr != "r2" && dr != x {
		e.line("mls r0, r2, %s, %s", dr, x)
	} else if op, a, ok := armSignedDivRegOps(d); ok {
		if op == "rsb" {
			e.line("rsb r1, r2, r2, lsl #%d", a)
		} else {
			e.line("adds r1, r2, r2, lsl #%d", a)
		}
		e.line("subs r0, %s, r1", x)
	} else {
		e.li("r1", uint64(d))
		e.line("mls r0, r2, r1, %s", x)
	}
	return e.storeDst(in.Dst, "r0")
}

// emitFusedUnsignedModAdd emits `other + (x % d)` directly as
// `other + x - q*d` using the unsigned magic quotient.  Both the magic and the
// divisor must already reside in registers (the hoist pass schedules them for
// hot fused sites); otherwise it declines and the caller emits the remainder
// and the add separately.
func (e *arm) emitFusedUnsignedModAdd(in, add *Inst, d, m uint32, shift uint) (bool, error) {
	hrM, ok := e.hoistVal[uint64(m)]
	if !ok {
		return false, nil
	}
	hrD, ok := e.hoistVal[uint64(d)]
	if !ok || hrD == hrM {
		return false, nil
	}
	var other Value
	if add.Ops[0].Kind == VLocal && add.Ops[0].Name == in.Dst {
		other = add.Ops[1]
	} else {
		other = add.Ops[0]
	}
	x, err := e.loadValTo(in.Ops[0], "r3")
	if err != nil {
		return true, err
	}
	if x == "r0" || x == "r1" || x == "r2" {
		e.line("mov r3, %s", x)
		x = "r3"
	}
	otherReg, err := e.loadValTo(other, "r1")
	if err != nil {
		return true, err
	}
	if hrM == x || hrM == otherReg || hrD == x || hrD == otherReg {
		return false, nil
	}
	// Pick two distinct low scratch registers that do not hold x or other.
	avail := make([]string, 0, 3)
	for _, r := range []string{"r0", "r1", "r2"} {
		if r != x && r != otherReg {
			avail = append(avail, r)
		}
	}
	if len(avail) < 2 && x != "r3" {
		avail = append(avail, "r3")
	}
	if len(avail) < 2 {
		return false, nil
	}
	lo, hi := avail[0], avail[1]
	e.line("umull %s, %s, %s, %s", lo, hi, hrM, x)
	if shift > 0 {
		e.line("lsr %s, %s, #%d", hi, hi, shift)
	}
	e.line("add %s, %s, %s", lo, otherReg, x)
	e.line("mls %s, %s, %s, %s", lo, hi, hrD, lo)
	e.modSkip[add] = true
	return true, e.storeDst(add.Dst, lo)
}

func (e *arm) emitSignedConstDiv(in *Inst, out string) (bool, error) {
	if !e.wide || out != "r0" {
		return false, nil
	}
	if in.Op != "sdiv" && in.Op != "srem" {
		return false, nil
	}
	c, ok := armConst(in.Ops[1])
	if !ok || c > 0x7fffffff {
		return false, nil
	}
	if e.armNonnegValue(in.Ops[0]) {
		if m, shift, ok := armUnsignedDivMagic(uint32(c)); ok {
			if in.Op == "srem" {
				if add := e.modAdd[in]; add != nil {
					if handled, err := e.emitFusedUnsignedModAdd(in, add, uint32(c), m, shift); handled {
						return true, err
					}
				}
			}
			return true, e.emitUnsignedConstDiv(in, uint32(c), m, shift)
		}
	}
	m, shift, ok := armSignedDivMagic(uint32(c))
	if !ok {
		return false, nil
	}
	x, err := e.loadValTo(in.Ops[0], "r3")
	if err != nil {
		return true, err
	}
	if x == "r0" || x == "r1" || x == "r2" {
		e.line("mov r3, %s", x)
		x = "r3"
	}
	mReg := ""
	if hr, ok := e.hoistVal[uint64(m)]; ok && hr != x {
		mReg = hr
	} else {
		e.li("r1", uint64(m))
		mReg = "r1"
	}
	if e.dsp {
		if m&0x80000000 != 0 {
			// t = mulhs(x, M) + x
			e.line("smmla r0, %s, %s, %s", mReg, x, x)
		} else {
			e.line("smmul r0, %s, %s", mReg, x)
		}
	} else {
		// Plain ARMv7-M (Cortex-M3) has SMULL but not the DSP high-half
		// multiplies; the low half goes to a scratch that cannot alias mReg.
		lo := "r2"
		if mReg == "r2" {
			lo = "r1"
		}
		e.line("smull %s, r0, %s, %s", lo, mReg, x)
		if m&0x80000000 != 0 {
			e.line("add r0, r0, %s", x)
		}
	}
	if shift > 0 {
		e.line("asrs r2, r0, #%d", shift)
		e.line("add r0, r2, r0, lsr #31")
	} else {
		e.line("add r0, r0, r0, lsr #31")
	}
	if in.Op == "srem" {
		d := uint32(c)
		if op, a, ok := armSignedDivRegOps(d); ok {
			if op == "rsb" {
				e.line("rsb r2, r0, r0, lsl #%d", a)
			} else {
				e.line("adds r2, r0, r0, lsl #%d", a)
			}
			e.line("subs r0, %s, r2", x)
		} else {
			// MLS already produces x - q*d (the remainder); subtracting it
			// from x again would return q*d instead.
			e.li("r1", uint64(d))
			e.line("mls r0, r0, r1, %s", x)
		}
	}
	return true, e.storeDst(in.Dst, out)
}
