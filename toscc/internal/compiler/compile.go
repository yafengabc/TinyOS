package compiler

import (
	"fmt"
	"strings"
)

// ParseOnly parses and type-shapes the C translation unit without lowering to
// IR. It is used to bring up newer C syntax before the full-C lowering exists.
func ParseOnly(src string) (prog *Program, err error) {
	defer func() {
		if r := recover(); r != nil {
			if ce, ok := r.(*CompileError); ok {
				prog = nil
				err = ce
				return
			}
			panic(r)
		}
	}()
	return parseProgram(src), nil
}

// Compile runs the front end, SSA construction and SSA optimizations, and
// returns the typed SSA module. The module is later handed to phi elimination
// plus a backend (RV32 or RIR8). The default mode keeps IEEE binary32 float
// semantics for the RV32 backend.
func Compile(src string) (*Module, error) {
	return compileWithMode(src, false)
}

// CompileSpeed is Compile with optional -O2 speed-mode optimizations, keeping
// SSA phis so -target ir can show the optimized SSA module.
func CompileSpeed(src string, speed bool) (*Module, error) {
	return compileWithOptionsModeSpeed(src, false, false, false, speed)
}

// CompileForBackend runs compilation and lowers the SSA module out of SSA
// (phi elimination + edge copies). Code generators run on this module.
func CompileForBackend(src string) (*Module, error) {
	return compileForBackendWithMode(src, false)
}

// CompileForBackendRIR8 compiles with the RIR8/csc dialect: float and double
// use Q16.16 fixed point (so RIR8 emits csc's R_FMUL/R_FDIV) and csc builtins
// are available.
func CompileForBackendRIR8(src string) (*Module, error) {
	return compileForBackendWithMode(src, true)
}

func CompileForBackendTarget(src, target string) (*Module, error) {
	return CompileForBackendTargetOptions(src, target, false)
}

// CompileForBackendTargetOptions is CompileForBackendTarget with extra
// translation-unit options. allowNoMain is used for TinyOS runtime/library
// sources that intentionally have no main().
func CompileForBackendTargetOptions(src, target string, allowNoMain bool) (*Module, error) {
	return CompileForBackendTargetOptionsSpeed(src, target, allowNoMain, false)
}

// CompileForBackendTargetOptionsSpeed is CompileForBackendTargetOptions with
// an optional speed-oriented (-O2) optimization mode.  The default remains
// the size-oriented pipeline used by TinyOS.
func CompileForBackendTargetOptionsSpeed(src, target string, allowNoMain, speed bool) (*Module, error) {
	switch target {
	case "rir8":
		return compileForBackendWithOptionsSpeed(src, true, false, allowNoMain, speed)
	case "arm", "thumb1":
		return compileForBackendWithOptionsSpeed(src, false, true, allowNoMain, speed)
	default:
		return compileForBackendWithOptionsSpeed(src, false, false, allowNoMain, speed)
	}
}

func compileForBackendWithMode(src string, rir8 bool) (*Module, error) {
	return compileForBackendWithOptions(src, rir8, false, false)
}

func compileForBackendWithOptions(src string, rir8, armOpt, allowNoMain bool) (*Module, error) {
	return compileForBackendWithOptionsSpeed(src, rir8, armOpt, allowNoMain, false)
}

func compileForBackendWithOptionsSpeed(src string, rir8, armOpt, allowNoMain, speed bool) (*Module, error) {
	m, err := compileWithOptionsModeSpeed(src, rir8, armOpt, allowNoMain, speed)
	if err != nil {
		return nil, err
	}
	EliminateAllPhis(m)
	return m, nil
}

func compileWithMode(src string, rir8 bool) (mod *Module, err error) {
	return compileWithOptions(src, rir8, false)
}

func compileWithOptions(src string, rir8, armOpt bool) (mod *Module, err error) {
	return compileWithOptionsMode(src, rir8, armOpt, false)
}

func compileWithOptionsMode(src string, rir8, armOpt, allowNoMain bool) (mod *Module, err error) {
	return compileWithOptionsModeSpeed(src, rir8, armOpt, allowNoMain, false)
}

func compileWithOptionsModeSpeed(src string, rir8, armOpt, allowNoMain, speed bool) (mod *Module, err error) {
	defer func() {
		if r := recover(); r != nil {
			if ce, ok := r.(*CompileError); ok {
				mod = nil
				err = ce
				return
			}
			panic(r)
		}
	}()
	rv32 := !rir8 && !armOpt
	prog := parseProgramTarget(src, rv32)
	prog.AllowNoMain = allowNoMain
	prog.FixedFloat = rir8
	prog.RIR8Mode = rir8
	prog.RV32 = rv32
	if needsFullC(prog) {
		mod = buildFullModule(prog)
	} else {
		mod = buildModule(prog)
	}
	mod.ARMCodeSize = armOpt
	mod.SpeedMode = speed
	optimizeModule(mod)
	return mod, nil
}

// EliminateAllPhis removes phis from every function in place.
func EliminateAllPhis(m *Module) {
	for _, fn := range m.Funcs {
		eliminatePhis(fn)
		simplifyCFGPostSSA(fn)
	}
}

// cloneModule deep-copies functions/instructions so a backend can mutate the
// IR during its own pre-codegen cleanup without affecting another backend.
func cloneFunc(f *Func) *Func {
	nf := *f
	nf.Params = append([]int(nil), f.Params...)
	nf.Vars = append([]VarInfo(nil), f.Vars...)
	nf.VTypes = append([]Type(nil), f.VTypes...)
	nf.Objects = append([]StackObject(nil), f.Objects...)
	nf.Blocks = make([]*Block, len(f.Blocks))
	for bi, b := range f.Blocks {
		nb := &Block{ID: b.ID, Instrs: make([]Instr, len(b.Instrs))}
		for ii, in := range b.Instrs {
			ni := in
			if in.Args != nil {
				ni.Args = append([]Operand(nil), in.Args...)
			}
			if in.PhiArgs != nil {
				ni.PhiArgs = append([]PhiArg(nil), in.PhiArgs...)
			}
			if in.SwitchVals != nil {
				ni.SwitchVals = append([]int32(nil), in.SwitchVals...)
			}
			if in.SwitchTargets != nil {
				ni.SwitchTargets = append([]int(nil), in.SwitchTargets...)
			}
			if in.LookupVals != nil {
				ni.LookupVals = append([]int32(nil), in.LookupVals...)
			}
			nb.Instrs[ii] = ni
		}
		nf.Blocks[bi] = nb
	}
	return &nf
}

func cloneModule(m *Module) *Module {
	nm := *m
	nm.TopAsm = append([]string(nil), m.TopAsm...)
	nm.Funcs = make([]*Func, len(m.Funcs))
	for i, f := range m.Funcs {
		nm.Funcs[i] = cloneFunc(f)
	}
	return &nm
}

// DumpIR prints the typed SSA IR in a compact, readable form.
func DumpIR(m *Module) string {
	var sb strings.Builder
	for gi, g := range m.Globals {
		kind := "word"
		if g.ArrayLen > 0 {
			kind = fmt.Sprintf("array[%d]", g.ArrayLen)
		}
		fmt.Fprintf(&sb, "global @%s %s -> G[%d..%d)\n", g.Name, kind, g.Base, g.Base+maxInt(g.ArrayLen, 1))
		_ = gi
	}
	for _, fn := range m.Funcs {
		ret := "i32"
		if fn.RetType.Kind == TypeVoid {
			ret = "void"
		} else if fn.RetType.Unsigned {
			ret = "u32"
		}
		params := make([]string, len(fn.Params))
		for i, p := range fn.Params {
			t := "i32"
			if fn.VTypes[p].Unsigned {
				t = "u32"
			}
			params[i] = fmt.Sprintf("%s %%v%d", t, p)
		}
		fmt.Fprintf(&sb, "fn @%s(%s) -> %s {\n", fn.Name, strings.Join(params, ", "), ret)
		for _, b := range fn.Blocks {
			fmt.Fprintf(&sb, "bb%d:\n", b.ID)
			for i := range b.Instrs {
				in := &b.Instrs[i]
				fmt.Fprintf(&sb, "  %s\n", dumpInstr(fn, in))
			}
		}
		fmt.Fprintf(&sb, "}\n")
	}
	return sb.String()
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func argsStr(args []Operand) string {
	parts := make([]string, len(args))
	for i, a := range args {
		parts[i] = opndStr(a)
	}
	return strings.Join(parts, ", ")
}

func opndStr(op Operand) string {
	if op.Kind == OpndImm {
		return fmt.Sprintf("%d", op.Imm)
	}
	return fmt.Sprintf("%%v%d", op.Reg)
}

func blockName(fn *Func, id int) string {
	if id >= 0 && id < len(fn.Blocks) {
		return fmt.Sprintf("bb%d", fn.Blocks[id].ID)
	}
	return fmt.Sprintf("bb?%d", id)
}

func dumpInstr(fn *Func, in *Instr) string {
	d := ""
	if dreg, ok := in.writesVReg(); ok {
		d = fmt.Sprintf("%%v%d = ", dreg)
	}
	bin := func(name string) string {
		u := ""
		if in.Unsigned {
			u = ".u"
		}
		return fmt.Sprintf("%s%s %s, %s", d, name+u, opndStr(in.X), opndStr(in.Y))
	}
	switch in.Op {
	case OpMov:
		return d + fmt.Sprintf("mov %s", opndStr(in.X))
	case OpAdd:
		return bin("add")
	case OpSub:
		return bin("sub")
	case OpMul:
		return bin("mul")
	case OpMulHigh:
		return bin("mulhu")
	case OpDiv:
		return bin("div")
	case OpMod:
		return bin("mod")
	case OpAnd:
		return bin("and")
	case OpOr:
		return bin("or")
	case OpXor:
		return bin("xor")
	case OpShl:
		return bin("shl")
	case OpShr:
		return bin("shr")
	case OpAshr:
		return bin("ashr")
	case OpMin:
		return bin("min")
	case OpMax:
		return bin("max")
	case OpClz:
		return d + fmt.Sprintf("clz %s", opndStr(in.X))
	case OpCtz:
		return d + fmt.Sprintf("ctz %s", opndStr(in.X))
	case OpCpop:
		return d + fmt.Sprintf("cpop %s", opndStr(in.X))
	case OpRev8:
		return d + fmt.Sprintf("rev8 %s", opndStr(in.X))
	case OpOrcB:
		return d + fmt.Sprintf("orc.b %s", opndStr(in.X))
	case OpRol:
		return bin("rol")
	case OpRor:
		return bin("ror")
	case OpCmp:
		cc := []string{"eq", "ne", "lt", "le", "gt", "ge"}[in.Cond]
		u := ""
		if in.Unsigned {
			u = ".u"
		}
		return d + fmt.Sprintf("cmp.%s%s %s, %s", cc, u, opndStr(in.X), opndStr(in.Y))
	case OpLoadGlobal:
		return d + fmt.Sprintf("loadg G[%d]", in.Word)
	case OpStoreGlobal:
		return fmt.Sprintf("storeg G[%d], %s", in.Word, opndStr(in.X))
	case OpArrayLoad:
		return d + fmt.Sprintf("loada G[%d+%s] len=%d", in.Word, opndStr(in.X), in.Len)
	case OpArrayStore:
		return fmt.Sprintf("storea G[%d+%s], %s len=%d", in.Word, opndStr(in.X), opndStr(in.Y), in.Len)
	case OpCall:
		args := make([]string, len(in.Args))
		for i, a := range in.Args {
			args[i] = opndStr(a)
		}
		if in.Dst >= 0 {
			return d + fmt.Sprintf("call @%s(%s)", in.FuncName, strings.Join(args, ", "))
		}
		return fmt.Sprintf("call @%s(%s)", in.FuncName, strings.Join(args, ", "))
	case OpRet:
		if in.HasVal {
			return fmt.Sprintf("ret %s", opndStr(in.X))
		}
		return "ret void"
	case OpTailCall:
		args := make([]string, len(in.Args))
		for i, a := range in.Args {
			args[i] = opndStr(a)
		}
		return fmt.Sprintf("tailcall @%s(%s)", in.FuncName, strings.Join(args, ", "))
	case OpJmp:
		return fmt.Sprintf("jmp %s", blockName(fn, in.Then))
	case OpBrCond:
		return fmt.Sprintf("br %s, %s, %s", opndStr(in.X), blockName(fn, in.Then), blockName(fn, in.Else))
	case OpPhi:
		parts := make([]string, len(in.PhiArgs))
		for i, a := range in.PhiArgs {
			parts[i] = fmt.Sprintf("[%s: %s]", blockName(fn, a.Block), opndStr(a.Value))
		}
		return d + "phi " + strings.Join(parts, ", ")
	case OpVarGet:
		return d + fmt.Sprintf("varget #%d", in.Var)
	case OpVarSet:
		return fmt.Sprintf("varset #%d, %s", in.Var, opndStr(in.X))
	case OpAddrGlobal:
		return d + fmt.Sprintf("addr @%s", in.SymName)
	case OpAddrFunc:
		return d + fmt.Sprintf("addrfn @%s", in.SymName)
	case OpCallIndirect:
		args := make([]string, len(in.Args))
		for i, a := range in.Args {
			args[i] = opndStr(a)
		}
		s := fmt.Sprintf("call *%s(%s)", opndStr(in.X), strings.Join(args, ", "))
		if in.Dst >= 0 {
			return d + s
		}
		return s
	case OpAddrLocal:
		return d + fmt.Sprintf("addr local#%d", in.Var)
	case OpLoad:
		ext := "s"
		if in.Unsigned {
			ext = "z"
		}
		return d + fmt.Sprintf("load%d%s [%s+%d]", in.Width, ext, opndStr(in.X), in.Offset)
	case OpStore:
		return fmt.Sprintf("store%d [%s+%d], %s", in.Width, opndStr(in.X), in.Offset, opndStr(in.Y))
	case OpMemcpy:
		return fmt.Sprintf("memcpy [%s], [%s], %d", opndStr(in.X), opndStr(in.Y), in.Len)
	case OpMemset:
		return fmt.Sprintf("memset [%s], %s, %d", opndStr(in.X), opndStr(in.Y), in.Len)
	case OpLookup:
		return d + fmt.Sprintf("lookup %s min=%d n=%d", opndStr(in.X), in.LookupMin, len(in.LookupVals))
	case OpSwitch:
		return fmt.Sprintf("switch %s, %d cases, default %s", opndStr(in.X), len(in.SwitchVals), blockName(fn, in.Else))
	case OpFMul:
		return bin("fmul")
	case OpFDiv:
		return bin("fdiv")
	case OpPrintInt:
		if in.Aux != 0 {
			return fmt.Sprintf("print_int %s, nl", opndStr(in.X))
		}
		return fmt.Sprintf("print_int %s", opndStr(in.X))
	case OpPrintFix:
		return fmt.Sprintf("print_fix %s, mode=%d", opndStr(in.X), in.Aux)
	case OpPrintStr:
		return fmt.Sprintf("print_str %s", opndStr(in.X))
	case OpStrLen:
		return d + fmt.Sprintf("strlen %s", opndStr(in.X))
	case OpStrCmp:
		return d + fmt.Sprintf("strcmp %s, %s", opndStr(in.X), opndStr(in.Y))
	case OpStrCpy:
		return d + fmt.Sprintf("strlcpy(%s)", argsStr(in.Args))
	case OpStrCat:
		return d + fmt.Sprintf("strlcat(%s)", argsStr(in.Args))
	case OpAtoi:
		return d + fmt.Sprintf("atoi %s", opndStr(in.X))
	case OpNative:
		return d + fmt.Sprintf("native #%d(%s)", in.Aux, argsStr(in.Args))
	}
	return "???"
}
