package compiler

import (
	"fmt"
	"math"
)

// Full-C lowering for pointers, arrays, structs/unions, small integer types,
// local stack objects and global data. The resulting TIR uses the same scalar
// SSA ops as the legacy subset plus OpAddrGlobal / OpAddrLocal / OpLoad /
// OpStore / OpMemcpy / OpMemset, which the RV32 backend lowers directly.

type fvalue struct {
	op   Operand
	hi   Operand // high 32 bits when typ is 64-bit integer
	typ  Type
	void bool
	agg  bool // op holds the address of a struct/union/array value
}

type flvKind int

const (
	flvVar flvKind = iota
	flvMem
)

type flvalue struct {
	kind        flvKind
	varID       int
	addr        Operand
	off         int32
	typ         Type
	bitWidth    int
	bitOffset   int
	storageSize int
}

type flocalKind int

const (
	flSSA flocalKind = iota
	flObj
	flGlobal
)

type flocal struct {
	name   string
	typ    Type
	kind   flocalKind
	varID  int
	objID  int
	global *GlobalVar
	addr   Operand // cached address for stack objects / local statics
	isArgv bool    // csc main(argc, char **argv): argv[i] is a native lookup
}

type fullLowerer struct {
	*fullCtx
	fn          *Func
	scopes      []map[string]*flocal
	cur         int
	breaks      []int
	continues   []int
	labels      map[string]int
	addrTaken   map[string]bool
	retAgg      bool
	sretVar     int
	vaSaveVar   int
	labelSeq    int
	loopDepth   int
	staticLocal []map[string]string
}

func (l *fullLowerer) errf(line int, format string, args ...any) {
	panic(&CompileError{Line: line, Msg: fmt.Sprintf(format, args...)})
}

func (l *fullLowerer) emit(ins Instr) {
	if l.cur < 0 {
		l.errf(ins.Line, "internal error: emitting into a terminated block")
	}
	b := l.fn.Blocks[l.cur]
	b.Instrs = append(b.Instrs, ins)
}

func (l *fullLowerer) newBlock() int {
	b := l.fn.addBlock()
	return b.ID
}

func (l *fullLowerer) emitTerm(ins Instr) {
	l.emit(ins)
	l.cur = -1
}

func (l *fullLowerer) emitDef(ins Instr, typ Type) Operand {
	ins.Dst = l.fn.newVReg(typ)
	l.emit(ins)
	return regOp(ins.Dst)
}

func (l *fullLowerer) rebuildStaticAliases() {
	if l.staticAliases == nil {
		return
	}
	for k := range l.staticAliases {
		delete(l.staticAliases, k)
	}
	for _, sc := range l.staticLocal {
		for k, v := range sc {
			l.staticAliases[k] = v
		}
	}
}

func (l *fullLowerer) pushScope() {
	l.scopes = append(l.scopes, map[string]*flocal{})
	l.staticLocal = append(l.staticLocal, map[string]string{})
	l.rebuildStaticAliases()
}

func (l *fullLowerer) popScope() {
	l.scopes = l.scopes[:len(l.scopes)-1]
	l.staticLocal = l.staticLocal[:len(l.staticLocal)-1]
	l.rebuildStaticAliases()
}

func (l *fullLowerer) lookupLocal(name string) *flocal {
	for i := len(l.scopes) - 1; i >= 0; i-- {
		if v, ok := l.scopes[i][name]; ok {
			return v
		}
	}
	return nil
}

func (l *fullLowerer) findGlobal(name string) *GlobalVar {
	if gi, ok := l.mod.GlobalIndex[name]; ok {
		return l.mod.Globals[gi]
	}
	return nil
}

func (l *fullLowerer) newObject(name string, typ Type, line int) int {
	layout := typeLayoutOrErr(typ, line)
	size, align := layout.Size, layout.Align
	if size < 1 {
		size = 1
	}
	if align < 1 {
		align = 1
	}
	id := len(l.fn.Objects)
	l.fn.Objects = append(l.fn.Objects, StackObject{Name: name, Size: size, Align: align})
	return id
}

// ---- function lowering ----

func (l *fullLowerer) lowerFunction(fd *FuncDecl) {
	oldAliases := l.staticAliases
	l.staticAliases = map[string]string{}
	l.staticLocal = nil
	defer func() { l.staticAliases = oldAliases }()
	l.cur = 0
	l.fn.Blocks = append(l.fn.Blocks, &Block{ID: 0})
	l.labels = map[string]int{}
	l.addrTaken = map[string]bool{}
	l.vaSaveVar = -1
	collectAddrTaken(fd.Body, l.addrTaken)
	l.pushScope()
	l.retAgg = fd.RetType.Kind == TypeStruct || fd.RetType.Kind == TypeUnion || fd.RetType.Kind == TypeLongLong
	if fd.Variadic {
		elem := Type{Kind: TypeInt}
		typ := Type{Kind: TypeArray, Elem: &elem, Dims: []int{8}, ArrayLen: 8}
		l.vaSaveVar = l.newObject("$va_save", typ, fd.Line)
		l.fn.VaSaveVar = l.vaSaveVar
	}

	// Pre-create blocks for every C label so forward gotos resolve.
	l.collectLabels(fd.Body)

	if l.retAgg {
		sretPtr := ptrTo(fd.RetType)
		v := l.fn.newVReg(sretPtr)
		l.fn.Params = append(l.fn.Params, v)
		l.sretVar = l.fn.newVar("$sret", sretPtr)
		l.emit(Instr{Op: OpVarSet, Var: l.sretVar, X: regOp(v), Line: fd.Line})
	}
	for _, p := range fd.Params {
		l.declareParam(p)
	}
	if l.prog.RIR8Mode && fd.Name == "main" && len(fd.Params) >= 2 {
		p := fd.Params[1]
		if typeIsCharDoublePtr(p.Type) && p.Name != "" {
			if loc := l.scopes[len(l.scopes)-1][p.Name]; loc != nil {
				loc.isArgv = true
			}
		}
	}
	if len(l.fn.Params) > 8 {
		l.errf(fd.Line, "function %q has more than 8 ABI parameters (including hidden struct-return pointer)", fd.Name)
	}
	l.pushScope()
	l.lowerBlockBody(fd.Body.Items)
	l.popScope()
	l.popScope()
	if l.cur >= 0 {
		if fd.RetType.Kind == TypeVoid || l.retAgg {
			l.emitTerm(Instr{Op: OpRet, HasVal: false, Line: fd.Line})
		} else {
			conv := l.convertToType(fvalue{op: immOp(0), typ: Type{Kind: TypeInt}}, fd.RetType, fd.Line)
			l.emitTerm(Instr{Op: OpRet, HasVal: true, X: conv.op, Line: fd.Line})
		}
	}
}

func (l *fullLowerer) declareParam(p Param) {
	typ := p.Type
	if typ.Kind == TypeArray {
		typ = typeDecay(typ)
	}
	if typ.Kind == TypeStruct || typ.Kind == TypeUnion || typ.Kind == TypeLongLong {
		// Aggregate and 64-bit integer parameters are passed by pointer to a
		// caller-owned copy (see evalCallFull). This keeps the backend's
		// 32-bit register ABI simple while all translation units agree on the
		// convention; the callee can mutate its copy without touching the
		// caller's object.
		ptr := ptrTo(typ)
		v := l.fn.newVReg(ptr)
		l.fn.Params = append(l.fn.Params, v)
		if p.Name != "" {
			scope := l.scopes[len(l.scopes)-1]
			if _, exists := scope[p.Name]; exists {
				l.errf(p.Line, "duplicate parameter %q", p.Name)
			}
			scope[p.Name] = &flocal{name: p.Name, typ: typ, kind: flObj, addr: regOp(v)}
		}
		return
	}
	v := l.fn.newVReg(typ)
	l.fn.Params = append(l.fn.Params, v)
	if p.Name == "" {
		return
	}
	scope := l.scopes[len(l.scopes)-1]
	if _, exists := scope[p.Name]; exists {
		l.errf(p.Line, "duplicate parameter %q", p.Name)
	}
	incoming := fvalue{op: regOp(v), typ: typ}
	if !typeIsSSAScalar(typ) || l.addrTaken[p.Name] {
		obj := l.newObject(p.Name, typ, p.Line)
		addr := l.emitDef(Instr{Op: OpAddrLocal, Var: obj, Line: p.Line}, ptrTo(typ))
		val := l.convertToType(incoming, typ, p.Line)
		l.emitStoreAt(addr, 0, typ, val.op, p.Line)
		scope[p.Name] = &flocal{name: p.Name, typ: typ, kind: flObj, objID: obj, addr: addr}
		return
	}
	val := l.convertToType(incoming, typ, p.Line)
	varID := l.fn.newVar(p.Name, typ)
	l.emit(Instr{Op: OpVarSet, Var: varID, X: val.op, Line: p.Line})
	scope[p.Name] = &flocal{name: p.Name, typ: typ, kind: flSSA, varID: varID}
}

func (l *fullLowerer) collectLabels(s Stmt) {
	switch x := s.(type) {
	case nil:
	case *BlockStmt:
		for _, it := range x.Items {
			l.collectLabels(it)
		}
	case *IfStmt:
		l.collectLabels(x.Then)
		l.collectLabels(x.Else)
	case *WhileStmt:
		l.collectLabels(x.Body)
	case *DoWhileStmt:
		l.collectLabels(x.Body)
	case *ForStmt:
		l.collectLabels(x.Body)
	case *SwitchStmt:
		l.collectLabels(x.Body)
	case *CaseStmt:
		l.collectLabels(x.Body)
	case *LabelStmt:
		if _, dup := l.labels[x.Name]; dup {
			l.errf(x.Line, "duplicate label %q", x.Name)
		}
		l.labels[x.Name] = l.newBlock()
		l.collectLabels(x.Body)
	}
}

func collectAddrTaken(s Stmt, out map[string]bool) {
	walkStmtExprs(s, func(e Expr) {
		walkExpr(e, func(x Expr) {
			if u, ok := x.(*UnaryExpr); ok && u.Op == TAmp {
				markRootIdent(u.X, out)
			}
		})
	})
}

func markRootIdent(e Expr, out map[string]bool) {
	switch x := e.(type) {
	case *Ident:
		out[x.Name] = true
	case *MemberExpr:
		markRootIdent(x.X, out)
	case *IndexExpr:
		markRootIdent(x.X, out)
	}
}

func walkStmtExprs(s Stmt, fn func(Expr)) {
	switch x := s.(type) {
	case nil:
	case *BlockStmt:
		for _, it := range x.Items {
			walkStmtExprs(it, fn)
		}
	case *DeclStmt:
		for _, it := range x.Items {
			if it.Init != nil {
				fn(it.Init)
				walkInitExpr(it.Init, fn)
			}
		}
	case *ExprStmt:
		fn(x.X)
		walkInitExpr(x.X, fn)
	case *IfStmt:
		fn(x.Cond)
		walkInitExpr(x.Cond, fn)
		walkStmtExprs(x.Then, fn)
		walkStmtExprs(x.Else, fn)
	case *WhileStmt:
		fn(x.Cond)
		walkInitExpr(x.Cond, fn)
		walkStmtExprs(x.Body, fn)
	case *DoWhileStmt:
		walkStmtExprs(x.Body, fn)
		fn(x.Cond)
		walkInitExpr(x.Cond, fn)
	case *ForStmt:
		walkStmtExprs(x.Init, fn)
		if x.Cond != nil {
			fn(x.Cond)
			walkInitExpr(x.Cond, fn)
		}
		if x.Post != nil {
			fn(x.Post)
			walkInitExpr(x.Post, fn)
		}
		walkStmtExprs(x.Body, fn)
	case *ReturnStmt:
		if x.Val != nil {
			fn(x.Val)
			walkInitExpr(x.Val, fn)
		}
	case *SwitchStmt:
		fn(x.Cond)
		walkInitExpr(x.Cond, fn)
		walkStmtExprs(x.Body, fn)
	case *CaseStmt:
		if x.Val != nil {
			fn(x.Val)
			walkInitExpr(x.Val, fn)
		}
		walkStmtExprs(x.Body, fn)
	case *LabelStmt:
		walkStmtExprs(x.Body, fn)
	}
}

func walkInitExpr(e Expr, fn func(Expr)) {
	switch x := e.(type) {
	case *InitList:
		for _, el := range x.Elems {
			fn(el)
			walkInitExpr(el, fn)
		}
	case *UnaryExpr:
		walkInitExpr(x.X, fn)
	case *BinaryExpr:
		walkInitExpr(x.X, fn)
		walkInitExpr(x.Y, fn)
	case *AssignExpr:
		walkInitExpr(x.L, fn)
		walkInitExpr(x.R, fn)
	case *CondExpr:
		walkInitExpr(x.Cond, fn)
		walkInitExpr(x.Then, fn)
		walkInitExpr(x.Else, fn)
	case *CallExpr:
		if x.Callee != nil {
			walkInitExpr(x.Callee, fn)
		}
		for _, a := range x.Args {
			walkInitExpr(a, fn)
		}
	case *IndexExpr:
		walkInitExpr(x.X, fn)
		walkInitExpr(x.Idx, fn)
	case *MemberExpr:
		walkInitExpr(x.X, fn)
	case *PostfixExpr:
		walkInitExpr(x.X, fn)
	case *CastExpr:
		walkInitExpr(x.X, fn)
	case *CompoundLit:
		walkInitExpr(x.Init, fn)
	case *SizeofExpr:
		if x.X != nil {
			walkInitExpr(x.X, fn)
		}
	case *AlignofExpr:
		if x.X != nil {
			walkInitExpr(x.X, fn)
		}
	}
}

func walkExpr(e Expr, fn func(Expr)) {
	fn(e)
	switch x := e.(type) {
	case *UnaryExpr:
		walkExpr(x.X, fn)
	case *BinaryExpr:
		walkExpr(x.X, fn)
		walkExpr(x.Y, fn)
	case *AssignExpr:
		walkExpr(x.L, fn)
		walkExpr(x.R, fn)
	case *CondExpr:
		walkExpr(x.Cond, fn)
		walkExpr(x.Then, fn)
		walkExpr(x.Else, fn)
	case *CallExpr:
		if x.Callee != nil {
			walkExpr(x.Callee, fn)
		}
		for _, a := range x.Args {
			walkExpr(a, fn)
		}
	case *IndexExpr:
		walkExpr(x.X, fn)
		walkExpr(x.Idx, fn)
	case *MemberExpr:
		walkExpr(x.X, fn)
	case *PostfixExpr:
		walkExpr(x.X, fn)
	case *CastExpr:
		walkExpr(x.X, fn)
	case *CompoundLit:
		walkExpr(x.Init, fn)
	case *SizeofExpr:
		if x.X != nil {
			walkExpr(x.X, fn)
		}
	case *AlignofExpr:
		if x.X != nil {
			walkExpr(x.X, fn)
		}
	case *InitList:
		for _, el := range x.Elems {
			walkExpr(el, fn)
		}
	}
}

// ---- statements ----

func (l *fullLowerer) lowerBlockBody(items []Stmt) {
	for _, it := range items {
		l.lowerStmt(it)
	}
}

func (l *fullLowerer) lowerStmt(s Stmt) {
	if l.cur < 0 {
		if ls, ok := s.(*LabelStmt); ok {
			l.lowerLabel(ls)
		}
		return
	}
	switch st := s.(type) {
	case *BlockStmt:
		l.pushScope()
		l.lowerBlockBody(st.Items)
		l.popScope()
	case *EmptyStmt:
	case *AsmStmt:
		if st.Template == "" {
			break
		}
		if st.Extended {
			l.errf(st.Line, "extended inline asm with operands is not supported yet")
		}
		l.emit(Instr{Op: OpInlineAsm, InlineAsm: st.Template, Line: st.Line})
	case *ExprStmt:
		l.evalExpr(st.X)
	case *DeclStmt:
		l.lowerLocalDecl(st)
	case *IfStmt:
		l.lowerIf(st)
	case *WhileStmt:
		l.lowerWhile(st)
	case *DoWhileStmt:
		l.lowerDoWhile(st)
	case *ForStmt:
		l.lowerFor(st)
	case *ReturnStmt:
		l.lowerReturn(st)
	case *BreakStmt:
		if len(l.breaks) == 0 {
			l.errf(st.Line, "break outside a loop or switch")
		}
		l.emitTerm(Instr{Op: OpJmp, Then: l.breaks[len(l.breaks)-1], Line: st.Line})
	case *ContinueStmt:
		if len(l.continues) == 0 {
			l.errf(st.Line, "continue outside a loop")
		}
		l.emitTerm(Instr{Op: OpJmp, Then: l.continues[len(l.continues)-1], Line: st.Line})
	case *SwitchStmt:
		l.lowerSwitch(st)
	case *GotoStmt:
		target, ok := l.labels[st.Label]
		if !ok {
			l.errf(st.Line, "goto to unknown label %q", st.Label)
		}
		l.emitTerm(Instr{Op: OpJmp, Then: target, Line: st.Line})
	case *LabelStmt:
		l.lowerLabel(st)
	case *CaseStmt:
		// Handled by lowerSwitch; stray case outside switch is invalid.
		l.errf(st.Line, "case/default outside switch")
	default:
		l.errf(stmtLineOf(s), "unsupported statement in full C lowering")
	}
}

func stmtLineOf(s Stmt) int {
	if s == nil {
		return 0
	}
	return s.stmtLine()
}

func (l *fullLowerer) lowerLabel(ls *LabelStmt) {
	blk, ok := l.labels[ls.Name]
	if !ok {
		l.errf(ls.Line, "unknown label %q", ls.Name)
	}
	if l.cur >= 0 {
		l.emitTerm(Instr{Op: OpJmp, Then: blk, Line: ls.Line})
	}
	l.cur = blk
	if ls.Body != nil {
		l.lowerStmt(ls.Body)
	}
}

func (l *fullLowerer) lowerBranchCond(e Expr, trueB, falseB int) {
	if l.cur < 0 {
		return
	}
	// Lower short-circuit operators and ! directly to control flow instead
	// of materializing a 0/1 value and branching on it again.
	if u, ok := e.(*UnaryExpr); ok && u.Op == TBang {
		l.lowerBranchCond(u.X, falseB, trueB)
		return
	}
	if b, ok := e.(*BinaryExpr); ok {
		if b.Op == TAndAnd {
			mid := l.newBlock()
			l.lowerBranchCond(b.X, mid, falseB)
			l.cur = mid
			l.lowerBranchCond(b.Y, trueB, falseB)
			l.cur = -1
			return
		}
		if b.Op == TOrOr {
			mid := l.newBlock()
			l.lowerBranchCond(b.X, trueB, mid)
			l.cur = mid
			l.lowerBranchCond(b.Y, trueB, falseB)
			l.cur = -1
			return
		}
	}
	v := l.evalExpr(e)
	if v.void {
		l.errf(exprLine(e), "void expression in condition")
	}
	v = l.decayValue(v, exprLine(e))
	if v.agg {
		l.errf(exprLine(e), "aggregate expression in condition")
	}
	if typeIsFloat(v.typ) {
		v = l.truthy(v, exprLine(e))
	}
	l.emitTerm(Instr{Op: OpBrCond, X: v.op, Then: trueB, Else: falseB, Line: exprLine(e)})
}

func (l *fullLowerer) lowerIf(st *IfStmt) {
	thenB := l.newBlock()
	elseB := l.newBlock()
	endB := l.newBlock()
	l.lowerBranchCond(st.Cond, thenB, elseB)

	l.cur = thenB
	l.pushScope()
	l.lowerStmt(st.Then)
	l.popScope()
	if l.cur >= 0 {
		l.emitTerm(Instr{Op: OpJmp, Then: endB, Line: st.Line})
	}

	l.cur = elseB
	if st.Else != nil {
		l.pushScope()
		l.lowerStmt(st.Else)
		l.popScope()
	}
	if l.cur >= 0 {
		l.emitTerm(Instr{Op: OpJmp, Then: endB, Line: st.Line})
	}
	l.cur = endB
}

func (l *fullLowerer) lowerWhile(st *WhileStmt) {
	condB := l.newBlock()
	bodyB := l.newBlock()
	endB := l.newBlock()
	if l.cur >= 0 {
		l.emitTerm(Instr{Op: OpJmp, Then: condB, Line: st.Line})
	}

	l.cur = condB
	l.lowerBranchCond(st.Cond, bodyB, endB)

	l.cur = bodyB
	l.breaks = append(l.breaks, endB)
	l.continues = append(l.continues, condB)
	l.pushScope()
	l.loopDepth++
	l.lowerStmt(st.Body)
	l.loopDepth--
	l.popScope()
	l.breaks = l.breaks[:len(l.breaks)-1]
	l.continues = l.continues[:len(l.continues)-1]
	if l.cur >= 0 {
		l.emitTerm(Instr{Op: OpJmp, Then: condB, Line: st.Line})
	}
	l.cur = endB
}

func (l *fullLowerer) lowerDoWhile(st *DoWhileStmt) {
	bodyB := l.newBlock()
	condB := l.newBlock()
	endB := l.newBlock()
	if l.cur >= 0 {
		l.emitTerm(Instr{Op: OpJmp, Then: bodyB, Line: st.Line})
	}

	l.cur = bodyB
	l.breaks = append(l.breaks, endB)
	l.continues = append(l.continues, condB)
	l.pushScope()
	l.loopDepth++
	l.lowerStmt(st.Body)
	l.loopDepth--
	l.popScope()
	l.breaks = l.breaks[:len(l.breaks)-1]
	l.continues = l.continues[:len(l.continues)-1]
	if l.cur >= 0 {
		l.emitTerm(Instr{Op: OpJmp, Then: condB, Line: st.Line})
	}

	l.cur = condB
	l.lowerBranchCond(st.Cond, bodyB, endB)
	l.cur = endB
}

func (l *fullLowerer) lowerFor(st *ForStmt) {
	l.pushScope()
	if st.Init != nil {
		l.lowerStmt(st.Init)
	}
	condB := l.newBlock()
	bodyB := l.newBlock()
	postB := l.newBlock()
	endB := l.newBlock()
	if l.cur >= 0 {
		l.emitTerm(Instr{Op: OpJmp, Then: condB, Line: st.Line})
	}

	l.cur = condB
	if st.Cond != nil {
		l.lowerBranchCond(st.Cond, bodyB, endB)
	} else {
		l.emitTerm(Instr{Op: OpJmp, Then: bodyB, Line: st.Line})
	}

	l.cur = bodyB
	l.breaks = append(l.breaks, endB)
	l.continues = append(l.continues, postB)
	l.pushScope()
	l.loopDepth++
	l.lowerStmt(st.Body)
	l.loopDepth--
	l.popScope()
	l.breaks = l.breaks[:len(l.breaks)-1]
	l.continues = l.continues[:len(l.continues)-1]
	if l.cur >= 0 {
		l.emitTerm(Instr{Op: OpJmp, Then: postB, Line: st.Line})
	}

	l.cur = postB
	if st.Post != nil {
		l.evalExpr(st.Post)
	}
	l.emitTerm(Instr{Op: OpJmp, Then: condB, Line: st.Line})
	l.cur = endB
	l.popScope()
}

func (l *fullLowerer) lowerReturn(st *ReturnStmt) {
	if l.fn.RetType.Kind == TypeVoid {
		if st.Val != nil {
			l.evalExpr(st.Val)
		}
		l.emitTerm(Instr{Op: OpRet, HasVal: false, Line: st.Line})
		return
	}
	if st.Val == nil {
		l.errf(st.Line, "non-void function must return a value")
	}
	val := l.evalExpr(st.Val)
	if val.void {
		l.errf(st.Line, "void value in return")
	}
	if l.fn.RetType.Kind == TypeLongLong {
		conv := l.convertToType(val, l.fn.RetType, st.Line)
		dst := l.emitDef(Instr{Op: OpVarGet, Var: l.sretVar, Line: st.Line}, ptrTo(l.fn.RetType))
		l.storeScalarValue(dst, 0, l.fn.RetType, conv, st.Line)
		l.emitTerm(Instr{Op: OpRet, HasVal: false, Line: st.Line})
		return
	}
	if l.retAgg {
		if !val.agg {
			l.errf(st.Line, "returning non-aggregate value from aggregate-returning function")
		}
		dst := l.emitDef(Instr{Op: OpVarGet, Var: l.sretVar, Line: st.Line}, ptrTo(l.fn.RetType))
		l.emitAggregateCopy(dst, val.op, l.fn.RetType, st.Line)
		l.emitTerm(Instr{Op: OpRet, HasVal: false, Line: st.Line})
		return
	}
	conv := l.convertToType(val, l.fn.RetType, st.Line)
	if conv.void {
		l.errf(st.Line, "void value in return")
	}
	l.emitTerm(Instr{Op: OpRet, HasVal: true, X: conv.op, Line: st.Line})
}

func (l *fullLowerer) lowerSwitch(st *SwitchStmt) {
	cond := l.evalExpr(st.Cond)
	if cond.void {
		l.errf(st.Line, "void switch expression")
	}
	cond = l.decayValue(cond, st.Line)
	if cond.agg {
		l.errf(st.Line, "aggregate switch expression")
	}
	if typeIsFloat(cond.typ) {
		l.errf(st.Line, "switch expression must have integer type")
	}
	condProm := l.convertToType(cond, typePromote(cond.typ), st.Line)

	var cases []*CaseStmt
	var def *CaseStmt
	var collectCase func(it Stmt)
	collectCase = func(it Stmt) {
		c, ok := it.(*CaseStmt)
		if !ok {
			return
		}
		if c.Val == nil {
			def = c
		} else {
			cases = append(cases, c)
		}
		// Consecutive labels like "case A: case B: stmt" are parsed as a
		// chain of nested CaseStmt bodies; register every label.
		if inner, ok := c.Body.(*CaseStmt); ok {
			collectCase(inner)
		}
	}
	switch b := st.Body.(type) {
	case *BlockStmt:
		for _, it := range b.Items {
			if _, ok := it.(*CaseStmt); ok {
				collectCase(it)
			}
		}
	case *CaseStmt:
		collectCase(b)
	}
	blockFor := map[*CaseStmt]int{}
	for _, c := range cases {
		blockFor[c] = l.newBlock()
	}
	if def != nil {
		blockFor[def] = l.newBlock()
	}
	endB := l.newBlock()
	var defTarget int = endB
	if def != nil {
		defTarget = blockFor[def]
	}

	// Dispatch chain: compare the promoted switch value against each case.
	for _, c := range cases {
		cv, ok := constEvalFull(l.prog.Enums, c.Val)
		if !ok {
			l.errf(c.Line, "case value is not an integer constant")
		}
		cvConv := l.convertToType(fvalue{op: immOp(int32(cv)), typ: Type{Kind: TypeInt, Unsigned: true}}, condProm.typ, c.Line)
		cmp := l.emitDef(Instr{Op: OpCmp, Cond: CmpEq, Unsigned: condProm.typ.Unsigned, X: condProm.op, Y: cvConv.op, Line: c.Line}, Type{Kind: TypeInt})
		next := l.newBlock()
		l.emitTerm(Instr{Op: OpBrCond, X: cmp, Then: blockFor[c], Else: next, Line: c.Line})
		l.cur = next
	}
	if l.cur >= 0 {
		l.emitTerm(Instr{Op: OpJmp, Then: defTarget, Line: st.Line})
	}

	// Lower the body as a sequence where CaseStmt markers switch the current
	// block. Fallthrough simply continues into the following items.
	l.breaks = append(l.breaks, endB)
	l.cur = -1
	var lowerItem func(it Stmt)
	lowerItem = func(it Stmt) {
		if c, ok := it.(*CaseStmt); ok {
			cb := blockFor[c]
			if l.cur >= 0 {
				l.emitTerm(Instr{Op: OpJmp, Then: cb, Line: c.Line})
			}
			l.cur = cb
			if c.Body != nil {
				if _, inner := c.Body.(*CaseStmt); inner {
					lowerItem(c.Body)
				} else {
					l.lowerStmt(c.Body)
				}
			}
			return
		}
		if l.cur >= 0 {
			l.lowerStmt(it)
		}
	}
	switch b := st.Body.(type) {
	case *BlockStmt:
		l.pushScope()
		for _, it := range b.Items {
			lowerItem(it)
		}
		l.popScope()
	case *CaseStmt:
		lowerItem(b)
	default:
		// A switch body without case labels just has an unreachable body.
	}
	if l.cur >= 0 {
		l.emitTerm(Instr{Op: OpJmp, Then: endB, Line: st.Line})
	}
	l.breaks = l.breaks[:len(l.breaks)-1]
	l.cur = endB
}

// ---- local declarations and initialization ----

func (l *fullLowerer) lowerLocalDecl(st *DeclStmt) {
	scope := l.scopes[len(l.scopes)-1]
	for _, it := range st.Items {
		typ := it.Type
		if old, exists := scope[it.Name]; exists {
			if st.IsExtern && old.kind == flGlobal {
				continue
			}
			l.errf(it.Line, "redeclaration of %q", it.Name)
		}
		if st.IsStatic {
			gname := fmt.Sprintf("__rv_static_%d", l.staticSeq)
			l.staticSeq++
			idx := len(l.mod.Globals)
			l.mod.GlobalIndex[gname] = idx
			l.mod.Globals = append(l.mod.Globals, &GlobalVar{Name: gname, Rich: true, Type: typ, Line: it.Line})
			if len(l.staticLocal) == 0 {
				l.staticLocal = append(l.staticLocal, map[string]string{})
			}
			l.staticLocal[len(l.staticLocal)-1][it.Name] = gname
			l.rebuildStaticAliases()
			gv := buildGlobalFromDecl(l.fullCtx, gname, typ, it.Init, false, false, it.Line)
			l.mod.Globals[idx] = gv
			addr := l.emitDef(Instr{Op: OpAddrGlobal, SymName: gv.Name, Line: it.Line}, ptrTo(typ))
			scope[it.Name] = &flocal{name: it.Name, typ: typ, kind: flGlobal, global: gv, addr: addr}
			continue
		}
		if st.IsExtern {
			if it.Init != nil {
				l.errf(it.Line, "block-scope extern declaration cannot have an initializer")
			}
			if old, exists := scope[it.Name]; exists {
				if old.kind == flGlobal && old.typ.Kind == typ.Kind {
					continue
				}
				l.errf(it.Line, "redeclaration of %q", it.Name)
			}
			gv := l.findGlobal(it.Name)
			if gv == nil {
				l.errf(it.Line, "undeclared extern identifier %q", it.Name)
			}
			eTyp := typ
			if eTyp.Kind == TypeArray && len(eTyp.Dims) > 0 && eTyp.Dims[0] == 0 && gv.Type.Kind == TypeArray {
				eTyp = gv.Type
			}
			addr := l.emitDef(Instr{Op: OpAddrGlobal, SymName: gv.Name, Line: it.Line}, ptrTo(eTyp))
			scope[it.Name] = &flocal{name: it.Name, typ: eTyp, kind: flGlobal, global: gv, addr: addr}
			continue
		}
		// Block-local variables inside loops stay in memory instead of being
		// promoted to SSA. Otherwise mem2reg creates a loop-header phi for
		// every switch-case local (rvm main has hundreds), turning the hot
		// loop into a giant phi/copy/spill machine even though each variable
		// lives inside a single case.
		if typeIsAggregate(typ) || !typeIsSSAScalar(typ) || l.addrTaken[it.Name] {
			if typeIsAggregate(typ) && typeSize(typ) > 1<<20 {
				l.errf(it.Line, "local %q is too large", it.Name)
			}
			obj := l.newObject(it.Name, typ, it.Line)
			addr := l.emitDef(Instr{Op: OpAddrLocal, Var: obj, Line: it.Line}, ptrTo(typ))
			scope[it.Name] = &flocal{name: it.Name, typ: typ, kind: flObj, objID: obj, addr: addr}
			if !typeIsAggregate(typ) {
				if it.Init != nil {
					l.initObjectAt(addr, typ, it.Init, it.Line)
				}
				// Uninitialized address-taken scalars are indeterminate in C.
				continue
			}
			if it.Init != nil {
				_, isCl := it.Init.(*CompoundLit)
				if (typ.Kind == TypeStruct || typ.Kind == TypeUnion) && !isInitListOrString(it.Init) && !isCl {
					// A full aggregate assignment overwrites every byte (and
					// padding); avoid zeroing first, which matters for struct
					// locals initialized inside hot loops.
					l.initObjectAt(addr, typ, it.Init, it.Line)
				} else {
					if !initFullyCovers(typ, it.Init) {
						l.emitMemset(addr, immOp(0), typeSize(typ), it.Line)
					}
					l.initObjectAt(addr, typ, it.Init, it.Line)
				}
			}
			// Uninitialized automatic aggregates are left indeterminate as in
			// C instead of emitting a zeroing loop at every declaration.
			continue
		}
		varID := l.fn.newVar(it.Name, typ)
		scope[it.Name] = &flocal{name: it.Name, typ: typ, kind: flSSA, varID: varID}
		if it.Init != nil {
			initExpr := unwrapScalarInit(it.Init)
			v := l.evalExpr(initExpr)
			if v.void {
				l.errf(it.Line, "void value initializing %q", it.Name)
			}
			conv := l.convertToType(v, typ, it.Line)
			l.emit(Instr{Op: OpVarSet, Var: varID, X: conv.op, Line: it.Line})
		}
	}
}

func isInitListOrString(e Expr) bool {
	if _, ok := e.(*InitList); ok {
		return true
	}
	if _, ok := e.(*StringLit); ok {
		return true
	}
	return false
}

// initFullyCovers reports whether an initializer assigns every element/member
// of an aggregate, so pre-zeroing the object is unnecessary.
func initHasDesignators(il *InitList) bool {
	if il == nil {
		return false
	}
	for i := range il.Elems {
		if len(il.designatorsAt(i)) > 0 {
			return true
		}
	}
	return false
}

func initFullyCovers(typ Type, init Expr) bool {
	if !typeIsAggregate(typ) {
		return true
	}
	// Brace lists and nested/designated/flat initializers are always preceded
	// by a zero fill; this is cheap and guarantees C's zero-fill rules for all
	// forms of brace elision. Only a string directly initializing a char array
	// is known to cover every byte when it fills the array.
	if il, ok := init.(*InitList); ok {
		_ = il
		return false
	}
	if typeIsArray(typ) {
		count := typeArrayLen(typ)
		if s, ok := unwrapStringBrace(init); ok {
			elem := typeArrayElem(typ)
			if elem.Kind != TypeChar && elem.Kind != TypeShort {
				return false
			}
			return len(s.Val)+1 >= count*typeSize(elem) && typeSize(elem) == 1
		}
		return false
	}
	if cl, ok := init.(*CompoundLit); ok {
		_ = cl
		return false
	}
	// Aggregate copy from another aggregate expression overwrites all bytes.
	return true
}

// emitAggregateCopy copies an aligned struct/union using word loads/stores
// when possible. The fixed-size copy (e.g. a 20-byte RIR in rvm's hot loop)
// is far cheaper than the generic byte-copy loop.
func (l *fullLowerer) emitAggregateCopy(dst, src Operand, typ Type, line int) {
	size := typeSize(typ)
	if size > 0 && size%4 == 0 && typeAlignOf(typ) >= 4 {
		for off := 0; off < size; off += 4 {
			tmp := l.emitDef(Instr{Op: OpLoad, X: src, Offset: int32(off), Width: 4, Unsigned: true, Line: line}, Type{Kind: TypeInt, Unsigned: true})
			l.emit(Instr{Op: OpStore, X: dst, Offset: int32(off), Width: 4, Y: tmp, Line: line})
		}
		return
	}
	l.emitMemcpy(dst, src, size, line)
}

func (l *fullLowerer) initObjectAt(addr Operand, typ Type, init Expr, line int) {
	l.emitInitPlan(addr, typ, init, line)
}

func (l *fullLowerer) storeScalarValue(addr Operand, off int32, typ Type, v fvalue, line int) fvalue {
	if typ.Kind == TypeLongLong {
		conv := l.convertToType(v, typ, line)
		l.emit(Instr{Op: OpStore, X: addr, Offset: off, Width: 4, Y: conv.op, Line: line})
		l.emit(Instr{Op: OpStore, X: addr, Offset: off + 4, Width: 4, Y: conv.hi, Line: line})
		return conv
	}
	conv := l.convertToType(v, typ, line)
	l.emitStoreAt(addr, off, typ, conv.op, line)
	return conv
}

func fieldIndexByName(t Type, name string) int {
	for i, f := range t.Fields {
		if f.Name == name {
			return i
		}
	}
	return -1
}

// initDesignatedAt initializes the subobject selected by a designator chain
// such as ".a[2].b".
func (l *fullLowerer) initDesignatedAt(addr Operand, typ Type, des []InitDesignator, val Expr, line int) {
	if len(des) == 0 {
		l.initSubObjectAt(addr, typ, val, line)
		return
	}
	d := des[0]
	rest := des[1:]
	if d.Field != "" {
		if typ.Kind != TypeStruct && typ.Kind != TypeUnion {
			l.errf(d.Line, "field designator for non-aggregate type %s", typ.String())
		}
		idx := fieldIndexByName(typ, d.Field)
		if idx < 0 {
			l.errf(d.Line, "no member named %q in %s", d.Field, typ.String())
		}
		f := typ.Fields[idx]
		off := 0
		if typ.Kind == TypeStruct {
			layouts, _, err := structFieldLayouts(typ)
			if err != nil {
				l.errf(line, "%s", err.Error())
			}
			off = layouts[idx].Offset
		}
		fa := l.addImm(addr, int32(off), ptrTo(f.Type), line)
		l.initDesignatedAt(fa, f.Type, rest, val, line)
		return
	}
	if !typeIsArray(typ) {
		l.errf(d.Line, "array designator for non-array type %s", typ.String())
	}
	if d.Index == nil {
		l.errf(d.Line, "array designator requires an index")
	}
	v, ok := constEvalFull(l.prog.Enums, d.Index)
	if !ok {
		l.errf(d.Line, "array designator index is not a constant expression")
	}
	idx := int(int32(v))
	elem := typeArrayElem(typ)
	count := typeArrayLen(typ)
	if idx < 0 || idx >= count {
		l.errf(d.Line, "array designator index %d out of bounds", idx)
	}
	ea := l.addImm(addr, int32(idx*typeSize(elem)), ptrTo(elem), line)
	l.initDesignatedAt(ea, elem, rest, val, line)
}

// isPlainScalarInit reports whether e is a scalar expression that cannot
// itself denote an aggregate value. Such an initializer for an aggregate
// subobject uses C brace elision to initialize its first scalar leaf.
func isPlainScalarInit(e Expr) bool {
	switch x := e.(type) {
	case *IntLit, *CharLit, *SizeofExpr, *AlignofExpr:
		return true
	case *UnaryExpr:
		return isPlainScalarInit(x.X)
	case *BinaryExpr:
		return isPlainScalarInit(x.X) && isPlainScalarInit(x.Y)
	case *CondExpr:
		return isPlainScalarInit(x.Cond) && isPlainScalarInit(x.Then) && isPlainScalarInit(x.Else)
	case *CastExpr:
		return isPlainScalarInit(x.X)
	case *PostfixExpr:
		return isPlainScalarInit(x.X)
	}
	return false
}

func (l *fullLowerer) initSubObjectAt(addr Operand, typ Type, e Expr, line int) {
	if typeIsAggregate(typ) {
		if sub, ok := e.(*InitList); ok {
			l.initAggregateAt(addr, typ, sub, line)
			return
		}
		if isPlainScalarInit(e) {
			l.initFirstScalarAt(addr, typ, e, line)
			return
		}
	}
	l.initObjectAt(addr, typ, e, line)
}

func (l *fullLowerer) initFirstScalarAt(addr Operand, typ Type, e Expr, line int) {
	off := int32(0)
	for typeIsAggregate(typ) {
		switch {
		case typeIsArray(typ):
			typ = typeArrayElem(typ)
		case typ.Kind == TypeStruct:
			layouts, _, err := structFieldLayouts(typ)
			if err != nil {
				l.errf(line, "%s", err.Error())
			}
			if len(typ.Fields) == 0 {
				l.errf(line, "cannot initialize empty struct %s", typ.String())
			}
			off += int32(layouts[0].Offset)
			typ = typ.Fields[0].Type
		case typ.Kind == TypeUnion:
			if len(typ.Fields) == 0 {
				l.errf(line, "cannot initialize empty union %s", typ.String())
			}
			typ = typ.Fields[0].Type
		}
	}
	fa := l.addImm(addr, off, ptrTo(typ), line)
	l.initObjectAt(fa, typ, e, line)
}

func (l *fullLowerer) initAggregateAt(addr Operand, typ Type, il *InitList, line int) {
	if typeIsArray(typ) {
		elem := typeArrayElem(typ)
		stride := typeSize(elem)
		count := typeArrayLen(typ)
		next := 0
		for i, e := range il.Elems {
			des := il.designatorsAt(i)
			idx := next
			if len(des) > 0 {
				if des[0].Field != "" {
					l.errf(des[0].Line, "field designator for array type")
				}
				if des[0].Index == nil {
					l.errf(des[0].Line, "array designator requires an index")
				}
				v, ok := constEvalFull(l.prog.Enums, des[0].Index)
				if !ok {
					l.errf(des[0].Line, "array designator index is not a constant expression")
				}
				idx = int(int32(v))
				if idx < 0 || idx >= count {
					l.errf(des[0].Line, "array designator index %d out of bounds", idx)
				}
				next = idx + 1
				if len(des) > 1 {
					ea := l.addImm(addr, int32(idx*stride), ptrTo(elem), line)
					l.initDesignatedAt(ea, elem, des[1:], e, line)
					continue
				}
			} else {
				next++
			}
			if idx >= count {
				// Like gcc/goc, ignore excess positional initializers.
				continue
			}
			eoff := idx * stride
			ea := l.addImm(addr, int32(eoff), ptrTo(elem), line)
			l.initSubObjectAt(ea, elem, e, line)
		}
		return
	}
	if typ.Kind == TypeUnion {
		next := 0
		for i, e := range il.Elems {
			if len(typ.Fields) == 0 {
				break
			}
			fi := next
			des := il.designatorsAt(i)
			if len(des) > 0 {
				if des[0].Field == "" {
					l.errf(des[0].Line, "array designator for union type")
				}
				fi = fieldIndexByName(typ, des[0].Field)
				if fi < 0 {
					l.errf(des[0].Line, "no member named %q in %s", des[0].Field, typ.String())
				}
				if len(des) > 1 {
					fa := l.addImm(addr, 0, ptrTo(typ.Fields[fi].Type), line)
					l.initDesignatedAt(fa, typ.Fields[fi].Type, des[1:], e, line)
					continue
				}
			} else if i > 0 {
				// C permits only one initializer for a union; ignore extras as
				// the previous implementation did.
				break
			}
			f := typ.Fields[fi]
			fa := l.addImm(addr, 0, ptrTo(f.Type), line)
			l.initSubObjectAt(fa, f.Type, e, line)
			next = fi + 1
		}
		return
	}
	if typ.Kind == TypeStruct {
		layouts, _, err := structFieldLayouts(typ)
		if err != nil {
			l.errf(line, "%s", err.Error())
		}
		next := 0
		for i, e := range il.Elems {
			fi := next
			des := il.designatorsAt(i)
			if len(des) > 0 {
				if des[0].Field == "" {
					l.errf(des[0].Line, "array designator for struct type")
				}
				fi = fieldIndexByName(typ, des[0].Field)
				if fi < 0 {
					l.errf(des[0].Line, "no member named %q in %s", des[0].Field, typ.String())
				}
				next = fi + 1
				if len(des) > 1 {
					fa := l.addImm(addr, int32(layouts[fi].Offset), ptrTo(typ.Fields[fi].Type), line)
					l.initDesignatedAt(fa, typ.Fields[fi].Type, des[1:], e, line)
					continue
				}
			} else {
				next++
			}
			if fi >= len(typ.Fields) {
				continue
			}
			f := typ.Fields[fi]
			fa := l.addImm(addr, int32(layouts[fi].Offset), ptrTo(f.Type), line)
			l.initSubObjectAt(fa, f.Type, e, line)
		}
		return
	}
	if len(il.Elems) > 0 {
		l.initObjectAt(addr, typ, il.Elems[0], line)
	}
}

// ---- low-level memory/address emission ----

func (l *fullLowerer) emitAddrLocal(obj int, typ Type, line int) Operand {
	return l.emitDef(Instr{Op: OpAddrLocal, Var: obj, Line: line}, typ)
}

func (l *fullLowerer) emitAddrGlobal(name string, typ Type, line int) Operand {
	return l.emitDef(Instr{Op: OpAddrGlobal, SymName: name, Line: line}, typ)
}

func (l *fullLowerer) addImm(base Operand, off int32, typ Type, line int) Operand {
	if off == 0 {
		return base
	}
	return l.emitDef(Instr{Op: OpAdd, X: base, Y: immOp(off), Line: line}, typ)
}

func (l *fullLowerer) memWidth(t Type, line int) int {
	sz := typeSize(t)
	if sz != 1 && sz != 2 && sz != 4 {
		l.errf(line, "unsupported memory access size %d for type %s", sz, t.String())
	}
	return sz
}

func (l *fullLowerer) emitLoadAt(addr Operand, off int32, typ Type, line int) Operand {
	if typ.Kind == TypeDouble || typ.Kind == TypeLongDouble {
		// Values use binary32 bits in the low word; the high word is padding.
		return l.emitDef(Instr{Op: OpLoad, X: addr, Offset: off, Width: 4, Unsigned: true, Line: line}, typ)
	}
	w := l.memWidth(typ, line)
	zeroExt := typeIsUnsigned(typ) || typ.Kind == TypePtr || typeIsFloat(typ)
	return l.emitDef(Instr{Op: OpLoad, X: addr, Offset: off, Width: w, Unsigned: zeroExt, Line: line}, typ)
}

func (l *fullLowerer) emitStoreAt(addr Operand, off int32, typ Type, val Operand, line int) {
	if typ.Kind == TypeDouble || typ.Kind == TypeLongDouble {
		l.emit(Instr{Op: OpStore, X: addr, Offset: off, Width: 4, Y: val, Line: line})
		l.emit(Instr{Op: OpStore, X: addr, Offset: off + 4, Width: 4, Y: immOp(0), Line: line})
		return
	}
	w := l.memWidth(typ, line)
	l.emit(Instr{Op: OpStore, X: addr, Offset: off, Width: w, Y: val, Line: line})
}

func (l *fullLowerer) emitMemcpy(dst, src Operand, size int, line int) {
	if size <= 0 {
		return
	}
	l.emit(Instr{Op: OpMemcpy, X: dst, Y: src, Len: size, Line: line})
}

func (l *fullLowerer) emitMemset(dst Operand, fill Operand, size int, line int) {
	if size <= 0 {
		return
	}
	l.emit(Instr{Op: OpMemset, X: dst, Y: fill, Len: size, Line: line})
}

// ---- lvalues ----

func (l *fullLowerer) materializeAddr(lv flvalue, line int) Operand {
	if lv.kind != flvMem {
		l.errf(line, "internal error: address of non-memory lvalue")
	}
	if lv.off == 0 {
		return lv.addr
	}
	return l.addImm(lv.addr, lv.off, ptrTo(lv.typ), line)
}

func (l *fullLowerer) lowerLValue(e Expr) flvalue {
	switch x := e.(type) {
	case *Ident:
		if loc := l.lookupLocal(x.Name); loc != nil {
			switch loc.kind {
			case flSSA:
				return flvalue{kind: flvVar, varID: loc.varID, typ: loc.typ}
			case flObj:
				return flvalue{kind: flvMem, addr: loc.addr, typ: loc.typ}
			case flGlobal:
				return flvalue{kind: flvMem, addr: loc.addr, typ: loc.typ}
			}
		}
		if gv := l.findGlobal(x.Name); gv != nil {
			addr := l.emitAddrGlobal(gv.Name, ptrTo(gv.Type), x.Line)
			return flvalue{kind: flvMem, addr: addr, typ: gv.Type}
		}
		if _, ok := l.prog.Enums[x.Name]; ok {
			l.errf(x.Line, "enumeration constant %q is not assignable", x.Name)
		}
		l.errf(x.Line, "undefined identifier %q", x.Name)
	case *IndexExpr:
		addr, elem := l.lowerIndexAddr(x)
		return flvalue{kind: flvMem, addr: addr, typ: elem}
	case *MemberExpr:
		return l.lowerMemberLValue(x)
	case *UnaryExpr:
		if x.Op == TStar {
			p := l.evalExpr(x.X)
			if p.void {
				l.errf(x.Line, "void pointer dereference")
			}
			p = l.decayValue(p, x.Line)
			if !typeIsPtr(p.typ) {
				l.errf(x.Line, "indirection requires a pointer operand")
			}
			return flvalue{kind: flvMem, addr: p.op, typ: typeElemOr(p.typ)}
		}
	}
	l.errf(exprLine(e), "expression is not assignable")
	return flvalue{}
}

func (l *fullLowerer) lowerIndexAddr(x *IndexExpr) (Operand, Type) {
	base := l.evalExpr(x.X)
	if base.void {
		l.errf(x.Line, "void array/pointer operand")
	}
	var idx fvalue
	if typeIsArray(base.typ) || typeIsPtr(base.typ) {
		idx = l.evalExpr(x.Idx)
		if idx.void {
			l.errf(x.Line, "void array index")
		}
	} else {
		// Support the commutative integer[pointer] form as well.
		idx0 := l.evalExpr(x.Idx)
		if idx0.void {
			l.errf(x.Line, "void array index")
		}
		if typeIsArray(idx0.typ) || typeIsPtr(idx0.typ) {
			idx = base
			base = idx0
		} else {
			l.errf(x.Line, "subscripted value is neither array nor pointer")
		}
	}
	var elem Type
	var baseAddr Operand
	if typeIsArray(base.typ) {
		elem = typeArrayElem(base.typ)
		baseAddr = base.op
	} else {
		elem = typeElemOr(base.typ)
		baseAddr = base.op
	}
	idx = l.decayValue(idx, x.Line)
	if !typeIsInteger(idx.typ) {
		l.errf(x.Line, "array index is not an integer")
	}
	stride := typeSize(elem)
	var scaled Operand
	if stride == 1 {
		scaled = idx.op
	} else if stride > 0 && (stride&(stride-1)) == 0 {
		k := 0
		for (1 << uint(k)) < stride {
			k++
		}
		scaled = l.emitDef(Instr{Op: OpShl, X: idx.op, Y: immOp(int32(k)), Line: x.Line}, idx.typ)
	} else {
		scaled = l.emitDef(Instr{Op: OpMul, X: idx.op, Y: immOp(int32(stride)), Line: x.Line}, idx.typ)
	}
	addr := baseAddr
	if !(scaled.Kind == OpndImm && scaled.Imm == 0) {
		addr = l.emitDef(Instr{Op: OpAdd, X: baseAddr, Y: scaled, Line: x.Line}, ptrTo(elem))
	}
	return addr, elem
}

func (l *fullLowerer) lowerMemberLValue(x *MemberExpr) flvalue {
	var st Type
	var baseAddr Operand
	if x.Arrow {
		p := l.evalExpr(x.X)
		if p.void {
			l.errf(x.Line, "void pointer in '->'")
		}
		p = l.decayValue(p, x.Line)
		if !typeIsPtr(p.typ) {
			l.errf(x.Line, "'->' requires a pointer to struct/union")
		}
		st = typeElemOr(p.typ)
		baseAddr = p.op
	} else {
		v := l.evalExpr(x.X)
		if v.void {
			l.errf(x.Line, "void struct operand")
		}
		if !v.agg || (v.typ.Kind != TypeStruct && v.typ.Kind != TypeUnion) {
			l.errf(x.Line, "member access on non-struct value")
		}
		st = v.typ
		baseAddr = v.op
	}
	fi, ok := typeFieldInfo(st, x.Name)
	if !ok {
		l.errf(x.Line, "struct/union has no member named %q", x.Name)
	}
	return flvalue{
		kind: flvMem, addr: baseAddr, off: int32(fi.Offset), typ: fi.Type,
		bitWidth: fi.BitWidth, bitOffset: fi.BitOffset, storageSize: fi.StorageSize,
	}
}

func (l *fullLowerer) readBitfield(lv flvalue, line int) fvalue {
	w := lv.storageSize
	if w == 0 {
		w = 4
	}
	ut := Type{Kind: TypeInt, Unsigned: true}
	unit := l.emitDef(Instr{Op: OpLoad, X: lv.addr, Offset: lv.off, Width: w, Unsigned: true, Line: line}, ut)
	val := unit
	if lv.bitOffset > 0 {
		val = l.emitDef(Instr{Op: OpShr, X: val, Y: immOp(int32(lv.bitOffset)), Unsigned: true, Line: line}, ut)
	}
	if lv.bitWidth > 0 && lv.bitWidth < 32 {
		mask := int32((uint32(1) << uint(lv.bitWidth)) - 1)
		val = l.emitDef(Instr{Op: OpAnd, X: val, Y: immOp(mask), Line: line}, ut)
	}
	if !typeIsUnsigned(lv.typ) && lv.bitWidth > 0 && lv.bitWidth < 32 {
		sh := int32(32 - lv.bitWidth)
		tmp := l.emitDef(Instr{Op: OpShl, X: val, Y: immOp(sh), Line: line}, lv.typ)
		val = l.emitDef(Instr{Op: OpAshr, X: tmp, Y: immOp(sh), Line: line}, lv.typ)
	}
	return fvalue{op: val, typ: lv.typ}
}

func (l *fullLowerer) readLValue(lv flvalue, line int) fvalue {
	if lv.kind == flvVar {
		op := l.emitDef(Instr{Op: OpVarGet, Var: lv.varID, Line: line}, lv.typ)
		return fvalue{op: op, typ: lv.typ}
	}
	if typeIsAggregate(lv.typ) {
		addr := l.materializeAddr(lv, line)
		return fvalue{op: addr, typ: lv.typ, agg: true}
	}
	if lv.bitWidth > 0 {
		return l.readBitfield(lv, line)
	}
	if lv.typ.Kind == TypeLongLong {
		ut := Type{Kind: TypeInt, Unsigned: true}
		lo := l.emitDef(Instr{Op: OpLoad, X: lv.addr, Offset: lv.off, Width: 4, Unsigned: true, Line: line}, ut)
		hi := l.emitDef(Instr{Op: OpLoad, X: lv.addr, Offset: lv.off + 4, Width: 4, Unsigned: true, Line: line}, ut)
		return fvalue{op: lo, hi: hi, typ: lv.typ}
	}
	if lv.typ.Kind == TypeDouble || lv.typ.Kind == TypeLongDouble {
		op := l.emitDef(Instr{Op: OpLoad, X: lv.addr, Offset: lv.off, Width: 4, Unsigned: true, Line: line}, lv.typ)
		return fvalue{op: op, typ: lv.typ}
	}
	op := l.emitLoadAt(lv.addr, lv.off, lv.typ, line)
	return fvalue{op: op, typ: lv.typ}
}

func (l *fullLowerer) writeBitfield(lv flvalue, v fvalue, line int) fvalue {
	w := lv.storageSize
	if w == 0 {
		w = 4
	}
	ut := Type{Kind: TypeInt, Unsigned: true}
	unit := l.emitDef(Instr{Op: OpLoad, X: lv.addr, Offset: lv.off, Width: w, Unsigned: true, Line: line}, ut)
	bw := lv.bitWidth
	if bw <= 0 || bw > 32 {
		bw = 32
	}
	lowMask := uint32(0xffffffff)
	if bw < 32 {
		lowMask = (uint32(1) << uint(bw)) - 1
	}
	shift := uint32(lv.bitOffset)
	mask := lowMask << shift
	clear := unit
	if mask != 0xffffffff {
		clear = l.emitDef(Instr{Op: OpAnd, X: unit, Y: immOp(int32(^mask)), Line: line}, ut)
	}
	stored := l.convertToType(v, lv.typ, line)
	fv := stored.op
	if bw < 32 {
		fv = l.emitDef(Instr{Op: OpAnd, X: fv, Y: immOp(int32(lowMask)), Line: line}, ut)
	}
	if shift > 0 {
		fv = l.emitDef(Instr{Op: OpShl, X: fv, Y: immOp(int32(shift)), Line: line}, ut)
	}
	newUnit := l.emitDef(Instr{Op: OpOr, X: clear, Y: fv, Line: line}, ut)
	l.emit(Instr{Op: OpStore, X: lv.addr, Offset: lv.off, Width: w, Y: newUnit, Line: line})
	// Assignment result: the truncated bit-field value (sign-extended when
	// the declared base type is signed).
	res := stored
	if bw < 32 {
		rv := l.emitDef(Instr{Op: OpAnd, X: stored.op, Y: immOp(int32(lowMask)), Line: line}, ut)
		if !typeIsUnsigned(lv.typ) {
			sh := int32(32 - bw)
			tmp := l.emitDef(Instr{Op: OpShl, X: rv, Y: immOp(sh), Line: line}, lv.typ)
			rv = l.emitDef(Instr{Op: OpAshr, X: tmp, Y: immOp(sh), Line: line}, lv.typ)
		}
		res = fvalue{op: rv, typ: lv.typ}
	}
	return res
}

func (l *fullLowerer) writeLValue(lv flvalue, v fvalue, line int) fvalue {
	if typeIsAggregate(lv.typ) {
		if typeIsArray(lv.typ) {
			l.errf(line, "array assignment is not allowed")
		}
		if !v.agg {
			l.errf(line, "assigning non-aggregate value to aggregate lvalue")
		}
		dst := l.materializeAddr(lv, line)
		l.emitAggregateCopy(dst, v.op, lv.typ, line)
		return fvalue{op: dst, typ: lv.typ, agg: true}
	}
	if lv.bitWidth > 0 {
		return l.writeBitfield(lv, v, line)
	}
	if lv.typ.Kind == TypeLongLong {
		conv := l.convertToType(v, lv.typ, line)
		l.emit(Instr{Op: OpStore, X: lv.addr, Offset: lv.off, Width: 4, Y: conv.op, Line: line})
		l.emit(Instr{Op: OpStore, X: lv.addr, Offset: lv.off + 4, Width: 4, Y: conv.hi, Line: line})
		return conv
	}
	stored := l.convertToType(v, lv.typ, line)
	if lv.kind == flvVar {
		l.emit(Instr{Op: OpVarSet, Var: lv.varID, X: stored.op, Line: line})
		return stored
	}
	if lv.typ.Kind == TypeDouble || lv.typ.Kind == TypeLongDouble {
		l.emit(Instr{Op: OpStore, X: lv.addr, Offset: lv.off, Width: 4, Y: stored.op, Line: line})
		l.emit(Instr{Op: OpStore, X: lv.addr, Offset: lv.off + 4, Width: 4, Y: immOp(0), Line: line})
		return stored
	}
	l.emitStoreAt(lv.addr, lv.off, lv.typ, stored.op, line)
	return stored
}

// ---- conversions ----

func (l *fullLowerer) decayValue(v fvalue, line int) fvalue {
	if v.void {
		return v
	}
	if typeIsArray(v.typ) {
		elem := typeArrayElem(v.typ)
		return fvalue{op: v.op, typ: ptrTo(elem)}
	}
	if v.typ.Kind == TypeFunc {
		return fvalue{op: v.op, typ: ptrTo(v.typ)}
	}
	return v
}

func funcTypeFromSig(sig FuncSig) Type {
	ret := sig.Ret
	params := append([]Type(nil), sig.Params...)
	return Type{Kind: TypeFunc, Ret: &ret, Params: params, Variadic: sig.Variadic, HasProto: sig.HasProto}
}

func funcSigFromType(t Type) (FuncSig, bool) {
	if t.Kind == TypePtr && t.Elem != nil {
		t = *t.Elem
	}
	if t.Kind != TypeFunc {
		return FuncSig{}, false
	}
	ret := Type{Kind: TypeInt}
	if t.Ret != nil {
		ret = *t.Ret
	}
	return FuncSig{Ret: ret, Params: append([]Type(nil), t.Params...), Variadic: t.Variadic, HasProto: t.HasProto}, true
}

func (l *fullLowerer) funcAddrValue(name string, line int) fvalue {
	sig, ok := l.mod.Sigs[name]
	if !ok {
		l.errf(line, "unknown function %q", name)
	}
	ft := ptrTo(funcTypeFromSig(sig))
	dst := l.fn.newVReg(ft)
	l.emit(Instr{Op: OpAddrFunc, Dst: dst, SymName: name, Line: line})
	return fvalue{op: regOp(dst), typ: ft}
}

func (l *fullLowerer) convertToType(v fvalue, t Type, line int) fvalue {
	if v.void {
		l.errf(line, "void value used where %s is required", t.String())
	}
	if t.Kind == TypeVoid {
		return fvalue{void: true, typ: t}
	}
	if typeIsArray(v.typ) || v.typ.Kind == TypeFunc {
		v = l.decayValue(v, line)
	}
	if t.Kind == TypePtr {
		if v.agg && !typeIsArray(v.typ) {
			l.errf(line, "cannot convert aggregate value to pointer")
		}
		return fvalue{op: v.op, typ: t}
	}
	if t.Kind == TypeStruct || t.Kind == TypeUnion {
		if !v.agg {
			l.errf(line, "cannot convert scalar value to %s", t.String())
		}
		return fvalue{op: v.op, typ: t, agg: true}
	}
	if typeIsFloat(t) {
		if v.agg {
			l.errf(line, "cannot convert aggregate value to %s", t.String())
		}
		if typeIsFloat(v.typ) {
			// float, double and long double share one 32-bit value
			// representation (double/long double use 8 bytes of storage).
			return fvalue{op: v.op, typ: t}
		}
		if v.typ.Kind == TypeLongLong {
			// Approximate 64-bit source conversion through its low word.
			v = fvalue{op: v.op, typ: Type{Kind: TypeInt, Unsigned: v.typ.Unsigned}}
		}
		if !typeIsInteger(v.typ) {
			l.errf(line, "cannot convert %s to %s", v.typ.String(), t.String())
		}
		if l.prog.FixedFloat {
			if v.op.Kind == OpndImm {
				return fvalue{op: immOp(int32(uint32(v.op.Imm) << 16)), typ: t}
			}
			op := l.emitDef(Instr{Op: OpShl, X: v.op, Y: immOp(16), Line: line}, t)
			return fvalue{op: op, typ: t}
		}
		helper := "__rvc_sf_from_i"
		if typeIsUnsigned(v.typ) {
			helper = "__rvc_sf_from_u"
		}
		op := l.callFloatHelper(helper, []Operand{v.op}, t, line)
		return fvalue{op: op, typ: t}
	}
	if typeIsFloat(v.typ) {
		if t.Kind == TypeBool {
			tr := l.truthy(v, line)
			return fvalue{op: tr.op, typ: t}
		}
		if l.prog.FixedFloat {
			if t.Kind == TypeLongLong {
				mid := l.convertToType(v, Type{Kind: TypeInt}, line)
				return l.convertToType(mid, t, line)
			}
			if v.op.Kind == OpndImm {
				v = fvalue{op: immOp(int32(v.op.Imm) >> 16), typ: Type{Kind: TypeInt}}
			} else {
				op := l.emitDef(Instr{Op: OpAshr, X: v.op, Y: immOp(16), Line: line}, Type{Kind: TypeInt})
				v = fvalue{op: op, typ: Type{Kind: TypeInt}}
			}
		} else {
			if t.Kind == TypeLongLong {
				// Extend the converted 32-bit integer result to 64 bits.
				mid := l.convertToType(v, Type{Kind: TypeInt, Unsigned: t.Unsigned}, line)
				return l.convertToType(mid, t, line)
			}
			helper := "__rvc_sf_to_i"
			if t.Unsigned {
				helper = "__rvc_sf_to_u"
			}
			op := l.callFloatHelper(helper, []Operand{v.op}, Type{Kind: TypeInt, Unsigned: t.Unsigned}, line)
			v = fvalue{op: op, typ: Type{Kind: TypeInt, Unsigned: t.Unsigned}}
		}
	}
	if !typeIsInteger(t) {
		l.errf(line, "unsupported conversion target %s", t.String())
	}
	if t.Kind == TypeBool {
		if v.agg {
			l.errf(line, "cannot convert aggregate value to _Bool")
		}
		if v.op.Kind == OpndImm && v.typ.Kind != TypeLongLong {
			if v.op.Imm != 0 {
				return fvalue{op: immOp(1), typ: t}
			}
			return fvalue{op: immOp(0), typ: t}
		}
		tv := l.truthy(v, line)
		return fvalue{op: tv.op, typ: t}
	}
	if t.Kind == TypeLongLong {
		if v.typ.Kind == TypeLongLong {
			return fvalue{op: v.op, hi: v.hi, typ: t}
		}
		if v.agg {
			l.errf(line, "cannot convert aggregate value to 64-bit integer")
		}
		lo := v.op
		ut := Type{Kind: TypeInt, Unsigned: true}
		var hi Operand
		if typeIsUnsigned(v.typ) || v.typ.Kind == TypePtr {
			hi = immOp(0)
		} else if lo.Kind == OpndImm {
			if lo.Imm < 0 {
				hi = immOp(-1)
			} else {
				hi = immOp(0)
			}
		} else {
			hi = l.emitDef(Instr{Op: OpAshr, X: lo, Y: immOp(31), Line: line}, ut)
		}
		return fvalue{op: lo, hi: hi, typ: t}
	}
	if v.typ.Kind == TypeLongLong {
		// Truncating conversion: keep the low word; the narrow/int target
		// handling below applies any char/short sign or zero extension.
		v = fvalue{op: v.op, typ: Type{Kind: TypeInt, Unsigned: v.typ.Unsigned}}
	}
	if t.Kind == TypeEnum {
		t = Type{Kind: TypeInt, Unsigned: t.Unsigned}
	}
	if t.Kind == TypeChar || t.Kind == TypeShort {
		if v.typ.Kind == t.Kind && v.typ.Unsigned == t.Unsigned {
			return fvalue{op: v.op, typ: t}
		}
		bits := uint(8)
		if t.Kind == TypeShort {
			bits = 16
		}
		if v.op.Kind == OpndImm {
			raw := uint32(v.op.Imm)
			var res int32
			if t.Unsigned {
				mask := (uint32(1) << bits) - 1
				res = int32(raw & mask)
			} else {
				shift := 32 - bits
				res = int32(int32(raw<<shift) >> shift)
			}
			return fvalue{op: immOp(res), typ: t}
		}
		if t.Unsigned {
			mask := int32((uint32(1) << bits) - 1)
			res := l.emitDef(Instr{Op: OpAnd, X: v.op, Y: immOp(mask), Line: line}, t)
			return fvalue{op: res, typ: t}
		}
		shift := int32(32 - bits)
		tmp := l.emitDef(Instr{Op: OpShl, X: v.op, Y: immOp(shift), Line: line}, t)
		res := l.emitDef(Instr{Op: OpAshr, X: tmp, Y: immOp(shift), Line: line}, t)
		return fvalue{op: res, typ: t}
	}
	// int / long: same 32-bit representation.
	return fvalue{op: v.op, typ: t}
}

// ---- expressions ----

func (l *fullLowerer) callFloatHelper(name string, args []Operand, ret Type, line int) Operand {
	dst := l.fn.newVReg(ret)
	l.emit(Instr{Op: OpCall, Dst: dst, FuncName: name, Args: args, Line: line})
	return regOp(dst)
}

func (l *fullLowerer) truthy(v fvalue, line int) fvalue {
	if typeIsFloat(v.typ) {
		if l.prog.FixedFloat {
			if v.op.Kind == OpndImm {
				if v.op.Imm != 0 {
					return fvalue{op: immOp(1), typ: Type{Kind: TypeInt}}
				}
				return fvalue{op: immOp(0), typ: Type{Kind: TypeInt}}
			}
			op := l.emitDef(Instr{Op: OpCmp, Cond: CmpNe, Unsigned: false, X: v.op, Y: immOp(0), Line: line}, Type{Kind: TypeInt})
			return fvalue{op: op, typ: Type{Kind: TypeInt}}
		}
		if v.op.Kind == OpndImm {
			if uint32(v.op.Imm)&0x7fffffff != 0 {
				return fvalue{op: immOp(1), typ: Type{Kind: TypeInt}}
			}
			return fvalue{op: immOp(0), typ: Type{Kind: TypeInt}}
		}
		op := l.callFloatHelper("__rvc_sf_truthy", []Operand{v.op}, Type{Kind: TypeInt}, line)
		return fvalue{op: op, typ: Type{Kind: TypeInt}}
	}
	if v.typ.Kind == TypeLongLong {
		lo := l.cmp32(CmpNe, true, v.op, immOp(0), line)
		hi := l.cmp32(CmpNe, true, v.hi, immOp(0), line)
		op := l.emitDef(Instr{Op: OpOr, X: lo, Y: hi, Line: line}, Type{Kind: TypeInt})
		return fvalue{op: op, typ: Type{Kind: TypeInt}}
	}
	if v.op.Kind == OpndImm {
		if v.op.Imm != 0 {
			return fvalue{op: immOp(1), typ: Type{Kind: TypeInt}}
		}
		return fvalue{op: immOp(0), typ: Type{Kind: TypeInt}}
	}
	op := l.emitDef(Instr{Op: OpCmp, Cond: CmpNe, Unsigned: true, X: v.op, Y: immOp(0), Line: line}, Type{Kind: TypeInt})
	return fvalue{op: op, typ: Type{Kind: TypeInt}}
}

func commonValueType(a, b Type) Type {
	a = typeDecay(a)
	b = typeDecay(b)
	if a.Kind == TypePtr || b.Kind == TypePtr {
		if a.Kind == TypePtr {
			return a
		}
		return b
	}
	if typeIsAggregate(a) || typeIsAggregate(b) {
		return a
	}
	if typeIsFloat(a) || typeIsFloat(b) {
		return typeUsualArith(a, b)
	}
	if typeIsInteger(a) && typeIsInteger(b) {
		return typeUsualArith(a, b)
	}
	if a.Kind == TypeVoid || b.Kind == TypeVoid {
		return Type{Kind: TypeVoid}
	}
	return a
}

func (l *fullLowerer) evalFloatLit(x *FloatLit) fvalue {
	if l.prog.FixedFloat {
		return fvalue{op: immOp(fixedFromFloat64(x.Val)), typ: x.Type}
	}
	bits := math.Float32bits(float32(x.Val))
	return fvalue{op: immOp(int32(bits)), typ: x.Type}
}

func (l *fullLowerer) evalExpr(e Expr) fvalue {
	switch x := e.(type) {
	case *IntLit:
		if x.Wide {
			u := x.Val64
			return fvalue{
				op:  immOp(int32(uint32(u))),
				hi:  immOp(int32(uint32(u >> 32))),
				typ: Type{Kind: TypeLongLong, Unsigned: x.U},
			}
		}
		return fvalue{op: immOp(x.Val), typ: Type{Kind: TypeInt, Unsigned: x.U}}
	case *CharLit:
		return fvalue{op: immOp(x.Val), typ: Type{Kind: TypeInt}}
	case *FloatLit:
		return l.evalFloatLit(x)
	case *StringLit:
		name := l.internString(x.Val)
		addr := l.emitDef(Instr{Op: OpAddrGlobal, SymName: name, Line: x.Line}, ptrTo(Type{Kind: TypeChar}))
		return fvalue{op: addr, typ: ptrTo(Type{Kind: TypeChar})}
	case *Ident:
		if loc := l.lookupLocal(x.Name); loc != nil {
			switch loc.kind {
			case flSSA:
				op := l.emitDef(Instr{Op: OpVarGet, Var: loc.varID, Line: x.Line}, loc.typ)
				return fvalue{op: op, typ: loc.typ}
			case flObj:
				return l.readLValue(flvalue{kind: flvMem, addr: loc.addr, typ: loc.typ}, x.Line)
			case flGlobal:
				return l.readLValue(flvalue{kind: flvMem, addr: loc.addr, typ: loc.typ}, x.Line)
			}
		}
		if gv := l.findGlobal(x.Name); gv != nil {
			addr := l.emitAddrGlobal(gv.Name, ptrTo(gv.Type), x.Line)
			return l.readLValue(flvalue{kind: flvMem, addr: addr, typ: gv.Type}, x.Line)
		}
		if v, ok := l.prog.Enums[x.Name]; ok {
			return fvalue{op: immOp(v), typ: Type{Kind: TypeInt}}
		}
		if _, ok := l.mod.Sigs[x.Name]; ok {
			return l.funcAddrValue(x.Name, x.Line)
		}
		l.errf(x.Line, "undefined identifier %q", x.Name)
	case *IndexExpr:
		if v, ok := l.tryLowerArgvIndex(x); ok {
			return v
		}
		addr, elem := l.lowerIndexAddr(x)
		return l.readLValue(flvalue{kind: flvMem, addr: addr, typ: elem}, x.Line)
	case *MemberExpr:
		lv := l.lowerMemberLValue(x)
		return l.readLValue(lv, x.Line)
	case *UnaryExpr:
		return l.evalUnaryFull(x)
	case *PostfixExpr:
		return l.evalIncDecFull(x.X, x.Op, true, x.Line)
	case *BinaryExpr:
		return l.evalBinaryFull(x)
	case *AssignExpr:
		return l.evalAssignFull(x)
	case *CondExpr:
		return l.evalCondFull(x)
	case *CallExpr:
		return l.evalCallFull(x)
	case *CastExpr:
		return l.evalCastFull(x)
	case *CompoundLit:
		return l.evalCompoundLit(x)
	case *SizeofExpr:
		var t Type
		if x.Type != nil {
			t = *x.Type
		} else {
			t = l.typeOfExpr(x.X)
		}
		layout := typeLayoutOrErr(t, x.Line)
		return fvalue{op: immOp(int32(layout.Size)), typ: Type{Kind: TypeInt, Unsigned: true}}
	case *AlignofExpr:
		var t Type
		if x.Type != nil {
			t = *x.Type
		} else {
			t = l.typeOfExpr(x.X)
		}
		return fvalue{op: immOp(int32(typeAlignOf(t))), typ: Type{Kind: TypeInt, Unsigned: true}}
	case *InitList:
		l.errf(x.Line, "initializer list used outside a declaration")
	}
	l.errf(exprLine(e), "unsupported expression in full C lowering")
	return fvalue{}
}

func (l *fullLowerer) evalCastFull(x *CastExpr) fvalue {
	if x.Type.Kind == TypeVoid {
		l.evalExpr(x.X)
		return fvalue{void: true, typ: x.Type}
	}
	v := l.evalExpr(x.X)
	if v.void {
		l.errf(x.Line, "void value in cast")
	}
	return l.convertToType(v, x.Type, x.Line)
}

func (l *fullLowerer) evalCompoundLit(x *CompoundLit) fvalue {
	typ := x.Type
	if typeIsAggregate(typ) {
		obj := l.newObject("<compound>", typ, x.Line)
		addr := l.emitDef(Instr{Op: OpAddrLocal, Var: obj, Line: x.Line}, ptrTo(typ))
		if !initFullyCovers(typ, x.Init) {
			l.emitMemset(addr, immOp(0), typeSize(typ), x.Line)
		}
		l.initObjectAt(addr, typ, x.Init, x.Line)
		return fvalue{op: addr, typ: typ, agg: true}
	}
	init := unwrapScalarInit(x.Init)
	v := l.evalExpr(init)
	if v.void {
		l.errf(x.Line, "void compound literal initializer")
	}
	return l.convertToType(v, typ, x.Line)
}

func (l *fullLowerer) evalUnaryFull(x *UnaryExpr) fvalue {
	switch x.Op {
	case TInc, TDec:
		return l.evalIncDecFull(x.X, x.Op, false, x.Line)
	case TAmp:
		if id, ok := x.X.(*Ident); ok && l.lookupLocal(id.Name) == nil && l.findGlobal(id.Name) == nil {
			if _, ok := l.mod.Sigs[id.Name]; ok {
				return l.funcAddrValue(id.Name, x.Line)
			}
		}
		lv := l.lowerLValue(x.X)
		if lv.kind != flvMem {
			l.errf(x.Line, "cannot take address of this expression")
		}
		addr := l.materializeAddr(lv, x.Line)
		return fvalue{op: addr, typ: ptrTo(lv.typ)}
	case TStar:
		p := l.evalExpr(x.X)
		if p.void {
			l.errf(x.Line, "void pointer dereference")
		}
		p = l.decayValue(p, x.Line)
		if !typeIsPtr(p.typ) {
			l.errf(x.Line, "indirection requires a pointer operand")
		}
		elem := typeElemOr(p.typ)
		if elem.Kind == TypeFunc {
			// Dereferencing a function pointer yields a function designator;
			// keep its pointer value and type so calls and decay work.
			return fvalue{op: p.op, typ: elem}
		}
		return l.readLValue(flvalue{kind: flvMem, addr: p.op, typ: elem}, x.Line)
	}
	v := l.evalExpr(x.X)
	if v.void {
		l.errf(x.Line, "void operand to unary operator")
	}
	v = l.decayValue(v, x.Line)
	if typeIsFloat(v.typ) {
		switch x.Op {
		case TPlus:
			return v
		case TMinus:
			if l.prog.FixedFloat {
				if v.op.Kind == OpndImm {
					return fvalue{op: immOp(-v.op.Imm), typ: v.typ}
				}
				op := l.emitDef(Instr{Op: OpSub, X: immOp(0), Y: v.op, Line: x.Line}, v.typ)
				return fvalue{op: op, typ: v.typ}
			}
			if v.op.Kind == OpndImm {
				return fvalue{op: immOp(int32(uint32(v.op.Imm) ^ 0x80000000)), typ: v.typ}
			}
			op := l.callFloatHelper("__rvc_sf_neg", []Operand{v.op}, v.typ, x.Line)
			return fvalue{op: op, typ: v.typ}
		case TBang:
			tv := l.truthy(v, x.Line)
			if tv.op.Kind == OpndImm {
				if tv.op.Imm == 0 {
					return fvalue{op: immOp(1), typ: Type{Kind: TypeInt}}
				}
				return fvalue{op: immOp(0), typ: Type{Kind: TypeInt}}
			}
			op := l.emitDef(Instr{Op: OpXor, X: tv.op, Y: immOp(1), Line: x.Line}, Type{Kind: TypeInt})
			return fvalue{op: op, typ: Type{Kind: TypeInt}}
		case TInc, TDec:
			return l.evalIncDecFull(x.X, x.Op, false, x.Line)
		}
		l.errf(x.Line, "operator requires an integer operand")
	}
	switch x.Op {
	case TPlus:
		if !typeIsInteger(v.typ) {
			l.errf(x.Line, "unary + requires an integer operand")
		}
		pt := typePromote(v.typ)
		v = l.convertToType(v, pt, x.Line)
		return fvalue{op: v.op, typ: pt}
	case TMinus:
		if !typeIsInteger(v.typ) && v.typ.Kind != TypeInt {
			l.errf(x.Line, "unary - requires an integer operand")
		}
		pt := typePromote(v.typ)
		if v.op.Kind == OpndImm {
			return fvalue{op: immOp(-v.op.Imm), typ: pt}
		}
		op := l.emitDef(Instr{Op: OpSub, X: immOp(0), Y: v.op, Line: x.Line}, pt)
		return fvalue{op: op, typ: pt}
	case TTilde:
		if !typeIsInteger(v.typ) {
			l.errf(x.Line, "unary ~ requires an integer operand")
		}
		pt := typePromote(v.typ)
		if v.op.Kind == OpndImm {
			return fvalue{op: immOp(^v.op.Imm), typ: pt}
		}
		op := l.emitDef(Instr{Op: OpXor, X: v.op, Y: immOp(-1), Line: x.Line}, pt)
		return fvalue{op: op, typ: pt}
	case TBang:
		if v.agg {
			l.errf(x.Line, "aggregate operand to !")
		}
		if v.op.Kind == OpndImm {
			if v.op.Imm == 0 {
				return fvalue{op: immOp(1), typ: Type{Kind: TypeInt}}
			}
			return fvalue{op: immOp(0), typ: Type{Kind: TypeInt}}
		}
		op := l.emitDef(Instr{Op: OpCmp, Cond: CmpEq, Unsigned: true, X: v.op, Y: immOp(0), Line: x.Line}, Type{Kind: TypeInt})
		return fvalue{op: op, typ: Type{Kind: TypeInt}}
	}
	l.errf(x.Line, "unsupported unary operator in full C lowering")
	return fvalue{}
}

func (l *fullLowerer) evalIncDecFull(target Expr, op TokKind, postfix bool, line int) fvalue {
	lv := l.lowerLValue(target)
	if typeIsAggregate(lv.typ) {
		l.errf(line, "increment/decrement of aggregate")
	}
	old := l.readLValue(lv, line)
	tok := TPlus
	if op == TDec {
		tok = TMinus
	}
	nv := l.emitBinaryFull(tok, old, fvalue{op: immOp(1), typ: Type{Kind: TypeInt}}, line)
	stored := l.writeLValue(lv, nv, line)
	if postfix {
		return old
	}
	return stored
}

func (l *fullLowerer) lowerIfValue(cond fvalue, thenB, elseB int, line int) {
	l.emitTerm(Instr{Op: OpBrCond, X: cond.op, Then: thenB, Else: elseB, Line: line})
}

func (l *fullLowerer) evalCondFull(x *CondExpr) fvalue {
	tThen := l.typeOfExpr(x.Then)
	tElse := l.typeOfExpr(x.Else)
	rt := commonValueType(tThen, tElse)
	if rt.Kind == TypeVoid {
		if tThen.Kind != TypeVoid || tElse.Kind != TypeVoid {
			l.errf(x.Line, "void/non-void mismatch in ?:")
		}
		thenB := l.newBlock()
		elseB := l.newBlock()
		endB := l.newBlock()
		l.lowerBranchCond(x.Cond, thenB, elseB)
		l.cur = thenB
		tv := l.evalExpr(x.Then)
		if !tv.void {
			l.errf(x.Line, "void branch in ?: expected")
		}
		l.emitTerm(Instr{Op: OpJmp, Then: endB, Line: x.Line})
		l.cur = elseB
		ev := l.evalExpr(x.Else)
		if !ev.void {
			l.errf(x.Line, "void branch in ?: expected")
		}
		l.emitTerm(Instr{Op: OpJmp, Then: endB, Line: x.Line})
		l.cur = endB
		return fvalue{void: true, typ: Type{Kind: TypeVoid}}
	}
	aggResult := typeIsAggregate(rt)
	// Anonymous results use ordinary SSA variables; pruned SSA construction
	// only inserts phis at the expression's join block, not at loop headers.
	useMem := aggResult
	resVar := -1
	var resAddr Operand
	if useMem {
		obj := l.newObject("<cond>", rt, x.Line)
		resAddr = l.emitDef(Instr{Op: OpAddrLocal, Var: obj, Line: x.Line}, ptrTo(rt))
	} else {
		resVar = l.fn.newVar("<cond>", rt)
	}
	thenB := l.newBlock()
	elseB := l.newBlock()
	endB := l.newBlock()
	l.lowerBranchCond(x.Cond, thenB, elseB)

	l.cur = thenB
	tv := l.evalExpr(x.Then)
	if tv.void {
		l.errf(x.Line, "void branch in ?:")
	}
	if aggResult {
		if !tv.agg {
			l.errf(x.Line, "aggregate branch in ?: expected")
		}
		l.emitAggregateCopy(resAddr, tv.op, rt, x.Line)
	} else {
		tv = l.convertToType(tv, rt, x.Line)
		if useMem {
			l.emitStoreAt(resAddr, 0, rt, tv.op, x.Line)
		} else {
			l.emit(Instr{Op: OpVarSet, Var: resVar, X: tv.op, Line: x.Line})
		}
	}
	l.emitTerm(Instr{Op: OpJmp, Then: endB, Line: x.Line})

	l.cur = elseB
	ev := l.evalExpr(x.Else)
	if ev.void {
		l.errf(x.Line, "void branch in ?:")
	}
	if aggResult {
		if !ev.agg {
			l.errf(x.Line, "aggregate branch in ?: expected")
		}
		l.emitAggregateCopy(resAddr, ev.op, rt, x.Line)
	} else {
		ev = l.convertToType(ev, rt, x.Line)
		if useMem {
			l.emitStoreAt(resAddr, 0, rt, ev.op, x.Line)
		} else {
			l.emit(Instr{Op: OpVarSet, Var: resVar, X: ev.op, Line: x.Line})
		}
	}
	l.emitTerm(Instr{Op: OpJmp, Then: endB, Line: x.Line})

	l.cur = endB
	if useMem {
		if aggResult {
			return fvalue{op: resAddr, typ: rt, agg: true}
		}
		op := l.emitLoadAt(resAddr, 0, rt, x.Line)
		return fvalue{op: op, typ: rt}
	}
	op := l.emitDef(Instr{Op: OpVarGet, Var: resVar, Line: x.Line}, rt)
	return fvalue{op: op, typ: rt}
}

func (l *fullLowerer) evalLogicalFull(x *BinaryExpr, isAnd bool) fvalue {
	rt := Type{Kind: TypeInt}
	useMem := false
	resVar := -1
	var resAddr Operand
	if useMem {
		obj := l.newObject("<logic>", rt, x.Line)
		resAddr = l.emitDef(Instr{Op: OpAddrLocal, Var: obj, Line: x.Line}, ptrTo(rt))
	} else {
		resVar = l.fn.newVar("<logic>", rt)
	}
	lhs := l.evalExpr(x.X)
	if lhs.void {
		l.errf(x.Line, "void operand to logical operator")
	}
	lhs = l.decayValue(lhs, x.Line)
	if lhs.agg {
		l.errf(x.Line, "aggregate operand to logical operator")
	}
	if typeIsFloat(lhs.typ) {
		lhs = l.truthy(lhs, x.Line)
	}
	rhsB := l.newBlock()
	shortB := l.newBlock()
	endB := l.newBlock()
	if isAnd {
		l.emitTerm(Instr{Op: OpBrCond, X: lhs.op, Then: rhsB, Else: shortB, Line: x.Line})
	} else {
		l.emitTerm(Instr{Op: OpBrCond, X: lhs.op, Then: shortB, Else: rhsB, Line: x.Line})
	}
	l.cur = shortB
	sv := int32(0)
	if !isAnd {
		sv = 1
	}
	if useMem {
		l.emitStoreAt(resAddr, 0, rt, immOp(sv), x.Line)
	} else {
		l.emit(Instr{Op: OpVarSet, Var: resVar, X: immOp(sv), Line: x.Line})
	}
	l.emitTerm(Instr{Op: OpJmp, Then: endB, Line: x.Line})

	l.cur = rhsB
	rhs := l.evalExpr(x.Y)
	if rhs.void {
		l.errf(x.Line, "void operand to logical operator")
	}
	rhs = l.decayValue(rhs, x.Line)
	if rhs.agg {
		l.errf(x.Line, "aggregate operand to logical operator")
	}
	tv := l.truthy(rhs, x.Line)
	if useMem {
		l.emitStoreAt(resAddr, 0, rt, tv.op, x.Line)
	} else {
		l.emit(Instr{Op: OpVarSet, Var: resVar, X: tv.op, Line: x.Line})
	}
	l.emitTerm(Instr{Op: OpJmp, Then: endB, Line: x.Line})

	l.cur = endB
	if useMem {
		op := l.emitLoadAt(resAddr, 0, rt, x.Line)
		return fvalue{op: op, typ: rt}
	}
	op := l.emitDef(Instr{Op: OpVarGet, Var: resVar, Line: x.Line}, rt)
	return fvalue{op: op, typ: rt}
}

func (l *fullLowerer) evalBinaryFull(x *BinaryExpr) fvalue {
	switch x.Op {
	case TAndAnd:
		return l.evalLogicalFull(x, true)
	case TOrOr:
		return l.evalLogicalFull(x, false)
	case TComma:
		l.evalExpr(x.X)
		return l.evalExpr(x.Y)
	}
	lhs := l.evalExpr(x.X)
	if lhs.void {
		l.errf(x.Line, "void left operand")
	}
	rhs := l.evalExpr(x.Y)
	if rhs.void {
		l.errf(x.Line, "void right operand")
	}
	return l.emitBinaryFull(x.Op, lhs, rhs, x.Line)
}

func (l *fullLowerer) scaleIndex(idx fvalue, size int, line int) Operand {
	if size == 1 {
		return idx.op
	}
	if idx.op.Kind == OpndImm {
		return immOp(idx.op.Imm * int32(size))
	}
	if size > 0 && (size&(size-1)) == 0 {
		k := 0
		for (1 << uint(k)) < size {
			k++
		}
		return l.emitDef(Instr{Op: OpShl, X: idx.op, Y: immOp(int32(k)), Line: line}, idx.typ)
	}
	return l.emitDef(Instr{Op: OpMul, X: idx.op, Y: immOp(int32(size)), Line: line}, idx.typ)
}

func (l *fullLowerer) ptrAddInt(ptr fvalue, idx fvalue, line int) fvalue {
	elem := typeElemOr(ptr.typ)
	size := typeSize(elem)
	if size <= 0 {
		l.errf(line, "cannot do pointer arithmetic on pointer to incomplete type")
	}
	scaled := l.scaleIndex(idx, size, line)
	res := l.emitDef(Instr{Op: OpAdd, X: ptr.op, Y: scaled, Line: line}, ptr.typ)
	return fvalue{op: res, typ: ptr.typ}
}

func (l *fullLowerer) ptrSubInt(ptr fvalue, idx fvalue, line int) fvalue {
	elem := typeElemOr(ptr.typ)
	size := typeSize(elem)
	if size <= 0 {
		l.errf(line, "cannot do pointer arithmetic on pointer to incomplete type")
	}
	scaled := l.scaleIndex(idx, size, line)
	res := l.emitDef(Instr{Op: OpSub, X: ptr.op, Y: scaled, Line: line}, ptr.typ)
	return fvalue{op: res, typ: ptr.typ}
}

func (l *fullLowerer) ptrDiff(a, b fvalue, line int) fvalue {
	diff := l.emitDef(Instr{Op: OpSub, X: a.op, Y: b.op, Line: line}, Type{Kind: TypeInt})
	size := typeSize(typeElemOr(a.typ))
	if size > 1 {
		diff = l.emitDef(Instr{Op: OpDiv, X: diff, Y: immOp(int32(size)), Line: line}, Type{Kind: TypeInt})
	}
	return fvalue{op: diff, typ: Type{Kind: TypeInt}}
}

func (l *fullLowerer) cmp32(cond CmpCond, unsigned bool, x, y Operand, line int) Operand {
	return l.emitDef(Instr{Op: OpCmp, Cond: cond, Unsigned: unsigned, X: x, Y: y, Line: line}, Type{Kind: TypeInt})
}

func (l *fullLowerer) boolNot(v Operand, line int) Operand {
	return l.emitDef(Instr{Op: OpXor, X: v, Y: immOp(1), Line: line}, Type{Kind: TypeInt})
}

func (l *fullLowerer) add64(a, b fvalue, sub bool, line int) fvalue {
	ut := Type{Kind: TypeInt, Unsigned: true}
	if !sub {
		lo := l.emitDef(Instr{Op: OpAdd, X: a.op, Y: b.op, Line: line}, ut)
		carry := l.cmp32(CmpLt, true, lo, a.op, line)
		hi := l.emitDef(Instr{Op: OpAdd, X: a.hi, Y: b.hi, Line: line}, ut)
		hi = l.emitDef(Instr{Op: OpAdd, X: hi, Y: carry, Line: line}, ut)
		return fvalue{op: lo, hi: hi, typ: a.typ}
	}
	lo := l.emitDef(Instr{Op: OpSub, X: a.op, Y: b.op, Line: line}, ut)
	borrow := l.cmp32(CmpLt, true, a.op, b.op, line)
	hi := l.emitDef(Instr{Op: OpSub, X: a.hi, Y: b.hi, Line: line}, ut)
	hi = l.emitDef(Instr{Op: OpSub, X: hi, Y: borrow, Line: line}, ut)
	return fvalue{op: lo, hi: hi, typ: a.typ}
}

// mul64Wide32 lowers a 64-bit multiply on RV32 using the M extension's
// mul/mulhu for the 32x32 products, then summing the cross terms modulo 2^32.
func (l *fullLowerer) mul64Wide32(a, b fvalue, typ Type, line int) fvalue {
	ut := Type{Kind: TypeInt, Unsigned: true}
	bit := func(op OpKind, x, y Operand) Operand {
		return l.emitDef(Instr{Op: op, X: x, Y: y, Line: line}, ut)
	}
	lo := bit(OpMul, a.op, b.op)
	hi := bit(OpMulHigh, a.op, b.op)
	if b.hi.Kind != OpndImm || b.hi.Imm != 0 {
		hi = bit(OpAdd, hi, bit(OpMul, a.op, b.hi))
	}
	if a.hi.Kind != OpndImm || a.hi.Imm != 0 {
		hi = bit(OpAdd, hi, bit(OpMul, a.hi, b.op))
	}
	return fvalue{op: lo, hi: hi, typ: typ}
}

func (l *fullLowerer) mul64Const(a fvalue, m uint32, typ Type, line int) fvalue {
	if l.prog.RV32 {
		return l.mul64Wide32(a, fvalue{op: immOp(int32(m)), hi: immOp(0), typ: typ}, typ, line)
	}
	ut := Type{Kind: TypeInt, Unsigned: true}
	res := fvalue{op: immOp(0), hi: immOp(0), typ: typ}
	shift := a
	bits := m
	for bits != 0 {
		if bits&1 != 0 {
			res = l.add64(res, shift, false, line)
		}
		bits >>= 1
		if bits == 0 {
			break
		}
		lo := l.emitDef(Instr{Op: OpShl, X: shift.op, Y: immOp(1), Line: line}, ut)
		carry := l.emitDef(Instr{Op: OpShr, X: shift.op, Y: immOp(31), Line: line}, ut)
		hi := l.emitDef(Instr{Op: OpShl, X: shift.hi, Y: immOp(1), Line: line}, ut)
		hi = l.emitDef(Instr{Op: OpOr, X: hi, Y: carry, Line: line}, ut)
		shift = fvalue{op: lo, hi: hi, typ: typ}
	}
	return res
}

func (l *fullLowerer) mul64Var(a, b fvalue, rt Type, line int) fvalue {
	if l.prog.RV32 {
		return l.mul64Wide32(a, b, rt, line)
	}
	ut := Type{Kind: TypeInt, Unsigned: true}
	mask := immOp(0xffff)
	bit := func(op OpKind, x, y Operand) Operand {
		return l.emitDef(Instr{Op: op, X: x, Y: y, Line: line}, ut)
	}
	mul32wide := func(x, y Operand) (Operand, Operand) {
		xl, xh := bit(OpAnd, x, mask), bit(OpShr, x, immOp(16))
		yl, yh := bit(OpAnd, y, mask), bit(OpShr, y, immOp(16))
		ll := bit(OpMul, xl, yl)
		lh := bit(OpMul, xl, yh)
		hl := bit(OpMul, xh, yl)
		hh := bit(OpMul, xh, yh)
		llh := bit(OpShr, ll, immOp(16))
		lhl := bit(OpAnd, lh, mask)
		hll := bit(OpAnd, hl, mask)
		mid := bit(OpAdd, bit(OpAdd, llh, lhl), hll)
		lo := bit(OpOr, bit(OpShl, mid, immOp(16)), bit(OpAnd, ll, mask))
		hi := bit(OpAdd, hh, bit(OpAdd, bit(OpShr, lh, immOp(16)), bit(OpShr, hl, immOp(16))))
		hi = bit(OpAdd, hi, bit(OpShr, mid, immOp(16)))
		return lo, hi
	}
	p0lo, p0hi := mul32wide(a.op, b.op)
	p1lo, _ := mul32wide(a.op, b.hi)
	p2lo, _ := mul32wide(a.hi, b.op)
	hi := bit(OpAdd, bit(OpAdd, p0hi, p1lo), p2lo)
	return fvalue{op: p0lo, hi: hi, typ: rt}
}

func (l *fullLowerer) compare64Values(op TokKind, a, b fvalue, unsigned bool, line int) fvalue {
	eqHi := l.cmp32(CmpEq, false, a.hi, b.hi, line)
	eqLo := l.cmp32(CmpEq, false, a.op, b.op, line)
	eq := l.emitDef(Instr{Op: OpAnd, X: eqHi, Y: eqLo, Line: line}, Type{Kind: TypeInt})
	ltHi := l.cmp32(CmpLt, unsigned, a.hi, b.hi, line)
	ltLo := l.cmp32(CmpLt, true, a.op, b.op, line)
	eqHiLtLo := l.emitDef(Instr{Op: OpAnd, X: eqHi, Y: ltLo, Line: line}, Type{Kind: TypeInt})
	lt := l.emitDef(Instr{Op: OpOr, X: ltHi, Y: eqHiLtLo, Line: line}, Type{Kind: TypeInt})
	var res Operand
	switch compareCond(op) {
	case CmpEq:
		res = eq
	case CmpNe:
		res = l.boolNot(eq, line)
	case CmpLt:
		res = lt
	case CmpLe:
		res = l.emitDef(Instr{Op: OpOr, X: lt, Y: eq, Line: line}, Type{Kind: TypeInt})
	case CmpGt:
		le := l.emitDef(Instr{Op: OpOr, X: lt, Y: eq, Line: line}, Type{Kind: TypeInt})
		res = l.boolNot(le, line)
	case CmpGe:
		res = l.boolNot(lt, line)
	}
	return fvalue{op: res, typ: Type{Kind: TypeInt}}
}

func (l *fullLowerer) callInt64ShiftHelper(name string, value fvalue, shift Operand, line int) fvalue {
	ll := Type{Kind: TypeLongLong}
	retObj := l.newObject("<i64ret>", ll, line)
	retAddr := l.emitDef(Instr{Op: OpAddrLocal, Var: retObj, Line: line}, ptrTo(ll))
	argObj := l.newObject("<i64arg>", ll, line)
	argAddr := l.emitDef(Instr{Op: OpAddrLocal, Var: argObj, Line: line}, ptrTo(ll))
	l.storeScalarValue(argAddr, 0, ll, value, line)
	l.emit(Instr{Op: OpCall, Dst: -1, FuncName: name, Args: []Operand{retAddr, argAddr, shift}, Line: line})
	ut := Type{Kind: TypeInt, Unsigned: true}
	lo := l.emitDef(Instr{Op: OpLoad, X: retAddr, Offset: 0, Width: 4, Unsigned: true, Line: line}, ut)
	hi := l.emitDef(Instr{Op: OpLoad, X: retAddr, Offset: 4, Width: 4, Unsigned: true, Line: line}, ut)
	return fvalue{op: lo, hi: hi, typ: ll}
}

func (l *fullLowerer) callInt64BinaryHelper(name string, x, y fvalue, line int) fvalue {
	ll := Type{Kind: TypeLongLong}
	retObj := l.newObject("<i64ret>", ll, line)
	retAddr := l.emitDef(Instr{Op: OpAddrLocal, Var: retObj, Line: line}, ptrTo(ll))
	x = l.convertToType(x, ll, line)
	y = l.convertToType(y, ll, line)
	argA := l.newObject("<i64a>", ll, line)
	addrA := l.emitDef(Instr{Op: OpAddrLocal, Var: argA, Line: line}, ptrTo(ll))
	l.storeScalarValue(addrA, 0, ll, x, line)
	argB := l.newObject("<i64b>", ll, line)
	addrB := l.emitDef(Instr{Op: OpAddrLocal, Var: argB, Line: line}, ptrTo(ll))
	l.storeScalarValue(addrB, 0, ll, y, line)
	l.emit(Instr{Op: OpCall, Dst: -1, FuncName: name, Args: []Operand{retAddr, addrA, addrB}, Line: line})
	ut := Type{Kind: TypeInt, Unsigned: true}
	lo := l.emitDef(Instr{Op: OpLoad, X: retAddr, Offset: 0, Width: 4, Unsigned: true, Line: line}, ut)
	hi := l.emitDef(Instr{Op: OpLoad, X: retAddr, Offset: 4, Width: 4, Unsigned: true, Line: line}, ut)
	return fvalue{op: lo, hi: hi, typ: ll}
}

func (l *fullLowerer) emitBinaryFull(op TokKind, x, y fvalue, line int) fvalue {
	x = l.decayValue(x, line)
	y = l.decayValue(y, line)
	if x.void || y.void {
		l.errf(line, "void operand to binary operator")
	}
	if x.agg || y.agg {
		l.errf(line, "aggregate operand to binary operator")
	}
	if typeIsFloat(x.typ) || typeIsFloat(y.typ) {
		if l.prog.FixedFloat {
			rt := typeUsualArith(x.typ, y.typ)
			a := l.convertToType(x, rt, line)
			b := l.convertToType(y, rt, line)
			if isCompareTok(op) {
				dst := l.emitDef(Instr{Op: OpCmp, Cond: compareCond(op), Unsigned: false, X: a.op, Y: b.op, Line: line}, Type{Kind: TypeInt})
				return fvalue{op: dst, typ: Type{Kind: TypeInt}}
			}
			switch op {
			case TPlus:
				res := l.emitDef(Instr{Op: OpAdd, X: a.op, Y: b.op, Line: line}, rt)
				return fvalue{op: res, typ: rt}
			case TMinus:
				res := l.emitDef(Instr{Op: OpSub, X: a.op, Y: b.op, Line: line}, rt)
				return fvalue{op: res, typ: rt}
			case TStar:
				res := l.emitDef(Instr{Op: OpFMul, X: a.op, Y: b.op, Line: line}, rt)
				return fvalue{op: res, typ: rt}
			case TSlash:
				res := l.emitDef(Instr{Op: OpFDiv, X: a.op, Y: b.op, Line: line}, rt)
				return fvalue{op: res, typ: rt}
			default:
				l.errf(line, "operator requires integer operands")
			}
		}
		if isCompareTok(op) {
			rt := typeUsualArith(x.typ, y.typ)
			a := l.convertToType(x, rt, line)
			b := l.convertToType(y, rt, line)
			helper := ""
			switch compareCond(op) {
			case CmpEq:
				helper = "__rvc_sf_eq"
			case CmpNe:
				helper = "__rvc_sf_ne"
			case CmpLt:
				helper = "__rvc_sf_lt"
			case CmpLe:
				helper = "__rvc_sf_le"
			case CmpGt:
				helper = "__rvc_sf_gt"
			case CmpGe:
				helper = "__rvc_sf_ge"
			}
			res := l.callFloatHelper(helper, []Operand{a.op, b.op}, Type{Kind: TypeInt}, line)
			return fvalue{op: res, typ: Type{Kind: TypeInt}}
		}
		rt := typeUsualArith(x.typ, y.typ)
		a := l.convertToType(x, rt, line)
		b := l.convertToType(y, rt, line)
		helper := ""
		switch op {
		case TPlus:
			helper = "__rvc_sf_add"
		case TMinus:
			helper = "__rvc_sf_sub"
		case TStar:
			helper = "__rvc_sf_mul"
		case TSlash:
			helper = "__rvc_sf_div"
		default:
			l.errf(line, "operator requires integer operands")
		}
		res := l.callFloatHelper(helper, []Operand{a.op, b.op}, rt, line)
		return fvalue{op: res, typ: rt}
	}
	if x.typ.Kind == TypeLongLong || y.typ.Kind == TypeLongLong {
		if isCompareTok(op) {
			rt := Type{Kind: TypeLongLong, Unsigned: x.typ.Unsigned || y.typ.Unsigned}
			a := l.convertToType(x, rt, line)
			b := l.convertToType(y, rt, line)
			return l.compare64Values(op, a, b, rt.Unsigned, line)
		}
		rt := Type{Kind: TypeLongLong, Unsigned: x.typ.Unsigned || y.typ.Unsigned}
		a := l.convertToType(x, rt, line)
		b := l.convertToType(y, rt, line)
		ut := Type{Kind: TypeInt, Unsigned: true}
		switch op {
		case TPlus:
			return l.add64(a, b, false, line)
		case TMinus:
			return l.add64(a, b, true, line)
		case TStar:
			if b.hi.Kind == OpndImm && b.hi.Imm == 0 && b.op.Kind == OpndImm && b.op.Imm >= 0 {
				return l.mul64Const(a, uint32(b.op.Imm), rt, line)
			}
			if a.hi.Kind == OpndImm && a.hi.Imm == 0 && a.op.Kind == OpndImm && a.op.Imm >= 0 {
				return l.mul64Const(b, uint32(a.op.Imm), rt, line)
			}
			return l.mul64Var(a, b, rt, line)
		case TSlash:
			helper := "__divdi3"
			if rt.Unsigned {
				helper = "__udivdi3"
			}
			return l.callInt64BinaryHelper(helper, a, b, line)
		case TPercent:
			helper := "__moddi3"
			if rt.Unsigned {
				helper = "__umoddi3"
			}
			return l.callInt64BinaryHelper(helper, a, b, line)
		case TAmp, TPipe, TCaret:
			irOp := OpAnd
			if op == TPipe {
				irOp = OpOr
			} else if op == TCaret {
				irOp = OpXor
			}
			lo := l.emitDef(Instr{Op: irOp, X: a.op, Y: b.op, Line: line}, ut)
			hi := l.emitDef(Instr{Op: irOp, X: a.hi, Y: b.hi, Line: line}, ut)
			return fvalue{op: lo, hi: hi, typ: rt}
		case TShl:
			sh := l.convertToType(y, Type{Kind: TypeInt}, line)
			return l.callInt64ShiftHelper("__ashldi3", a, sh.op, line)
		case TShr:
			sh := l.convertToType(y, Type{Kind: TypeInt}, line)
			helper := "__ashrdi3"
			if rt.Unsigned {
				helper = "__lshrdi3"
			}
			return l.callInt64ShiftHelper(helper, a, sh.op, line)
		}
		l.errf(line, "unsupported 64-bit binary operator")
	}
	switch op {
	case TPlus:
		if typeIsPtr(x.typ) && typeIsInteger(y.typ) {
			return l.ptrAddInt(x, y, line)
		}
		if typeIsInteger(x.typ) && typeIsPtr(y.typ) {
			return l.ptrAddInt(y, x, line)
		}
	case TMinus:
		if typeIsPtr(x.typ) && typeIsInteger(y.typ) {
			return l.ptrSubInt(x, y, line)
		}
		if typeIsPtr(x.typ) && typeIsPtr(y.typ) {
			return l.ptrDiff(x, y, line)
		}
	}
	if isCompareTok(op) {
		if (typeIsPtr(x.typ) && !(typeIsPtr(y.typ) || typeIsInteger(y.typ))) ||
			(typeIsPtr(y.typ) && !(typeIsPtr(x.typ) || typeIsInteger(x.typ))) {
			l.errf(line, "invalid pointer comparison")
		}
		unsigned := true
		if !typeIsPtr(x.typ) && !typeIsPtr(y.typ) {
			if !typeIsInteger(x.typ) || !typeIsInteger(y.typ) {
				l.errf(line, "comparison requires scalar operands")
			}
			rt := typeUsualArith(x.typ, y.typ)
			unsigned = rt.Unsigned
		}
		cond := compareCond(op)
		dst := l.emitDef(Instr{Op: OpCmp, Cond: cond, Unsigned: unsigned, X: x.op, Y: y.op, Line: line}, Type{Kind: TypeInt})
		return fvalue{op: dst, typ: Type{Kind: TypeInt}}
	}
	if op == TShl || op == TShr {
		if !typeIsInteger(x.typ) || !typeIsInteger(y.typ) {
			l.errf(line, "shift requires integer operands")
		}
		rt := typePromote(x.typ)
		if rt.Kind != TypeInt && rt.Kind != TypeLong {
			rt = Type{Kind: TypeInt, Unsigned: rt.Unsigned}
		}
		var irop OpKind
		if op == TShl {
			irop = OpShl
		} else if rt.Unsigned {
			irop = OpShr
		} else {
			irop = OpAshr
		}
		res := l.emitDef(Instr{Op: irop, X: x.op, Y: y.op, Unsigned: rt.Unsigned, Line: line}, rt)
		return fvalue{op: res, typ: rt}
	}
	if !typeIsInteger(x.typ) || !typeIsInteger(y.typ) {
		l.errf(line, "operator requires integer operands")
	}
	rt := typeUsualArith(x.typ, y.typ)
	irOp, opUnsigned := mapBinaryToIR(op, rt.Unsigned)
	if irOp == 0 {
		l.errf(line, "unsupported binary operator in full C lowering")
	}
	res := l.emitDef(Instr{Op: irOp, X: x.op, Y: y.op, Unsigned: opUnsigned, Line: line}, rt)
	return fvalue{op: res, typ: rt}
}

func sameAggregateShape(a, b Type) bool {
	if a.Kind != b.Kind || a.Tag != b.Tag || typeSize(a) != typeSize(b) {
		return false
	}
	if len(a.Fields) != len(b.Fields) {
		return false
	}
	for i := range a.Fields {
		if a.Fields[i].Name != b.Fields[i].Name {
			return false
		}
	}
	return true
}

func (l *fullLowerer) evalAssignFull(x *AssignExpr) fvalue {
	lv := l.lowerLValue(x.L)
	if x.Op == TAssign {
		// Assigning a struct/union compound literal directly into the target
		// avoids materializing a stack temporary and copying it word by word.
		if cl, ok := x.R.(*CompoundLit); ok && (lv.typ.Kind == TypeStruct || lv.typ.Kind == TypeUnion) &&
			(cl.Type.Kind == TypeStruct || cl.Type.Kind == TypeUnion) && sameAggregateShape(lv.typ, cl.Type) {
			if il, ok := cl.Init.(*InitList); ok {
				dst := l.materializeAddr(lv, x.Line)
				l.emitMemset(dst, immOp(0), typeSize(lv.typ), x.Line)
				l.emitInitPlan(dst, lv.typ, il, x.Line)
				return fvalue{op: dst, typ: lv.typ, agg: true}
			}
		}
		rhs := l.evalExpr(x.R)
		if rhs.void {
			l.errf(x.Line, "void value assigned")
		}
		return l.writeLValue(lv, rhs, x.Line)
	}
	binOp := TokKind(0)
	switch x.Op {
	case TPlusAssign:
		binOp = TPlus
	case TMinusAssign:
		binOp = TMinus
	case TStarAssign:
		binOp = TStar
	case TSlashAssign:
		binOp = TSlash
	case TPercentAssign:
		binOp = TPercent
	case TAndAssign:
		binOp = TAmp
	case TOrAssign:
		binOp = TPipe
	case TXorAssign:
		binOp = TCaret
	case TShlAssign:
		binOp = TShl
	case TShrAssign:
		binOp = TShr
	default:
		l.errf(x.Line, "unsupported assignment operator")
	}
	if typeIsAggregate(lv.typ) {
		l.errf(x.Line, "compound assignment to aggregate")
	}
	old := l.readLValue(lv, x.Line)
	rhs := l.evalExpr(x.R)
	if rhs.void {
		l.errf(x.Line, "void value in compound assignment")
	}
	nv := l.emitBinaryFull(binOp, old, rhs, x.Line)
	return l.writeLValue(lv, nv, x.Line)
}

func (l *fullLowerer) evalCallFull(x *CallExpr) fvalue {
	directName := ""
	if x.Callee != nil {
		if id, ok := x.Callee.(*Ident); ok && l.lookupLocal(id.Name) == nil && l.findGlobal(id.Name) == nil {
			if _, ok := l.mod.Sigs[id.Name]; ok {
				directName = id.Name
			}
		}
	} else if x.Name != "" && l.lookupLocal(x.Name) == nil && l.findGlobal(x.Name) == nil {
		if _, ok := l.mod.Sigs[x.Name]; ok {
			directName = x.Name
		}
	}
	builtin := ""
	if x.Callee != nil {
		if id, ok := x.Callee.(*Ident); ok {
			builtin = id.Name
		}
	} else {
		builtin = x.Name
	}
	if builtin == "__builtin_unreachable" || builtin == "__builtin_trap" {
		return fvalue{void: true, typ: Type{Kind: TypeVoid}}
	}
	if builtin == "__builtin_va_start" {
		if l.vaSaveVar < 0 {
			l.errf(x.Line, "va_start used outside a variadic function")
		}
		if l.prog.FixedFloat {
			l.errf(x.Line, "variadic functions are not supported for RIR8")
		}
		if len(x.Args) != 2 {
			l.errf(x.Line, "va_start expects 2 arguments")
		}
		lv := l.lowerLValue(x.Args[0])
		base := l.emitDef(Instr{Op: OpAddrLocal, Var: l.vaSaveVar, Line: x.Line}, ptrTo(Type{Kind: TypeChar}))
		off := int32(len(l.fn.Params) * 4)
		ptr := l.addImm(base, off, ptrTo(Type{Kind: TypeChar}), x.Line)
		l.writeLValue(lv, fvalue{op: ptr, typ: ptrTo(Type{Kind: TypeChar})}, x.Line)
		return fvalue{void: true, typ: Type{Kind: TypeVoid}}
	}
	if builtin == "__builtin_va_end" {
		if len(x.Args) != 1 {
			l.errf(x.Line, "va_end expects 1 argument")
		}
		return fvalue{void: true, typ: Type{Kind: TypeVoid}}
	}
	if builtin == "__builtin_va_copy" {
		if len(x.Args) != 2 {
			l.errf(x.Line, "va_copy expects 2 arguments")
		}
		dst := l.lowerLValue(x.Args[0])
		src := l.evalExpr(x.Args[1])
		if src.void {
			l.errf(x.Line, "void value in va_copy")
		}
		l.writeLValue(dst, src, x.Line)
		return fvalue{void: true, typ: Type{Kind: TypeVoid}}
	}
	if builtin == "__builtin_va_arg" {
		if l.prog.FixedFloat {
			l.errf(x.Line, "variadic functions are not supported for RIR8")
		}
		if len(x.Args) != 1 || x.TypeArg == nil {
			l.errf(x.Line, "va_arg expects (ap, type)")
		}
		lv := l.lowerLValue(x.Args[0])
		ap := l.readLValue(lv, x.Line)
		if ap.void || !typeIsPtr(ap.typ) {
			l.errf(x.Line, "va_arg first argument must be a va_list")
		}
		valTy := *x.TypeArg
		sz := typeSize(valTy)
		if sz != 1 && sz != 2 && sz != 4 {
			l.errf(x.Line, "va_arg type %s is not supported yet", valTy.String())
		}
		zeroExt := typeIsUnsigned(valTy) || valTy.Kind == TypePtr || typeIsFloat(valTy)
		val := l.emitDef(Instr{Op: OpLoad, X: ap.op, Offset: 0, Width: sz, Unsigned: zeroExt, Line: x.Line}, valTy)
		step := int32(4)
		next := l.addImm(ap.op, step, ap.typ, x.Line)
		l.writeLValue(lv, fvalue{op: next, typ: ap.typ}, x.Line)
		return fvalue{op: val, typ: valTy}
	}
	if fv, ok := l.tryLowerZbbBuiltin(builtin, x); ok {
		return fv
	}
	if fv, ok := l.tryLowerCSCBuiltin(x, x.Line); ok {
		return fv
	}
	var sig FuncSig
	var target fvalue
	indirect := false
	if directName != "" {
		sig = l.mod.Sigs[directName]
	} else if x.Callee != nil {
		target = l.evalExpr(x.Callee)
		if target.void {
			l.errf(x.Line, "void callee")
		}
		target = l.decayValue(target, x.Line)
		var ok bool
		sig, ok = funcSigFromType(target.typ)
		if !ok {
			l.errf(x.Line, "called object is not a function or function pointer")
		}
		indirect = true
	} else {
		l.errf(x.Line, "call to undeclared function %q", x.Name)
	}
	callDesc := directName
	if callDesc == "" {
		callDesc = "function pointer"
	}
	if sig.HasProto && !sig.Variadic && len(x.Args) != len(sig.Params) {
		l.errf(x.Line, "function %q expects %d arguments, got %d", callDesc, len(sig.Params), len(x.Args))
	}
	if sig.HasProto && sig.Variadic && len(x.Args) < len(sig.Params) {
		l.errf(x.Line, "function %q expects at least %d arguments, got %d", callDesc, len(sig.Params), len(x.Args))
	}
	args := make([]Operand, 0, len(x.Args)+1)
	retAgg := sig.Ret.Kind == TypeStruct || sig.Ret.Kind == TypeUnion
	retLong := sig.Ret.Kind == TypeLongLong
	var retAddr Operand
	if retAgg || retLong {
		obj := l.newObject("<ret>", sig.Ret, x.Line)
		retAddr = l.emitDef(Instr{Op: OpAddrLocal, Var: obj, Line: x.Line}, ptrTo(sig.Ret))
		args = append(args, retAddr)
	}
	for i, a := range x.Args {
		v := l.evalExpr(a)
		if v.void {
			l.errf(x.Line, "void argument to %q", callDesc)
		}
		var pt Type
		if sig.HasProto && i < len(sig.Params) {
			pt = sig.Params[i]
		} else {
			// Default argument promotions (also used for old-style calls
			// through a declaration without a prototype and variadic args).
			if v.typ.Kind == TypeFloat {
				pt = Type{Kind: TypeDouble}
			} else {
				pt = typePromote(v.typ)
			}
			if typeIsPtr(v.typ) || typeIsArray(v.typ) || v.typ.Kind == TypeFunc {
				pt = typeDecay(v.typ)
			}
		}
		if pt.Kind == TypeStruct || pt.Kind == TypeUnion || pt.Kind == TypeLongLong {
			if (pt.Kind == TypeStruct || pt.Kind == TypeUnion) && !v.agg {
				l.errf(x.Line, "aggregate parameter to %q requires an aggregate argument", callDesc)
			}
			// Pass a pointer to a caller-owned copy so the callee may treat
			// the parameter as ordinary mutable local storage.
			obj := l.newObject("<arg>", pt, x.Line)
			tmpAddr := l.emitDef(Instr{Op: OpAddrLocal, Var: obj, Line: x.Line}, ptrTo(pt))
			if pt.Kind == TypeLongLong {
				l.storeScalarValue(tmpAddr, 0, pt, l.convertToType(v, pt, x.Line), x.Line)
			} else {
				l.emitAggregateCopy(tmpAddr, v.op, pt, x.Line)
			}
			args = append(args, tmpAddr)
			continue
		}
		conv := l.convertToType(v, pt, x.Line)
		args = append(args, conv.op)
	}
	maxArgs := 8
	if !l.prog.FixedFloat {
		maxArgs = 16 // RV32 passes arguments beyond a0..a7 on the stack
	}
	if len(args) > maxArgs {
		l.errf(x.Line, "call to %q has more than %d ABI arguments", callDesc, maxArgs)
	}
	loadLongReturn := func(addr Operand) fvalue {
		ut := Type{Kind: TypeInt, Unsigned: true}
		lo := l.emitDef(Instr{Op: OpLoad, X: addr, Offset: 0, Width: 4, Unsigned: true, Line: x.Line}, ut)
		hi := l.emitDef(Instr{Op: OpLoad, X: addr, Offset: 4, Width: 4, Unsigned: true, Line: x.Line}, ut)
		return fvalue{op: lo, hi: hi, typ: sig.Ret}
	}
	if indirect {
		if retLong {
			l.emit(Instr{Op: OpCallIndirect, Dst: -1, X: target.op, Args: args, Line: x.Line})
			return loadLongReturn(retAddr)
		}
		if retAgg {
			l.emit(Instr{Op: OpCallIndirect, Dst: -1, X: target.op, Args: args, Line: x.Line})
			return fvalue{op: retAddr, typ: sig.Ret, agg: true}
		}
		if sig.Ret.Kind == TypeVoid {
			l.emit(Instr{Op: OpCallIndirect, Dst: -1, X: target.op, Args: args, Line: x.Line})
			return fvalue{void: true, typ: sig.Ret}
		}
		dst := l.fn.newVReg(sig.Ret)
		l.emit(Instr{Op: OpCallIndirect, Dst: dst, X: target.op, Args: args, Line: x.Line})
		return fvalue{op: regOp(dst), typ: sig.Ret}
	}
	if retLong {
		l.emit(Instr{Op: OpCall, Dst: -1, FuncName: directName, Args: args, Line: x.Line})
		return loadLongReturn(retAddr)
	}
	if retAgg {
		l.emit(Instr{Op: OpCall, Dst: -1, FuncName: directName, Args: args, Line: x.Line})
		return fvalue{op: retAddr, typ: sig.Ret, agg: true}
	}
	if sig.Ret.Kind == TypeVoid {
		l.emit(Instr{Op: OpCall, Dst: -1, FuncName: directName, Args: args, Line: x.Line})
		return fvalue{void: true, typ: sig.Ret}
	}
	dst := l.fn.newVReg(sig.Ret)
	l.emit(Instr{Op: OpCall, Dst: dst, FuncName: directName, Args: args, Line: x.Line})
	return fvalue{op: regOp(dst), typ: sig.Ret}
}

// ---- static expression types (for sizeof and ?: result typing) ----

func (l *fullLowerer) typeOfExpr(e Expr) Type {
	switch x := e.(type) {
	case *IntLit:
		if x.Wide {
			return Type{Kind: TypeLongLong, Unsigned: x.U}
		}
		return Type{Kind: TypeInt, Unsigned: x.U}
	case *CharLit:
		return Type{Kind: TypeInt}
	case *FloatLit:
		return x.Type
	case *StringLit:
		elem := Type{Kind: TypeChar}
		n := len(x.Val) + 1
		return Type{Kind: TypeArray, Elem: &elem, Dims: []int{n}, ArrayLen: n}
	case *Ident:
		if loc := l.lookupLocal(x.Name); loc != nil {
			return loc.typ
		}
		if gv := l.findGlobal(x.Name); gv != nil {
			return gv.Type
		}
		if _, ok := l.prog.Enums[x.Name]; ok {
			return Type{Kind: TypeInt}
		}
		if sig, ok := l.mod.Sigs[x.Name]; ok {
			return funcTypeFromSig(sig)
		}
		l.errf(x.Line, "undefined identifier %q in sizeof/type context", x.Name)
	case *UnaryExpr:
		switch x.Op {
		case TAmp:
			return ptrTo(l.typeOfExpr(x.X))
		case TStar:
			return typeElemOr(typeDecay(l.typeOfExpr(x.X)))
		case TPlus, TMinus, TTilde:
			return typePromote(l.typeOfExpr(x.X))
		case TBang:
			return Type{Kind: TypeInt}
		case TInc, TDec:
			return l.typeOfExpr(x.X)
		}
	case *PostfixExpr:
		return l.typeOfExpr(x.X)
	case *IndexExpr:
		t := l.typeOfExpr(x.X)
		if typeIsArray(t) {
			return typeArrayElem(t)
		}
		if typeIsPtr(t) {
			return typeElemOr(t)
		}
		return Type{Kind: TypeInt}
	case *MemberExpr:
		var st Type
		if x.Arrow {
			st = typeElemOr(typeDecay(l.typeOfExpr(x.X)))
		} else {
			st = l.typeOfExpr(x.X)
		}
		if _, ft, ok := typeField(st, x.Name); ok {
			return ft
		}
		l.errf(x.Line, "struct/union has no member named %q", x.Name)
	case *CastExpr:
		return x.Type
	case *CompoundLit:
		return x.Type
	case *SizeofExpr, *AlignofExpr:
		return Type{Kind: TypeInt, Unsigned: true}
	case *CallExpr:
		if name, ok := cscCallName(x, l); ok {
			if t, ok := cscBuiltinReturnType(name, l); ok {
				return t
			}
		}
		if x.Callee != nil {
			if id, ok := x.Callee.(*Ident); ok {
				if l.lookupLocal(id.Name) == nil && l.findGlobal(id.Name) == nil {
					if sig, ok := l.mod.Sigs[id.Name]; ok {
						return sig.Ret
					}
					if id.Name == "__builtin_unreachable" || id.Name == "__builtin_trap" {
						return Type{Kind: TypeVoid}
					}
				}
			}
			ct := typeDecay(l.typeOfExpr(x.Callee))
			if sig, ok := funcSigFromType(ct); ok {
				return sig.Ret
			}
			l.errf(x.Line, "called object is not a function or function pointer")
		}
		if sig, ok := l.mod.Sigs[x.Name]; ok {
			return sig.Ret
		}
		if x.Name == "__builtin_unreachable" || x.Name == "__builtin_trap" {
			return Type{Kind: TypeVoid}
		}
		l.errf(x.Line, "call to undeclared function %q", x.Name)
	case *AssignExpr:
		return l.typeOfExpr(x.L)
	case *CondExpr:
		return commonValueType(l.typeOfExpr(x.Then), l.typeOfExpr(x.Else))
	case *BinaryExpr:
		switch x.Op {
		case TComma:
			return l.typeOfExpr(x.Y)
		case TAndAnd, TOrOr:
			return Type{Kind: TypeInt}
		}
		if isCompareTok(x.Op) {
			return Type{Kind: TypeInt}
		}
		a := typeDecay(l.typeOfExpr(x.X))
		b := typeDecay(l.typeOfExpr(x.Y))
		if x.Op == TShl || x.Op == TShr {
			return typePromote(a)
		}
		if x.Op == TPlus && typeIsPtr(a) {
			return a
		}
		if x.Op == TPlus && typeIsPtr(b) {
			return b
		}
		if x.Op == TMinus && typeIsPtr(a) && typeIsPtr(b) {
			return Type{Kind: TypeInt}
		}
		if x.Op == TMinus && typeIsPtr(a) {
			return a
		}
		if typeIsFloat(a) || typeIsFloat(b) {
			return typeUsualArith(a, b)
		}
		if typeIsInteger(a) && typeIsInteger(b) {
			return typeUsualArith(a, b)
		}
		if typeIsPtr(a) {
			return a
		}
		if typeIsPtr(b) {
			return b
		}
		return Type{Kind: TypeInt}
	case *InitList:
		l.errf(x.Line, "initializer list has no type")
	}
	l.errf(exprLine(e), "cannot determine type of expression")
	return Type{}
}

var _ = fmt.Sprintf
