package compiler

// Typed integer constant expression evaluation. Unlike the original helper,
// this tracks the C type of every subexpression so unsigned comparisons,
// division, shifts and casts match the run-time semantics.

func (p *parser) constEval(e Expr) (int32, bool) {
	v, _, ok := constEvalIntTyped(p.enums, nil, e)
	return int32(v), ok
}

func constEvalFull(enums map[string]int32, e Expr) (uint32, bool) {
	v, _, ok := constEvalIntTyped(enums, nil, e)
	return v, ok
}

func constEvalFullWithType(enums map[string]int32, typeOf func(Expr) (Type, bool), e Expr) (uint32, bool) {
	v, _, ok := constEvalIntTyped(enums, typeOf, e)
	return v, ok
}

func constEvalFullCtx(ctx *fullCtx, e Expr) (uint32, bool) {
	return constEvalFullWithType(ctx.prog.Enums, func(x Expr) (Type, bool) {
		return tryTypeOfGlobalExpr(ctx, x)
	}, e)
}

func constIntCast(v uint32, t Type) uint32 {
	switch t.Kind {
	case TypeBool:
		if v != 0 {
			return 1
		}
		return 0
	case TypeChar:
		if t.Unsigned {
			return v & 0xff
		}
		return uint32(int32(int8(byte(v))))
	case TypeShort:
		if t.Unsigned {
			return v & 0xffff
		}
		return uint32(int32(int16(uint16(v))))
	}
	return v
}

func constIntTypeOf(t Type) Type {
	if t.Kind == TypeEnum {
		return Type{Kind: TypeInt, Unsigned: t.Unsigned}
	}
	if t.Kind == TypePtr {
		return Type{Kind: TypeInt, Unsigned: true}
	}
	return t
}

func constEvalIntTyped(enums map[string]int32, typeOf func(Expr) (Type, bool), e Expr) (uint32, Type, bool) {
	switch x := e.(type) {
	case *IntLit:
		if x.Wide {
			return uint32(x.Val64), Type{Kind: TypeLongLong, Unsigned: x.U}, true
		}
		return uint32(x.Val), Type{Kind: TypeInt, Unsigned: x.U}, true
	case *CharLit:
		return uint32(x.Val), Type{Kind: TypeInt}, true
	case *Ident:
		v, ok := enums[x.Name]
		if !ok {
			return 0, Type{}, false
		}
		return uint32(v), Type{Kind: TypeInt}, true
	case *CastExpr:
		if typeIsFloat(x.Type) {
			return 0, Type{}, false
		}
		v, _, ok := constEvalIntTyped(enums, typeOf, x.X)
		if !ok {
			return 0, Type{}, false
		}
		t := x.Type
		v = constIntCast(v, t)
		t = constIntTypeOf(t)
		return v, t, true
	case *SizeofExpr:
		if x.Type != nil {
			if l, err := typeLayout(*x.Type); err == nil {
				return uint32(l.Size), Type{Kind: TypeInt, Unsigned: true}, true
			}
		}
		if x.X != nil && typeOf != nil {
			if t, ok := typeOf(x.X); ok {
				if l, err := typeLayout(t); err == nil {
					return uint32(l.Size), Type{Kind: TypeInt, Unsigned: true}, true
				}
			}
		}
		return 0, Type{}, false
	case *AlignofExpr:
		if x.Type != nil {
			if l, err := typeLayout(*x.Type); err == nil {
				return uint32(l.Align), Type{Kind: TypeInt, Unsigned: true}, true
			}
		}
		if x.X != nil && typeOf != nil {
			if t, ok := typeOf(x.X); ok {
				return uint32(typeAlignOf(t)), Type{Kind: TypeInt, Unsigned: true}, true
			}
		}
		return 0, Type{}, false
	case *CompoundLit:
		if typeIsAggregate(x.Type) {
			return 0, Type{}, false
		}
		v, _, ok := constEvalIntTyped(enums, typeOf, x.Init)
		if !ok {
			return 0, Type{}, false
		}
		v = constIntCast(v, x.Type)
		return v, constIntTypeOf(x.Type), true
	case *UnaryExpr:
		v, t, ok := constEvalIntTyped(enums, typeOf, x.X)
		if !ok || typeIsFloat(t) {
			return 0, Type{}, false
		}
		t = typePromote(t)
		switch x.Op {
		case TPlus:
			v = constIntCast(v, t)
			return v, t, true
		case TMinus:
			v = uint32(-int32(v))
			v = constIntCast(v, t)
			return v, t, true
		case TTilde:
			v = ^v
			v = constIntCast(v, t)
			return v, t, true
		case TBang:
			if v == 0 {
				return 1, Type{Kind: TypeInt}, true
			}
			return 0, Type{Kind: TypeInt}, true
		}
	case *BinaryExpr:
		if x.Op == TComma {
			if _, _, ok := constEvalIntTyped(enums, typeOf, x.X); !ok {
				return 0, Type{}, false
			}
			return constEvalIntTyped(enums, typeOf, x.Y)
		}
		a, ta, oka := constEvalIntTyped(enums, typeOf, x.X)
		b, tb, okb := constEvalIntTyped(enums, typeOf, x.Y)
		if !oka || !okb || typeIsFloat(ta) || typeIsFloat(tb) {
			return 0, Type{}, false
		}
		switch x.Op {
		case TAndAnd:
			if a != 0 && b != 0 {
				return 1, Type{Kind: TypeInt}, true
			}
			return 0, Type{Kind: TypeInt}, true
		case TOrOr:
			if a != 0 || b != 0 {
				return 1, Type{Kind: TypeInt}, true
			}
			return 0, Type{Kind: TypeInt}, true
		case TShl, TShr:
			lt := typePromote(ta)
			a = constIntCast(a, lt)
			var r uint32
			if x.Op == TShl {
				r = a << (b & 31)
			} else if typeIsUnsigned(lt) {
				r = a >> (b & 31)
			} else {
				r = uint32(int32(a) >> (b & 31))
			}
			r = constIntCast(r, lt)
			return r, lt, true
		}
		rt := typeUsualArith(ta, tb)
		isUnsigned := typeIsUnsigned(rt)
		sa, sb := int32(a), int32(b)
		switch x.Op {
		case TPlus:
			return a + b, rt, true
		case TMinus:
			return a - b, rt, true
		case TStar:
			return a * b, rt, true
		case TSlash:
			if b == 0 {
				return 0, Type{}, false
			}
			if isUnsigned {
				return a / b, rt, true
			}
			if sa == -1<<31 && sb == -1 {
				return a, rt, true
			}
			return uint32(sa / sb), rt, true
		case TPercent:
			if b == 0 {
				return 0, Type{}, false
			}
			if isUnsigned {
				return a % b, rt, true
			}
			if sa == -1<<31 && sb == -1 {
				return 0, rt, true
			}
			return uint32(sa % sb), rt, true
		case TAmp:
			return a & b, rt, true
		case TPipe:
			return a | b, rt, true
		case TCaret:
			return a ^ b, rt, true
		case TEq:
			if a == b {
				return 1, Type{Kind: TypeInt}, true
			}
			return 0, Type{Kind: TypeInt}, true
		case TNe:
			if a != b {
				return 1, Type{Kind: TypeInt}, true
			}
			return 0, Type{Kind: TypeInt}, true
		case TLt:
			var r bool
			if isUnsigned {
				r = a < b
			} else {
				r = sa < sb
			}
			return boolU32(r), Type{Kind: TypeInt}, true
		case TLe:
			var r bool
			if isUnsigned {
				r = a <= b
			} else {
				r = sa <= sb
			}
			return boolU32(r), Type{Kind: TypeInt}, true
		case TGt:
			var r bool
			if isUnsigned {
				r = a > b
			} else {
				r = sa > sb
			}
			return boolU32(r), Type{Kind: TypeInt}, true
		case TGe:
			var r bool
			if isUnsigned {
				r = a >= b
			} else {
				r = sa >= sb
			}
			return boolU32(r), Type{Kind: TypeInt}, true
		}
	case *CondExpr:
		c, _, ok := constEvalIntTyped(enums, typeOf, x.Cond)
		if !ok {
			if cf, okf := constEvalFloatExpr(enums, x.Cond); okf {
				if cf != 0 {
					return constEvalIntTyped(enums, typeOf, x.Then)
				}
				return constEvalIntTyped(enums, typeOf, x.Else)
			}
			return 0, Type{}, false
		}
		if c != 0 {
			return constEvalIntTyped(enums, typeOf, x.Then)
		}
		return constEvalIntTyped(enums, typeOf, x.Else)
	}
	return 0, Type{}, false
}
