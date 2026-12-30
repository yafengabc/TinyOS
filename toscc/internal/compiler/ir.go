package compiler

// Type of a TIR virtual value. Only 32-bit signed/unsigned integers live in
// registers; aggregates and pointers are outside this first validation subset.
type IRType int

const (
	IRInt IRType = iota
	IRUint
)

func irTypeOf(t Type) IRType {
	if t.Unsigned {
		return IRUint
	}
	return IRInt
}

type OperandKind int

const (
	OpndReg OperandKind = iota
	OpndImm
)

type Operand struct {
	Kind OperandKind
	Reg  int
	Imm  int32
}

func regOp(r int) Operand   { return Operand{Kind: OpndReg, Reg: r} }
func immOp(v int32) Operand { return Operand{Kind: OpndImm, Imm: v} }

type CmpCond int

const (
	CmpEq CmpCond = iota
	CmpNe
	CmpLt
	CmpLe
	CmpGt
	CmpGe
)

// OpKind is the typed three-address TIR opcode set. Values are 32-bit
// virtual registers; control flow is explicit basic blocks. This is a
// deliberately small, verifiable pre-register-allocation IR (see README for
// how it relates to SSA and to RIR8).
type OpKind int

const (
	OpMov OpKind = iota
	OpAdd
	OpSub
	OpMul
	OpMulHigh // unsigned high 32 bits of a 32x32 multiply (RV32 mulhu)
	OpDiv
	OpMod
	OpAnd
	OpOr
	OpXor
	OpShl
	OpShr // logical right shift
	OpAshr
	OpMin
	OpMax
	OpClz
	OpCtz
	OpCpop
	OpRev8
	OpOrcB
	OpRol
	OpRor
	OpCmp
	OpLoadGlobal
	OpStoreGlobal
	OpArrayLoad
	OpArrayStore
	OpCall
	OpRet
	OpJmp
	OpBrCond
	OpTailCall // terminator: call callee and return its result directly

	// Frontend-only variable operations. The SSA construction pass
	// (promoteVars) replaces these with SSA values and OpPhi, then removes
	// them. They never reach the optimizer or a backend.
	OpVarGet
	OpVarSet

	// OpPhi is part of the typed SSA IR. PhiArgs are filled by mem2reg;
	// the out-of-SSA pass eliminates phis and inserts edge copies.
	OpPhi

	// Full-C memory and address operations. These are used by the richer C
	// front end (pointers, structs, local arrays, stack objects) and are
	// lowered by the RV32 backend. Legacy subset functions never use them.
	OpAddrGlobal   // Dst = &SymName (Offset may be added? no; plain address)
	OpAddrLocal    // Dst = &stack object Obj (Var holds the object index)
	OpLoad         // Dst = *(X + Offset), Width bytes, Unsigned=true zero-extends
	OpStore        // *(X + Offset) = Y, Width bytes
	OpMemcpy       // copy Len bytes from *Y to *X
	OpMemset       // fill Len bytes at *X with low byte of Y
	OpAddrFunc     // Dst = address/identifier of function SymName
	OpCallIndirect // call function pointer X with Args, result in Dst if >= 0
	OpSwitch       // dense switch jump table: X against SwitchVals -> SwitchTargets, Else default
	OpLookup       // dense constant-return lookup: Dst = LookupVals[X-LookupMin]

	// csc-compatible builtins and fixed-point operations. RIR8 lowers these
	// directly to csc's native opcodes (R_FMUL/R_FDIV/R_PRINT*/R_STR*/R_NATIVE).
	OpFMul     // Q16.16 multiply (R_FMUL)
	OpFDiv     // Q16.16 divide (R_FDIV)
	OpPrintInt // print integer: Aux=1 newline (R_PRINT), Aux=0 no newline (R_PRINTV)
	OpPrintFix // print Q16.16: Aux>=0 precision (R_PRINTFIXN), -1 (R_PRINTFIX), -2 (R_PRINTFIXV)
	OpPrintStr // print string pointer no newline (R_PRINTSTR)
	OpStrLen   // X -> Dst (R_STRLEN)
	OpStrCmp   // X, Y -> Dst (R_STRCMP)
	OpStrCpy   // Args: dst, src, cap -> Dst (R_STRCPY)
	OpStrCat   // Args: dst, src, cap -> Dst (R_STRCAT)
	OpAtoi     // X -> Dst (R_ATOI)
	OpNative   // Aux=native id, Args=arguments, Dst if result used

	// ARM backend address-mode fusion: *(X + Y<<IndexScale), Width bytes.
	// OpStoreIdx stores Z and has no result.
	OpLoadIndexed
	OpStoreIndexed

	// OpInlineAsm emits one raw no-operand assembly template verbatim.
	OpInlineAsm
)

type PhiArg struct {
	Block int
	Value Operand
}

// Instr is one TIR instruction. Fields are shared by opcode families to keep
// the Go representation compact and easy to print.
type Instr struct {
	Op         OpKind
	Dst        int // destination vreg, or -1 when the instruction has no result
	X, Y       Operand
	Unsigned   bool
	IndexScale int // shift applied to Y for OpLoadIndexed/OpStoreIndexed
	Z          Operand
	Cond       CmpCond
	// global / array operands
	Word int // OpLoadGlobal / OpStoreGlobal / OpArrayLoad / OpArrayStore base word
	Len  int // array length for OpArrayLoad / OpArrayStore; byte count for Memcpy/Memset
	// full-C memory / address operands
	Offset  int32  // byte offset folded into OpLoad / OpStore
	SymName string // symbol for OpAddrGlobal
	Width   int    // access width in bytes (1, 2, 4) for OpLoad / OpStore
	// inline assembly template for OpInlineAsm
	InlineAsm string
	// call / control flow
	FuncName string
	Args     []Operand
	Then     int // OpBrCond true target, OpJmp target
	Else     int // OpBrCond false target, OpSwitch default target
	// OpSwitch jump table (parallel arrays); created late in the RV32 backend
	// from dense compare/branch chains, so it never needs RIR8 lowering.
	SwitchVals    []int32
	SwitchTargets []int
	// SwitchNoBounds records that known bits prove the switch index lies in
	// the table's [min,max] range, allowing the backend to omit the bounds
	// check. Computed immediately after switch-chain formation while SSA phis
	// are still present.
	SwitchNoBounds bool
	// OpLookup byte/halfword table (created in the RV32 backend from a switch
	// whose targets all return small constants).
	LookupMin     int32
	LookupDefault int32
	LookupVals    []int32
	HasVal        bool
	NoReturn      bool // OpTailCall to a noreturn target: frame restore skipped
	Line          int
	// frontend variables and SSA phis
	Var     int
	PhiArgs []PhiArg
	// Aux holds small opcode-specific metadata (print mode, native id).
	Aux int
}

type Block struct {
	ID     int
	Instrs []Instr
}

type VarInfo struct {
	Name string
	Type Type
}

type Func struct {
	Name    string
	RetType Type
	Params  []int
	Vars    []VarInfo
	VTypes  []Type // Type.Kind is TypeInt; Unsigned selects IRUint
	Objects []StackObject
	Blocks  []*Block
	Entry   int
	Line    int
	// VaSaveVar >= 0 is the index of the 8-word stack object where the RV32
	// prologue saves a0..a7 for a variadic function.
	VaSaveVar int
	Variadic  bool
	Export    bool // externally visible (non-static) function
}

type StackObject struct {
	Name  string
	Size  int
	Align int
}

type FuncSig struct {
	Ret      Type
	Params   []Type
	Variadic bool
	HasProto bool
}

type GlobalReloc struct {
	Offset int
	Sym    string
	Addend int32
}

type GlobalVar struct {
	Name     string
	Unsigned bool
	ArrayLen int // 0 => scalar, >0 => array length
	Base     int // first word index in G
	Line     int
	// Full-C data definition. When Rich is set the backend emits the symbol
	// from Type/Size/Align/Init/ReadOnly instead of the legacy tp-relative
	// word map.
	Rich     bool
	Type     Type
	Size     int
	Align    int
	Init     []byte
	Relocs   []GlobalReloc
	ReadOnly bool
	Extern   bool
	Export   bool
}

type Module struct {
	Funcs       []*Func
	FuncIndex   map[string]int
	Globals     []*GlobalVar
	GlobalIndex map[string]int
	GSize       int
	Entry       int
	SigReturn   map[string]Type // return type for every declared function
	SigParams   map[string][]Type
	// Full-C front end metadata.
	FullC       bool
	SpeedMode   bool     // -O2: trade some code size for faster code
	TopAsm      []string // raw file-scope asm blocks appended to .text
	FixedFloat  bool     // Q16.16 fixed-point value semantics (RIR8/csc mode)
	ARMCodeSize bool     // ARM/Thumb target: allow more aggressive size inlining
	Sigs        map[string]FuncSig
}

func (f *Func) newVReg(typ Type) int {
	id := len(f.VTypes)
	f.VTypes = append(f.VTypes, typ)
	return id
}

func (f *Func) newVar(name string, typ Type) int {
	id := len(f.Vars)
	f.Vars = append(f.Vars, VarInfo{Name: name, Type: typ})
	return id
}

func (f *Func) vregType(r int) IRType {
	if r < 0 || r >= len(f.VTypes) {
		return IRInt
	}
	return irTypeOf(f.VTypes[r])
}

func (f *Func) addBlock() *Block {
	b := &Block{ID: len(f.Blocks)}
	f.Blocks = append(f.Blocks, b)
	return b
}

func (in Instr) writesVReg() (int, bool) {
	switch in.Op {
	case OpMov, OpAdd, OpSub, OpMul, OpMulHigh, OpDiv, OpMod, OpAnd, OpOr, OpXor, OpShl, OpShr, OpAshr,
		OpMin, OpMax, OpClz, OpCtz, OpCpop, OpRev8, OpOrcB, OpRol, OpRor, OpCmp,
		OpLoadGlobal, OpArrayLoad, OpVarGet, OpPhi, OpLookup,
		OpAddrGlobal, OpAddrLocal, OpLoad, OpLoadIndexed, OpAddrFunc, OpFMul, OpFDiv,
		OpStrLen, OpStrCmp, OpStrCpy, OpStrCat, OpAtoi:
		return in.Dst, true
	case OpCall, OpCallIndirect, OpNative:
		if in.Dst >= 0 {
			return in.Dst, true
		}
	}
	return -1, false
}

func (in Instr) isTerminator() bool {
	return in.Op == OpRet || in.Op == OpJmp || in.Op == OpBrCond || in.Op == OpTailCall || in.Op == OpSwitch
}

func (in Instr) isPure() bool {
	switch in.Op {
	case OpMov, OpAdd, OpSub, OpMul, OpMulHigh, OpDiv, OpMod, OpAnd, OpOr, OpXor, OpShl, OpShr, OpAshr,
		OpMin, OpMax, OpClz, OpCtz, OpCpop, OpRev8, OpOrcB, OpRol, OpRor, OpCmp, OpLoadGlobal, OpArrayLoad, OpFMul, OpFDiv, OpLookup:
		return true
	}
	return false
}

// eachUse calls fn for every register operand read by the instruction.
func (in *Instr) eachUse(fn func(*Operand)) {
	switch in.Op {
	case OpMov, OpClz, OpCtz, OpCpop, OpRev8, OpOrcB, OpLookup:
		fn(&in.X)
	case OpAdd, OpSub, OpMul, OpMulHigh, OpDiv, OpMod, OpAnd, OpOr, OpXor, OpShl, OpShr, OpAshr, OpMin, OpMax, OpRol, OpRor, OpCmp,
		OpArrayLoad, OpArrayStore:
		fn(&in.X)
		fn(&in.Y)
	case OpStoreGlobal, OpVarSet:
		fn(&in.X)
	case OpRet:
		if in.HasVal {
			fn(&in.X)
		}
	case OpCall, OpTailCall:
		for i := range in.Args {
			fn(&in.Args[i])
		}
	case OpCallIndirect:
		fn(&in.X)
		for i := range in.Args {
			fn(&in.Args[i])
		}
	case OpBrCond:
		fn(&in.X)
	case OpPhi:
		for i := range in.PhiArgs {
			fn(&in.PhiArgs[i].Value)
		}
	case OpLoad:
		fn(&in.X)
	case OpLoadIndexed:
		fn(&in.X)
		fn(&in.Y)
	case OpStoreIndexed:
		fn(&in.X)
		fn(&in.Y)
		fn(&in.Z)
	case OpStore, OpMemcpy, OpMemset:
		fn(&in.X)
		fn(&in.Y)
	case OpSwitch:
		fn(&in.X)
	case OpFMul, OpFDiv, OpStrCmp:
		fn(&in.X)
		fn(&in.Y)
	case OpPrintInt, OpPrintFix, OpPrintStr, OpStrLen, OpAtoi:
		fn(&in.X)
	case OpStrCpy, OpStrCat, OpNative:
		for i := range in.Args {
			fn(&in.Args[i])
		}
	}
}

// eachUseRO is the same as eachUse for read-only inspection.
func (in *Instr) eachUseRO(fn func(Operand)) {
	switch in.Op {
	case OpMov, OpClz, OpCtz, OpCpop, OpRev8, OpOrcB, OpLookup:
		fn(in.X)
	case OpAdd, OpSub, OpMul, OpMulHigh, OpDiv, OpMod, OpAnd, OpOr, OpXor, OpShl, OpShr, OpAshr, OpMin, OpMax, OpRol, OpRor, OpCmp,
		OpArrayLoad, OpArrayStore:
		fn(in.X)
		fn(in.Y)
	case OpStoreGlobal, OpVarSet:
		fn(in.X)
	case OpRet:
		if in.HasVal {
			fn(in.X)
		}
	case OpCall, OpTailCall:
		for _, a := range in.Args {
			fn(a)
		}
	case OpCallIndirect:
		fn(in.X)
		for _, a := range in.Args {
			fn(a)
		}
	case OpBrCond:
		fn(in.X)
	case OpPhi:
		for _, a := range in.PhiArgs {
			fn(a.Value)
		}
	case OpLoad:
		fn(in.X)
	case OpLoadIndexed:
		fn(in.X)
		fn(in.Y)
	case OpStoreIndexed:
		fn(in.X)
		fn(in.Y)
		fn(in.Z)
	case OpStore, OpMemcpy, OpMemset:
		fn(in.X)
		fn(in.Y)
	case OpSwitch:
		fn(in.X)
	case OpFMul, OpFDiv, OpStrCmp:
		fn(in.X)
		fn(in.Y)
	case OpPrintInt, OpPrintFix, OpPrintStr, OpStrLen, OpAtoi:
		fn(in.X)
	case OpStrCpy, OpStrCat, OpNative:
		for _, a := range in.Args {
			fn(a)
		}
	}
}

// resolveOperand replaces register operands that have an SSA substitute.
func resolveOpnd(op Operand, subst map[int]Operand) Operand {
	for op.Kind == OpndReg {
		n, ok := subst[op.Reg]
		if !ok {
			return op
		}
		op = n
	}
	return op
}

func (in *Instr) eachDef(fn func(int)) {
	if d, ok := in.writesVReg(); ok {
		fn(d)
	}
}
