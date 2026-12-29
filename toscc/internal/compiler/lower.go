package compiler

import "fmt"

type localVar struct {
	name  string
	varID int
	typ   Type
}

type lowerer struct {
	mod       *Module
	fn        *Func
	scopes    []map[string]*localVar
	cur       int
	breaks    []int
	continues []int
}

type value struct {
	op   Operand
	typ  Type
	void bool
}

type lvalKind int

const (
	lvLocal lvalKind = iota
	lvGlobal
	lvArray
)

type lvalue struct {
	kind   lvalKind
	varID  int
	typ    Type
	global *GlobalVar
	idx    Operand
}

func buildModule(prog *Program) *Module {
	m := &Module{
		FuncIndex:   map[string]int{},
		GlobalIndex: map[string]int{},
		SigReturn:   map[string]Type{},
		SigParams:   map[string][]Type{},
		TopAsm:      append([]string(nil), prog.TopAsm...),
	}
	// global layout: each scalar consumes one word, arrays consume their length
	for _, g := range prog.Globals {
		if _, ok := m.GlobalIndex[g.Name]; ok {
			panic(&CompileError{Line: g.Line, Msg: fmt.Sprintf("duplicate global %q", g.Name)})
		}
		if _, ok := m.SigReturn[g.Name]; ok {
			panic(&CompileError{Line: g.Line, Msg: fmt.Sprintf("name %q already used by a function", g.Name)})
		}
		words := 1
		if g.ArrayLen > 0 {
			words = g.ArrayLen
		}
		gv := &GlobalVar{Name: g.Name, Unsigned: g.Unsigned, ArrayLen: g.ArrayLen, Base: m.GSize, Line: g.Line}
		m.GSize += words
		m.GlobalIndex[g.Name] = len(m.Globals)
		m.Globals = append(m.Globals, gv)
	}

	type sigInfo struct {
		ret  Type
		args []Type
	}
	sigs := map[string]sigInfo{}
	var sigOrder []string
	defs := map[string]*FuncDecl{}
	var defOrder []string
	for _, fd := range prog.Funcs {
		ret := Type{Kind: TypeInt, Unsigned: fd.RetUnsigned}
		if fd.RetVoid {
			ret = Type{Kind: TypeVoid}
		}
		if sig, ok := sigs[fd.Name]; ok {
			if sig.ret.Kind != ret.Kind || sig.ret.Unsigned != ret.Unsigned || len(sig.args) != len(fd.Params) {
				panic(&CompileError{Line: fd.Line, Msg: fmt.Sprintf("conflicting declaration of %q", fd.Name)})
			}
			for i, p := range fd.Params {
				if sig.args[i].Unsigned != p.Unsigned {
					panic(&CompileError{Line: p.Line, Msg: fmt.Sprintf("conflicting parameter type for %q", fd.Name)})
				}
			}
		} else {
			args := make([]Type, len(fd.Params))
			for i, p := range fd.Params {
				args[i] = Type{Kind: TypeInt, Unsigned: p.Unsigned}
			}
			sigs[fd.Name] = sigInfo{ret: ret, args: args}
			sigOrder = append(sigOrder, fd.Name)
		}
		// check for duplicate params in definitions
		if fd.Body != nil {
			seen := map[string]bool{}
			for _, p := range fd.Params {
				if seen[p.Name] {
					panic(&CompileError{Line: p.Line, Msg: fmt.Sprintf("duplicate parameter %q", p.Name)})
				}
				seen[p.Name] = true
			}
			if _, ok := defs[fd.Name]; ok {
				panic(&CompileError{Line: fd.Line, Msg: fmt.Sprintf("redefinition of %q", fd.Name)})
			}
			if int64(len(fd.Params)) > 8 {
				panic(&CompileError{Line: fd.Line, Msg: "more than 8 parameters are not supported yet"})
			}
			defs[fd.Name] = fd
			defOrder = append(defOrder, fd.Name)
		}
	}
	for _, name := range sigOrder {
		s := sigs[name]
		m.SigReturn[name] = s.ret
		m.SigParams[name] = s.args
	}
	for _, name := range defOrder {
		fd := defs[name]
		fn := &Func{Name: name, RetType: sigs[name].ret, Line: fd.Line, VaSaveVar: -1, Variadic: fd.Variadic, Export: true}
		m.FuncIndex[name] = len(m.Funcs)
		m.Funcs = append(m.Funcs, fn)
	}
	if _, ok := defs["main"]; !ok {
		if !prog.AllowNoMain {
			panic(&CompileError{Msg: "missing definition of main"})
		}
		m.Entry = -1
	} else {
		mainSig := sigs["main"]
		if mainSig.ret.Kind != TypeInt || len(mainSig.args) != 0 {
			panic(&CompileError{Msg: "main must be declared as int main(void)"})
		}
		m.Entry = m.FuncIndex["main"]
	}
	// Lower definitions in source order (m.Funcs is already in that order).
	for _, name := range defOrder {
		fd := defs[name]
		lo := &lowerer{mod: m, fn: m.Funcs[m.FuncIndex[name]]}
		lo.lowerFunction(fd)
	}
	return m
}

func (l *lowerer) errf(line int, format string, args ...any) {
	panic(&CompileError{Line: line, Msg: fmt.Sprintf(format, args...)})
}

func (l *lowerer) emit(ins Instr) {
	if l.cur < 0 {
		l.errf(ins.Line, "internal error: emitting into a terminated block")
	}
	b := l.fn.Blocks[l.cur]
	b.Instrs = append(b.Instrs, ins)
}

func (l *lowerer) newBlock() int {
	b := l.fn.addBlock()
	return b.ID
}

func (l *lowerer) emitTerm(ins Instr) {
	l.emit(ins)
	l.cur = -1
}

func (l *lowerer) emitDef(ins Instr, typ Type) Operand {
	ins.Dst = l.fn.newVReg(typ)
	l.emit(ins)
	return regOp(ins.Dst)
}

func (l *lowerer) pushScope() {
	l.scopes = append(l.scopes, map[string]*localVar{})
}

func (l *lowerer) popScope() {
	l.scopes = l.scopes[:len(l.scopes)-1]
}

func (l *lowerer) lookup(name string, line int) (*localVar, *GlobalVar) {
	for i := len(l.scopes) - 1; i >= 0; i-- {
		if v, ok := l.scopes[i][name]; ok {
			return v, nil
		}
	}
	if gi, ok := l.mod.GlobalIndex[name]; ok {
		return nil, l.mod.Globals[gi]
	}
	if _, ok := l.mod.FuncIndex[name]; ok {
		l.errf(line, "function %q used as a value (function pointers are not supported yet)", name)
	}
	if _, ok := l.mod.SigReturn[name]; ok {
		l.errf(line, "function %q used as a value (function pointers are not supported yet)", name)
	}
	l.errf(line, "undefined identifier %q", name)
	return nil, nil
}

func (l *lowerer) lowerFunction(fd *FuncDecl) {
	l.cur = 0
	l.fn.Blocks = append(l.fn.Blocks, &Block{ID: 0})
	l.pushScope()
	for _, p := range fd.Params {
		typ := Type{Kind: TypeInt, Unsigned: p.Unsigned}
		// A parameter is an entry-defined SSA value. It is bound to a variable
		// ID via OpVarSet so that the SSA construction pass treats it like any
		// other definition and can place phis where the parameter is modified.
		v := l.fn.newVReg(typ)
		l.fn.Params = append(l.fn.Params, v)
		varID := l.fn.newVar(p.Name, typ)
		l.emit(Instr{Op: OpVarSet, Var: varID, X: regOp(v), Line: p.Line})
		l.scopes[len(l.scopes)-1][p.Name] = &localVar{name: p.Name, varID: varID, typ: typ}
	}
	l.pushScope()
	l.lowerBlockBody(fd.Body.Items)
	l.popScope()
	l.popScope()
	if l.cur >= 0 {
		if l.fn.RetType.Kind == TypeVoid {
			l.emitTerm(Instr{Op: OpRet, HasVal: false, Line: fd.Line})
		} else {
			l.emitTerm(Instr{Op: OpRet, HasVal: true, X: immOp(0), Line: fd.Line})
		}
	}
}

func (l *lowerer) lowerBlockBody(items []Stmt) {
	for _, it := range items {
		l.lowerStmt(it)
	}
}

func (l *lowerer) lowerStmt(s Stmt) {
	if l.cur < 0 {
		return
	}
	switch st := s.(type) {
	case *BlockStmt:
		l.pushScope()
		l.lowerBlockBody(st.Items)
		l.popScope()
	case *EmptyStmt:
	case *AsmStmt:
		if st.Template != "" {
			panic(&CompileError{Line: st.Line, Msg: "inline asm requires the full C path"})
		}
		// nothing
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
			l.errf(st.Line, "break outside a loop")
		}
		l.emitTerm(Instr{Op: OpJmp, Then: l.breaks[len(l.breaks)-1], Line: st.Line})
	case *ContinueStmt:
		if len(l.continues) == 0 {
			l.errf(st.Line, "continue outside a loop")
		}
		l.emitTerm(Instr{Op: OpJmp, Then: l.continues[len(l.continues)-1], Line: st.Line})
	default:
		l.errf(0, "internal error: unsupported statement")
	}
}

func (l *lowerer) lowerLocalDecl(st *DeclStmt) {
	scope := l.scopes[len(l.scopes)-1]
	for _, it := range st.Items {
		if st.Type.ArrayLen > 0 || it.ArrayLen > 0 {
			l.errf(it.Line, "local arrays are not supported yet (use a global array)")
		}
		if _, exists := scope[it.Name]; exists {
			l.errf(it.Line, "redeclaration of %q", it.Name)
		}
		typ := Type{Kind: TypeInt, Unsigned: st.Type.Unsigned}
		varID := l.fn.newVar(it.Name, typ)
		scope[it.Name] = &localVar{name: it.Name, varID: varID, typ: typ}
		if it.Init != nil {
			val := l.evalExpr(it.Init)
			if val.void {
				l.errf(it.Line, "void value used to initialize %q", it.Name)
			}
			l.emit(Instr{Op: OpVarSet, Var: varID, X: val.op, Line: it.Line})
		} else {
			// Deterministic initialization (C leaves this indeterminate; zero is
			// friendlier to tests and lets DCE drop it when overwritten).
			l.emit(Instr{Op: OpVarSet, Var: varID, X: immOp(0), Line: it.Line})
		}
	}
}

// lowerCondToBlocks lowers a condition directly to branches, short-circuiting
// && and || without materializing a 0/1 value. The current block is left
// terminated (cur == -1) on return.
func (l *lowerer) lowerCondToBlocks(e Expr, trueB, falseB int) {
	if l.cur < 0 {
		return
	}
	switch x := e.(type) {
	case *BinaryExpr:
		if x.Op == TAndAnd {
			mid := l.newBlock()
			l.lowerCondToBlocks(x.X, mid, falseB)
			l.cur = mid
			l.lowerCondToBlocks(x.Y, trueB, falseB)
			l.cur = -1
			return
		}
		if x.Op == TOrOr {
			mid := l.newBlock()
			l.lowerCondToBlocks(x.X, trueB, mid)
			l.cur = mid
			l.lowerCondToBlocks(x.Y, trueB, falseB)
			l.cur = -1
			return
		}
	case *UnaryExpr:
		if x.Op == TBang {
			l.lowerCondToBlocks(x.X, falseB, trueB)
			return
		}
	}
	val := l.evalExpr(e)
	if val.void {
		l.errf(exprLine(e), "void expression in condition")
	}
	l.emitTerm(Instr{Op: OpBrCond, X: val.op, Then: trueB, Else: falseB, Line: exprLine(e)})
}

func (l *lowerer) lowerIf(st *IfStmt) {
	thenB := l.newBlock()
	elseB := l.newBlock()
	endB := l.newBlock()
	l.lowerCondToBlocks(st.Cond, thenB, elseB)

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

func (l *lowerer) lowerWhile(st *WhileStmt) {
	condB := l.newBlock()
	bodyB := l.newBlock()
	endB := l.newBlock()
	l.emitTerm(Instr{Op: OpJmp, Then: condB, Line: st.Line})

	l.cur = condB
	l.lowerCondToBlocks(st.Cond, bodyB, endB)

	l.cur = bodyB
	l.breaks = append(l.breaks, endB)
	l.continues = append(l.continues, condB)
	l.pushScope()
	l.lowerStmt(st.Body)
	l.popScope()
	l.breaks = l.breaks[:len(l.breaks)-1]
	l.continues = l.continues[:len(l.continues)-1]
	if l.cur >= 0 {
		l.emitTerm(Instr{Op: OpJmp, Then: condB, Line: st.Line})
	}
	l.cur = endB
}

func (l *lowerer) lowerDoWhile(st *DoWhileStmt) {
	bodyB := l.newBlock()
	condB := l.newBlock()
	endB := l.newBlock()
	l.emitTerm(Instr{Op: OpJmp, Then: bodyB, Line: st.Line})

	l.cur = bodyB
	l.breaks = append(l.breaks, endB)
	l.continues = append(l.continues, condB)
	l.pushScope()
	l.lowerStmt(st.Body)
	l.popScope()
	l.breaks = l.breaks[:len(l.breaks)-1]
	l.continues = l.continues[:len(l.continues)-1]
	if l.cur >= 0 {
		l.emitTerm(Instr{Op: OpJmp, Then: condB, Line: st.Line})
	}

	l.cur = condB
	l.lowerCondToBlocks(st.Cond, bodyB, endB)
	l.cur = endB
}

func (l *lowerer) lowerFor(st *ForStmt) {
	l.pushScope()
	if st.Init != nil {
		l.lowerStmt(st.Init)
	}
	condB := l.newBlock()
	bodyB := l.newBlock()
	postB := l.newBlock()
	endB := l.newBlock()
	l.emitTerm(Instr{Op: OpJmp, Then: condB, Line: st.Line})

	l.cur = condB
	if st.Cond != nil {
		l.lowerCondToBlocks(st.Cond, bodyB, endB)
	} else {
		l.emitTerm(Instr{Op: OpJmp, Then: bodyB, Line: st.Line})
	}

	l.cur = bodyB
	l.breaks = append(l.breaks, endB)
	l.continues = append(l.continues, postB)
	l.pushScope()
	l.lowerStmt(st.Body)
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

func (l *lowerer) lowerReturn(st *ReturnStmt) {
	if l.fn.RetType.Kind == TypeVoid {
		if st.Val != nil {
			l.errf(st.Line, "void function cannot return a value")
		}
		l.emitTerm(Instr{Op: OpRet, HasVal: false, Line: st.Line})
		return
	}
	if st.Val == nil {
		l.errf(st.Line, "non-void function must return a value")
	}
	val := l.evalExpr(st.Val)
	if val.void {
		l.errf(st.Line, "void value used in return")
	}
	l.emitTerm(Instr{Op: OpRet, HasVal: true, X: val.op, Line: st.Line})
}

// ---- lvalues and expressions ----

func (l *lowerer) lowerLValue(e Expr) lvalue {
	switch x := e.(type) {
	case *Ident:
		lv, gv := l.lookup(x.Name, x.Line)
		if lv != nil {
			return lvalue{kind: lvLocal, varID: lv.varID, typ: lv.typ}
		}
		if gv.ArrayLen > 0 {
			l.errf(x.Line, "array %q used without an index", x.Name)
		}
		return lvalue{kind: lvGlobal, global: gv, typ: Type{Kind: TypeInt, Unsigned: gv.Unsigned}}
	case *IndexExpr:
		base, ok := x.X.(*Ident)
		if !ok {
			l.errf(x.Line, "only indexing a named global array is supported")
		}
		_, gv := l.lookup(base.Name, x.Line)
		if gv == nil || gv.ArrayLen == 0 {
			l.errf(x.Line, "%q is not a global array", base.Name)
		}
		iv := l.evalExpr(x.Idx)
		if iv.void {
			l.errf(x.Line, "void array index")
		}
		return lvalue{
			kind:   lvArray,
			global: gv,
			idx:    iv.op,
			typ:    Type{Kind: TypeInt, Unsigned: gv.Unsigned},
		}
	default:
		l.errf(exprLine(e), "expression is not assignable")
	}
	return lvalue{}
}

func (l *lowerer) readLValue(lv lvalue, line int) value {
	switch lv.kind {
	case lvLocal:
		op := l.emitDef(Instr{Op: OpVarGet, Var: lv.varID, Line: line}, lv.typ)
		return value{op: op, typ: lv.typ}
	case lvGlobal:
		op := l.emitDef(Instr{Op: OpLoadGlobal, Word: lv.global.Base, Line: line}, lv.typ)
		return value{op: op, typ: lv.typ}
	case lvArray:
		op := l.emitDef(Instr{Op: OpArrayLoad, Word: lv.global.Base, Len: lv.global.ArrayLen, X: lv.idx, Line: line}, lv.typ)
		return value{op: op, typ: lv.typ}
	}
	l.errf(line, "internal error: bad lvalue")
	return value{}
}

func (l *lowerer) writeLValue(lv lvalue, v value, line int) {
	switch lv.kind {
	case lvLocal:
		l.emit(Instr{Op: OpVarSet, Var: lv.varID, X: v.op, Line: line})
	case lvGlobal:
		l.emit(Instr{Op: OpStoreGlobal, Word: lv.global.Base, X: v.op, Line: line})
	case lvArray:
		l.emit(Instr{Op: OpArrayStore, Word: lv.global.Base, Len: lv.global.ArrayLen, X: lv.idx, Y: v.op, Line: line})
	default:
		l.errf(line, "internal error: bad lvalue")
	}
}

// In SSA, reading a variable already yields an immutable value, so postfix
// increment can return the old SSA value without copying it.
func (l *lowerer) copyToTemp(v value, line int) value { return v }

func (l *lowerer) truthy(v value) value {
	if v.op.Kind == OpndImm {
		if v.op.Imm != 0 {
			return value{op: immOp(1), typ: Type{Kind: TypeInt}}
		}
		return value{op: immOp(0), typ: Type{Kind: TypeInt}}
	}
	op := l.emitDef(Instr{Op: OpCmp, Cond: CmpNe, X: v.op, Y: immOp(0)}, Type{Kind: TypeInt})
	return value{op: op, typ: Type{Kind: TypeInt}}
}

func (l *lowerer) evalExpr(e Expr) value {
	switch x := e.(type) {
	case *IntLit:
		if x.Wide {
			l.errf(x.Line, "64-bit integer literal requires the full C backend")
		}
		t := Type{Kind: TypeInt, Unsigned: x.U}
		return value{op: immOp(x.Val), typ: t}
	case *CharLit:
		return value{op: immOp(x.Val), typ: Type{Kind: TypeInt}}
	case *StringLit:
		l.errf(x.Line, "string literals are not supported yet")
	case *Ident:
		lv, gv := l.lookup(x.Name, x.Line)
		if lv != nil {
			op := l.emitDef(Instr{Op: OpVarGet, Var: lv.varID, Line: x.Line}, lv.typ)
			return value{op: op, typ: lv.typ}
		}
		if gv.ArrayLen > 0 {
			l.errf(x.Line, "array %q used as a value (arrays must be indexed)", x.Name)
		}
		return l.readLValue(lvalue{kind: lvGlobal, global: gv, typ: Type{Kind: TypeInt, Unsigned: gv.Unsigned}}, x.Line)
	case *IndexExpr:
		lv := l.lowerLValue(x)
		return l.readLValue(lv, x.Line)
	case *UnaryExpr:
		return l.evalUnary(x)
	case *PostfixExpr:
		return l.evalIncDec(x.X, x.Op, true, x.Line)
	case *BinaryExpr:
		return l.evalBinary(x)
	case *AssignExpr:
		return l.evalAssign(x)
	case *CondExpr:
		return l.evalCond(x)
	case *CallExpr:
		return l.evalCall(x)
	case *MemberExpr:
		l.errf(x.Line, "structure member access is not supported yet")
	}
	l.errf(exprLine(e), "unsupported expression")
	return value{}
}

func (l *lowerer) evalUnary(x *UnaryExpr) value {
	switch x.Op {
	case TInc, TDec:
		return l.evalIncDec(x.X, x.Op, false, x.Line)
	}
	v := l.evalExpr(x.X)
	if v.void {
		l.errf(x.Line, "void operand to unary operator")
	}
	switch x.Op {
	case TPlus:
		return v
	case TMinus:
		if v.op.Kind == OpndImm {
			return value{op: immOp(i32(0 - u32(v.op.Imm))), typ: v.typ}
		}
		op := l.emitDef(Instr{Op: OpSub, X: immOp(0), Y: v.op, Dst: -1}, v.typ)
		return value{op: op, typ: v.typ}
	case TTilde:
		if v.op.Kind == OpndImm {
			return value{op: immOp(^v.op.Imm), typ: v.typ}
		}
		op := l.emitDef(Instr{Op: OpXor, X: v.op, Y: immOp(-1)}, v.typ)
		return value{op: op, typ: v.typ}
	case TBang:
		if v.op.Kind == OpndImm {
			if v.op.Imm == 0 {
				return value{op: immOp(1), typ: Type{Kind: TypeInt}}
			}
			return value{op: immOp(0), typ: Type{Kind: TypeInt}}
		}
		op := l.emitDef(Instr{Op: OpCmp, Cond: CmpEq, X: v.op, Y: immOp(0)}, Type{Kind: TypeInt})
		return value{op: op, typ: Type{Kind: TypeInt}}
	}
	l.errf(x.Line, "unsupported unary operator")
	return value{}
}

func (l *lowerer) evalIncDec(target Expr, op TokKind, postfix bool, line int) value {
	lv := l.lowerLValue(target)
	old := l.readLValue(lv, line)
	var oldCopy value
	if postfix {
		oldCopy = l.copyToTemp(old, line)
	}
	binOp := TPlus
	if op == TDec {
		binOp = TMinus
	}
	nv := l.emitBinaryValues(binOp, old, value{op: immOp(1), typ: Type{Kind: TypeInt}}, line)
	l.writeLValue(lv, nv, line)
	res := nv
	if postfix {
		res = oldCopy
	}
	res.typ = lv.typ
	return res
}

func (l *lowerer) evalAssign(x *AssignExpr) value {
	lv := l.lowerLValue(x.L)
	if x.Op == TAssign {
		rhs := l.evalExpr(x.R)
		if rhs.void {
			l.errf(x.Line, "void value assigned")
		}
		l.writeLValue(lv, rhs, x.Line)
		return value{op: rhs.op, typ: lv.typ}
	}
	var binOp TokKind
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
	old := l.readLValue(lv, x.Line)
	rhs := l.evalExpr(x.R)
	if rhs.void {
		l.errf(x.Line, "void value in compound assignment")
	}
	nv := l.emitBinaryValues(binOp, old, rhs, x.Line)
	l.writeLValue(lv, nv, x.Line)
	return value{op: nv.op, typ: lv.typ}
}

func (l *lowerer) evalCond(x *CondExpr) value {
	cond := l.evalExpr(x.Cond)
	if cond.void {
		l.errf(x.Line, "void condition in ?:")
	}
	thenB := l.newBlock()
	elseB := l.newBlock()
	endB := l.newBlock()
	l.emitTerm(Instr{Op: OpBrCond, X: cond.op, Then: thenB, Else: elseB, Line: x.Line})

	// Model the result as an anonymous variable assigned in each arm. SSA
	// construction turns the join into a phi automatically.
	resVar := l.fn.newVar("<cond>", Type{Kind: TypeInt})
	l.cur = thenB
	tv := l.evalExpr(x.Then)
	if tv.void {
		l.errf(x.Line, "void branch in ?:")
	}
	l.emit(Instr{Op: OpVarSet, Var: resVar, X: tv.op, Line: x.Line})
	l.emitTerm(Instr{Op: OpJmp, Then: endB, Line: x.Line})

	l.cur = elseB
	ev := l.evalExpr(x.Else)
	if ev.void {
		l.errf(x.Line, "void branch in ?:")
	}
	l.emit(Instr{Op: OpVarSet, Var: resVar, X: ev.op, Line: x.Line})
	l.emitTerm(Instr{Op: OpJmp, Then: endB, Line: x.Line})
	l.cur = endB
	un := tv.typ.Unsigned || ev.typ.Unsigned
	rt := Type{Kind: TypeInt, Unsigned: un}
	l.fn.Vars[resVar].Type = rt
	op := l.emitDef(Instr{Op: OpVarGet, Var: resVar, Line: x.Line}, rt)
	return value{op: op, typ: rt}
}

func (l *lowerer) evalLogical(x *BinaryExpr, isAnd bool) value {
	rt := Type{Kind: TypeInt}
	resVar := l.fn.newVar("<logic>", rt)
	lhs := l.evalExpr(x.X)
	if lhs.void {
		l.errf(x.Line, "void operand to logical operator")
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
	l.emit(Instr{Op: OpVarSet, Var: resVar, X: immOp(sv), Line: x.Line})
	l.emitTerm(Instr{Op: OpJmp, Then: endB, Line: x.Line})

	l.cur = rhsB
	rhs := l.evalExpr(x.Y)
	if rhs.void {
		l.errf(x.Line, "void operand to logical operator")
	}
	tv := l.truthy(rhs)
	l.emit(Instr{Op: OpVarSet, Var: resVar, X: tv.op, Line: x.Line})
	l.emitTerm(Instr{Op: OpJmp, Then: endB, Line: x.Line})
	l.cur = endB
	op := l.emitDef(Instr{Op: OpVarGet, Var: resVar, Line: x.Line}, rt)
	return value{op: op, typ: rt}
}

func (l *lowerer) evalBinary(x *BinaryExpr) value {
	if x.Op == TAndAnd {
		return l.evalLogical(x, true)
	}
	if x.Op == TOrOr {
		return l.evalLogical(x, false)
	}
	lhs := l.evalExpr(x.X)
	if lhs.void {
		l.errf(x.Line, "void left operand")
	}
	rhs := l.evalExpr(x.Y)
	if rhs.void {
		l.errf(x.Line, "void right operand")
	}
	return l.emitBinaryValues(x.Op, lhs, rhs, x.Line)
}

func (l *lowerer) evalCall(x *CallExpr) value {
	ret, ok := l.mod.SigReturn[x.Name]
	if !ok {
		l.errf(x.Line, "call to undeclared function %q", x.Name)
	}
	params := l.mod.SigParams[x.Name]
	if len(params) != len(x.Args) {
		l.errf(x.Line, "function %q expects %d arguments, got %d", x.Name, len(params), len(x.Args))
	}
	args := make([]Operand, len(x.Args))
	for i, a := range x.Args {
		v := l.evalExpr(a)
		if v.void {
			l.errf(x.Line, "void argument to %q", x.Name)
		}
		args[i] = v.op
	}
	if ret.Kind == TypeVoid {
		l.emit(Instr{Op: OpCall, Dst: -1, FuncName: x.Name, Args: args, Line: x.Line})
		return value{void: true, typ: ret}
	}
	dst := l.fn.newVReg(ret)
	l.emit(Instr{Op: OpCall, Dst: dst, FuncName: x.Name, Args: args, Line: x.Line})
	return value{op: regOp(dst), typ: ret}
}

func mapBinaryToIR(op TokKind, unsigned bool) (OpKind, bool) {
	switch op {
	case TPlus:
		return OpAdd, false
	case TMinus:
		return OpSub, false
	case TStar:
		return OpMul, false
	case TSlash:
		return OpDiv, unsigned
	case TPercent:
		return OpMod, unsigned
	case TAmp:
		return OpAnd, false
	case TPipe:
		return OpOr, false
	case TCaret:
		return OpXor, false
	case TShl:
		return OpShl, false
	case TShr:
		if unsigned {
			return OpShr, false
		}
		return OpAshr, false
	}
	return 0, false
}

func compareCond(op TokKind) CmpCond {
	switch op {
	case TEq:
		return CmpEq
	case TNe:
		return CmpNe
	case TLt:
		return CmpLt
	case TLe:
		return CmpLe
	case TGt:
		return CmpGt
	case TGe:
		return CmpGe
	}
	return CmpEq
}

func isCompareTok(op TokKind) bool {
	return op == TEq || op == TNe || op == TLt || op == TLe || op == TGt || op == TGe
}

func isPowerOfTwo(v int32) (int, bool) {
	if v <= 0 {
		return 0, false
	}
	u := uint32(v)
	if u&(u-1) != 0 {
		return 0, false
	}
	k := 0
	for u > 1 {
		u >>= 1
		k++
	}
	return k, true
}

func flipCmp(c CmpCond) CmpCond {
	switch c {
	case CmpLt:
		return CmpGt
	case CmpLe:
		return CmpGe
	case CmpGt:
		return CmpLt
	case CmpGe:
		return CmpLe
	}
	return c
}

// negateCmp is the logical negation of a condition on the same operands.
func negateCmp(c CmpCond) CmpCond {
	switch c {
	case CmpEq:
		return CmpNe
	case CmpNe:
		return CmpEq
	case CmpLt:
		return CmpGe
	case CmpLe:
		return CmpGt
	case CmpGt:
		return CmpLe
	case CmpGe:
		return CmpLt
	}
	return c
}

func (l *lowerer) emitBinaryValues(op TokKind, x, y value, line int) value {
	if isCompareTok(op) {
		unsigned := x.typ.Unsigned || y.typ.Unsigned
		cond := compareCond(op)
		if x.op.Kind == OpndImm && y.op.Kind == OpndImm {
			r := int32(0)
			if foldCmpIR(cond, x.op.Imm, y.op.Imm, unsigned) {
				r = 1
			}
			return value{op: immOp(r), typ: Type{Kind: TypeInt}}
		}
		// constant on the left: swap and flip the condition
		if x.op.Kind == OpndImm && y.op.Kind != OpndImm {
			x, y = y, x
			cond = flipCmp(cond)
		}
		// EQ/NE with zero can be left as Cmp; codegen recognizes zero operands.
		opnd := l.emitDef(Instr{Op: OpCmp, Cond: cond, Unsigned: unsigned, X: x.op, Y: y.op, Line: line}, Type{Kind: TypeInt})
		return value{op: opnd, typ: Type{Kind: TypeInt}}
	}
	unsigned := x.typ.Unsigned || y.typ.Unsigned
	if op == TShr || op == TShl {
		unsigned = x.typ.Unsigned
	}
	resultType := Type{Kind: TypeInt, Unsigned: unsigned}
	irOp, opUnsigned := mapBinaryToIR(op, unsigned)
	if x.op.Kind == OpndImm && y.op.Kind == OpndImm {
		r, ok := foldBinIR(irOp, x.op.Imm, y.op.Imm, opUnsigned)
		if ok {
			return value{op: immOp(r), typ: resultType}
		}
	}

	// Put a constant on the right for commutative operators so immediate
	// selection can fire in both backends.
	switch op {
	case TPlus, TStar, TAmp, TPipe, TCaret:
		if x.op.Kind == OpndImm && y.op.Kind != OpndImm {
			x, y = y, x
		}
	}

	// Algebraic identities and cheap strength reductions.
	if y.op.Kind == OpndImm {
		c := y.op.Imm
		switch op {
		case TPlus:
			if c == 0 {
				return value{op: x.op, typ: resultType}
			}
		case TMinus:
			if c == 0 {
				return value{op: x.op, typ: resultType}
			}
		case TStar:
			if c == 0 {
				return value{op: immOp(0), typ: resultType}
			}
			if c == 1 {
				return value{op: x.op, typ: resultType}
			}
			if k, ok := isPowerOfTwo(c); ok && k > 0 {
				opnd := l.emitDef(Instr{Op: OpShl, X: x.op, Y: immOp(int32(k)), Line: line}, resultType)
				return value{op: opnd, typ: resultType}
			}
		case TSlash:
			if c == 1 {
				return value{op: x.op, typ: resultType}
			}
			if opUnsigned {
				if k, ok := isPowerOfTwo(c); ok {
					opnd := l.emitDef(Instr{Op: OpShr, X: x.op, Y: immOp(int32(k)), Line: line}, resultType)
					return value{op: opnd, typ: resultType}
				}
			}
		case TPercent:
			if !opUnsigned && c == 1 {
				return value{op: immOp(0), typ: resultType}
			}
			if opUnsigned {
				if k, ok := isPowerOfTwo(c); ok {
					if k == 0 {
						return value{op: immOp(0), typ: resultType}
					}
					opnd := l.emitDef(Instr{Op: OpAnd, X: x.op, Y: immOp(c - 1), Line: line}, resultType)
					return value{op: opnd, typ: resultType}
				}
			} else if c == 1 {
				return value{op: immOp(0), typ: resultType}
			}
		case TAmp:
			if c == 0 {
				return value{op: immOp(0), typ: resultType}
			}
			if c == -1 {
				return value{op: x.op, typ: resultType}
			}
		case TPipe:
			if c == 0 {
				return value{op: x.op, typ: resultType}
			}
			if c == -1 {
				return value{op: immOp(-1), typ: resultType}
			}
		case TCaret:
			if c == 0 {
				return value{op: x.op, typ: resultType}
			}
		case TShl, TShr:
			k := int32(u32(c) & 31)
			if k == 0 {
				return value{op: x.op, typ: resultType}
			}
			if x.op.Kind == OpndImm && x.op.Imm == 0 && op == TShr {
				return value{op: immOp(0), typ: resultType}
			}
			opnd := l.emitDef(Instr{Op: irOp, X: x.op, Y: immOp(k), Unsigned: opUnsigned, Line: line}, resultType)
			return value{op: opnd, typ: resultType}
		}
	}
	if op == TStar && x.op.Kind == OpndImm && y.op.Kind != OpndImm {
		// x was swapped only when it was a non-imm in the switch above; this
		// case is handled by the commutative swap.
	}

	opnd := l.emitDef(Instr{Op: irOp, X: x.op, Y: y.op, Unsigned: opUnsigned, Line: line}, resultType)
	return value{op: opnd, typ: resultType}
}
