package native32

import (
	"strings"
	"testing"
)

func TestRV32EmitPhiCopiesToRegister(t *testing.T) {
	i32 := &Type{Kind: KInt, Bits: 32}
	f := &Func{Blocks: []*Block{
		{Label: "t"},
		{Label: "j", Insts: []*Inst{{
			Op:     "phi",
			Dst:    "p",
			Ty:     i32,
			Ops:    []Value{{Kind: VLocal, Name: "x"}},
			Labels: []string{"t"},
		}}},
	}}
	e := &rv32{
		fn:     f,
		alloc:  map[string]string{"p": "s0"},
		slots:  map[string]int{"x": 8, "p": 24},
		phiTmp: map[string]int{"p": 0},
	}
	if err := e.emitPhiCopies("j", "t"); err != nil {
		t.Fatal(err)
	}
	out := e.b.String()
	for _, want := range []string{"lw q0, 8(sp)", "sw q0, 0(sp)", "lw s0, 0(sp)"} {
		if !strings.Contains(out, want) {
			t.Fatalf("register phi copy missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "sw q0, 24(sp)") || strings.Contains(out, "lw q0, 0(sp)") {
		t.Fatalf("allocated phi still used its stack slot:\n%s", out)
	}
}

func TestPlanRV32SSARegsIncludesPhi(t *testing.T) {
	i32 := &Type{Kind: KInt, Bits: 32}
	loc := func(n string) Value { return Value{Kind: VLocal, Name: n} }
	f := &Func{Name: "g", Blocks: []*Block{{
		Label: "loop",
		Insts: []*Inst{
			{Op: "phi", Dst: "p", Ty: i32, Ops: []Value{loc("x")}, Labels: []string{"loop"}},
			{Op: "add", Dst: "q", Ty: i32, Ops: []Value{loc("p"), loc("p")}},
			{Op: "br", Labels: []string{"loop"}},
		},
	}}}
	alloc := planSSARegs(f, map[string]bool{}, map[string]string{}, map[string]string{}, []string{"s0"}, true)
	if alloc["p"] != "s0" {
		t.Fatalf("phi destination not allocated: %v", alloc)
	}
	def := planSSARegs(f, map[string]bool{"p": true}, map[string]string{}, map[string]string{}, []string{"s0"}, false)
	if _, ok := def["p"]; ok {
		t.Fatalf("default pipeline allocated a phi destination: %v", def)
	}
}
