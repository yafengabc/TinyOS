package compiler

import "fmt"

// lowerCSCBuiltinsForRV32 rewrites csc builtin/fixed-point TIR operations into
// ordinary calls to the freestanding RV32 runtime. This keeps all frame,
// register-allocation and call-clobber analyses working unchanged.
func lowerCSCBuiltinsForRV32(m *Module) {
	for _, fn := range m.Funcs {
		for _, blk := range fn.Blocks {
			out := make([]Instr, 0, len(blk.Instrs))
			for _, in := range blk.Instrs {
				call := func(name string, args []Operand, dst int) Instr {
					return Instr{Op: OpCall, FuncName: name, Args: args, Dst: dst, Line: in.Line}
				}
				switch in.Op {
				case OpFMul, OpFDiv:
					name := "__rv_fmul16"
					if in.Op == OpFDiv {
						name = "__rv_fdiv16"
					}
					out = append(out, call(name, []Operand{in.X, in.Y}, in.Dst))
				case OpPrintInt:
					out = append(out, call("putint", []Operand{in.X}, -1))
					if in.Aux != 0 {
						out = append(out, call("putchar", []Operand{immOp(10)}, -1))
					}
				case OpPrintFix:
					prefix := "__rv_print_fix"
					if !m.FixedFloat {
						prefix = "__rv_print_bf"
					}
					if in.Aux >= 0 {
						out = append(out, call(prefix+"_n", []Operand{in.X, immOp(int32(in.Aux))}, -1))
					} else if in.Aux == -1 {
						out = append(out, call(prefix+"_nl", []Operand{in.X}, -1))
					} else {
						out = append(out, call(prefix, []Operand{in.X}, -1))
					}
				case OpPrintStr:
					out = append(out, call("puts", []Operand{in.X}, -1))
				case OpStrLen:
					out = append(out, call("strlen", []Operand{in.X}, in.Dst))
				case OpStrCmp:
					out = append(out, call("strcmp", []Operand{in.X, in.Y}, in.Dst))
				case OpAtoi:
					out = append(out, call("atoi", []Operand{in.X}, in.Dst))
				case OpStrCpy:
					args := append([]Operand(nil), in.Args...)
					out = append(out, call("__rv_strlcpy", args, in.Dst))
				case OpStrCat:
					args := append([]Operand(nil), in.Args...)
					out = append(out, call("__rv_strlcat", args, in.Dst))
				case OpNative:
					args := append([]Operand(nil), in.Args...)
					out = append(out, call(fmt.Sprintf("__rv_csc_nat_%d", in.Aux), args, in.Dst))
				default:
					out = append(out, in)
				}
			}
			blk.Instrs = out
		}
	}
}
