package compiler

import (
	"fmt"
	"math"
)

// ---- unified C initializer planning ----
//
// Both global/static initializers (byte images at compile time) and automatic
// initializers (code emitted at run time) are described by the same list of
// leaf actions. The planner implements C89 brace elision for nested arrays and
// structs, scalar braces, brace-enclosed string initializers, designators and
// bit-field targets.

type initActionKind int

const (
	initScalar initActionKind = iota
	initString
	initAggCopy
)

type initAction struct {
	kind initActionKind
	off  int
	typ  Type
	bit  *fieldLayout
	expr Expr
}

type initNode struct {
	typ      Type
	off      int
	bit      *fieldLayout
	children []*initNode
	start    int
	end      int
}

func (n *initNode) isAggregate() bool { return len(n.children) > 0 || typeIsAggregate(n.typ) }

type initPlanner struct {
	root    *initNode
	leaves  []*initNode
	actions []initAction
	enums   map[string]int32
	typeOf  func(Expr) (Type, bool)
	line    int
}

func buildInitNodeTree(typ Type, off int, line int) *initNode {
	n := &initNode{typ: typ, off: off}
	if typeIsArray(typ) {
		elem := typeArrayElem(typ)
		count := typeArrayLen(typ)
		stride := typeSize(elem)
		if stride < 1 {
			stride = 1
		}
		for i := 0; i < count; i++ {
			child := buildInitNodeTree(elem, off+i*stride, line)
			n.children = append(n.children, child)
		}
		return n
	}
	if typ.Kind == TypeStruct || typ.Kind == TypeUnion {
		layouts, _, err := structFieldLayouts(typ)
		if err != nil {
			panic(&CompileError{Line: line, Msg: err.Error()})
		}
		for i, f := range typ.Fields {
			fl := layouts[i]
			child := buildInitNodeTree(f.Type, off+fl.Offset, line)
			if fl.BitWidth > 0 {
				bit := fl
				child.bit = &bit
			}
			n.children = append(n.children, child)
		}
	}
	return n
}

func (p *initPlanner) flatten(n *initNode) {
	n.start = len(p.leaves)
	if len(n.children) == 0 {
		p.leaves = append(p.leaves, n)
		n.end = len(p.leaves)
		return
	}
	for _, c := range n.children {
		p.flatten(c)
	}
	n.end = len(p.leaves)
}

func (p *initPlanner) directChildStartingAt(n *initNode, leaf int) *initNode {
	for _, c := range n.children {
		if c.start == leaf {
			return c
		}
	}
	return nil
}

func (p *initPlanner) leafAt(leaf int) *initNode {
	if leaf < 0 || leaf >= len(p.leaves) {
		return nil
	}
	return p.leaves[leaf]
}

func isCharArrayType(t Type) bool {
	if !typeIsArray(t) {
		return false
	}
	e := typeArrayElem(t)
	return e.Kind == TypeChar || e.Kind == TypeShort
}

func unwrapScalarInit(e Expr) Expr {
	for {
		if cl, ok := e.(*CompoundLit); ok && !typeIsAggregate(cl.Type) {
			e = cl.Init
			continue
		}
		il, ok := e.(*InitList)
		if !ok {
			return e
		}
		if len(il.Elems) == 0 {
			return &IntLit{Line: il.Line, Val: 0}
		}
		e = il.Elems[0]
	}
}

func unwrapStringBrace(e Expr) (*StringLit, bool) {
	for {
		if s, ok := e.(*StringLit); ok {
			return s, true
		}
		il, ok := e.(*InitList)
		if !ok || len(il.Elems) != 1 || len(il.designatorsAt(0)) != 0 {
			return nil, false
		}
		e = il.Elems[0]
	}
}

func scalarLeafCount(t Type) int {
	if typeIsArray(t) {
		n := typeArrayLen(t)
		if n < 1 {
			return 1
		}
		e := scalarLeafCount(typeArrayElem(t))
		if e < 1 {
			e = 1
		}
		return n * e
	}
	if t.Kind == TypeStruct {
		n := 0
		for _, f := range t.Fields {
			n += scalarLeafCount(f.Type)
		}
		if n < 1 {
			return 1
		}
		return n
	}
	if t.Kind == TypeUnion {
		n := 0
		for _, f := range t.Fields {
			k := scalarLeafCount(f.Type)
			if k > n {
				n = k
			}
		}
		if n < 1 {
			return 1
		}
		return n
	}
	return 1
}

func initItemCoversWhole(elem Type, e Expr) bool {
	if _, ok := e.(*InitList); ok {
		return true
	}
	if _, ok := e.(*CompoundLit); ok {
		return true
	}
	if isCharArrayType(elem) {
		if _, ok := unwrapStringBrace(e); ok {
			return true
		}
	}
	if elem.Kind == TypeStruct || elem.Kind == TypeUnion {
		switch e.(type) {
		case *CallExpr, *MemberExpr, *IndexExpr, *Ident:
			return true
		}
	}
	return false
}

// inferArrayInitLength determines the element count of an unsized outer array
// from its initializer, accounting for brace-enclosed strings and flat brace
// elision into nested arrays/structs.
func inferArrayInitLength(elem Type, init Expr, enums map[string]int32) int {
	if isCharArrayType(Type{Kind: TypeArray, Elem: &elem, Dims: []int{0}}) {
		if s, ok := unwrapStringBrace(init); ok {
			return len(s.Val) + 1
		}
	}
	il, ok := init.(*InitList)
	if !ok {
		return -1
	}
	maxN := 0
	next := 0
	for i := 0; i < len(il.Elems); {
		des := il.designatorsAt(i)
		idx := next
		if len(des) > 0 {
			if des[0].Field != "" || des[0].Index == nil {
				return -1
			}
			v, ok := constEvalFull(enums, des[0].Index)
			if !ok || int32(v) < 0 {
				return -1
			}
			idx = int(int32(v))
			next = idx
		}
		if idx+1 > maxN {
			maxN = idx + 1
		}
		if len(des) > 1 || initItemCoversWhole(elem, il.Elems[i]) || !typeIsAggregate(elem) {
			i++
			next = idx + 1
			continue
		}
		// Brace elision: this element consumes up to its scalar leaf count
		// following items, stopping at a designator for the outer level.
		want := scalarLeafCount(elem)
		got := 0
		for got < want && i < len(il.Elems) && len(il.designatorsAt(i)) == 0 {
			if _, ok := il.Elems[i].(*InitList); ok {
				got = want
				i++
				break
			}
			i++
			got++
		}
		if got == 0 {
			i++
		}
		next = idx + 1
	}
	return maxN
}

func sameAggregateKind(a, b Type) bool {
	if (a.Kind != TypeStruct && a.Kind != TypeUnion) || a.Kind != b.Kind {
		return false
	}
	if a.Tag != "" || b.Tag != "" {
		return a.Tag == b.Tag
	}
	if len(a.Fields) != len(b.Fields) {
		return false
	}
	for i := range a.Fields {
		if a.Fields[i].Name != b.Fields[i].Name {
			return false
		}
	}
	return typeSize(a) == typeSize(b)
}

func (p *initPlanner) isWholeAggregateValue(n *initNode, e Expr) bool {
	if cl, ok := e.(*CompoundLit); ok {
		return sameAggregateKind(n.typ, cl.Type)
	}
	if isCharArrayType(n.typ) {
		if _, ok := unwrapStringBrace(e); ok {
			return true
		}
		return false
	}
	if n.typ.Kind != TypeStruct && n.typ.Kind != TypeUnion {
		return false
	}
	if p.typeOf == nil {
		return false
	}
	t, ok := p.typeOf(e)
	if !ok {
		return false
	}
	return sameAggregateKind(n.typ, t)
}

func (p *initPlanner) addScalarAction(n *initNode, e Expr) {
	if n.bit != nil {
		p.actions = append(p.actions, initAction{kind: initScalar, off: n.off, typ: n.typ, bit: n.bit, expr: unwrapScalarInit(e)})
		return
	}
	p.actions = append(p.actions, initAction{kind: initScalar, off: n.off, typ: n.typ, expr: unwrapScalarInit(e)})
}

func (p *initPlanner) addStringAction(n *initNode, e Expr) {
	s, ok := unwrapStringBrace(e)
	if !ok {
		panic(&CompileError{Line: exprLine(e), Msg: "expected a string initializer"})
	}
	p.actions = append(p.actions, initAction{kind: initString, off: n.off, typ: n.typ, expr: s})
}

func (p *initPlanner) applyNodeAtItem(n *initNode, il *InitList, i int) int {
	if len(n.children) == 0 {
		if n.bit == nil && typeIsAggregate(n.typ) {
			return i
		}
		p.addScalarAction(n, il.Elems[i])
		return i + 1
	}
	if _, ok := il.Elems[i].(*InitList); ok {
		p.fillBraced(n, il.Elems[i].(*InitList))
		return i + 1
	}
	if isCharArrayType(n.typ) {
		if _, ok := unwrapStringBrace(il.Elems[i]); ok {
			p.addStringAction(n, il.Elems[i])
			return i + 1
		}
	}
	if cl, ok := il.Elems[i].(*CompoundLit); ok && sameAggregateKind(n.typ, cl.Type) {
		if inner, ok := cl.Init.(*InitList); ok {
			p.fillBraced(n, inner)
			return i + 1
		}
	}
	if p.isWholeAggregateValue(n, il.Elems[i]) {
		p.actions = append(p.actions, initAction{kind: initAggCopy, off: n.off, typ: n.typ, expr: il.Elems[i]})
		return i + 1
	}
	// C brace elision: consume consecutive initializers from this list until
	// this aggregate subobject is filled or the list ends / a designator
	// belonging to an outer brace level appears.
	return p.fillFlat(n, il, i)
}

func (p *initPlanner) fillFlat(n *initNode, il *InitList, i int) int {
	limit := len(n.children)
	if n.typ.Kind == TypeUnion && limit > 1 {
		limit = 1
	}
	for ci := 0; ci < limit; ci++ {
		if i >= len(il.Elems) || len(il.designatorsAt(i)) > 0 {
			return i
		}
		c := n.children[ci]
		if len(c.children) == 0 {
			if c.bit == nil && typeIsAggregate(c.typ) {
				return i
			}
			p.addScalarAction(c, il.Elems[i])
			i++
			continue
		}
		if _, ok := il.Elems[i].(*InitList); ok {
			p.fillBraced(c, il.Elems[i].(*InitList))
			i++
			continue
		}
		if isCharArrayType(c.typ) {
			if _, ok := unwrapStringBrace(il.Elems[i]); ok {
				p.addStringAction(c, il.Elems[i])
				i++
				continue
			}
		}
		if p.isWholeAggregateValue(c, il.Elems[i]) {
			p.actions = append(p.actions, initAction{kind: initAggCopy, off: c.off, typ: c.typ, expr: il.Elems[i]})
			i++
			continue
		}
		i = p.fillFlat(c, il, i)
	}
	return i
}

func (p *initPlanner) resolveDesignator(root *initNode, des []InitDesignator, line int) *initNode {
	n := root
	for _, d := range des {
		if d.Field != "" {
			if n.typ.Kind != TypeStruct && n.typ.Kind != TypeUnion {
				panic(&CompileError{Line: d.Line, Msg: fmt.Sprintf("field designator for non-aggregate type %s", n.typ.String())})
			}
			idx := -1
			for i, f := range n.typ.Fields {
				if f.Name == d.Field {
					idx = i
					break
				}
			}
			if idx < 0 {
				panic(&CompileError{Line: d.Line, Msg: fmt.Sprintf("no member named %q in %s", d.Field, n.typ.String())})
			}
			if idx >= len(n.children) {
				panic(&CompileError{Line: d.Line, Msg: "bad member designator"})
			}
			n = n.children[idx]
			continue
		}
		if !typeIsArray(n.typ) {
			panic(&CompileError{Line: d.Line, Msg: fmt.Sprintf("array designator for non-array type %s", n.typ.String())})
		}
		if d.Index == nil {
			panic(&CompileError{Line: d.Line, Msg: "array designator requires an index"})
		}
		v, ok := constEvalFull(p.enums, d.Index)
		if !ok {
			panic(&CompileError{Line: d.Line, Msg: "array designator index is not a constant expression"})
		}
		idx := int(int32(v))
		if idx < 0 || idx >= len(n.children) {
			panic(&CompileError{Line: d.Line, Msg: fmt.Sprintf("array designator index %d out of bounds", idx)})
		}
		n = n.children[idx]
	}
	_ = line
	return n
}

func (p *initPlanner) fillBraced(n *initNode, il *InitList) {
	if n.typ.Kind != TypeStruct && n.typ.Kind != TypeUnion && !typeIsArray(n.typ) {
		// Scalar braces: { expr }.
		if len(il.Elems) > 0 {
			p.addScalarAction(n, il.Elems[0])
		}
		return
	}
	if isCharArrayType(n.typ) && len(il.Elems) == 1 && len(il.designatorsAt(0)) == 0 {
		if _, ok := unwrapStringBrace(il.Elems[0]); ok {
			p.addStringAction(n, il.Elems[0])
			return
		}
	}
	if len(n.children) == 0 {
		return
	}
	unionPos := 0
	nextLeaf := n.start
	for i := 0; i < len(il.Elems); {
		des := il.designatorsAt(i)
		if len(des) > 0 {
			sel := p.resolveDesignator(n, des, il.Line)
			next := p.applyNodeAtItem(sel, il, i)
			if next <= i {
				next = i + 1
			}
			i = next
			nextLeaf = sel.end
			if n.typ.Kind == TypeUnion && i < len(il.Elems) {
				// Only one member of a union is initialized; ignore trailing
				// positional entries as the previous frontend did.
				break
			}
			continue
		}
		if n.typ.Kind == TypeUnion {
			if unionPos > 0 {
				break
			}
			unionPos++
			c := n.children[0]
			i = p.applyNodeAtItem(c, il, i)
			nextLeaf = c.end
			continue
		}
		if nextLeaf >= n.end {
			break
		}
		var target *initNode
		if c := p.directChildStartingAt(n, nextLeaf); c != nil {
			target = c
		} else {
			target = p.leafAt(nextLeaf)
		}
		if target == nil {
			break
		}
		i = p.applyNodeAtItem(target, il, i)
		if i <= 0 {
			i = 1
		}
		if target.end > nextLeaf {
			nextLeaf = target.end
		} else {
			nextLeaf++
		}
	}
}

func buildInitPlanWithTypes(typ Type, init Expr, enums map[string]int32, typeOf func(Expr) (Type, bool), line int) []initAction {
	p := &initPlanner{enums: enums, typeOf: typeOf, line: line}
	p.planTop(typ, init)
	return p.actions
}

func buildInitPlan(typ Type, init Expr, enums map[string]int32, line int) []initAction {
	return buildInitPlanWithTypes(typ, init, enums, nil, line)
}

func (p *initPlanner) planTop(typ Type, init Expr) {
	if !typeIsAggregate(typ) {
		root := &initNode{typ: typ}
		p.root = root
		p.leaves = []*initNode{root}
		p.addScalarAction(root, init)
		return
	}
	root := buildInitNodeTree(typ, 0, p.line)
	p.root = root
	p.flatten(root)
	if il, ok := init.(*InitList); ok {
		p.fillBraced(root, il)
		return
	}
	if isCharArrayType(typ) {
		if _, ok := unwrapStringBrace(init); ok {
			p.addStringAction(root, init)
			return
		}
	}
	if cl, ok := init.(*CompoundLit); ok && sameAggregateKind(typ, cl.Type) {
		if il, ok := cl.Init.(*InitList); ok {
			p.fillBraced(root, il)
			return
		}
	}
	if p.isWholeAggregateValue(root, init) {
		p.actions = append(p.actions, initAction{kind: initAggCopy, off: 0, typ: typ, expr: init})
		return
	}
	panic(&CompileError{Line: pthreadLine(init, p.line), Msg: "aggregate initializer is not an aggregate value"})
}

func pthreadLine(e Expr, fallback int) int {
	if l := exprLine(e); l > 0 {
		return l
	}
	return fallback
}

// ---- concrete global/static image filling ----

func fillGlobalPlan(ctx *fullCtx, typ Type, init Expr, data []byte, relocs *[]GlobalReloc, line int) {
	typeOf := func(e Expr) (Type, bool) {
		return tryTypeOfGlobalExpr(ctx, e)
	}
	acts := buildInitPlanWithTypes(typ, init, ctx.prog.Enums, typeOf, line)
	for _, a := range acts {
		switch a.kind {
		case initScalar:
			fillGlobalScalarAction(ctx, a, data, relocs, line)
		case initString:
			s := a.expr.(*StringLit)
			copyStringToData(typAtOff(a.typ), s, data, a.off)
		case initAggCopy:
			panic(&CompileError{Line: exprLine(a.expr), Msg: "initializer element is not a compile-time constant"})
		}
	}
}

func typAtOff(t Type) Type { return t }

func copyStringToData(typ Type, s *StringLit, data []byte, off int) {
	es := typeSize(typeArrayElem(typ))
	if es < 1 {
		es = 1
	}
	nbytes := typeSize(typ)
	for i := 0; i < len(s.Val) && off+i*es+es <= off+nbytes && off+i*es < len(data); i++ {
		v := uint32(s.Val[i])
		for b := 0; b < es; b++ {
			if off+i*es+b < len(data) {
				data[off+i*es+b] = byte(v >> (8 * uint(b)))
			}
		}
	}
}

func writeGlobalLE(data []byte, off int, sz int, v uint32) {
	for i := 0; i < sz; i++ {
		if off+i >= 0 && off+i < len(data) {
			data[off+i] = byte(v >> (8 * uint(i)))
		}
	}
}

func writeGlobalBitfield(data []byte, off int, bit *fieldLayout, v uint32) {
	if bit == nil {
		return
	}
	sz := bit.StorageSize
	if sz <= 0 {
		sz = 4
	}
	if sz > 4 {
		sz = 4
	}
	if bit.StorageSize == 0 {
		sz = 0
	}
	if bit.StorageSize == 0 {
		sz = 4
	}
	var unit uint32
	for i := 0; i < sz; i++ {
		if off+i < len(data) {
			unit |= uint32(data[off+i]) << (8 * uint(i))
		}
	}
	bw := bit.BitWidth
	if bw <= 0 || bw > 32 {
		bw = 32
	}
	var lowMask uint32 = 0xffffffff
	if bw < 32 {
		lowMask = (uint32(1) << uint(bw)) - 1
	}
	shift := uint(bit.BitOffset)
	mask := lowMask << shift
	unit = (unit &^ mask) | ((v << shift) & mask)
	for i := 0; i < sz; i++ {
		if off+i < len(data) {
			data[off+i] = byte(unit >> (8 * uint(i)))
		}
	}
}

// constEvalWideExpr evaluates the subset of 64-bit constant expressions that
// contain a >32-bit literal, for static initializers. Narrow expressions keep
// using the 32-bit typed evaluator so their sign extension rules are unchanged.
func constEvalWideExpr(e Expr) (uint64, bool) {
	switch x := e.(type) {
	case *IntLit:
		if !x.Wide {
			return 0, false
		}
		return x.Val64, true
	case *UnaryExpr:
		v, ok := constEvalWideExpr(x.X)
		if !ok {
			return 0, false
		}
		switch x.Op {
		case TPlus:
			return v, true
		case TMinus:
			return -v, true
		case TTilde:
			return ^v, true
		}
	case *CastExpr:
		if !typeIsInteger(x.Type) {
			return 0, false
		}
		v, ok := constEvalWideExpr(x.X)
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
				return uint64(v & 0xff), true
			}
			return uint64(int64(int8(v))), true
		case TypeShort:
			if x.Type.Unsigned {
				return uint64(v & 0xffff), true
			}
			return uint64(int64(int16(v))), true
		case TypeInt, TypeLong, TypeEnum:
			if x.Type.Unsigned {
				return uint64(uint32(v)), true
			}
			return uint64(int64(int32(v))), true
		case TypeLongLong:
			return v, true
		}
	}
	return 0, false
}

func fillGlobalScalarAction(ctx *fullCtx, a initAction, data []byte, relocs *[]GlobalReloc, line int) {
	typ := a.typ
	if typ.Kind == TypeFloat || typ.Kind == TypeDouble || typ.Kind == TypeLongDouble {
		var bits uint32
		if ctx.prog.FixedFloat {
			typeOf := func(x Expr) (Type, bool) { return tryTypeOfGlobalExpr(ctx, x) }
			v, isf, ok := constEvalFixedExpr(ctx.prog.Enums, typeOf, a.expr)
			if !ok {
				panic(&CompileError{Line: exprLine(a.expr), Msg: "initializer element is not a compile-time constant"})
			}
			if !isf {
				v = int32(uint32(v) << 16)
			}
			bits = uint32(v)
		} else if v, ok := constEvalFloatExpr(ctx.prog.Enums, a.expr); ok {
			bits = math.Float32bits(float32(v))
		} else if v, ok := constEvalFull(ctx.prog.Enums, a.expr); ok {
			bits = math.Float32bits(float32(int32(v)))
		} else {
			panic(&CompileError{Line: exprLine(a.expr), Msg: "initializer element is not a compile-time constant"})
		}
		if typ.Kind == TypeFloat {
			writeGlobalLE(data, a.off, 4, bits)
		} else {
			writeGlobalLE(data, a.off, 4, bits)
			writeGlobalLE(data, a.off+4, 4, 0)
		}
		return
	}
	if typ.Kind == TypePtr {
		if sym, addend, ok := evalStaticAddrValue(ctx, a.expr); ok {
			*relocs = append(*relocs, GlobalReloc{Offset: a.off, Sym: sym, Addend: addend})
			writeGlobalLE(data, a.off, 4, 0)
			return
		}
		if v, ok := constEvalFullCtx(ctx, a.expr); ok {
			writeGlobalLE(data, a.off, 4, v)
			return
		}
		panic(&CompileError{Line: exprLine(a.expr), Msg: "initializer element is not a compile-time constant"})
	}
	if typ.Kind == TypeLongLong {
		if w, okw := constEvalWideExpr(a.expr); okw {
			writeGlobalLE(data, a.off, 4, uint32(w))
			writeGlobalLE(data, a.off+4, 4, uint32(w>>32))
			return
		}
	}
	v, ok := constEvalFullCtx(ctx, a.expr)
	if !ok && ctx.prog.FixedFloat {
		typeOf := func(x Expr) (Type, bool) { return tryTypeOfGlobalExpr(ctx, x) }
		if fv, isf, okf := constEvalFixedExpr(ctx.prog.Enums, typeOf, a.expr); okf {
			if isf {
				fv = fv >> 16
			}
			v = uint32(fv)
			ok = true
		}
	}
	if !ok && !ctx.prog.FixedFloat {
		if fv, okf := constEvalFloatExpr(ctx.prog.Enums, a.expr); okf {
			v = uint32(int32(fv))
			ok = true
		}
	}
	if !ok {
		panic(&CompileError{Line: exprLine(a.expr), Msg: "initializer element is not a compile-time constant"})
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
		} else {
			v = 0
		}
	}
	if a.bit != nil {
		writeGlobalBitfield(data, a.off, a.bit, v)
		return
	}
	sz := typeSize(typ)
	if sz == 8 {
		writeGlobalLE(data, a.off, 4, v)
		var hi uint32
		if !typeIsUnsigned(typ) && typ.Kind != TypePtr && int32(v) < 0 {
			hi = 0xffffffff
		}
		writeGlobalLE(data, a.off+4, 4, hi)
		return
	}
	if sz != 1 && sz != 2 && sz != 4 {
		panic(&CompileError{Line: line, Msg: fmt.Sprintf("unsupported scalar initializer size %d", sz)})
	}
	writeGlobalLE(data, a.off, sz, v)
}

func constEvalFloatExpr(enums map[string]int32, e Expr) (float64, bool) {
	if !constExprHasFloat(e) {
		if v, t, ok := constEvalIntTyped(enums, nil, e); ok {
			if typeIsUnsigned(t) || t.Kind == TypePtr {
				return float64(uint32(v)), true
			}
			return float64(int32(v)), true
		}
	}
	switch x := e.(type) {
	case *FloatLit:
		return x.Val, true
	case *CompoundLit:
		if !typeIsAggregate(x.Type) {
			return constEvalFloatExpr(enums, x.Init)
		}
	case *IntLit:
		if x.U {
			return float64(uint32(x.Val)), true
		}
		return float64(x.Val), true
	case *CharLit:
		return float64(x.Val), true
	case *Ident:
		if v, ok := enums[x.Name]; ok {
			return float64(v), true
		}
	case *UnaryExpr:
		v, ok := constEvalFloatExpr(enums, x.X)
		if !ok {
			return 0, false
		}
		switch x.Op {
		case TPlus:
			return v, true
		case TMinus:
			return -v, true
		}
	case *BinaryExpr:
		a, oka := constEvalFloatExpr(enums, x.X)
		b, okb := constEvalFloatExpr(enums, x.Y)
		if !oka || !okb {
			return 0, false
		}
		switch x.Op {
		case TPlus:
			return a + b, true
		case TMinus:
			return a - b, true
		case TStar:
			return a * b, true
		case TSlash:
			return a / b, true
		case TEq:
			return boolFloat(a == b), true
		case TNe:
			return boolFloat(a != b), true
		case TLt:
			return boolFloat(a < b), true
		case TLe:
			return boolFloat(a <= b), true
		case TGt:
			return boolFloat(a > b), true
		case TGe:
			return boolFloat(a >= b), true
		}
	case *CastExpr:
		if typeIsFloat(x.Type) {
			if v, ok := constEvalFloatExpr(enums, x.X); ok {
				return v, true
			}
			if v, ok := constEvalFull(enums, x.X); ok {
				return float64(int32(v)), true
			}
			return 0, false
		}
		if !typeIsInteger(x.Type) {
			return 0, false
		}
		if v, ok := constEvalFloatExpr(enums, x.X); ok {
			switch x.Type.Kind {
			case TypeChar:
				if x.Type.Unsigned {
					return float64(uint32(int32(v)) & 0xff), true
				}
				return float64(int32(int8(int32(v)))), true
			case TypeShort:
				if x.Type.Unsigned {
					return float64(uint32(int32(v)) & 0xffff), true
				}
				return float64(int32(int16(int32(v)))), true
			}
			return float64(int32(v)), true
		}
	case *CondExpr:
		c, ok := constEvalFull(enums, x.Cond)
		if !ok {
			if cf, okf := constEvalFloatExpr(enums, x.Cond); okf {
				if cf != 0 {
					return constEvalFloatExpr(enums, x.Then)
				}
				return constEvalFloatExpr(enums, x.Else)
			}
			return 0, false
		}
		if c != 0 {
			return constEvalFloatExpr(enums, x.Then)
		}
		return constEvalFloatExpr(enums, x.Else)
	}
	return 0, false
}

func constExprHasFloat(e Expr) bool {
	switch x := e.(type) {
	case *FloatLit:
		return true
	case *IntLit, *CharLit, *Ident, *SizeofExpr, *AlignofExpr:
		return false
	case *CastExpr:
		return typeIsFloat(x.Type) || constExprHasFloat(x.X)
	case *CompoundLit:
		if typeIsFloat(x.Type) {
			return true
		}
		return constExprHasFloat(x.Init)
	case *UnaryExpr:
		return constExprHasFloat(x.X)
	case *BinaryExpr:
		return constExprHasFloat(x.X) || constExprHasFloat(x.Y)
	case *CondExpr:
		return constExprHasFloat(x.Cond) || constExprHasFloat(x.Then) || constExprHasFloat(x.Else)
	case *InitList:
		for _, el := range x.Elems {
			if constExprHasFloat(el) {
				return true
			}
		}
	}
	return false
}

func boolFloat(b bool) float64 {
	if b {
		return 1
	}
	return 0
}

// ---- static address constant evaluation ----

func tryTypeOfGlobalExpr(ctx *fullCtx, e Expr) (Type, bool) {
	switch x := e.(type) {
	case *FloatLit:
		return x.Type, true
	case *IntLit:
		if x.Wide {
			return Type{Kind: TypeLongLong, Unsigned: x.U}, true
		}
		return Type{Kind: TypeInt, Unsigned: x.U}, true
	case *CharLit:
		return Type{Kind: TypeInt}, true
	case *StringLit:
		t := plainCharType(ctx.prog)
		n := len(x.Val) + 1
		return Type{Kind: TypeArray, Elem: &t, Dims: []int{n}, ArrayLen: n}, true
	case *Ident:
		if gv, ok := ctxLookupGlobal(ctx, x.Name); ok {
			return gv.Type, true
		}
		if _, ok := ctx.prog.Enums[x.Name]; ok {
			return Type{Kind: TypeInt}, true
		}
		if ctx.funcNames[x.Name] {
			return Type{Kind: TypeFunc}, true
		}
	case *CompoundLit:
		return x.Type, true
	case *CastExpr:
		return x.Type, true
	case *MemberExpr:
		bt, ok := tryTypeOfGlobalExpr(ctx, x.X)
		if !ok {
			return Type{}, false
		}
		if x.Arrow {
			bt = typeElemOr(bt)
		}
		if fi, ok := typeFieldInfo(bt, x.Name); ok {
			return fi.Type, true
		}
	case *IndexExpr:
		bt, ok := tryTypeOfGlobalExpr(ctx, x.X)
		if !ok {
			return Type{}, false
		}
		if typeIsArray(bt) {
			return typeArrayElem(bt), true
		}
		if typeIsPtr(bt) {
			return typeElemOr(bt), true
		}
	case *UnaryExpr:
		if x.Op == TStar {
			bt, ok := tryTypeOfGlobalExpr(ctx, x.X)
			if ok && typeIsPtr(bt) {
				return typeElemOr(bt), true
			}
		}
		if x.Op == TAmp {
			if bt, ok := tryTypeOfGlobalExpr(ctx, x.X); ok {
				return ptrTo(bt), true
			}
		}
	}
	return Type{}, false
}

func evalStaticAddrValue(ctx *fullCtx, e Expr) (string, int32, bool) {
	return evalStaticAddrValueRec(ctx, e, false)
}

// evalStaticAddrValueRec evaluates a pointer-valued static expression to a
// symbol plus byte addend. rawLValue requests the address of an lvalue instead
// of its value (used by unary &).
func evalStaticAddrValueRec(ctx *fullCtx, e Expr, wantAddr bool) (string, int32, bool) {
	switch x := e.(type) {
	case *StringLit:
		if wantAddr {
			return "", 0, false
		}
		return ctx.internString(x.Val), 0, true
	case *Ident:
		if gv, ok := ctxLookupGlobal(ctx, x.Name); ok {
			if wantAddr || typeIsArray(gv.Type) || gv.Type.Kind == TypeFunc {
				return gv.Name, 0, true
			}
			return "", 0, false
		}
		if ctx.funcNames[x.Name] {
			return x.Name, 0, true
		}
	case *CompoundLit:
		if typeIsAggregate(x.Type) {
			name := ctx.internCompoundLiteral(x)
			return name, 0, true
		}
	case *CastExpr:
		if x.Type.Kind == TypePtr && !wantAddr {
			return evalStaticAddrValueRec(ctx, x.X, false)
		}
	case *UnaryExpr:
		switch x.Op {
		case TAmp:
			if wantAddr {
				return "", 0, false
			}
			if id, ok := x.X.(*Ident); ok && ctx.funcNames[id.Name] {
				if _, isG := ctxLookupGlobal(ctx, id.Name); !isG {
					return id.Name, 0, true
				}
			}
			return staticLValueAddr(ctx, x.X)
		case TStar:
			if wantAddr {
				return "", 0, false
			}
			if id, ok := x.X.(*Ident); ok {
				// *&arr-like expressions are unusual; generic pointer value
				// below handles them.
				_ = id
			}
			return evalStaticAddrValueRec(ctx, x.X, false)
		}
	case *BinaryExpr:
		if wantAddr {
			return "", 0, false
		}
		switch x.Op {
		case TPlus:
			if sym, add, ok := evalStaticAddrValueRec(ctx, x.X, false); ok {
				if v, okc := constEvalFull(ctx.prog.Enums, x.Y); okc {
					// Pointer arithmetic scales by the pointed-to element type.
					scale := int32(1)
					if t, tok := tryTypeOfGlobalExpr(ctx, x.X); tok {
						if typeIsArray(t) {
							scale = int32(typeSize(typeArrayElem(t)))
						} else if typeIsPtr(t) {
							scale = int32(typeSize(typeElemOr(t)))
						}
					}
					return sym, add + int32(int32(v)*scale), true
				}
			}
			if sym, add, ok := evalStaticAddrValueRec(ctx, x.Y, false); ok {
				if v, okc := constEvalFull(ctx.prog.Enums, x.X); okc {
					scale := int32(1)
					if t, tok := tryTypeOfGlobalExpr(ctx, x.Y); tok {
						if typeIsArray(t) {
							scale = int32(typeSize(typeArrayElem(t)))
						} else if typeIsPtr(t) {
							scale = int32(typeSize(typeElemOr(t)))
						}
					}
					return sym, add + int32(int32(v)*scale), true
				}
			}
		case TMinus:
			if sym, add, ok := evalStaticAddrValueRec(ctx, x.X, false); ok {
				if v, okc := constEvalFull(ctx.prog.Enums, x.Y); okc {
					scale := int32(1)
					if t, tok := tryTypeOfGlobalExpr(ctx, x.X); tok {
						if typeIsArray(t) {
							scale = int32(typeSize(typeArrayElem(t)))
						} else if typeIsPtr(t) {
							scale = int32(typeSize(typeElemOr(t)))
						}
					}
					return sym, add - int32(int32(v)*scale), true
				}
			}
		}
	case *MemberExpr, *IndexExpr:
		if wantAddr {
			return staticLValueAddr(ctx, e)
		}
		if t, ok := tryTypeOfGlobalExpr(ctx, e); ok && (typeIsArray(t) || t.Kind == TypeFunc) {
			return staticLValueAddr(ctx, e)
		}
		return "", 0, false
	}
	return "", 0, false
}

func (ctx *fullCtx) internCompoundLiteral(cl *CompoundLit) string {
	name := fmt.Sprintf("__rv_cl_%d", ctx.clSeq)
	ctx.clSeq++
	idx := len(ctx.mod.Globals)
	ctx.mod.GlobalIndex[name] = idx
	ctx.mod.Globals = append(ctx.mod.Globals, &GlobalVar{Name: name, Rich: true, Type: cl.Type, Line: cl.Line})
	gv := buildGlobalFromDecl(ctx, name, cl.Type, cl.Init, false, false, cl.Line)
	ctx.mod.Globals[idx] = gv
	return name
}

func staticLValueAddr(ctx *fullCtx, e Expr) (string, int32, bool) {
	switch x := e.(type) {
	case *Ident:
		if gv, ok := ctxLookupGlobal(ctx, x.Name); ok {
			return gv.Name, 0, true
		}
		if ctx.funcNames[x.Name] {
			return x.Name, 0, true
		}
	case *MemberExpr:
		var baseSym string
		var baseAdd int32
		var st Type
		if x.Arrow {
			sym, add, ok := evalStaticAddrValueRec(ctx, x.X, false)
			if !ok {
				return "", 0, false
			}
			t, tok := tryTypeOfGlobalExpr(ctx, x.X)
			if !tok || !typeIsPtr(t) {
				return "", 0, false
			}
			baseSym, baseAdd, st = sym, add, typeElemOr(t)
		} else {
			sym, add, ok := staticLValueAddr(ctx, x.X)
			if !ok {
				return "", 0, false
			}
			t, tok := tryTypeOfGlobalExpr(ctx, x.X)
			if !tok {
				return "", 0, false
			}
			baseSym, baseAdd, st = sym, add, t
		}
		if fi, ok := typeFieldInfo(st, x.Name); ok {
			return baseSym, baseAdd + int32(fi.Offset), true
		}
	case *IndexExpr:
		scaleOf := func(bt Type) (int32, bool) {
			if typeIsArray(bt) {
				return int32(typeSize(typeArrayElem(bt))), true
			}
			if typeIsPtr(bt) {
				return int32(typeSize(typeElemOr(bt))), true
			}
			return 0, false
		}
		if sym, add, ok := evalStaticAddrValueRec(ctx, x.X, false); ok {
			t, tok := tryTypeOfGlobalExpr(ctx, x.X)
			if !tok {
				return "", 0, false
			}
			if sc, ok := scaleOf(t); ok {
				if v, okc := constEvalFull(ctx.prog.Enums, x.Idx); okc {
					return sym, add + int32(int32(v))*sc, true
				}
			}
		}
		// Commutative integer[pointer] form.
		if sym, add, ok := evalStaticAddrValueRec(ctx, x.Idx, false); ok {
			t, tok := tryTypeOfGlobalExpr(ctx, x.Idx)
			if !tok {
				return "", 0, false
			}
			if sc, ok := scaleOf(t); ok {
				if v, okc := constEvalFull(ctx.prog.Enums, x.X); okc {
					return sym, add + int32(int32(v))*sc, true
				}
			}
		}
	case *StringLit:
		return ctx.internString(x.Val), 0, true
	case *CompoundLit:
		if typeIsAggregate(x.Type) {
			return ctx.internCompoundLiteral(x), 0, true
		}
	case *UnaryExpr:
		if x.Op == TStar {
			// *ptr as lvalue: address equals the pointer value.
			return evalStaticAddrValueRec(ctx, x.X, false)
		}
	}
	return "", 0, false
}

// ---- local runtime emission ----

func (l *fullLowerer) tryTypeOfInitExpr(e Expr) (t Type, ok bool) {
	defer func() {
		if r := recover(); r != nil {
			if _, isCE := r.(*CompileError); isCE {
				t, ok = Type{}, false
				return
			}
			panic(r)
		}
	}()
	return l.typeOfExpr(e), true
}

func (l *fullLowerer) storeScalarAt(addr Operand, off int32, typ Type, expr Expr, line int) {
	v := l.evalExpr(expr)
	if v.void {
		l.errf(exprLine(expr), "void value in initializer")
	}
	conv := l.convertToType(v, typ, line)
	if typ.Kind == TypeLongLong {
		l.emit(Instr{Op: OpStore, X: addr, Offset: off, Width: 4, Y: conv.op, Line: line})
		l.emit(Instr{Op: OpStore, X: addr, Offset: off + 4, Width: 4, Y: conv.hi, Line: line})
		return
	}
	if typ.Kind == TypeDouble || typ.Kind == TypeLongDouble {
		l.emit(Instr{Op: OpStore, X: addr, Offset: off, Width: 4, Y: conv.op, Line: line})
		l.emit(Instr{Op: OpStore, X: addr, Offset: off + 4, Width: 4, Y: immOp(0), Line: line})
		return
	}
	w := l.memWidth(typ, line)
	l.emit(Instr{Op: OpStore, X: addr, Offset: off, Width: w, Y: conv.op, Line: line})
}

func (l *fullLowerer) emitInitPlan(addr Operand, typ Type, init Expr, line int) {
	typeOf := func(e Expr) (Type, bool) { return l.tryTypeOfInitExpr(e) }
	acts := buildInitPlanWithTypes(typ, init, l.prog.Enums, typeOf, line)
	for _, a := range acts {
		switch a.kind {
		case initScalar:
			if a.bit != nil {
				lv := flvalue{kind: flvMem, addr: addr, off: int32(a.off), typ: a.typ,
					bitWidth: a.bit.BitWidth, bitOffset: a.bit.BitOffset, storageSize: a.bit.StorageSize}
				v := l.evalExpr(unwrapScalarInit(a.expr))
				if v.void {
					l.errf(exprLine(a.expr), "void value in initializer")
				}
				l.writeBitfield(lv, v, line)
				continue
			}
			l.storeScalarAt(addr, int32(a.off), a.typ, a.expr, line)
		case initString:
			s := a.expr.(*StringLit)
			name := l.internString(s.Val)
			strAddr := l.emitDef(Instr{Op: OpAddrGlobal, SymName: name, Line: line}, ptrTo(plainCharType(l.prog)))
			n := typeSize(a.typ)
			if len(s.Val)+1 < n {
				n = len(s.Val) + 1
			}
			dst := l.addImm(addr, int32(a.off), ptrTo(a.typ), line)
			l.emitMemcpy(dst, strAddr, n, line)
		case initAggCopy:
			v := l.evalExpr(a.expr)
			if v.void || !v.agg {
				l.errf(exprLine(a.expr), "aggregate initializer is not an aggregate value")
			}
			dst := l.addImm(addr, int32(a.off), ptrTo(a.typ), line)
			l.emitAggregateCopy(dst, v.op, a.typ, line)
		}
	}
}
