package native32

import (
	"fmt"
	"strings"
)

// RV32 constant div/rem pairing.
//
// C code commonly writes both `x / c` and `x % c` (or two expressions that
// mention each other).  The constant-divisor magic computes the quotient; the
// remainder is then just x - q*c.  Finding a quotient and remainder with the
// same dividend and divisor in one block lets the remainder reuse the already
// computed quotient instead of running the magic multiply a second time.
//
// If the remainder appears before the quotient, the pure division instruction
// is moved just before the first remainder.  Its dividend is already available
// there (the remainder uses it) and it has no side effects.

type rv32DivPairKey struct {
	signed bool
	c      uint32
	x      string
}

func rv32DivPairKeyOf(in *Inst) (rv32DivPairKey, bool) {
	var signed bool
	switch in.Op {
	case "udiv", "urem":
		signed = false
	case "sdiv", "srem":
		signed = true
	default:
		return rv32DivPairKey{}, false
	}
	if len(in.Ops) < 2 {
		return rv32DivPairKey{}, false
	}
	c, ok := rv32ConstU32(in.Ops[1])
	if !ok || c == 0 {
		return rv32DivPairKey{}, false
	}
	// Power-of-two remainders are already a mask (unsigned) or a cheap
	// bias+shift; leave them alone.  INT_MIN as a signed divisor falls back to
	// hardware DIV, so it has no quotient magic to share.
	if c&(c-1) == 0 {
		return rv32DivPairKey{}, false
	}
	if signed && c == 0x80000000 {
		return rv32DivPairKey{}, false
	}
	x := in.Ops[0]
	return rv32DivPairKey{
		signed: signed,
		c:      c,
		x:      rv32DivValueKey(x),
	}, true
}

func rv32DivValueKey(v Value) string {
	switch v.Kind {
	case VLocal:
		return "%" + v.Name
	case VInt, VBool, VNull:
		if u, ok := irConstU32(v); ok {
			return fmt.Sprintf("c%d", u)
		}
	}
	return fmt.Sprintf("k%d:%s", int(v.Kind), v.String())
}

func rv32PairConstDivRem(m *Module) map[*Inst]Value {
	out := map[*Inst]Value{}
	for _, f := range m.Funcs {
		for _, blk := range f.Blocks {
			out = rv32PairBlock(blk, out)
		}
	}
	return out
}

func rv32PairBlock(blk *Block, out map[*Inst]Value) map[*Inst]Value {
	type info struct {
		q    *Inst
		rems []*Inst
	}
	groups := map[rv32DivPairKey]*info{}
	var order []rv32DivPairKey
	get := func(k rv32DivPairKey) *info {
		g := groups[k]
		if g == nil {
			g = &info{}
			groups[k] = g
			order = append(order, k)
		}
		return g
	}
	for _, in := range blk.Insts {
		k, ok := rv32DivPairKeyOf(in)
		if !ok {
			continue
		}
		g := get(k)
		switch in.Op {
		case "udiv", "sdiv":
			if g.q == nil {
				g.q = in
			}
		case "urem", "srem":
			g.rems = append(g.rems, in)
		}
	}
	moved := map[*Inst]bool{}
	insertBefore := map[*Inst][]*Inst{}
	for _, k := range order {
		g := groups[k]
		if g.q == nil || len(g.rems) == 0 {
			continue
		}
		qname := g.q.Dst
		if qname == "" {
			continue
		}
		first := g.rems[0]
		firstIdx, qIdx := -1, -1
		for i, in := range blk.Insts {
			if in == first {
				firstIdx = i
			}
			if in == g.q {
				qIdx = i
			}
		}
		if firstIdx < 0 || qIdx < 0 {
			continue
		}
		if qIdx > firstIdx {
			moved[g.q] = true
			insertBefore[first] = append(insertBefore[first], g.q)
		}
		for _, r := range g.rems {
			out[r] = Value{Kind: VLocal, Name: qname}
		}
	}
	if len(moved) == 0 && len(out) == 0 {
		return out
	}
	insts := make([]*Inst, 0, len(blk.Insts))
	for _, in := range blk.Insts {
		if moved[in] {
			continue
		}
		for _, q := range insertBefore[in] {
			insts = append(insts, q)
		}
		insts = append(insts, in)
	}
	blk.Insts = insts
	return out
}

// emitRemViaQuotient emits x - q*c for a remainder whose quotient has already
// been computed (or moved just before it).  res/tmp are t2/t3 scratch regs.
func (e *rv32) emitRemViaQuotient(in *Inst, out string, q Value) (bool, error) {
	if len(in.Ops) < 2 {
		return false, nil
	}
	c, ok := rv32ConstU32(in.Ops[1])
	if !ok || c == 0 {
		return false, nil
	}
	x, err := e.loadValTo(in.Ops[0], "q0")
	if err != nil {
		return true, err
	}
	qr, err := e.loadValTo(q, "q1")
	if err != nil {
		return true, err
	}
	e.emitMulConstReg(qr, c, "t2", "t3")
	e.line("sub t2, %s, t2", x)
	return true, e.storeDst(in.Dst, "t2")
}

// emitMulConstReg writes qr*c (mod 2^32) into res, using tmp as a scratch.
// It shares the constant-multiply strength-reduction shapes with the normal
// MUL emitter; a constant without a short shape uses a register multiply.
func (e *rv32) emitMulConstReg(qr string, c uint32, res, tmp string) {
	neg := false
	kind, a, b, ok := rv32MulShape(c)
	if !ok {
		if k, aa, bb, ok2 := rv32MulShape(uint32(0) - c); ok2 {
			kind, a, b, ok = k, aa, bb, true
			neg = true
		}
	}
	if !ok {
		e.line("li %s, %d", tmp, int64(int32(c)))
		e.line("mul %s, %s, %s", res, qr, tmp)
		return
	}
	if neg && kind == 'o' {
		e.line("sub %s, zero, %s", res, qr)
		return
	}
	switch kind {
	case 'z':
		e.line("li %s, 0", res)
	case 'o':
		e.line("mv %s, %s", res, qr)
	case 'p':
		if a == 0 {
			e.line("mv %s, %s", res, qr)
		} else {
			e.line("slli %s, %s, %d", res, qr, a)
		}
	case 's':
		e.line("slli %s, %s, %d", res, qr, a)
		if b == 0 {
			e.line("add %s, %s, %s", res, res, qr)
		} else {
			e.line("slli %s, %s, %d", tmp, qr, b)
			e.line("add %s, %s, %s", res, res, tmp)
		}
	case 'd':
		e.line("slli %s, %s, %d", res, qr, a)
		if b == 0 {
			e.line("sub %s, %s, %s", res, res, qr)
		} else {
			e.line("slli %s, %s, %d", tmp, qr, b)
			e.line("sub %s, %s, %s", res, res, tmp)
		}
	}
	if neg {
		e.line("sub %s, zero, %s", res, res)
	}
}

// rv32PairDebugString is used by tests to describe a pairing map.
func rv32PairDebugString(m map[*Inst]Value) string {
	var b strings.Builder
	for in, q := range m {
		fmt.Fprintf(&b, "%s->%s;", in.Op, q.Name)
	}
	return b.String()
}
