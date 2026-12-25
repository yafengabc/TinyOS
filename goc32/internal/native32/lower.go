package native32

import (
	"fmt"
	"math"
)

// lowerOps rewrites operations the emitters do not implement natively into
// calls to helpers that the TinyOS user runtime provides (softfloat32.c and
// aeabi.c):
//
//   - 64-bit division/remainder on both 32-bit targets;
//   - float arithmetic and comparisons on targets without an FPU path.
//
// The LLVM IR stays the reference form; lowering happens only in the native32
// backend, after the front-end IR has been parsed and its integer passes have
// run, so every ordinary call/ABI path handles argument placement and return.
func lowerOps(m *Module) error {
	for _, f := range m.Funcs {
		used := map[string]bool{}
		for _, blk := range f.Blocks {
			for _, in := range blk.Insts {
				if in.Dst != "" {
					used[in.Dst] = true
				}
			}
		}
		fresh := func(base string) string {
			name := base
			for n := 1; used[name]; n++ {
				name = fmt.Sprintf("%s%d", base, n)
			}
			used[name] = true
			return name
		}
		for _, blk := range f.Blocks {
			var out []*Inst
			for _, in := range blk.Insts {
				if call, ok := lowerOne(in); ok {
					out = append(out, call)
					continue
				}
				if in.Op == "fcmp" && in.Ty != nil && in.Ty.Kind == KFloat {
					helper, pred, ok := floatCmpLowering(in.Pred)
					if !ok {
						return fmt.Errorf("%s: unsupported fcmp predicate %s", f.Name, in.Pred)
					}
					tmp := fresh(in.Dst + ".fcmp")
					i32 := &Type{Kind: KInt, Bits: 32}
					out = append(out,
						&Inst{
							Op: "call", Dst: tmp, Ty: i32, Callee: helper,
							Ops: in.Ops, OpTys: []*Type{in.Ty, in.Ty},
						},
						&Inst{
							Op: "icmp", Dst: in.Dst, Ty: i32, Pred: pred,
							Ops:   []Value{{Kind: VLocal, Name: tmp}, {Kind: VInt, I: 0, U: 0}},
							OpTys: []*Type{i32, i32},
						},
					)
					continue
				}
				out = append(out, in)
			}
			blk.Insts = out
		}
	}
	return nil
}

func lowerOne(in *Inst) (*Inst, bool) {
	if in.Ty == nil {
		return nil, false
	}
	if in.Ty.Size() > 4 {
		name := ""
		switch in.Op {
		case "sdiv":
			name = "__goc32_sdiv64"
		case "srem":
			name = "__goc32_srem64"
		case "udiv":
			name = "__goc32_udiv64"
		case "urem":
			name = "__goc32_urem64"
		}
		if name != "" {
			return &Inst{
				Op: "call", Dst: in.Dst, Ty: in.Ty, Callee: name,
				Ops: in.Ops, OpTys: []*Type{in.Ty, in.Ty},
			}, true
		}
	}
	if in.Ty.Kind == KFloat {
		name := ""
		switch in.Op {
		case "fadd":
			name = "__addsf3"
		case "fsub":
			name = "__subsf3"
		case "fmul":
			name = "__mulsf3"
		case "fdiv":
			name = "__divsf3"
		}
		if name != "" {
			return &Inst{
				Op: "call", Dst: in.Dst, Ty: in.Ty, Callee: name,
				Ops: in.Ops, OpTys: []*Type{in.Ty, in.Ty},
			}, true
		}
		if in.Op == "fneg" {
			return &Inst{
				Op: "call", Dst: in.Dst, Ty: in.Ty, Callee: "__negsf2",
				Ops: in.Ops, OpTys: []*Type{in.Ty},
			}, true
		}
	}
	return nil, false
}

// floatCmpLowering maps an LLVM fcmp predicate over float operands to a
// softfloat compiler-rt comparison helper plus the integer predicate applied
// to its result. softfloat32.c follows the compiler-rt return conventions.
func floatCmpLowering(pred string) (helper, cmp string, ok bool) {
	switch pred {
	case "oeq":
		return "__eqsf2", "eq", true
	case "one":
		return "__nesf2", "ne", true
	case "ogt":
		return "__gtsf2", "sgt", true
	case "oge":
		return "__gesf2", "sgt", true
	case "olt":
		return "__ltsf2", "slt", true
	case "ole":
		return "__lesf2", "sle", true
	case "ord":
		return "__unordsf2", "eq", true
	case "ueq":
		return "__nesf2", "eq", true
	case "une":
		return "__eqsf2", "ne", true
	case "ugt":
		return "__lesf2", "sgt", true
	case "uge":
		return "__ltsf2", "sge", true
	case "ult":
		return "__gesf2", "sle", true
	case "ule":
		return "__gtsf2", "sle", true
	case "uno":
		return "__unordsf2", "ne", true
	}
	return "", "", false
}

// floatBitcastConst recognises the gocl spelling of a float literal:
//
//	%t = bitcast float 0x3ff0000000000000 to float
//
// The 64-bit pattern is the double value the float literal widens to; the
// materialised word must be its binary32 bit pattern, not the low half of the
// double encoding.
func floatBitcastConst(in *Inst) (uint32, bool) {
	if in.Op != "bitcast" || in.Ty == nil || in.Ty.Kind != KFloat ||
		in.SrcTy == nil || in.SrcTy.Kind != KFloat ||
		len(in.Ops) != 1 || in.Ops[0].Kind != VInt {
		return 0, false
	}
	return float32FromDoubleHex(in.Ops[0].U), true
}

// float32FromDoubleHex converts a gocl float constant, spelled as the bit
// pattern of the double it widens to, into its binary32 bit pattern.
func float32FromDoubleHex(u uint64) uint32 {
	return math.Float32bits(float32(math.Float64frombits(u)))
}

// irConstLow32 resolves a local back through no-op-like casts (zext/sext/
// trunc/bitcast) to a constant and returns its low 32 bits.  The emitters use
// it to recognise constant shift counts that the 32-bit folder left wrapped
// in an i64 cast.
func irConstLow32(f *Func, v Value) (uint32, bool) {
	for depth := 0; depth < 16; depth++ {
		if u, ok := irConstU32(v); ok {
			return u, true
		}
		if v.Kind != VLocal {
			return 0, false
		}
		var def *Inst
		for _, b := range f.Blocks {
			for _, in := range b.Insts {
				if in.Dst == v.Name {
					def = in
					break
				}
			}
			if def != nil {
				break
			}
		}
		if def == nil || len(def.Ops) != 1 {
			return 0, false
		}
		switch def.Op {
		case "zext", "sext", "trunc", "bitcast", "ptrtoint", "inttoptr":
			v = def.Ops[0]
		default:
			return 0, false
		}
	}
	return 0, false
}
