package compiler

import "fmt"

type parser struct {
	toks         []Token
	pos          int
	typedefs     map[string]Type
	tags         map[string]Type
	enums        map[string]int32
	usesFloat    bool
	usesCSC      bool
	usesArgcArgv bool
	// charUnsigned is the target ABI's plain-char signedness. RISC-V defines
	// __CHAR_UNSIGNED__; explicit signed/unsigned char still override it.
	charUnsigned bool
}

func newParser(src string, charUnsigned bool) *parser {
	charTy := Type{Kind: TypeChar, Unsigned: charUnsigned}
	return &parser{
		toks: lexAll(src),
		typedefs: map[string]Type{
			"__builtin_va_list": {Kind: TypePtr, Elem: &charTy},
		},
		tags:         map[string]Type{},
		enums:        map[string]int32{},
		charUnsigned: charUnsigned,
	}
}

func (p *parser) cur() Token { return p.toks[p.pos] }

func (p *parser) peekKind(off int) TokKind {
	i := p.pos + off
	if i >= len(p.toks) {
		return TEOF
	}
	return p.toks[i].Kind
}

func (p *parser) advance() Token {
	t := p.toks[p.pos]
	if p.pos < len(p.toks)-1 {
		p.pos++
	}
	return t
}

func (p *parser) errf(line int, format string, args ...any) {
	panic(&CompileError{Line: line, Msg: fmt.Sprintf(format, args...)})
}

func (p *parser) expect(k TokKind, what string) Token {
	t := p.cur()
	if t.Kind != k {
		p.errf(t.Line, "expected %s, got %q", what, tokenDesc(t))
	}
	return p.advance()
}

func (p *parser) match(k TokKind) bool {
	if p.cur().Kind == k {
		p.advance()
		return true
	}
	return false
}

func tokenDesc(t Token) string {
	if t.Kind == TEOF {
		return "end of file"
	}
	if t.Lit != "" {
		return t.Lit
	}
	return fmt.Sprintf("token %d", int(t.Kind))
}

type declFlags struct {
	typedef  bool
	static   bool
	extern   bool
	inline   bool
	noreturn bool
}

func (p *parser) isQualifier(k TokKind) bool {
	switch k {
	case KConst, KStatic, KExtern, KVolatile, KInline, KTypedef, KRestrict, KNoreturn, KAuto, KRegister:
		return true
	}
	return false
}

func (p *parser) isTypeNameToken(k TokKind, lit string) bool {
	switch k {
	case KInt, TUnsigned, KSigned, KChar, KBool, KShort, KLong, KVoid, KStruct, KUnion, KEnum, KFloat, KDouble, KString:
		return true
	case TIdent:
		_, ok := p.typedefs[lit]
		return ok
	}
	return false
}

func (p *parser) isTypeStart(k TokKind) bool {
	return p.isTypeNameToken(k, p.cur().Lit) || p.isQualifier(k)
}

func (p *parser) isTypeStartAt(off int) bool {
	i := p.pos + off
	if i < 0 || i >= len(p.toks) {
		return false
	}
	t := p.toks[i]
	return p.isTypeNameToken(t.Kind, t.Lit) || p.isQualifier(t.Kind)
}

func ptrTo(elem Type) Type {
	e := elem
	return Type{Kind: TypePtr, Elem: &e}
}

func arrayOf(elem Type, dims []int) Type {
	if len(dims) == 0 {
		return elem
	}
	e := elem
	d := append([]int(nil), dims...)
	// TypeArray is now used uniformly for every array type. Unsigned mirrors
	// the element's signedness so the legacy subset lowering can treat simple
	// int arrays exactly as before.
	return Type{Kind: TypeArray, Unsigned: elem.Unsigned, Elem: &e, Dims: d, ArrayLen: d[0]}
}

type paramInfo struct {
	Name string
	Type Type
	Line int
}

type declResult struct {
	Name     string
	Type     Type
	IsFunc   bool
	FuncRet  Type
	Params   []paramInfo
	Variadic bool
	HasProto bool
	Line     int
}

func (p *parser) skipStaticAssert() {
	p.advance()
	p.expect(TLParen, "'(' after _Static_assert")
	depth := 1
	for depth > 0 && p.cur().Kind != TEOF {
		k := p.advance().Kind
		if k == TLParen {
			depth++
		} else if k == TRParen {
			depth--
		}
	}
	p.expect(TSemi, "';' after _Static_assert")
}

func (p *parser) isAttributeStart() bool {
	t := p.cur()
	if t.Kind != TIdent {
		return false
	}
	switch t.Lit {
	case "__attribute__", "__attribute", "__declspec":
		return true
	}
	return false
}

// skipAttributes consumes GCC/Clang __attribute__((...)) and __declspec(...)
// specifier lists. TinyOS uses them for section/alignment/noreturn hints; the
// backend currently derives the needed behavior from symbol names and
// declaration kinds, so accepting the syntax is what matters here.
func (p *parser) skipAttributes() {
	for p.isAttributeStart() {
		t := p.advance()
		if p.cur().Kind != TLParen {
			p.errf(t.Line, "expected '(' after %s", t.Lit)
		}
		depth := 0
		for p.cur().Kind != TEOF {
			k := p.advance().Kind
			if k == TLParen {
				depth++
			} else if k == TRParen {
				depth--
				if depth == 0 {
					break
				}
			}
		}
	}
}

func (p *parser) parseDeclSpecs() (Type, declFlags) {
	var f declFlags
	line := p.cur().Line
	unsigned := false
	signed := false
	longCount := 0
	shortCount := 0
	hasChar := false
	hasBool := false
	hasInt := false
	hasVoid := false
	hasFloat := false
	hasDouble := false
	hasString := false
	var custom *Type
	for {
		if p.isAttributeStart() {
			p.skipAttributes()
			continue
		}
		switch p.cur().Kind {
		case KTypedef:
			f.typedef = true
			p.advance()
			continue
		case KStatic:
			f.static = true
			p.advance()
			continue
		case KExtern:
			f.extern = true
			p.advance()
			continue
		case KInline:
			f.inline = true
			p.advance()
			continue
		case KNoreturn:
			f.noreturn = true
			p.advance()
			continue
		case KConst, KVolatile, KRestrict, KAuto, KRegister:
			p.advance()
			continue
		case KBool:
			hasBool = true
			p.advance()
			continue
		case TUnsigned:
			unsigned = true
			p.advance()
			continue
		case KSigned:
			signed = true
			p.advance()
			continue
		case KLong:
			longCount++
			p.advance()
			continue
		case KShort:
			shortCount++
			p.advance()
			continue
		case KChar:
			hasChar = true
			p.advance()
			continue
		case KInt:
			hasInt = true
			p.advance()
			continue
		case KVoid:
			hasVoid = true
			p.advance()
			continue
		case KFloat:
			hasFloat = true
			p.usesFloat = true
			p.advance()
			continue
		case KDouble:
			hasDouble = true
			p.usesFloat = true
			p.advance()
			continue
		case KString:
			hasString = true
			p.usesCSC = true
			p.advance()
			continue
		case KStruct, KUnion:
			t := p.parseStructUnionSpec()
			custom = &t
			continue
		case KEnum:
			t := p.parseEnumSpec()
			custom = &t
			continue
		case TIdent:
			if td, ok := p.typedefs[p.cur().Lit]; ok && custom == nil && !hasInt && !hasChar && !hasVoid && !unsigned && !signed && longCount == 0 && shortCount == 0 {
				p.advance()
				t := td
				custom = &t
				continue
			}
		}
		break
	}
	if f.typedef || f.static || f.extern || f.inline || f.noreturn || unsigned || signed || longCount > 0 || shortCount > 0 || hasChar || hasBool || hasInt || hasVoid || hasFloat || hasDouble || hasString || custom != nil {
		// valid specifier set
	} else {
		p.errf(line, "expected a type")
	}
	_ = signed
	if hasString {
		if custom != nil || hasInt || hasChar || hasBool || hasVoid || hasFloat || hasDouble || longCount > 0 || shortCount > 0 {
			p.errf(line, "invalid type specifier combination with string")
		}
		return ptrTo(Type{Kind: TypeChar, Unsigned: p.charUnsigned}), f
	}
	if custom != nil {
		return *custom, f
	}
	if hasFloat {
		if hasDouble || hasChar || hasBool || shortCount > 0 || longCount > 1 || hasVoid {
			p.errf(line, "invalid type specifier combination with float")
		}
		return Type{Kind: TypeFloat}, f
	}
	if hasDouble {
		if hasChar || hasBool || shortCount > 0 || longCount > 1 || hasVoid || hasInt && longCount > 0 {
			p.errf(line, "invalid type specifier combination with double")
		}
		if longCount == 1 {
			return Type{Kind: TypeLongDouble}, f
		}
		return Type{Kind: TypeDouble}, f
	}
	if hasVoid {
		return Type{Kind: TypeVoid}, f
	}
	if hasBool {
		return Type{Kind: TypeBool}, f
	}
	if hasChar {
		return Type{Kind: TypeChar, Unsigned: unsigned || (!signed && p.charUnsigned)}, f
	}
	if shortCount > 0 {
		return Type{Kind: TypeShort, Unsigned: unsigned}, f
	}
	if longCount > 0 {
		if longCount > 1 {
			return Type{Kind: TypeLongLong, Unsigned: unsigned}, f
		}
		return Type{Kind: TypeLong, Unsigned: unsigned}, f
	}
	return Type{Kind: TypeInt, Unsigned: unsigned}, f
}

func (p *parser) parseStructUnionSpec() Type {
	kw := p.advance()
	kind := TypeStruct
	if kw.Kind == KUnion {
		kind = TypeUnion
	}
	tag := ""
	if p.cur().Kind == TIdent {
		tag = p.advance().Lit
	}
	if p.cur().Kind != TLBrace {
		if t, ok := p.tags[tag]; ok {
			return t
		}
		return Type{Kind: kind, Tag: tag}
	}
	p.advance()
	typ := Type{Kind: kind, Tag: tag}
	if tag != "" {
		// allow self-referential pointer fields to resolve the tag
		p.tags[tag] = typ
	}
	for p.cur().Kind != TRBrace && p.cur().Kind != TEOF {
		if p.cur().Kind == KStaticAssert {
			p.skipStaticAssert()
			continue
		}
		baseLine := p.cur().Line
		base, _ := p.parseDeclSpecs()
		if p.match(TSemi) {
			// C11 anonymous struct/union member: union { ... }; inside a struct.
			if base.Kind == TypeStruct || base.Kind == TypeUnion {
				typ.Fields = append(typ.Fields, Field{Type: base, Line: baseLine})
			}
			continue
		}
		for {
			dr := p.parseDeclarator(base, true)
			fld := Field{Name: dr.Name, Type: dr.Type, Line: dr.Line}
			if p.match(TColon) {
				w := p.parseAssignExpr()
				fld.BitWidth = w
				if v, ok := p.constEval(w); ok {
					fld.BitWidthVal = int(v)
				}
			}
			typ.Fields = append(typ.Fields, fld)
			if !p.match(TComma) {
				break
			}
		}
		p.expect(TSemi, "';' after struct field")
	}
	p.expect(TRBrace, "'}' after struct fields")
	if tag != "" {
		// Resolve self-referential pointer fields (struct Node { Node *next; })
		// now that the member list is known.
		for i := range typ.Fields {
			typ.Fields[i].Type = patchIncompleteTagType(typ.Fields[i].Type, typ.Kind, tag, typ)
		}
		p.tags[tag] = typ
		// Complete forward declarations such as "typedef struct Node Node;".
		for name, td := range p.typedefs {
			if (td.Kind == TypeStruct || td.Kind == TypeUnion) && td.Tag == tag && len(td.Fields) == 0 {
				p.typedefs[name] = typ
			}
		}
	}
	return typ
}

func patchIncompleteTagType(t Type, kind TypeKind, tag string, complete Type) Type {
	return patchIncompleteTagTypeVisited(t, kind, tag, complete, map[string]bool{})
}

func patchIncompleteTagTypeVisited(t Type, kind TypeKind, tag string, complete Type, visiting map[string]bool) Type {
	if (t.Kind == TypeStruct || t.Kind == TypeUnion) && t.Tag == tag && len(t.Fields) == 0 {
		return Type{Kind: complete.Kind, Tag: complete.Tag, Fields: complete.Fields}
	}
	if t.Kind == TypeStruct || t.Kind == TypeUnion {
		if t.Tag != "" {
			if visiting[t.Tag] {
				return t
			}
			visiting[t.Tag] = true
			defer delete(visiting, t.Tag)
		}
	}
	if t.Elem != nil {
		e := patchIncompleteTagTypeVisited(*t.Elem, kind, tag, complete, visiting)
		t.Elem = &e
	}
	if t.Ret != nil {
		r := patchIncompleteTagTypeVisited(*t.Ret, kind, tag, complete, visiting)
		t.Ret = &r
	}
	if len(t.Params) > 0 {
		ps := append([]Type(nil), t.Params...)
		for i := range ps {
			ps[i] = patchIncompleteTagTypeVisited(ps[i], kind, tag, complete, visiting)
		}
		t.Params = ps
	}
	if len(t.Fields) > 0 {
		fs := append([]Field(nil), t.Fields...)
		for i := range fs {
			fs[i].Type = patchIncompleteTagTypeVisited(fs[i].Type, kind, tag, complete, visiting)
		}
		t.Fields = fs
	}
	return t
}

func resolveTaggedType(t Type, tags map[string]Type) Type {
	return resolveTaggedTypeVisited(t, tags, map[string]bool{})
}

func resolveTaggedTypeVisited(t Type, tags map[string]Type, visiting map[string]bool) Type {
	if t.Kind == TypeStruct || t.Kind == TypeUnion {
		if t.Tag != "" {
			if visiting[t.Tag] {
				return t
			}
			full := t
			if len(t.Fields) == 0 {
				if def, ok := tags[t.Tag]; ok && len(def.Fields) > 0 {
					full = Type{Kind: def.Kind, Tag: def.Tag, Fields: def.Fields}
				}
			}
			if len(full.Fields) == 0 {
				return full
			}
			visiting[t.Tag] = true
			fs := append([]Field(nil), full.Fields...)
			for i := range fs {
				fs[i].Type = resolveTaggedTypeVisited(fs[i].Type, tags, visiting)
			}
			full.Fields = fs
			delete(visiting, t.Tag)
			return full
		}
	}
	if t.Elem != nil {
		e := resolveTaggedTypeVisited(*t.Elem, tags, visiting)
		t.Elem = &e
	}
	if t.Ret != nil {
		r := resolveTaggedTypeVisited(*t.Ret, tags, visiting)
		t.Ret = &r
	}
	if len(t.Params) > 0 {
		ps := append([]Type(nil), t.Params...)
		for i := range ps {
			ps[i] = resolveTaggedTypeVisited(ps[i], tags, visiting)
		}
		t.Params = ps
	}
	if len(t.Fields) > 0 {
		fs := append([]Field(nil), t.Fields...)
		for i := range fs {
			fs[i].Type = resolveTaggedTypeVisited(fs[i].Type, tags, visiting)
		}
		t.Fields = fs
	}
	return t
}

func (p *parser) parseEnumSpec() Type {
	p.advance() // enum
	tag := ""
	if p.cur().Kind == TIdent {
		tag = p.advance().Lit
	}
	if p.match(TLBrace) {
		nextVal := int32(0)
		for p.cur().Kind != TRBrace && p.cur().Kind != TEOF {
			name := p.expect(TIdent, "enumerator name")
			if p.match(TAssign) {
				e := p.parseAssignExpr()
				if v, ok := p.constEval(e); ok {
					nextVal = v
				}
			}
			p.enums[name.Lit] = nextVal
			nextVal++
			if !p.match(TComma) {
				break
			}
		}
		p.expect(TRBrace, "'}' after enum")
	}
	return Type{Kind: TypeEnum, Tag: tag}
}

func (p *parser) parseTypeName(allowAbstract bool) Type {
	base, _ := p.parseDeclSpecs()
	dr := p.parseDeclarator(base, allowAbstract)
	return dr.Type
}

func flattenParamTypes(ps []paramInfo) []Type {
	out := make([]Type, len(ps))
	for i := range ps {
		out[i] = ps[i].Type
	}
	return out
}

// declSuffix is one postfix part of a C declarator: array dimensions or a
// function parameter list.
type declSuffix struct {
	isFunc   bool
	dims     []int
	params   []paramInfo
	variadic bool
	hasProto bool
}

// declNode is a parsed C declarator tree (prefix pointers, optional
// parenthesized inner declarator, and postfix suffixes). Building the type
// inside-out supports function pointers such as int (*fp)(int) and arrays of
// them as well as ordinary arrays/pointers.
type declNode struct {
	name     string
	ptr      int
	paren    bool
	inner    *declNode
	suffixes []declSuffix
}

func (p *parser) isParenDeclarator(allowAbstract bool) bool {
	if p.cur().Kind != TLParen {
		return false
	}
	next := p.peekKind(1)
	if next == TStar || next == TLParen {
		return true
	}
	if !allowAbstract {
		return true
	}
	return false
}

func (p *parser) parseDeclNode(allowAbstract bool) *declNode {
	n := &declNode{}
	for p.match(TStar) {
		for p.cur().Kind == KConst || p.cur().Kind == KVolatile || p.cur().Kind == KRestrict {
			p.advance()
		}
		n.ptr++
	}
	if p.cur().Kind == TIdent {
		n.name = p.advance().Lit
	} else if p.isParenDeclarator(allowAbstract) {
		p.advance()
		n.paren = true
		n.inner = p.parseDeclNode(allowAbstract)
		p.expect(TRParen, "')' in declarator")
		if n.inner != nil && n.inner.name != "" {
			n.name = n.inner.name
		}
	} else if !allowAbstract {
		p.errf(p.cur().Line, "expected a declaration name")
	} else if p.cur().Kind != TLParen && p.cur().Kind != TLBrack &&
		p.cur().Kind != TComma && p.cur().Kind != TRParen &&
		p.cur().Kind != TSemi && p.cur().Kind != TAssign && p.cur().Kind != TColon {
		p.errf(p.cur().Line, "expected a declarator")
	}
	for {
		if p.match(TLBrack) {
			for p.cur().Kind == KStatic || p.cur().Kind == KConst ||
				p.cur().Kind == KVolatile || p.cur().Kind == KRestrict {
				p.advance()
			}
			dim := 0
			if p.cur().Kind != TRBrack {
				e := p.parseAssignExpr()
				v, ok := p.constEval(e)
				if !ok {
					p.errf(exprLine(e), "variable-length arrays are not supported")
				}
				dim = int(v)
			}
			p.expect(TRBrack, "']'")
			if len(n.suffixes) > 0 && !n.suffixes[len(n.suffixes)-1].isFunc {
				last := &n.suffixes[len(n.suffixes)-1]
				last.dims = append(last.dims, dim)
			} else {
				n.suffixes = append(n.suffixes, declSuffix{dims: []int{dim}})
			}
			continue
		}
		if p.match(TLParen) {
			params, variadic, hasProto, ok := p.parseParamList()
			if !ok {
				p.errf(p.cur().Line, "expected parameter list")
			}
			n.suffixes = append(n.suffixes, declSuffix{isFunc: true, params: params, variadic: variadic, hasProto: hasProto})
			continue
		}
		break
	}
	return n
}

func applyDeclSuffixes(t Type, sufs []declSuffix) (Type, *declSuffix) {
	var meta *declSuffix
	for i := range sufs {
		s := &sufs[i]
		if s.isFunc {
			ret := t
			t = Type{Kind: TypeFunc, Ret: &ret, Params: flattenParamTypes(s.params), Variadic: s.variadic, HasProto: s.hasProto}
			meta = s
		} else {
			t = arrayOf(t, s.dims)
			meta = nil
		}
	}
	return t, meta
}

func buildDeclType(node *declNode, base Type) (Type, *declSuffix) {
	t := base
	for i := 0; i < node.ptr; i++ {
		t = ptrTo(t)
	}
	if node.paren {
		var innerMeta *declSuffix
		t, _ = applyDeclSuffixes(t, node.suffixes)
		if node.inner != nil {
			t, innerMeta = buildDeclType(node.inner, t)
		}
		return t, innerMeta
	}
	return applyDeclSuffixes(t, node.suffixes)
}

func (p *parser) parseDeclarator(base Type, allowAbstract bool) declResult {
	res := declResult{Line: p.cur().Line}
	node := p.parseDeclNode(allowAbstract)
	typ, meta := buildDeclType(node, base)
	res.Name = node.name
	res.Type = typ
	if typ.Kind == TypeFunc {
		res.IsFunc = true
		if typ.Ret != nil {
			res.FuncRet = *typ.Ret
		}
		if meta != nil {
			res.Params = meta.params
			res.Variadic = meta.variadic
			res.HasProto = meta.hasProto
		} else {
			res.Params = make([]paramInfo, len(typ.Params))
			for i, pt := range typ.Params {
				res.Params[i] = paramInfo{Type: pt}
			}
			res.Variadic = typ.Variadic
			res.HasProto = typ.HasProto
		}
	}
	return res
}

func (p *parser) parseParamList() ([]paramInfo, bool, bool, bool) {
	if p.match(TRParen) {
		// f(): old-style declaration with an unspecified parameter list.
		return nil, false, false, true
	}
	// f(void)
	if p.cur().Kind == KVoid && p.peekKind(1) == TRParen {
		p.advance()
		p.advance()
		return nil, false, true, true
	}
	var params []paramInfo
	variadic := false
	for {
		if p.match(TEllipsis) {
			variadic = true
			p.match(TComma)
			p.expect(TRParen, "')' after variadic parameter")
			return params, variadic, true, true
		}
		base, _ := p.parseDeclSpecs()
		dr := p.parseDeclarator(base, true)
		pt := dr.Type
		// Function parameters adjust to pointer-to-function; array
		// parameters decay to pointers.
		if pt.Kind == TypeFunc {
			pt = ptrTo(pt)
		}
		if pt.Kind == TypeArray {
			e := pt.Elem
			if e == nil {
				e = &Type{Kind: TypeInt}
			}
			pt = ptrTo(*e)
		}
		params = append(params, paramInfo{Name: dr.Name, Type: pt, Line: dr.Line})
		if p.match(TComma) {
			continue
		}
		break
	}
	if !p.match(TRParen) {
		return nil, false, false, false
	}
	return params, variadic, true, true
}

func (p *parser) parseInit() Expr {
	if p.cur().Kind == TLBrace {
		lb := p.advance()
		il := &InitList{Line: lb.Line}
		for p.cur().Kind != TRBrace && p.cur().Kind != TEOF {
			var des []InitDesignator
			for {
				if p.cur().Kind == TDot {
					dot := p.advance()
					name := p.expect(TIdent, "member name after '.' in designator")
					des = append(des, InitDesignator{Line: dot.Line, Field: name.Lit})
					continue
				}
				if p.cur().Kind == TLBrack {
					lb2 := p.advance()
					idx := p.parseAssignExpr()
					p.expect(TRBrack, "']' after array designator")
					des = append(des, InitDesignator{Line: lb2.Line, Index: idx})
					continue
				}
				break
			}
			if len(des) > 0 {
				p.expect(TAssign, "'=' after initializer designator")
			}
			val := p.parseInit()
			il.Elems = append(il.Elems, val)
			il.Desigs = append(il.Desigs, des)
			if !p.match(TComma) {
				break
			}
		}
		p.expect(TRBrace, "'}' after initializer list")
		return il
	}
	return p.parseAssignExpr()
}

// initArrayLength infers the element count of an unsized array from its
// initializer, accounting for C99 designated [index] entries.
func (p *parser) initArrayLength(init Expr) int {
	switch x := init.(type) {
	case *StringLit:
		return len(x.Val) + 1
	case *InitList:
		next := 0
		max := 0
		any := false
		for i := range x.Elems {
			des := x.designatorsAt(i)
			if len(des) > 0 {
				if des[0].Index == nil {
					return -1
				}
				v, ok := p.constEval(des[0].Index)
				if !ok || v < 0 {
					return -1
				}
				next = int(v)
			}
			if next+1 > max {
				max = next + 1
			}
			any = true
			next++
		}
		if any {
			return max
		}
	}
	return -1
}

func isAsmIdent(lit string) bool { return lit == "__asm__" || lit == "asm" }

func (p *parser) parseAsmStatement() (template string, extended bool, line int, ok bool) {
	t := p.cur()
	if t.Kind != TIdent || !isAsmIdent(t.Lit) {
		return "", false, 0, false
	}
	line = t.Line
	p.advance()
	for {
		q := p.cur()
		if q.Kind == KVolatile || q.Kind == KInline ||
			(q.Kind == TIdent && (q.Lit == "__volatile__" || q.Lit == "__volatile" || q.Lit == "volatile" || q.Lit == "goto" || q.Lit == "__inline__")) {
			p.advance()
			continue
		}
		break
	}
	p.expect(TLParen, "'(' after asm")
	var sb []byte
	for p.cur().Kind == TString {
		sb = append(sb, p.advance().Str...)
	}
	template = string(sb)
	if p.cur().Kind == TRParen {
		p.advance()
		p.expect(TSemi, "';' after asm")
		return template, false, line, true
	}
	extended = true
	depth := 1 // outer asm '(' consumed
	for p.cur().Kind != TEOF && depth > 0 {
		switch p.cur().Kind {
		case TLParen:
			depth++
		case TRParen:
			depth--
			if depth == 0 {
				p.advance()
				p.expect(TSemi, "';' after asm")
				return template, true, line, true
			}
		}
		p.advance()
	}
	p.errf(line, "unterminated asm statement")
	return "", false, line, false
}

func parseProgram(src string) *Program {
	return parseProgramTarget(src, false)
}

func parseProgramTarget(src string, charUnsigned bool) *Program {
	p := newParser(src, charUnsigned)
	prog := &Program{Enums: map[string]int32{}, CharUnsigned: charUnsigned}
	defer func() { prog.UsesFloat = p.usesFloat }()
	for p.cur().Kind != TEOF {
		if p.cur().Kind == TSemi {
			p.advance()
			continue
		}
		if p.cur().Kind == KStaticAssert {
			p.skipStaticAssert()
			continue
		}
		if p.cur().Kind == TIdent && isAsmIdent(p.cur().Lit) {
			tmpl, extended, line, _ := p.parseAsmStatement()
			if extended {
				p.errf(line, "file-scope extended asm is not supported")
			}
			if tmpl != "" {
				prog.TopAsm = append(prog.TopAsm, tmpl)
			}
			continue
		}
		base, flags := p.parseDeclSpecs()
		if p.match(TSemi) {
			continue
		}
		for {
			dr := p.parseDeclarator(base, false)
			p.skipAttributes()
			if flags.typedef {
				p.typedefs[dr.Name] = dr.Type
				if !p.match(TComma) {
					p.expect(TSemi, "';' after typedef")
					break
				}
				continue
			}
			if dr.IsFunc {
				fn := &FuncDecl{
					Name:        dr.Name,
					RetType:     dr.FuncRet,
					RetVoid:     dr.FuncRet.Kind == TypeVoid,
					RetUnsigned: dr.FuncRet.Unsigned,
					Variadic:    dr.Variadic,
					HasProto:    dr.HasProto,
					IsStatic:    flags.static,
					IsInline:    flags.inline,
					Line:        dr.Line,
				}
				for _, pi := range dr.Params {
					fn.Params = append(fn.Params, Param{Name: pi.Name, Unsigned: pi.Type.Unsigned, Type: pi.Type, Line: pi.Line})
				}
				if p.cur().Kind == TLBrace {
					fn.Body = p.parseBlock()
				} else {
					p.expect(TSemi, "';' after function declaration")
				}
				prog.Funcs = append(prog.Funcs, fn)
				break
			}
			var init Expr
			if p.match(TAssign) {
				init = p.parseInit()
			}
			g := &GlobalDecl{
				Name:     dr.Name,
				Unsigned: typeIsUnsignedInt(dr.Type),
				ArrayLen: dr.Type.ArrayLen,
				Type:     dr.Type,
				Init:     init,
				IsStatic: flags.static,
				IsExtern: flags.extern,
				Line:     dr.Line,
			}
			// If a global array's length is determined by its initializer, infer
			// it when the declarator left the dimension unspecified (0).
			if g.ArrayLen == 0 && init != nil && dr.Type.Kind == TypeArray {
				n := inferArrayInitLength(typeArrayElem(dr.Type), init, p.enums)
				if n < 0 {
					n = p.initArrayLength(init)
				}
				if n >= 0 {
					g.ArrayLen = n
					if dr.Type.Kind == TypeArray {
						g.Type.ArrayLen = n
						if len(g.Type.Dims) > 0 && g.Type.Dims[0] == 0 {
							g.Type.Dims = append([]int(nil), g.Type.Dims...)
							g.Type.Dims[0] = n
						}
					}
				}
			}
			prog.Globals = append(prog.Globals, g)
			if p.match(TComma) {
				continue
			}
			p.expect(TSemi, "';' after global declaration")
			break
		}
	}
	// Resolve pointers/references to tags whose definitions appeared later
	// in the translation unit (struct S; struct S *p; struct S { ... };
	// and struct fields declared through such forward references).
	for _, g := range prog.Globals {
		g.Type = resolveTaggedType(g.Type, p.tags)
		if g.ArrayLen == 0 && g.Type.Kind == TypeArray {
			g.ArrayLen = g.Type.ArrayLen
		}
	}
	for _, fd := range prog.Funcs {
		fd.RetType = resolveTaggedType(fd.RetType, p.tags)
		for i := range fd.Params {
			fd.Params[i].Type = resolveTaggedType(fd.Params[i].Type, p.tags)
		}
	}
	prog.Enums = p.enums
	prog.UsesFloat = p.usesFloat
	prog.UsesCSC = p.usesCSC
	prog.UsesArgcArgv = p.usesArgcArgv
	return prog
}

func (p *parser) parseBlock() *BlockStmt {
	lb := p.expect(TLBrace, "'{'")
	b := &BlockStmt{Line: lb.Line}
	for p.cur().Kind != TRBrace {
		if p.cur().Kind == TEOF {
			p.errf(lb.Line, "unterminated block")
		}
		b.Items = append(b.Items, p.parseStmt())
	}
	p.advance()
	return b
}

func (p *parser) parseStmt() Stmt {
	t := p.cur()
	switch t.Kind {
	case TLBrace:
		return p.parseBlock()
	case TSemi:
		p.advance()
		return &EmptyStmt{Line: t.Line}
	case KIf:
		p.advance()
		p.expect(TLParen, "'(' after if")
		cond := p.parseExpr()
		p.expect(TRParen, "')' after if condition")
		then := p.parseStmt()
		var els Stmt
		if p.match(KElse) {
			els = p.parseStmt()
		}
		return &IfStmt{Line: t.Line, Cond: cond, Then: then, Else: els}
	case KWhile:
		p.advance()
		p.expect(TLParen, "'(' after while")
		cond := p.parseExpr()
		p.expect(TRParen, "')' after while condition")
		body := p.parseStmt()
		return &WhileStmt{Line: t.Line, Cond: cond, Body: body}
	case KDo:
		p.advance()
		body := p.parseStmt()
		p.expect(KWhile, "'while' after do body")
		p.expect(TLParen, "'(' after while")
		cond := p.parseExpr()
		p.expect(TRParen, "')' after while condition")
		p.expect(TSemi, "';' after do-while")
		return &DoWhileStmt{Line: t.Line, Body: body, Cond: cond}
	case KFor:
		return p.parseFor()
	case KSwitch:
		p.advance()
		p.expect(TLParen, "'(' after switch")
		cond := p.parseExpr()
		p.expect(TRParen, "')' after switch expression")
		body := p.parseStmt()
		return &SwitchStmt{Line: t.Line, Cond: cond, Body: body}
	case KCase:
		p.advance()
		val := p.parseAssignExpr()
		p.expect(TColon, "':' after case value")
		var body Stmt
		if p.cur().Kind != TRBrace && p.cur().Kind != TEOF {
			body = p.parseStmt()
		}
		return &CaseStmt{Line: t.Line, Val: val, Body: body}
	case KDefault:
		p.advance()
		p.expect(TColon, "':' after default")
		var body Stmt
		if p.cur().Kind != TRBrace && p.cur().Kind != TEOF {
			body = p.parseStmt()
		}
		return &CaseStmt{Line: t.Line, Val: nil, Body: body}
	case KGoTo:
		p.advance()
		lbl := p.expect(TIdent, "label after goto")
		p.expect(TSemi, "';' after goto")
		return &GotoStmt{Line: t.Line, Label: lbl.Lit}
	case KReturn:
		p.advance()
		var val Expr
		if p.cur().Kind != TSemi {
			val = p.parseExpr()
		}
		p.expect(TSemi, "';' after return")
		return &ReturnStmt{Line: t.Line, Val: val}
	case KStaticAssert:
		p.skipStaticAssert()
		return &EmptyStmt{Line: t.Line}
	case KBreak:
		p.advance()
		p.expect(TSemi, "';' after break")
		return &BreakStmt{Line: t.Line}
	case KContinue:
		p.advance()
		p.expect(TSemi, "';' after continue")
		return &ContinueStmt{Line: t.Line}
	}
	if p.cur().Kind == TIdent && isAsmIdent(p.cur().Lit) {
		tmpl, extended, line, _ := p.parseAsmStatement()
		return &AsmStmt{Line: line, Template: tmpl, Extended: extended}
	}
	if p.cur().Kind == TIdent && p.peekKind(1) == TColon {
		name := p.advance()
		p.advance()
		var body Stmt
		if p.cur().Kind != TRBrace && p.cur().Kind != TEOF {
			body = p.parseStmt()
		}
		return &LabelStmt{Line: name.Line, Name: name.Lit, Body: body}
	}
	if p.isTypeStart(t.Kind) || p.isAttributeStart() {
		return p.parseLocalDecl()
	}
	x := p.parseExpr()
	p.expect(TSemi, "';' after expression")
	return &ExprStmt{Line: t.Line, X: x}
}

func (p *parser) parseLocalDecl() *DeclStmt {
	line := p.cur().Line
	base, flags := p.parseDeclSpecs()
	decl := &DeclStmt{Line: line, Type: base, IsStatic: flags.static, IsExtern: flags.extern}
	if p.match(TSemi) {
		return decl
	}
	for {
		dr := p.parseDeclarator(base, false)
		p.skipAttributes()
		if flags.typedef {
			p.typedefs[dr.Name] = dr.Type
			if !p.match(TComma) {
				break
			}
			continue
		}
		if dr.IsFunc {
			// Block-scope function declaration/prototype.
			fn := &FuncDecl{
				Name:        dr.Name,
				RetType:     dr.FuncRet,
				RetVoid:     dr.FuncRet.Kind == TypeVoid,
				RetUnsigned: dr.FuncRet.Unsigned,
				Variadic:    dr.Variadic,
				HasProto:    dr.HasProto,
				IsStatic:    flags.static,
				IsInline:    flags.inline,
				Line:        dr.Line,
			}
			for _, pi := range dr.Params {
				fn.Params = append(fn.Params, Param{Name: pi.Name, Unsigned: pi.Type.Unsigned, Type: pi.Type, Line: pi.Line})
			}
			decl.FuncDecls = append(decl.FuncDecls, fn)
			if p.cur().Kind == TLBrace {
				p.errf(dr.Line, "nested function definition is not allowed")
			}
			if !p.match(TComma) {
				break
			}
			continue
		}
		item := DeclItem{Name: dr.Name, Type: dr.Type, ArrayLen: dr.Type.ArrayLen, Line: dr.Line}
		if p.match(TAssign) {
			item.Init = p.parseInit()
		}
		if item.Type.Kind == TypeArray && len(item.Type.Dims) > 0 && item.Type.Dims[0] == 0 && item.Init != nil {
			n := inferArrayInitLength(typeArrayElem(item.Type), item.Init, p.enums)
			if n < 0 {
				n = p.initArrayLength(item.Init)
			}
			if n >= 0 {
				item.Type.Dims = append([]int(nil), item.Type.Dims...)
				item.Type.Dims[0] = n
				item.Type.ArrayLen = n
				item.ArrayLen = n
			}
		}
		decl.Items = append(decl.Items, item)
		if !p.match(TComma) {
			break
		}
	}
	p.expect(TSemi, "';' after declaration")
	return decl
}

func (p *parser) parseFor() Stmt {
	line := p.expect(KFor, "for").Line
	p.expect(TLParen, "'(' after for")
	var init Stmt
	if p.cur().Kind == TSemi {
		p.advance()
	} else if p.isTypeStart(p.cur().Kind) {
		init = p.parseLocalDecl()
	} else {
		x := p.parseExpr()
		p.expect(TSemi, "';' after for initializer")
		init = &ExprStmt{Line: line, X: x}
	}
	var cond Expr
	if p.cur().Kind != TSemi {
		cond = p.parseExpr()
	}
	p.expect(TSemi, "';' after for condition")
	var post Expr
	if p.cur().Kind != TRParen {
		post = p.parseExpr()
	}
	p.expect(TRParen, "')' after for clauses")
	body := p.parseStmt()
	return &ForStmt{Line: line, Init: init, Cond: cond, Post: post, Body: body}
}

// ---- expressions ----

func (p *parser) parseExpr() Expr {
	x := p.parseAssignExpr()
	for p.match(TComma) {
		op := p.toks[p.pos-1]
		y := p.parseAssignExpr()
		x = &BinaryExpr{Line: op.Line, Op: TComma, X: x, Y: y}
	}
	return x
}

func isAssignOp(k TokKind) bool {
	switch k {
	case TAssign, TPlusAssign, TMinusAssign, TStarAssign, TSlashAssign, TPercentAssign,
		TAndAssign, TOrAssign, TXorAssign, TShlAssign, TShrAssign:
		return true
	}
	return false
}

func (p *parser) parseAssignExpr() Expr {
	x := p.parseCondExpr()
	if isAssignOp(p.cur().Kind) {
		op := p.advance()
		y := p.parseAssignExpr()
		return &AssignExpr{Line: op.Line, Op: op.Kind, L: x, R: y}
	}
	return x
}

func (p *parser) parseCondExpr() Expr {
	c := p.parseBinaryExpr(1)
	if p.match(TQuestion) {
		t := p.parseExpr()
		p.expect(TColon, "':' in conditional expression")
		e := p.parseCondExpr()
		return &CondExpr{Line: exprLine(c), Cond: c, Then: t, Else: e}
	}
	return c
}

func exprLine(e Expr) int {
	switch x := e.(type) {
	case *IntLit:
		return x.Line
	case *CharLit:
		return x.Line
	case *FloatLit:
		return x.Line
	case *StringLit:
		return x.Line
	case *InitList:
		return x.Line
	case *CastExpr:
		return x.Line
	case *CompoundLit:
		return x.Line
	case *SizeofExpr:
		return x.Line
	case *AlignofExpr:
		return x.Line
	case *MemberExpr:
		return x.Line
	case *Ident:
		return x.Line
	case *UnaryExpr:
		return x.Line
	case *BinaryExpr:
		return x.Line
	case *AssignExpr:
		return x.Line
	case *CondExpr:
		return x.Line
	case *CallExpr:
		return x.Line
	case *IndexExpr:
		return x.Line
	case *PostfixExpr:
		return x.Line
	}
	return 0
}

func binPrec(k TokKind) int {
	switch k {
	case TOrOr:
		return 1
	case TAndAnd:
		return 2
	case TPipe:
		return 3
	case TCaret:
		return 4
	case TAmp:
		return 5
	case TEq, TNe:
		return 6
	case TLt, TLe, TGt, TGe:
		return 7
	case TShl, TShr:
		return 8
	case TPlus, TMinus:
		return 9
	case TStar, TSlash, TPercent:
		return 10
	}
	return 0
}

func (p *parser) parseBinaryExpr(minPrec int) Expr {
	x := p.parseUnaryExpr()
	for {
		op := p.cur().Kind
		prec := binPrec(op)
		if prec < minPrec {
			break
		}
		opTok := p.advance()
		y := p.parseBinaryExpr(prec + 1)
		x = &BinaryExpr{Line: opTok.Line, Op: op, X: x, Y: y}
	}
	return x
}

func (p *parser) looksLikeCast() bool {
	if p.cur().Kind != TLParen {
		return false
	}
	i := p.pos + 1
	for i < len(p.toks) && (p.toks[i].Kind == KConst || p.toks[i].Kind == KVolatile || p.toks[i].Kind == KRestrict) {
		i++
	}
	if i >= len(p.toks) {
		return false
	}
	t := p.toks[i]
	if t.Kind == TIdent {
		_, ok := p.typedefs[t.Lit]
		return ok
	}
	return p.isTypeNameToken(t.Kind, t.Lit)
}

func (p *parser) parseUnaryExpr() Expr {
	t := p.cur()
	switch t.Kind {
	case TPlus, TMinus, TTilde, TBang, TStar, TAmp:
		p.advance()
		x := p.parseUnaryExpr()
		return &UnaryExpr{Line: t.Line, Op: t.Kind, X: x}
	case TInc, TDec:
		p.advance()
		x := p.parseUnaryExpr()
		return &UnaryExpr{Line: t.Line, Op: t.Kind, X: x}
	case KSizeof:
		p.advance()
		se := &SizeofExpr{Line: t.Line}
		if p.cur().Kind == TLParen && p.isTypeStartAt(1) {
			// Could still be sizeof(expr) where expr starts with typedef name.
			save := p.pos
			p.advance()
			typ := p.parseTypeName(true)
			if p.match(TRParen) {
				se.Type = &typ
				return se
			}
			p.pos = save
		}
		se.X = p.parseUnaryExpr()
		return se
	case KAlignof:
		p.advance()
		ae := &AlignofExpr{Line: t.Line}
		if p.cur().Kind == TLParen && p.isTypeStartAt(1) {
			save := p.pos
			p.advance()
			typ := p.parseTypeName(true)
			if p.match(TRParen) {
				ae.Type = &typ
				return ae
			}
			p.pos = save
		}
		ae.X = p.parseUnaryExpr()
		return ae
	}
	if p.looksLikeCast() {
		lp := p.advance()
		typ := p.parseTypeName(true)
		p.expect(TRParen, "')' after cast type")
		if p.cur().Kind == TLBrace {
			// Compound literal: (Type){ initializer-list }.
			init := p.parseInit()
			if typ.Kind == TypeArray && len(typ.Dims) > 0 && typ.Dims[0] == 0 {
				if n := inferArrayInitLength(typeArrayElem(typ), init, p.enums); n >= 0 {
					typ.Dims = append([]int(nil), typ.Dims...)
					typ.Dims[0] = n
					typ.ArrayLen = n
				}
			}
			return &CompoundLit{Line: lp.Line, Type: typ, Init: init}
		}
		x := p.parseUnaryExpr()
		return &CastExpr{Line: lp.Line, Type: typ, X: x}
	}
	return p.parsePostfixExpr()
}

func (p *parser) parsePostfixExpr() Expr {
	x := p.parsePrimaryExpr()
	for {
		switch p.cur().Kind {
		case TLBrack:
			lb := p.advance()
			idx := p.parseExpr()
			p.expect(TRBrack, "']'")
			x = &IndexExpr{Line: lb.Line, X: x, Idx: idx}
		case TLParen:
			lp := p.advance()
			call := &CallExpr{Line: lp.Line, Callee: x}
			if id, ok := x.(*Ident); ok {
				call.Name = id.Name
				if id.Name == "argc" || id.Name == "argv" {
					p.usesArgcArgv = true
				}
			}
			if p.cur().Kind != TRParen {
				if call.Name == "__builtin_va_arg" {
					call.Args = append(call.Args, p.parseAssignExpr())
					p.expect(TComma, "',' after va_arg list")
					typ := p.parseTypeName(true)
					call.TypeArg = &typ
				} else {
					for {
						call.Args = append(call.Args, p.parseAssignExpr())
						if p.match(TComma) {
							continue
						}
						break
					}
				}
			}
			p.expect(TRParen, "')' after arguments")
			x = call
		case TDot, TArrow:
			t := p.advance()
			name := p.expect(TIdent, "member name")
			x = &MemberExpr{Line: t.Line, X: x, Name: name.Lit, Arrow: t.Kind == TArrow}
		case TInc, TDec:
			t := p.advance()
			x = &PostfixExpr{Line: t.Line, Op: t.Kind, X: x}
		default:
			return x
		}
	}
}

func (p *parser) parsePrimaryExpr() Expr {
	t := p.cur()
	switch t.Kind {
	case TInt:
		p.advance()
		return &IntLit{Line: t.Line, Val: t.IVal, U: t.Unsigned, Wide: t.Wide, Val64: t.U64}
	case TChar:
		p.advance()
		return &CharLit{Line: t.Line, Val: t.IVal}
	case TFloat:
		p.advance()
		ft := Type{Kind: TypeDouble}
		if t.FloatKind == 'f' {
			ft = Type{Kind: TypeFloat}
		} else if t.FloatKind == 'l' {
			ft = Type{Kind: TypeLongDouble}
		}
		p.usesFloat = true
		return &FloatLit{Line: t.Line, Val: t.FVal, Type: ft}
	case TString:
		p.advance()
		s := t.Str
		for p.cur().Kind == TString {
			s += p.advance().Str
		}
		return &StringLit{Line: t.Line, Val: s}
	case TIdent:
		p.advance()
		if isCSCBuiltinName(t.Lit) {
			p.usesCSC = true
		}
		return &Ident{Line: t.Line, Name: t.Lit}
	case TLParen:
		p.advance()
		if p.cur().Kind == TLBrace {
			// GNU statement expression not supported yet
			p.errf(t.Line, "statement expressions are not supported yet")
		}
		x := p.parseExpr()
		p.expect(TRParen, "')'")
		return x
	}
	p.errf(t.Line, "expected an expression, got %q", tokenDesc(t))
	return nil
}

// ---- constant expression evaluation for array bounds / enum values ----

func (p *parser) constEvalLegacy(e Expr) (int32, bool) {
	switch x := e.(type) {
	case *IntLit:
		return x.Val, true
	case *CharLit:
		return x.Val, true
	case *Ident:
		v, ok := p.enums[x.Name]
		return v, ok
	case *CastExpr:
		v, ok := p.constEval(x.X)
		if !ok {
			return 0, false
		}
		return constCastInt(v, x.Type), true
	case *SizeofExpr:
		if x.Type != nil {
			if sz, ok := sizeofType(*x.Type); ok {
				return sz, true
			}
		}
		return 0, false
	case *AlignofExpr:
		if x.Type != nil {
			return int32(typeAlignOf(*x.Type)), true
		}
		return 0, false
	case *UnaryExpr:
		v, ok := p.constEval(x.X)
		if !ok {
			return 0, false
		}
		switch x.Op {
		case TPlus:
			return v, true
		case TMinus:
			return int32(uint32(0) - uint32(v)), true
		case TTilde:
			return ^v, true
		case TBang:
			if v == 0 {
				return 1, true
			}
			return 0, true
		}
	case *BinaryExpr:
		a, oka := p.constEval(x.X)
		b, okb := p.constEval(x.Y)
		if !oka || !okb {
			return 0, false
		}
		switch x.Op {
		case TPlus:
			return int32(uint32(a) + uint32(b)), true
		case TMinus:
			return int32(uint32(a) - uint32(b)), true
		case TStar:
			return int32(uint32(a) * uint32(b)), true
		case TSlash:
			if b == 0 {
				return 0, false
			}
			return a / b, true
		case TPercent:
			if b == 0 {
				return 0, false
			}
			return a % b, true
		case TShl:
			return int32(uint32(a) << (uint32(b) & 31)), true
		case TShr:
			return int32(uint32(a) >> (uint32(b) & 31)), true
		case TAmp:
			return a & b, true
		case TPipe:
			return a | b, true
		case TCaret:
			return a ^ b, true
		case TEq:
			if a == b {
				return 1, true
			}
			return 0, true
		case TNe:
			if a != b {
				return 1, true
			}
			return 0, true
		case TLt:
			if a < b {
				return 1, true
			}
			return 0, true
		case TLe:
			if a <= b {
				return 1, true
			}
			return 0, true
		case TGt:
			if a > b {
				return 1, true
			}
			return 0, true
		case TGe:
			if a >= b {
				return 1, true
			}
			return 0, true
		case TAndAnd:
			if a != 0 && b != 0 {
				return 1, true
			}
			return 0, true
		case TOrOr:
			if a != 0 || b != 0 {
				return 1, true
			}
			return 0, true
		}
	case *CondExpr:
		c, ok := p.constEval(x.Cond)
		if !ok {
			return 0, false
		}
		if c != 0 {
			return p.constEval(x.Then)
		}
		return p.constEval(x.Else)
	}
	return 0, false
}

func sizeofType(t Type) (int32, bool) {
	l, err := typeLayout(t)
	if err != nil {
		return 0, false
	}
	return int32(l.Size), true
}
