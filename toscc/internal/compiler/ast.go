package compiler

import "fmt"

type CompileError struct {
	Line int
	Msg  string
}

func (e *CompileError) Error() string {
	if e.Line > 0 {
		return fmt.Sprintf("line %d: %s", e.Line, e.Msg)
	}
	return e.Msg
}

type TypeKind int

const (
	TypeVoid TypeKind = iota
	TypeInt
	TypeChar
	TypeBool
	TypeShort
	TypeLong
	TypeLongLong
	TypeStruct
	TypeUnion
	TypeEnum
	TypePtr
	TypeArray
	TypeFunc
	TypeFloat
	TypeDouble
	TypeLongDouble
)

// Type is the source-level type. The legacy subset lowering uses Kind=TypeInt
// or TypeVoid, Unsigned and ArrayLen (for simple int arrays); richer C types
// (char/short/long, pointers, structs/unions/enums, arrays-of-anything,
// function types) are represented by the additional fields and will be
// lowered by the full-C path.
type Type struct {
	Kind     TypeKind
	Unsigned bool
	ArrayLen int // legacy single-dim int array marker; 0 for non-arrays
	Elem     *Type
	Dims     []int
	Tag      string
	Fields   []Field
	Ret      *Type
	Params   []Type
	Variadic bool
	HasProto bool
}

func (t Type) IsArray() bool { return t.ArrayLen > 0 || t.Kind == TypeArray }

type Field struct {
	Name        string
	Type        Type
	BitWidth    Expr // optional bitfield width expression
	BitWidthVal int  // evaluated bit-field width when BitWidth != nil
	Line        int
}

// ---- expressions ----

type Expr interface {
	exprLine() int
}

type IntLit struct {
	Line  int
	Val   int32
	U     bool
	Wide  bool
	Val64 uint64
}

func (e *IntLit) exprLine() int { return e.Line }

type CharLit struct {
	Line int
	Val  int32
}

func (e *CharLit) exprLine() int { return e.Line }

type FloatLit struct {
	Line int
	Val  float64
	Type Type // TypeFloat, TypeDouble or TypeLongDouble
}

func (e *FloatLit) exprLine() int { return e.Line }

type StringLit struct {
	Line int
	Val  string
}

func (e *StringLit) exprLine() int { return e.Line }

// InitDesignator is one element of a C99 designated initializer such as
// ".field" or "[index]". Nested designators form a chain.
type InitDesignator struct {
	Line  int
	Field string // non-empty for .field
	Index Expr   // non-nil for [index]
}

type InitList struct {
	Line  int
	Elems []Expr
	// Desigs is parallel to Elems: nil/empty for positional entries, or the
	// designator chain for a designated entry.
	Desigs [][]InitDesignator
}

func (e *InitList) exprLine() int { return e.Line }

func (e *InitList) designatorsAt(i int) []InitDesignator {
	if i >= 0 && i < len(e.Desigs) {
		return e.Desigs[i]
	}
	return nil
}

type CastExpr struct {
	Line int
	Type Type
	X    Expr
}

func (e *CastExpr) exprLine() int { return e.Line }

type CompoundLit struct {
	Line int
	Type Type
	Init Expr
}

func (e *CompoundLit) exprLine() int { return e.Line }

type SizeofExpr struct {
	Line int
	Type *Type
	X    Expr
}

func (e *SizeofExpr) exprLine() int { return e.Line }

type AlignofExpr struct {
	Line int
	Type *Type
	X    Expr
}

func (e *AlignofExpr) exprLine() int { return e.Line }

type Ident struct {
	Line int
	Name string
}

func (e *Ident) exprLine() int { return e.Line }

type UnaryExpr struct {
	Line int
	Op   TokKind // TPlus, TMinus, TTilde, TBang, TInc, TDec
	X    Expr
}

func (e *UnaryExpr) exprLine() int { return e.Line }

type BinaryExpr struct {
	Line int
	Op   TokKind
	X, Y Expr
}

func (e *BinaryExpr) exprLine() int { return e.Line }

type AssignExpr struct {
	Line int
	Op   TokKind // TAssign or compound assignment operator
	L, R Expr
}

func (e *AssignExpr) exprLine() int { return e.Line }

type CondExpr struct {
	Line       int
	Cond       Expr
	Then, Else Expr
}

func (e *CondExpr) exprLine() int { return e.Line }

type CallExpr struct {
	Line    int
	Name    string
	Callee  Expr
	Args    []Expr
	TypeArg *Type // __builtin_va_arg(ap, type)
}

func (e *CallExpr) exprLine() int { return e.Line }

type IndexExpr struct {
	Line int
	X    Expr
	Idx  Expr
}

func (e *IndexExpr) exprLine() int { return e.Line }

type MemberExpr struct {
	Line  int
	X     Expr
	Name  string
	Arrow bool
}

func (e *MemberExpr) exprLine() int { return e.Line }

type PostfixExpr struct {
	Line int
	Op   TokKind // TInc, TDec
	X    Expr
}

func (e *PostfixExpr) exprLine() int { return e.Line }

// ---- statements ----

type Stmt interface {
	stmtLine() int
}

type BlockStmt struct {
	Line  int
	Items []Stmt
}

func (s *BlockStmt) stmtLine() int { return s.Line }

type DeclItem struct {
	Name     string
	Type     Type // full C type of this declarator
	ArrayLen int
	Init     Expr
	Line     int
}

type DeclStmt struct {
	Line     int
	Type     Type
	IsStatic bool
	IsExtern bool
	Items    []DeclItem
	// FuncDecls holds block-scope function declarations (prototypes) in this
	// declaration statement. They are no-ops at run time but contribute to the
	// module's function signature table.
	FuncDecls []*FuncDecl
}

func (s *DeclStmt) stmtLine() int { return s.Line }

type ExprStmt struct {
	Line int
	X    Expr
}

func (s *ExprStmt) stmtLine() int { return s.Line }

type EmptyStmt struct{ Line int }

func (s *EmptyStmt) stmtLine() int { return s.Line }

// AsmStmt is a function-scope basic/extended asm statement. Only empty
// extended barriers and no-operand basic templates are emitted for now.
type AsmStmt struct {
	Line     int
	Template string
	Extended bool
}

func (s *AsmStmt) stmtLine() int { return s.Line }

type IfStmt struct {
	Line int
	Cond Expr
	Then Stmt
	Else Stmt
}

func (s *IfStmt) stmtLine() int { return s.Line }

type WhileStmt struct {
	Line int
	Cond Expr
	Body Stmt
}

func (s *WhileStmt) stmtLine() int { return s.Line }

type DoWhileStmt struct {
	Line int
	Body Stmt
	Cond Expr
}

func (s *DoWhileStmt) stmtLine() int { return s.Line }

type ForStmt struct {
	Line int
	Init Stmt // nil, *DeclStmt or *ExprStmt
	Cond Expr // nil means true
	Post Expr // nil
	Body Stmt
}

func (s *ForStmt) stmtLine() int { return s.Line }

type ReturnStmt struct {
	Line int
	Val  Expr // nil for return;
}

func (s *ReturnStmt) stmtLine() int { return s.Line }

type BreakStmt struct{ Line int }

func (s *BreakStmt) stmtLine() int { return s.Line }

type ContinueStmt struct{ Line int }

func (s *ContinueStmt) stmtLine() int { return s.Line }

type SwitchStmt struct {
	Line int
	Cond Expr
	Body Stmt
}

func (s *SwitchStmt) stmtLine() int { return s.Line }

type CaseStmt struct {
	Line int
	Val  Expr // nil for default
	Body Stmt // may be nil until following statement? kept as sequence item
}

func (s *CaseStmt) stmtLine() int { return s.Line }

type GotoStmt struct {
	Line  int
	Label string
}

func (s *GotoStmt) stmtLine() int { return s.Line }

type LabelStmt struct {
	Line int
	Name string
	Body Stmt
}

func (s *LabelStmt) stmtLine() int { return s.Line }

// ---- top level ----

type Param struct {
	Name     string
	Unsigned bool
	Type     Type
	Line     int
}

type FuncDecl struct {
	Name        string
	RetVoid     bool
	RetUnsigned bool
	RetType     Type
	Params      []Param
	Variadic    bool
	HasProto    bool
	IsStatic    bool
	IsInline    bool
	Body        *BlockStmt // nil for prototype
	Line        int
}

type GlobalDecl struct {
	Name     string
	Unsigned bool
	ArrayLen int
	Type     Type
	Init     Expr
	IsStatic bool
	IsExtern bool
	Line     int
}

type Program struct {
	Funcs        []*FuncDecl
	Globals      []*GlobalDecl
	TopAsm       []string // file-scope basic __asm__ blocks
	Enums        map[string]int32
	UsesFloat    bool
	UsesCSC      bool
	UsesArgcArgv bool
	FixedFloat   bool // RIR8 target: Q16.16 fixed point like csc
	RIR8Mode     bool
	RV32         bool // RV32 target: use 32-bit M-extension operations where possible
	CharUnsigned bool // target ABI: plain char is unsigned (RISC-V __CHAR_UNSIGNED__)
	AllowNoMain  bool // compile a library/runtime translation unit without main
}
