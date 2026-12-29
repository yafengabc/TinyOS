package compiler

import "strings"

import "fmt"

// ---- selection between the legacy scalar-subset path and the full-C path ----

func needsFullC(prog *Program) bool {
	if prog.UsesFloat || prog.UsesCSC || len(prog.Enums) > 0 {
		return true
	}
	seenGlobals := map[string]bool{}
	for _, g := range prog.Globals {
		if g.IsExtern || g.Init != nil || seenGlobals[g.Name] {
			return true
		}
		seenGlobals[g.Name] = true
		t := g.Type
		if t.Kind == TypeArray {
			if t.Elem == nil || t.Elem.Kind != TypeInt {
				return true
			}
		} else if t.Kind != TypeInt {
			return true
		}
	}
	voidFuncs := map[string]bool{}
	for _, fd := range prog.Funcs {
		if fd.RetVoid || fd.RetType.Kind == TypeVoid {
			voidFuncs[fd.Name] = true
		}
	}
	for _, fd := range prog.Funcs {
		if fd.Variadic || !fd.HasProto {
			return true
		}
		if fd.Body != nil && stmtHasVoidCond(fd.Body, voidFuncs) {
			return true
		}
		if fd.Name == "main" && len(fd.Params) != 0 {
			return true
		}
		for _, p := range fd.Params {
			if p.Type.Kind != TypeInt {
				return true
			}
		}
		if fd.RetType.Kind != TypeInt && fd.RetType.Kind != TypeVoid {
			return true
		}
		if fd.Body != nil && stmtNeedsFull(fd.Body) {
			return true
		}
	}
	return false
}

func exprIsVoidCall(e Expr, voidFuncs map[string]bool) bool {
	c, ok := e.(*CallExpr)
	if !ok {
		return false
	}
	if c.Name != "" {
		return voidFuncs[c.Name]
	}
	if id, ok := c.Callee.(*Ident); ok {
		return voidFuncs[id.Name]
	}
	return false
}

func stmtHasVoidCond(s Stmt, voidFuncs map[string]bool) bool {
	found := false
	walkStmtExprs(s, func(e Expr) {
		if found || e == nil {
			return
		}
		walkExpr(e, func(x Expr) {
			if found {
				return
			}
			if c, ok := x.(*CondExpr); ok {
				if exprIsVoidCall(c.Then, voidFuncs) || exprIsVoidCall(c.Else, voidFuncs) {
					found = true
				}
			}
		})
	})
	return found
}

func stmtNeedsFull(s Stmt) bool {
	switch x := s.(type) {
	case nil:
		return false
	case *BlockStmt:
		for _, it := range x.Items {
			if stmtNeedsFull(it) {
				return true
			}
		}
	case *DeclStmt:
		if x.IsStatic || x.IsExtern || len(x.FuncDecls) > 0 {
			return true
		}
		for _, it := range x.Items {
			if it.Type.Kind != TypeInt || it.ArrayLen != 0 || it.Init != nil && exprNeedsFull(it.Init) {
				return true
			}
		}
	case *AsmStmt:
		return true
	case *ExprStmt:
		return exprNeedsFull(x.X)
	case *IfStmt:
		return exprNeedsFull(x.Cond) || stmtNeedsFull(x.Then) || stmtNeedsFull(x.Else)
	case *WhileStmt:
		return exprNeedsFull(x.Cond) || stmtNeedsFull(x.Body)
	case *DoWhileStmt:
		return exprNeedsFull(x.Cond) || stmtNeedsFull(x.Body)
	case *ForStmt:
		return stmtNeedsFull(x.Init) || (x.Cond != nil && exprNeedsFull(x.Cond)) ||
			(x.Post != nil && exprNeedsFull(x.Post)) || stmtNeedsFull(x.Body)
	case *ReturnStmt:
		return x.Val != nil && exprNeedsFull(x.Val)
	case *SwitchStmt, *CaseStmt, *GotoStmt, *LabelStmt:
		return true
	}
	return false
}

func exprNeedsFull(e Expr) bool {
	switch x := e.(type) {
	case nil:
		return false
	case *IntLit, *CharLit, *Ident:
		return false
	case *FloatLit, *StringLit, *InitList, *CastExpr, *CompoundLit, *SizeofExpr, *AlignofExpr, *MemberExpr:
		return true
	case *UnaryExpr:
		if x.Op == TAmp {
			return true
		}
		return exprNeedsFull(x.X)
	case *PostfixExpr:
		return exprNeedsFull(x.X)
	case *BinaryExpr:
		if x.Op == TComma {
			return true
		}
		return exprNeedsFull(x.X) || exprNeedsFull(x.Y)
	case *AssignExpr:
		return exprNeedsFull(x.L) || exprNeedsFull(x.R)
	case *CondExpr:
		return exprNeedsFull(x.Cond) || exprNeedsFull(x.Then) || exprNeedsFull(x.Else)
	case *CallExpr:
		if x.Callee != nil {
			if _, ok := x.Callee.(*Ident); !ok {
				return true
			}
		}
		for _, a := range x.Args {
			if exprNeedsFull(a) {
				return true
			}
		}
		return false
	case *IndexExpr:
		if _, ok := x.X.(*Ident); !ok {
			return true
		}
		return exprNeedsFull(x.X) || exprNeedsFull(x.Idx)
	}
	return true
}

// ---- full-C module construction ----

type fullCtx struct {
	mod           *Module
	prog          *Program
	strIntern     map[string]string
	strSeq        int
	staticSeq     int
	clSeq         int
	funcNames     map[string]bool
	staticAliases map[string]string
}

func funcRefName(e Expr) (string, bool) {
	switch x := e.(type) {
	case *Ident:
		return x.Name, true
	case *UnaryExpr:
		if x.Op == TAmp {
			if id, ok := x.X.(*Ident); ok {
				return id.Name, true
			}
		}
	}
	return "", false
}

// typesCompatible reports whether two declarations describe compatible
// types. Array parameters are already decayed by the parser; incomplete array
// bounds (0) are compatible with any bound.
func typesCompatible(a, b Type) bool {
	if a.Kind != b.Kind {
		return false
	}
	switch a.Kind {
	case TypePtr:
		if a.Elem == nil || b.Elem == nil {
			return true
		}
		if a.Elem.Kind == TypeVoid || b.Elem.Kind == TypeVoid {
			return true
		}
		return typesCompatible(*a.Elem, *b.Elem)
	case TypeArray:
		if a.Elem == nil || b.Elem == nil {
			return typesCompatibleElems(a, b)
		}
		if !typesCompatible(*a.Elem, *b.Elem) {
			return false
		}
		if len(a.Dims) != len(b.Dims) {
			return false
		}
		for i := range a.Dims {
			if a.Dims[i] != 0 && b.Dims[i] != 0 && a.Dims[i] != b.Dims[i] {
				return false
			}
		}
		return true
	case TypeFunc:
		if !typesCompatible(*a.Ret, *b.Ret) {
			return false
		}
		if a.HasProto && b.HasProto {
			if a.Variadic != b.Variadic || len(a.Params) != len(b.Params) {
				return false
			}
			for i := range a.Params {
				if !typesCompatible(a.Params[i], b.Params[i]) {
					return false
				}
			}
		}
		return true
	case TypeStruct, TypeUnion:
		if a.Tag != "" || b.Tag != "" {
			return a.Tag == b.Tag
		}
		if len(a.Fields) != len(b.Fields) {
			return false
		}
		for i := range a.Fields {
			if a.Fields[i].Name != b.Fields[i].Name || (a.Fields[i].BitWidth != nil) != (b.Fields[i].BitWidth != nil) ||
				!typesCompatible(a.Fields[i].Type, b.Fields[i].Type) {
				return false
			}
		}
		return true
	}
	return a.Unsigned == b.Unsigned
}

func typesCompatibleElems(a, b Type) bool {
	if a.Elem == nil || b.Elem == nil {
		return true
	}
	return typesCompatible(*a.Elem, *b.Elem)
}

func mergeCompatibleType(a, b Type, line int) Type {
	if !typesCompatible(a, b) {
		panic(&CompileError{Line: line, Msg: fmt.Sprintf("conflicting types %s and %s", a.String(), b.String())})
	}
	if a.Kind == TypeArray && b.Kind == TypeArray && len(a.Dims) == len(b.Dims) {
		// Adopt known array bounds over incomplete ones.
		out := a
		out.Dims = append([]int(nil), a.Dims...)
		for i := range out.Dims {
			if out.Dims[i] == 0 && b.Dims[i] != 0 {
				out.Dims[i] = b.Dims[i]
			}
		}
		if out.ArrayLen == 0 && len(out.Dims) > 0 {
			out.ArrayLen = out.Dims[0]
		}
		if out.Elem != nil && b.Elem != nil {
			e := mergeCompatibleType(*out.Elem, *b.Elem, line)
			out.Elem = &e
		}
		return out
	}
	return a
}

func resolveGlobals(prog *Program) []*GlobalDecl {
	var out []*GlobalDecl
	byName := map[string]*GlobalDecl{}
	for _, g := range prog.Globals {
		if old, ok := byName[g.Name]; ok {
			if old.Type.Kind == TypeFunc || g.Type.Kind == TypeFunc {
				panic(&CompileError{Line: g.Line, Msg: fmt.Sprintf("global %q has function type", g.Name)})
			}
			old.Type = mergeCompatibleType(old.Type, g.Type, g.Line)
			if old.Type.ArrayLen == 0 && old.Type.Kind == TypeArray && len(old.Type.Dims) > 0 {
				old.Type.ArrayLen = old.Type.Dims[0]
			}
			if old.Init != nil && g.Init != nil {
				panic(&CompileError{Line: g.Line, Msg: fmt.Sprintf("redefinition of global %q", g.Name)})
			}
			if g.Init != nil {
				old.Init = g.Init
				old.IsExtern = false
				old.Line = g.Line
			} else if !g.IsExtern {
				old.IsExtern = false
			}
			if g.IsStatic {
				old.IsStatic = true
			}
			continue
		}
		cp := *g
		if cp.Type.Kind == TypeFunc {
			panic(&CompileError{Line: g.Line, Msg: fmt.Sprintf("global %q has function type", g.Name)})
		}
		byName[g.Name] = &cp
		out = append(out, &cp)
	}
	// A tentative array definition with an incomplete type has one element.
	for _, g := range out {
		if !g.IsExtern && g.Init == nil && g.Type.Kind == TypeArray {
			if len(g.Type.Dims) > 0 && g.Type.Dims[0] == 0 {
				g.Type.Dims = append([]int(nil), g.Type.Dims...)
				g.Type.Dims[0] = 1
				g.Type.ArrayLen = 1
			}
		}
	}
	return out
}

type blockDeclInfo struct {
	protos  []*FuncDecl
	externs []*DeclStmt
}

func collectBlockDecls(s Stmt, info *blockDeclInfo) {
	switch x := s.(type) {
	case nil:
	case *BlockStmt:
		for _, it := range x.Items {
			collectBlockDecls(it, info)
		}
	case *DeclStmt:
		info.protos = append(info.protos, x.FuncDecls...)
		if x.IsExtern && len(x.Items) > 0 {
			info.externs = append(info.externs, x)
		}
	case *IfStmt:
		collectBlockDecls(x.Then, info)
		collectBlockDecls(x.Else, info)
	case *WhileStmt:
		collectBlockDecls(x.Body, info)
	case *DoWhileStmt:
		collectBlockDecls(x.Body, info)
	case *ForStmt:
		collectBlockDecls(x.Init, info)
		collectBlockDecls(x.Body, info)
	case *SwitchStmt:
		collectBlockDecls(x.Body, info)
	case *CaseStmt:
		collectBlockDecls(x.Body, info)
	case *LabelStmt:
		collectBlockDecls(x.Body, info)
	}
}

func funcDeclParams(fd *FuncDecl) []Type {
	var params []Type
	for _, p := range fd.Params {
		pt := p.Type
		if pt.Kind == TypeArray {
			pt = typeDecay(pt)
		}
		if pt.Kind == TypeFunc {
			pt = ptrTo(pt)
		}
		params = append(params, pt)
	}
	return params
}

func buildFullModule(prog *Program) *Module {
	if prog.UsesFloat && !prog.FixedFloat && !hasFuncDecl(prog, "__rvc_sf_add") {
		hp := parseProgramTarget(softFloatHelperSource, prog.CharUnsigned)
		prog.Funcs = append(prog.Funcs, hp.Funcs...)
	}
	m := &Module{
		FuncIndex:   map[string]int{},
		GlobalIndex: map[string]int{},
		SigReturn:   map[string]Type{},
		SigParams:   map[string][]Type{},
		Sigs:        map[string]FuncSig{},
		FullC:       true,
		TopAsm:      append([]string(nil), prog.TopAsm...),
		FixedFloat:  prog.FixedFloat,
	}
	ctx := &fullCtx{mod: m, prog: prog, strIntern: map[string]string{}, funcNames: map[string]bool{}, staticAliases: map[string]string{}}
	for _, fd := range prog.Funcs {
		ctx.funcNames[fd.Name] = true
	}

	globals := resolveGlobals(prog)
	for _, g := range globals {
		if _, ok := m.Sigs[g.Name]; ok {
			panic(&CompileError{Line: g.Line, Msg: fmt.Sprintf("name %q already used by a function", g.Name)})
		}
		idx := len(m.Globals)
		m.GlobalIndex[g.Name] = idx
		m.Globals = append(m.Globals, &GlobalVar{Name: g.Name, Rich: true, Type: g.Type, Line: g.Line})
		gv := buildGlobalFromDecl(ctx, g.Name, g.Type, g.Init, g.IsExtern, false, g.Line)
		gv.Export = !g.IsStatic && !g.IsExtern
		m.Globals[idx] = gv
	}

	// Gather block-scope prototypes and extern declarations from all bodies.
	var binfo blockDeclInfo
	for _, fd := range prog.Funcs {
		if fd.Body != nil {
			collectBlockDecls(fd.Body, &binfo)
		}
	}

	// Register local extern variables. A file-scope definition wins; otherwise
	// the symbol is declared extern and resolved by the linker.
	for _, ds := range binfo.externs {
		for _, it := range ds.Items {
			if it.Init != nil {
				panic(&CompileError{Line: it.Line, Msg: "block-scope extern declaration cannot have an initializer"})
			}
			if gv, ok := ctxGlobalByName(m, it.Name); ok {
				gv.Type = mergeCompatibleType(gv.Type, it.Type, it.Line)
				continue
			}
			gv := &GlobalVar{Name: it.Name, Rich: true, Type: it.Type, Extern: true, Line: it.Line}
			m.GlobalIndex[it.Name] = len(m.Globals)
			m.Globals = append(m.Globals, gv)
		}
	}

	type funcSummary struct {
		ret      Type
		params   []Type
		variadic bool
		hasProto bool
		line     int
	}
	summaries := map[string]*funcSummary{}
	var sumOrder []string
	mergeFunc := func(fd *FuncDecl) {
		if _, isGlobal := m.GlobalIndex[fd.Name]; isGlobal {
			panic(&CompileError{Line: fd.Line, Msg: fmt.Sprintf("name %q already used by a global", fd.Name)})
		}
		params := funcDeclParams(fd)
		if old, ok := summaries[fd.Name]; ok {
			old.ret = mergeCompatibleType(old.ret, fd.RetType, fd.Line)
			if old.hasProto && fd.HasProto {
				if old.variadic != fd.Variadic || len(old.params) != len(params) {
					panic(&CompileError{Line: fd.Line, Msg: fmt.Sprintf("conflicting declaration of %q", fd.Name)})
				}
				for i := range old.params {
					old.params[i] = mergeCompatibleType(old.params[i], params[i], fd.Line)
				}
			} else if !fd.HasProto {
				// An old-style declaration without a prototype makes the visible
				// parameter list unspecified.
				old.hasProto = false
				old.params = nil
				old.variadic = false
			}
			return
		}
		s := &funcSummary{ret: fd.RetType, line: fd.Line, hasProto: fd.HasProto}
		if fd.HasProto {
			s.params = params
			s.variadic = fd.Variadic
		}
		summaries[fd.Name] = s
		sumOrder = append(sumOrder, fd.Name)
	}
	for _, fd := range prog.Funcs {
		mergeFunc(fd)
	}
	for _, fd := range binfo.protos {
		mergeFunc(fd)
	}
	for _, name := range sumOrder {
		s := summaries[name]
		sig := FuncSig{Ret: s.ret, Variadic: s.variadic, HasProto: s.hasProto}
		if s.hasProto {
			sig.Params = append([]Type(nil), s.params...)
		}
		m.Sigs[name] = sig
		m.SigReturn[name] = s.ret
		m.SigParams[name] = sig.Params
	}

	// Locate definitions and lower every one (including compiler-provided
	// soft-float helpers appended above).
	var defs []*FuncDecl
	defined := map[string]*FuncDecl{}
	for _, fd := range prog.Funcs {
		if fd.Body == nil {
			continue
		}
		if old, ok := defined[fd.Name]; ok {
			panic(&CompileError{Line: fd.Line, Msg: fmt.Sprintf("redefinition of %q (previous line %d)", fd.Name, old.Line)})
		}
		defined[fd.Name] = fd
		defs = append(defs, fd)
		fn := &Func{Name: fd.Name, RetType: fd.RetType, Line: fd.Line, VaSaveVar: -1, Variadic: fd.Variadic,
			Export: !fd.IsStatic && !strings.HasPrefix(fd.Name, "__rvc_sf_")}
		m.FuncIndex[fd.Name] = len(m.Funcs)
		m.Funcs = append(m.Funcs, fn)
	}
	mainFD, ok := defined["main"]
	if !ok {
		if !prog.AllowNoMain {
			panic(&CompileError{Msg: "missing definition of main"})
		}
		m.Entry = -1
	} else {
		if mainFD.RetType.Kind != TypeInt {
			panic(&CompileError{Line: mainFD.Line, Msg: "main must return int"})
		}
		if len(mainFD.Params) > 3 {
			panic(&CompileError{Line: mainFD.Line, Msg: "main has too many parameters"})
		}
		if !prog.FixedFloat && prog.UsesArgcArgv && len(mainFD.Params) == 0 {
			// The RV32 startup stub passes argc/argv in a0/a1 even for main().
			// Capture them in hidden params so argc()/argv(i) work like csc.
			argvTy := ptrTo(ptrTo(plainCharType(prog)))
			mainFD.Params = append(mainFD.Params,
				Param{Name: "__csc_argc", Type: Type{Kind: TypeInt}, Line: mainFD.Line},
				Param{Name: "__csc_argv", Type: argvTy, Line: mainFD.Line},
			)
		}
		m.Entry = m.FuncIndex["main"]
	}

	for i, fd := range defs {
		lo := &fullLowerer{fullCtx: ctx, fn: m.Funcs[i]}
		lo.lowerFunction(fd)
	}
	return m
}

func ctxGlobalByName(m *Module, name string) (*GlobalVar, bool) {
	if gi, ok := m.GlobalIndex[name]; ok {
		return m.Globals[gi], true
	}
	return nil, false
}

func ctxLookupGlobal(ctx *fullCtx, name string) (*GlobalVar, bool) {
	if ctx != nil && ctx.staticAliases != nil {
		if sym, ok := ctx.staticAliases[name]; ok {
			if gv, ok := ctxGlobalByName(ctx.mod, sym); ok {
				return gv, true
			}
		}
	}
	return ctxGlobalByName(ctx.mod, name)
}

func hasFuncDecl(prog *Program, name string) bool {
	for _, fd := range prog.Funcs {
		if fd.Name == name {
			return true
		}
	}
	return false
}

func buildGlobalFromDecl(ctx *fullCtx, name string, typ Type, init Expr, isExtern bool, readOnly bool, line int) *GlobalVar {
	if isExtern && init == nil {
		return &GlobalVar{Name: name, Rich: true, Type: typ, Size: 0, Align: 1, Extern: true, Line: line}
	}
	l := typeLayoutOrErr(typ, line)
	size, align := l.Size, l.Align
	if size < 1 {
		size = 1
	}
	if align < 1 {
		align = 1
	}
	var data []byte
	var relocs []GlobalReloc
	if init != nil {
		data = make([]byte, size)
		fillGlobalPlan(ctx, typ, init, data, &relocs, line)
	}
	return &GlobalVar{
		Name: name, Rich: true, Type: typ, Size: size, Align: align,
		Init: data, Relocs: relocs, ReadOnly: readOnly, Line: line,
	}
}

// fillGlobalDesignated handles a designator chain such as ".a[2].b".
// fillGlobalSubInit handles one nested initializer for a subobject, including
// C brace elision where a scalar initializes an aggregate's first leaf.
func fillGlobalSubInit(ctx *fullCtx, typ Type, e Expr, data []byte, off int, relocs *[]GlobalReloc, line int) {
	if typeIsAggregate(typ) {
		if _, ok := e.(*InitList); !ok && isPlainScalarInit(e) {
			fillGlobalFirstScalar(ctx, typ, e, data, off, relocs, line)
			return
		}
	}
	fillGlobalInit(ctx, typ, e, data, off, relocs, line)
}

func fillGlobalFirstScalar(ctx *fullCtx, typ Type, e Expr, data []byte, off int, relocs *[]GlobalReloc, line int) {
	for typeIsAggregate(typ) {
		switch {
		case typeIsArray(typ):
			typ = typeArrayElem(typ)
		case typ.Kind == TypeStruct:
			layouts, _, err := structFieldLayouts(typ)
			if err != nil {
				panic(&CompileError{Line: line, Msg: err.Error()})
			}
			if len(typ.Fields) == 0 {
				panic(&CompileError{Line: line, Msg: fmt.Sprintf("cannot initialize empty struct %s", typ.String())})
			}
			off += layouts[0].Offset
			typ = typ.Fields[0].Type
		case typ.Kind == TypeUnion:
			if len(typ.Fields) == 0 {
				panic(&CompileError{Line: line, Msg: fmt.Sprintf("cannot initialize empty union %s", typ.String())})
			}
			typ = typ.Fields[0].Type
		}
	}
	fillGlobalInit(ctx, typ, e, data, off, relocs, line)
}

func fillGlobalDesignated(ctx *fullCtx, typ Type, des []InitDesignator, val Expr, data []byte, off int, relocs *[]GlobalReloc, line int) {
	if len(des) == 0 {
		fillGlobalSubInit(ctx, typ, val, data, off, relocs, line)
		return
	}
	d := des[0]
	rest := des[1:]
	if d.Field != "" {
		if typ.Kind != TypeStruct && typ.Kind != TypeUnion {
			panic(&CompileError{Line: d.Line, Msg: fmt.Sprintf("field designator for non-aggregate type %s", typ.String())})
		}
		idx := fieldIndexByName(typ, d.Field)
		if idx < 0 {
			panic(&CompileError{Line: d.Line, Msg: fmt.Sprintf("no member named %q in %s", d.Field, typ.String())})
		}
		layouts, _, err := structFieldLayouts(typ)
		if err != nil {
			panic(&CompileError{Line: line, Msg: err.Error()})
		}
		fo := layouts[idx].Offset
		if typ.Kind == TypeUnion {
			fo = 0
		}
		fillGlobalDesignated(ctx, typ.Fields[idx].Type, rest, val, data, off+fo, relocs, line)
		return
	}
	if !typeIsArray(typ) {
		panic(&CompileError{Line: d.Line, Msg: fmt.Sprintf("array designator for non-array type %s", typ.String())})
	}
	v, ok := constEvalFull(ctx.prog.Enums, d.Index)
	if !ok {
		panic(&CompileError{Line: d.Line, Msg: "array designator index is not a constant expression"})
	}
	elem := typeArrayElem(typ)
	count := typeArrayLen(typ)
	idx := int(int32(v))
	if idx < 0 || idx >= count {
		panic(&CompileError{Line: d.Line, Msg: fmt.Sprintf("array designator index %d out of bounds", idx)})
	}
	fillGlobalDesignated(ctx, elem, rest, val, data, off+idx*typeSize(elem), relocs, line)
}

func fillGlobalInit(ctx *fullCtx, typ Type, init Expr, data []byte, off int, relocs *[]GlobalReloc, line int) {
	if cl, ok := init.(*CompoundLit); ok {
		if (typ.Kind == TypeStruct || typ.Kind == TypeUnion) && !sameAggregateShape(typ, cl.Type) {
			panic(&CompileError{Line: cl.Line, Msg: "compound literal type does not match declared type"})
		}
		fillGlobalInit(ctx, typ, cl.Init, data, off, relocs, line)
		return
	}
	if il, ok := init.(*InitList); ok {
		switch {
		case typeIsArray(typ):
			elem := typeArrayElem(typ)
			stride := typeSize(elem)
			count := typeArrayLen(typ)
			next := 0
			for i, e := range il.Elems {
				des := il.designatorsAt(i)
				idx := next
				if len(des) > 0 {
					if des[0].Field != "" {
						panic(&CompileError{Line: des[0].Line, Msg: "field designator for array type"})
					}
					v, ok := constEvalFull(ctx.prog.Enums, des[0].Index)
					if !ok {
						panic(&CompileError{Line: des[0].Line, Msg: "array designator index is not a constant expression"})
					}
					idx = int(int32(v))
					if idx < 0 || idx >= count {
						panic(&CompileError{Line: des[0].Line, Msg: fmt.Sprintf("array designator index %d out of bounds", idx)})
					}
					next = idx + 1
					if len(des) > 1 {
						fillGlobalDesignated(ctx, elem, des[1:], e, data, off+idx*stride, relocs, line)
						continue
					}
				} else {
					next++
				}
				if idx >= count {
					continue
				}
				fillGlobalSubInit(ctx, elem, e, data, off+idx*stride, relocs, line)
			}
			return
		case typ.Kind == TypeStruct:
			layouts, _, err := structFieldLayouts(typ)
			if err != nil {
				panic(&CompileError{Line: line, Msg: err.Error()})
			}
			next := 0
			for i, e := range il.Elems {
				fi := next
				des := il.designatorsAt(i)
				if len(des) > 0 {
					if des[0].Field == "" {
						panic(&CompileError{Line: des[0].Line, Msg: "array designator for struct type"})
					}
					fi = fieldIndexByName(typ, des[0].Field)
					if fi < 0 {
						panic(&CompileError{Line: des[0].Line, Msg: fmt.Sprintf("no member named %q in %s", des[0].Field, typ.String())})
					}
					next = fi + 1
					if len(des) > 1 {
						fillGlobalDesignated(ctx, typ.Fields[fi].Type, des[1:], e, data, off+layouts[fi].Offset, relocs, line)
						continue
					}
				} else {
					next++
				}
				if fi >= len(layouts) {
					continue
				}
				fillGlobalSubInit(ctx, typ.Fields[fi].Type, e, data, off+layouts[fi].Offset, relocs, line)
			}
			return
		case typ.Kind == TypeUnion:
			if len(il.Elems) == 0 || len(typ.Fields) == 0 {
				return
			}
			layout, _, err := structFieldLayouts(typ)
			if err != nil {
				panic(&CompileError{Line: line, Msg: err.Error()})
			}
			for i, e := range il.Elems {
				fi := 0
				des := il.designatorsAt(i)
				if len(des) > 0 {
					if des[0].Field == "" {
						panic(&CompileError{Line: des[0].Line, Msg: "array designator for union type"})
					}
					fi = fieldIndexByName(typ, des[0].Field)
					if fi < 0 {
						panic(&CompileError{Line: des[0].Line, Msg: fmt.Sprintf("no member named %q in %s", des[0].Field, typ.String())})
					}
					if len(des) > 1 {
						fillGlobalDesignated(ctx, typ.Fields[fi].Type, des[1:], e, data, off, relocs, line)
						continue
					}
				} else if i > 0 {
					break
				}
				fillGlobalSubInit(ctx, typ.Fields[fi].Type, e, data, off+layout[fi].Offset, relocs, line)
			}
			return
		default:
			if len(il.Elems) == 0 {
				return
			}
			fillGlobalInit(ctx, typ, il.Elems[0], data, off, relocs, line)
			return
		}
	}
	if typeIsArray(typ) {
		if s, ok := init.(*StringLit); ok {
			elem := typeArrayElem(typ)
			if elem.Kind != TypeChar && elem.Kind != TypeShort {
				panic(&CompileError{Line: s.Line, Msg: "string initializer for non-character array"})
			}
			n := typeSize(typ)
			es := typeSize(elem)
			for i := 0; i < len(s.Val) && i*es < n; i++ {
				data[off+i*es] = s.Val[i]
			}
			return
		}
		panic(&CompileError{Line: line, Msg: "unsupported array initializer"})
	}
	if typ.Kind == TypePtr {
		if s, ok := init.(*StringLit); ok {
			name := ctx.internString(s.Val)
			*relocs = append(*relocs, GlobalReloc{Offset: off, Sym: name})
			return
		}
		if name, ok := funcRefName(init); ok && ctx.funcNames[name] {
			*relocs = append(*relocs, GlobalReloc{Offset: off, Sym: name})
			return
		}
	}
	v, ok := constEvalFull(ctx.prog.Enums, init)
	if !ok {
		panic(&CompileError{Line: exprLine(init), Msg: "initializer element is not a compile-time constant"})
	}
	sz := typeSize(typ)
	if sz != 1 && sz != 2 && sz != 4 {
		panic(&CompileError{Line: line, Msg: fmt.Sprintf("unsupported scalar initializer size %d", sz)})
	}
	if typ.Kind == TypeChar {
		if typ.Unsigned {
			v &= 0xff
		} else {
			v = uint32(int32(int8(v)))
		}
	} else if typ.Kind == TypeShort {
		if typ.Unsigned {
			v &= 0xffff
		} else {
			v = uint32(int32(int16(v)))
		}
	} else if typ.Kind == TypeBool {
		if v != 0 {
			v = 1
		}
	}
	for i := 0; i < sz; i++ {
		if off+i < len(data) {
			data[off+i] = byte(v >> (8 * uint(i)))
		}
	}
}

// constEvalFullLegacy is kept as a reference for old initializer paths; new
// code uses the typed constant evaluator in consteval_typed.go.
func constEvalFullLegacy(enums map[string]int32, e Expr) (uint32, bool) {
	switch x := e.(type) {
	case *IntLit:
		return uint32(x.Val), true
	case *CharLit:
		return uint32(x.Val), true
	case *Ident:
		v, ok := enums[x.Name]
		return uint32(v), ok
	case *CastExpr:
		v, ok := constEvalFull(enums, x.X)
		if !ok {
			return 0, false
		}
		switch x.Type.Kind {
		case TypeBool:
			if v != 0 {
				return 1, true
			}
			return 0, true
		case TypeChar:
			if x.Type.Unsigned {
				return v & 0xff, true
			}
			return uint32(int32(int8(v))), true
		case TypeShort:
			if x.Type.Unsigned {
				return v & 0xffff, true
			}
			return uint32(int32(int16(v))), true
		case TypeInt, TypeLong, TypeEnum, TypePtr:
			return v, true
		}
		return v, true
	case *SizeofExpr:
		if x.Type != nil {
			if l, err := typeLayout(*x.Type); err == nil {
				return uint32(l.Size), true
			}
		}
		return 0, false
	case *AlignofExpr:
		if x.Type != nil {
			if l, err := typeLayout(*x.Type); err == nil {
				return uint32(l.Align), true
			}
		}
		return 0, false
	case *UnaryExpr:
		v, ok := constEvalFull(enums, x.X)
		if !ok {
			return 0, false
		}
		switch x.Op {
		case TPlus:
			return v, true
		case TMinus:
			return uint32(-int32(v)), true
		case TTilde:
			return ^v, true
		case TBang:
			if v == 0 {
				return 1, true
			}
			return 0, true
		}
	case *BinaryExpr:
		a, oka := constEvalFull(enums, x.X)
		b, okb := constEvalFull(enums, x.Y)
		if !oka || !okb {
			return 0, false
		}
		sa, sb := int32(a), int32(b)
		switch x.Op {
		case TPlus:
			return a + b, true
		case TMinus:
			return a - b, true
		case TStar:
			return a * b, true
		case TSlash:
			if b == 0 {
				return 0, false
			}
			return uint32(sa / sb), true
		case TPercent:
			if b == 0 {
				return 0, false
			}
			return uint32(sa % sb), true
		case TShl:
			return a << (b & 31), true
		case TShr:
			return uint32(sa >> (b & 31)), true
		case TAmp:
			return a & b, true
		case TPipe:
			return a | b, true
		case TCaret:
			return a ^ b, true
		case TEq:
			return boolU32(a == b), true
		case TNe:
			return boolU32(a != b), true
		case TLt:
			return boolU32(sa < sb), true
		case TLe:
			return boolU32(sa <= sb), true
		case TGt:
			return boolU32(sa > sb), true
		case TGe:
			return boolU32(sa >= sb), true
		case TAndAnd:
			return boolU32(a != 0 && b != 0), true
		case TOrOr:
			return boolU32(a != 0 || b != 0), true
		case TComma:
			return b, true
		}
	case *CondExpr:
		c, ok := constEvalFull(enums, x.Cond)
		if !ok {
			return 0, false
		}
		if c != 0 {
			return constEvalFull(enums, x.Then)
		}
		return constEvalFull(enums, x.Else)
	}
	return 0, false
}

func boolU32(b bool) uint32 {
	if b {
		return 1
	}
	return 0
}

func (ctx *fullCtx) internString(s string) string {
	if name, ok := ctx.strIntern[s]; ok {
		return name
	}
	name := fmt.Sprintf("__rv_str_%d", ctx.strSeq)
	ctx.strSeq++
	data := make([]byte, len(s)+1)
	copy(data, s)
	elem := plainCharType(ctx.prog)
	n := len(data)
	typ := Type{Kind: TypeArray, Elem: &elem, Dims: []int{n}, ArrayLen: n}
	gv := &GlobalVar{Name: name, Rich: true, Type: typ, Size: n, Align: 1, Init: data, ReadOnly: true}
	ctx.mod.Globals = append(ctx.mod.Globals, gv)
	ctx.strIntern[s] = name
	return name
}
