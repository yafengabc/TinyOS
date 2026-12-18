package native32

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
	e.li("r1", uint64(m))
	if m&0x80000000 != 0 {
		// t = mulhs(x, M) + x
		e.line("smmla r0, r1, %s, %s", x, x)
	} else {
		e.line("smmul r0, r1, %s", x)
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
		} else {
			e.li("r1", uint64(d))
			e.line("mls r2, r0, r1, %s", x)
		}
		e.line("subs r0, %s, r2", x)
	}
	return true, e.storeDst(in.Dst, out)
}
