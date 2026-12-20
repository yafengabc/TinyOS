package gocl

import "goc/frontend"

// Bit-field member access. The front end computes each member's storage-unit
// offset (Member.Offset), bit offset (BitOff) and width (BitWidth); the IR
// carries storage units as ordinary loads/stores of the declared base type
// and masks/shifts the field in/out here. Only integer bit-fields occur in
// the supported C subset.
func (tr *typeResolver) memberInfo(n *frontend.MemberExpr) (*frontend.Member, bool) {
	t := tr.exprType(n.Base)
	if n.Arrow {
		if t != nil && (t.Kind == frontend.KPtr || t.Kind == frontend.KArr) && t.Elem != nil {
			t = t.Elem
		}
	}
	if t == nil || (t.Kind != frontend.KStruct && t.Kind != frontend.KUnion) {
		return nil, false
	}
	for _, m := range t.Members {
		if m.Name == n.Name {
			return m, true
		}
	}
	return nil, false
}

func (e *irEmitter) bitFieldMember(x frontend.Expr) *frontend.Member {
	n, ok := x.(*frontend.MemberExpr)
	if !ok {
		return nil
	}
	m, ok := e.tr.memberInfo(n)
	if !ok || m.BitWidth <= 0 {
		return nil
	}
	return m
}

func bitFieldMask(w int) uint32 {
	if w >= 32 {
		return ^uint32(0)
	}
	if w <= 0 {
		return 0
	}
	return (uint32(1) << uint(w)) - 1
}

// storageToI32 widens a loaded storage unit to an i32 bit pattern with the
// storage bits in the low positions (loads of sub-word integer types are
// zero-extended here regardless of the type's signedness).
func (e *irEmitter) storageToI32(raw val, t *frontend.Type) val {
	if t != nil && t.Kind == frontend.KInt && t.Width == 4 {
		return val{op: raw.op, ty: frontend.IntType()}
	}
	if t != nil && t.Kind == frontend.KBool {
		return e.coerce(raw, frontend.IntType())
	}
	v := e.newTmp()
	e.line("%s = zext %s %s to i32", v, e.ty(t), raw.op)
	return val{op: v, ty: frontend.IntType()}
}

func (e *irEmitter) asI32(v val) val {
	if v.ty == nil || (v.ty.Kind == frontend.KInt && v.ty.Width == 4) ||
		(v.ty.Kind == frontend.KBool) {
		if v.ty != nil && v.ty.Kind == frontend.KBool {
			return e.coerce(v, frontend.IntType())
		}
		return val{op: v.op, ty: frontend.IntType()}
	}
	return e.coerce(v, frontend.IntType())
}

func (e *irEmitter) loadBitField(p string, m *frontend.Member, t *frontend.Type) val {
	raw := e.storageToI32(e.load(p, m.Type), m.Type)
	cur := raw
	if m.BitOff > 0 {
		v := e.newTmp()
		e.line("%s = lshr i32 %s, %d", v, cur.op, m.BitOff)
		cur = val{op: v, ty: frontend.IntType()}
	}
	if m.BitWidth < 32 {
		v := e.newTmp()
		e.line("%s = and i32 %s, %d", v, cur.op, int64(bitFieldMask(m.BitWidth)))
		cur = val{op: v, ty: frontend.IntType()}
	}
	signed := m.Type != nil && m.Type.Signed
	if signed && m.BitWidth < 32 {
		sh := 32 - m.BitWidth
		a := e.newTmp()
		e.line("%s = shl i32 %s, %d", a, cur.op, sh)
		b := e.newTmp()
		e.line("%s = ashr i32 %s, %d", b, a, sh)
		cur = val{op: b, ty: frontend.IntType()}
	}
	if t == nil {
		t = m.Type
	}
	if e.ty(t) == "i32" || t.Kind == frontend.KInt && t.Width == 4 {
		return val{op: cur.op, ty: t}
	}
	conv := e.newTmp()
	e.line("%s = trunc i32 %s to %s", conv, cur.op, e.ty(t))
	return val{op: conv, ty: t}
}

func (e *irEmitter) storeBitField(p string, m *frontend.Member, v val) {
	raw := e.storageToI32(e.load(p, m.Type), m.Type)
	v32 := e.asI32(v)
	field := v32
	if m.BitWidth < 32 {
		t := e.newTmp()
		e.line("%s = and i32 %s, %d", t, field.op, int64(bitFieldMask(m.BitWidth)))
		field = val{op: t, ty: frontend.IntType()}
	}
	if m.BitOff > 0 {
		t := e.newTmp()
		e.line("%s = shl i32 %s, %d", t, field.op, m.BitOff)
		field = val{op: t, ty: frontend.IntType()}
	}
	storageBits := 32
	if m.Type != nil && m.Type.Kind == frontend.KInt && m.Type.Width > 0 && m.Type.Width < 4 {
		storageBits = m.Type.Width * 8
	}
	storageMask := bitFieldMask(storageBits)
	clear := storageMask
	if m.BitWidth > 0 {
		clear &^= bitFieldMask(m.BitWidth) << uint(m.BitOff)
	}
	cl := e.newTmp()
	e.line("%s = and i32 %s, %d", cl, raw.op, int64(int32(clear)))
	mg := e.newTmp()
	e.line("%s = or i32 %s, %s", mg, cl, field.op)
	outTy := m.Type
	if e.ty(outTy) != "i32" {
		tr := e.newTmp()
		e.line("%s = trunc i32 %s to %s", tr, mg, e.ty(outTy))
		e.store(p, val{op: tr, ty: outTy})
		return
	}
	e.store(p, val{op: mg, ty: outTy})
}

func (e *irEmitter) loadLValue(x frontend.Expr, p string, t *frontend.Type) val {
	if m := e.bitFieldMember(x); m != nil {
		return e.loadBitField(p, m, t)
	}
	return e.load(p, t)
}

func (e *irEmitter) storeLValue(x frontend.Expr, p string, v val) {
	if m := e.bitFieldMember(x); m != nil {
		e.storeBitField(p, m, v)
		return
	}
	e.store(p, v)
}
