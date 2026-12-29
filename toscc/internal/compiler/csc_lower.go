package compiler

import "fmt"

func typeIsCharDoublePtr(t Type) bool {
	if !typeIsPtr(t) || t.Elem == nil {
		return false
	}
	e := typeElemOr(t)
	if !typeIsPtr(e) {
		return false
	}
	return typeElemOr(e).Kind == TypeChar
}

func typeIsCharPtr(t Type) bool {
	if !typeIsPtr(t) {
		return false
	}
	return typeElemOr(t).Kind == TypeChar
}

// cscCallName returns the identifier callee of a call when it names a csc
// builtin and is not a local variable. Builtins may still be shadowed by a
// user-defined function of the same name (checked by the lowering helpers),
// preserving standard C programs while matching csc for its tests.
func cscCallName(x *CallExpr, l *fullLowerer) (string, bool) {
	name := x.Name
	if x.Callee != nil {
		id, ok := x.Callee.(*Ident)
		if !ok {
			return "", false
		}
		name = id.Name
	}
	if name == "" || !isCSCBuiltinName(name) {
		return "", false
	}
	if l != nil && l.lookupLocal(name) != nil {
		return "", false
	}
	// An explicit C prototype (for example from compat/rvm or compat/goc
	// headers) selects the ordinary libc/runtime symbol instead of the csc
	// builtin lowering. csc scripts call these names without declarations.
	if l != nil && l.mod != nil {
		if _, declared := l.mod.Sigs[name]; declared {
			return "", false
		}
	}
	return name, true
}

func cscBuiltinReturnType(name string, l *fullLowerer) (Type, bool) {
	if l != nil {
		if _, userDef := l.mod.FuncIndex[name]; userDef {
			return Type{}, false
		}
		if _, declared := l.mod.Sigs[name]; declared {
			return Type{}, false
		}
	}
	if cscPrintCalls[name] {
		return Type{Kind: TypeInt}, true
	}
	if cscStringCalls[name] {
		return Type{Kind: TypeInt}, true
	}
	if d, ok := cscNativeByName[name]; ok {
		if !d.hasret {
			return Type{Kind: TypeVoid}, true
		}
		if d.id == NAT_ARGV {
			return ptrTo(Type{Kind: TypeChar}), true
		}
		return Type{Kind: TypeInt}, true
	}
	return Type{}, false
}

func (l *fullLowerer) tryLowerArgvIndex(x *IndexExpr) (fvalue, bool) {
	id, ok := x.X.(*Ident)
	if !ok {
		return fvalue{}, false
	}
	loc := l.lookupLocal(id.Name)
	if loc == nil || !loc.isArgv {
		return fvalue{}, false
	}
	idx := l.evalExpr(x.Idx)
	if idx.void {
		l.errf(x.Line, "void argv index")
	}
	idx = l.convertToType(idx, Type{Kind: TypeInt}, x.Line)
	return l.emitNativeCall(cscNativeByName["argv"], []Operand{idx.op}, x.Line)
}

func (l *fullLowerer) tryLowerCSCBuiltin(x *CallExpr, line int) (fvalue, bool) {
	name, ok := cscCallName(x, l)
	if !ok {
		return fvalue{}, false
	}
	if _, userDef := l.mod.FuncIndex[name]; userDef {
		return fvalue{}, false
	}
	if _, declared := l.mod.Sigs[name]; declared {
		return fvalue{}, false
	}
	if cscPrintCalls[name] {
		return l.lowerCSCPrintCall(name, x, line), true
	}
	if cscStringCalls[name] {
		return l.lowerCSCStringCall(name, x, line), true
	}
	if d, ok := cscNativeByName[name]; ok {
		return l.lowerCSCNativeCall(d, x, line), true
	}
	return fvalue{}, false
}

func (l *fullLowerer) emitPrintLiteral(s string, line int) {
	if s == "" {
		return
	}
	name := l.internString(s)
	addr := l.emitDef(Instr{Op: OpAddrGlobal, SymName: name, Line: line}, ptrTo(Type{Kind: TypeChar}))
	l.emit(Instr{Op: OpPrintStr, X: addr, Line: line})
}

func (l *fullLowerer) lowerCSCPrintCall(name string, x *CallExpr, line int) fvalue {
	switch name {
	case "print":
		if len(x.Args) != 1 {
			l.errf(line, "print expects 1 argument, got %d", len(x.Args))
		}
		v := l.evalExpr(x.Args[0])
		if v.void {
			l.errf(line, "void value in print")
		}
		v = l.decayValue(v, line)
		if typeIsFloat(v.typ) {
			l.emit(Instr{Op: OpPrintFix, X: v.op, Aux: -1, Line: line})
			return fvalue{op: v.op, typ: v.typ}
		}
		if typeIsPtr(v.typ) {
			l.emit(Instr{Op: OpPrintStr, X: v.op, Line: line})
			return fvalue{op: v.op, typ: v.typ}
		}
		cv := l.convertToType(v, Type{Kind: TypeInt}, line)
		l.emit(Instr{Op: OpPrintInt, X: cv.op, Aux: 1, Line: line})
		return fvalue{op: cv.op, typ: Type{Kind: TypeInt}}
	case "puts":
		if len(x.Args) != 1 {
			l.errf(line, "puts expects 1 argument, got %d", len(x.Args))
		}
		v := l.evalExpr(x.Args[0])
		if v.void {
			l.errf(line, "void value in puts")
		}
		v = l.decayValue(v, line)
		if !typeIsCharPtr(v.typ) {
			l.errf(line, "puts requires a string argument")
		}
		l.emit(Instr{Op: OpPrintStr, X: v.op, Line: line})
		return fvalue{op: immOp(0), typ: Type{Kind: TypeInt}}
	case "printf":
		if len(x.Args) < 1 {
			l.errf(line, "printf expects a format string")
		}
		lit, ok := x.Args[0].(*StringLit)
		if !ok {
			l.errf(line, "printf format string expected")
		}
		argIdx := 1
		fmtStr := lit.Val
		for len(fmtStr) > 0 {
			p := -1
			for i := 0; i < len(fmtStr); i++ {
				if fmtStr[i] == '%' {
					p = i
					break
				}
			}
			if p < 0 {
				l.emitPrintLiteral(fmtStr, line)
				break
			}
			if p > 0 {
				l.emitPrintLiteral(fmtStr[:p], line)
			}
			if p+1 < len(fmtStr) && fmtStr[p+1] == '%' {
				l.emitPrintLiteral("%", line)
				fmtStr = fmtStr[p+2:]
				continue
			}
			j := p + 1
			prec := -2 // no explicit precision
			if j < len(fmtStr) && fmtStr[j] == '.' {
				j++
				if j >= len(fmtStr) || fmtStr[j] < '0' || fmtStr[j] > '9' {
					// csc allows "%f" with no precision, but a bare "." is
					// malformed; treat it as no precision.
					prec = -2
				} else {
					pv := 0
					for j < len(fmtStr) && fmtStr[j] >= '0' && fmtStr[j] <= '9' {
						pv = pv*10 + int(fmtStr[j]-'0')
						j++
					}
					prec = pv
				}
			}
			if j >= len(fmtStr) {
				l.errf(line, "printf: unsupported conversion")
			}
			conv := fmtStr[j]
			fmtStr = fmtStr[j+1:]
			if conv != '%' {
				if argIdx >= len(x.Args) {
					l.errf(line, "printf conversion needs an argument")
				}
				arg := x.Args[argIdx]
				argIdx++
				v := l.evalExpr(arg)
				if v.void {
					l.errf(line, "void printf argument")
				}
				v = l.decayValue(v, line)
				switch conv {
				case 'f':
					fv := l.convertToType(v, Type{Kind: TypeFloat}, line)
					mode := prec
					if prec == -2 {
						mode = -2
					}
					l.emit(Instr{Op: OpPrintFix, X: fv.op, Aux: mode, Line: line})
				case 'd', 'i':
					iv := l.convertToType(v, Type{Kind: TypeInt}, line)
					l.emit(Instr{Op: OpPrintInt, X: iv.op, Aux: 0, Line: line})
				case 'u':
					iv := l.convertToType(v, Type{Kind: TypeInt, Unsigned: true}, line)
					iv = l.convertToType(iv, Type{Kind: TypeInt}, line)
					l.emit(Instr{Op: OpPrintInt, X: iv.op, Aux: 0, Line: line})
				case 's':
					if !typeIsCharPtr(v.typ) {
						l.errf(line, "printf %%s needs a string")
					}
					l.emit(Instr{Op: OpPrintStr, X: v.op, Line: line})
				default:
					l.errf(line, "printf: unsupported conversion")
				}
			}
		}
		return fvalue{op: immOp(0), typ: Type{Kind: TypeInt}}
	}
	l.errf(line, "unsupported print builtin %q", name)
	return fvalue{}
}

func (l *fullLowerer) lowerCSCStringCall(name string, x *CallExpr, line int) fvalue {
	want := 1
	switch name {
	case "strcmp":
		want = 2
	case "strlcpy", "strlcat":
		want = 3
	}
	if len(x.Args) != want {
		l.errf(line, "%s expects %d arguments, got %d", name, want, len(x.Args))
	}
	argStr := func(e Expr) Operand {
		v := l.evalExpr(e)
		if v.void {
			l.errf(line, "void string argument to %s", name)
		}
		v = l.decayValue(v, line)
		if !typeIsCharPtr(v.typ) {
			l.errf(line, "string argument expected for %s", name)
		}
		return v.op
	}
	dst := l.fn.newVReg(Type{Kind: TypeInt})
	switch name {
	case "strlen":
		s := argStr(x.Args[0])
		l.emit(Instr{Op: OpStrLen, X: s, Dst: dst, Line: line})
	case "atoi":
		s := argStr(x.Args[0])
		l.emit(Instr{Op: OpAtoi, X: s, Dst: dst, Line: line})
	case "strcmp":
		a := argStr(x.Args[0])
		b := argStr(x.Args[1])
		l.emit(Instr{Op: OpStrCmp, X: a, Y: b, Dst: dst, Line: line})
	case "strlcpy", "strlcat":
		d := argStr(x.Args[0])
		s := argStr(x.Args[1])
		capv := l.evalExpr(x.Args[2])
		if capv.void {
			l.errf(line, "void length argument to %s", name)
		}
		capv = l.convertToType(capv, Type{Kind: TypeInt}, line)
		op := OpStrCpy
		if name == "strlcat" {
			op = OpStrCat
		}
		l.emit(Instr{Op: op, Args: []Operand{d, s, capv.op}, Dst: dst, Line: line})
	}
	return fvalue{op: regOp(dst), typ: Type{Kind: TypeInt}}
}

func (l *fullLowerer) emitNativeCall(desc nativeDesc, args []Operand, line int) (fvalue, bool) {
	dst := -1
	if desc.hasret {
		dst = l.fn.newVReg(Type{Kind: TypeInt})
	}
	l.emit(Instr{Op: OpNative, Aux: desc.id, Args: args, Dst: dst, Line: line})
	if !desc.hasret {
		return fvalue{void: true, typ: Type{Kind: TypeVoid}}, true
	}
	if desc.id == NAT_ARGV {
		return fvalue{op: regOp(dst), typ: ptrTo(Type{Kind: TypeChar})}, true
	}
	return fvalue{op: regOp(dst), typ: Type{Kind: TypeInt}}, true
}

func (l *fullLowerer) lowerCSCNativeCall(desc nativeDesc, x *CallExpr, line int) fvalue {
	if len(x.Args) != desc.nargs {
		l.errf(line, "%s expects %d arguments, got %d", desc.name, desc.nargs, len(x.Args))
	}
	args := make([]Operand, 0, len(x.Args))
	for i, a := range x.Args {
		v := l.evalExpr(a)
		if v.void {
			l.errf(line, "void argument to %s", desc.name)
		}
		v = l.decayValue(v, line)
		if (desc.strargs & (1 << uint(i))) != 0 {
			if !typeIsPtr(v.typ) {
				l.errf(line, "string argument expected for %s", desc.name)
			}
			args = append(args, v.op)
		} else {
			if typeIsPtr(v.typ) {
				l.errf(line, "number argument expected for %s", desc.name)
			}
			iv := l.convertToType(v, Type{Kind: TypeInt}, line)
			args = append(args, iv.op)
		}
	}
	if !l.prog.FixedFloat && (desc.id == NAT_ARGC || desc.id == NAT_ARGV) {
		argcLoc := l.lookupLocal("__csc_argc")
		argvLoc := l.lookupLocal("__csc_argv")
		if argcLoc != nil && argvLoc != nil {
			readLocal := func(loc *flocal) fvalue {
				if loc.kind == flSSA {
					op := l.emitDef(Instr{Op: OpVarGet, Var: loc.varID, Line: line}, loc.typ)
					return fvalue{op: op, typ: loc.typ}
				}
				return l.readLValue(flvalue{kind: flvMem, addr: loc.addr, typ: loc.typ}, line)
			}
			if desc.id == NAT_ARGC {
				v := readLocal(argcLoc)
				return fvalue{op: v.op, typ: Type{Kind: TypeInt}}
			}
			base := readLocal(argvLoc)
			idx := l.convertToType(fvalue{op: args[0], typ: Type{Kind: TypeInt}}, Type{Kind: TypeInt}, line)
			scaled := l.scaleIndex(idx, 4, line)
			addr := l.emitDef(Instr{Op: OpAdd, X: base.op, Y: scaled, Line: line}, ptrTo(ptrTo(Type{Kind: TypeChar})))
			val := l.emitLoadAt(addr, 0, ptrTo(Type{Kind: TypeChar}), line)
			return fvalue{op: val, typ: ptrTo(Type{Kind: TypeChar})}
		}
	}
	fv, _ := l.emitNativeCall(desc, args, line)
	return fv
}

var _ = fmt.Sprintf
