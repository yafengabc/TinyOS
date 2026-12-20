package native32

import (
	"strings"
	"testing"
)

func TestRV32EmitPhiCopiesWide(t *testing.T) {
	i64 := &Type{Kind: KInt, Bits: 64}
	f := &Func{Blocks: []*Block{
		{Label: "t"},
		{Label: "j", Insts: []*Inst{{
			Op:     "phi",
			Dst:    "p",
			Ty:     i64,
			Ops:    []Value{{Kind: VLocal, Name: "x"}},
			Labels: []string{"t"},
		}}},
	}}
	e := &rv32{
		fn:     f,
		phiTmp: map[string]int{"p": 0},
		slots:  map[string]int{"x": 8, "p": 24},
	}
	if err := e.emitPhiCopies("j", "t"); err != nil {
		t.Fatal(err)
	}
	out := e.b.String()
	for _, want := range []string{
		"lw q0, 8(sp)", "sw q0, 0(sp)",
		"lw q0, 12(sp)", "sw q0, 4(sp)",
		"lw q0, 0(sp)", "sw q0, 24(sp)",
		"lw q0, 4(sp)", "sw q0, 28(sp)",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("64-bit phi copy missing %q:\n%s", want, out)
		}
	}
}

func TestARMEmitPhiCopiesToRegister(t *testing.T) {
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
	var b strings.Builder
	e := &arm{
		b:      &b,
		fn:     f,
		alloc:  map[string]string{"p": "r4"},
		slots:  map[string]int{"x": 8, "p": 24},
		phiTmp: map[string]int{"p": 0},
	}
	if err := e.emitPhiCopies("j", "t"); err != nil {
		t.Fatal(err)
	}
	out := b.String()
	for _, want := range []string{"ldr r0, [sp, #8]", "str r0, [sp, #0]", "ldr r4, [sp, #0]"} {
		if !strings.Contains(out, want) {
			t.Fatalf("register phi copy missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "str r0, [sp, #24]") || strings.Contains(out, "mov r4, r0") {
		t.Fatalf("allocated phi still uses its stack slot:\n%s", out)
	}
}

func TestARMEmitPhiCopiesWide(t *testing.T) {
	i64 := &Type{Kind: KInt, Bits: 64}
	f := &Func{Blocks: []*Block{
		{Label: "t"},
		{Label: "j", Insts: []*Inst{{
			Op:     "phi",
			Dst:    "p",
			Ty:     i64,
			Ops:    []Value{{Kind: VLocal, Name: "x"}},
			Labels: []string{"t"},
		}}},
	}}
	var b strings.Builder
	e := &arm{
		b:      &b,
		fn:     f,
		phiTmp: map[string]int{"p": 0},
		slots:  map[string]int{"x": 8, "p": 24},
	}
	if err := e.emitPhiCopies("j", "t"); err != nil {
		t.Fatal(err)
	}
	out := b.String()
	for _, want := range []string{
		"ldr r0, [sp, #8]", "str r0, [sp, #0]",
		"ldr r0, [sp, #12]", "str r0, [sp, #4]",
		"ldr r0, [sp, #0]", "str r0, [sp, #24]",
		"ldr r0, [sp, #4]", "str r0, [sp, #28]",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("64-bit phi copy missing %q:\n%s", want, out)
		}
	}
}
