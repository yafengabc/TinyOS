package compiler

func (l *fullLowerer) tryLowerZbbBuiltin(name string, x *CallExpr) (fvalue, bool) {
	u32 := Type{Kind: TypeInt, Unsigned: true}
	i32 := Type{Kind: TypeInt}
	unary := func(op OpKind, result Type, what string) (fvalue, bool) {
		if len(x.Args) != 1 {
			l.errf(x.Line, "%s expects 1 argument", what)
		}
		v := l.evalExpr(x.Args[0])
		if v.void {
			l.errf(x.Line, "void argument to %s", what)
		}
		v = l.convertToType(v, u32, x.Line)
		dst := l.emitDef(Instr{Op: op, X: v.op, Line: x.Line}, result)
		return fvalue{op: dst, typ: result}, true
	}
	rotate := func(op OpKind, what string) (fvalue, bool) {
		if len(x.Args) != 2 {
			l.errf(x.Line, "%s expects 2 arguments", what)
		}
		a := l.evalExpr(x.Args[0])
		b := l.evalExpr(x.Args[1])
		if a.void || b.void {
			l.errf(x.Line, "void argument to %s", what)
		}
		a = l.convertToType(a, u32, x.Line)
		b = l.convertToType(b, u32, x.Line)
		dst := l.emitDef(Instr{Op: op, X: a.op, Y: b.op, Line: x.Line}, u32)
		return fvalue{op: dst, typ: u32}, true
	}
	switch name {
	case "__builtin_clz":
		return unary(OpClz, i32, name)
	case "__builtin_ctz":
		return unary(OpCtz, i32, name)
	case "__builtin_popcount":
		return unary(OpCpop, i32, name)
	case "__builtin_bswap32":
		return unary(OpRev8, u32, name)
	case "__builtin_orcb", "__builtin_riscv_orc_b":
		return unary(OpOrcB, u32, name)
	case "__builtin_rotateleft32":
		return rotate(OpRol, name)
	case "__builtin_rotateright32":
		return rotate(OpRor, name)
	}
	return fvalue{}, false
}
