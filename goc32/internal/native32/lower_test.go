package native32

import (
	"strings"
	"testing"
)

func TestLowerWideDivAndFloatOps(t *testing.T) {
	m, err := ParseModule(`@.str.0 = global [8 x i8] c"nop\0A\09nop", align 1
define i64 @divs(i64 %a, i64 %b) {
entry:
  %q = sdiv i64 %a, %b
  %r = udiv i64 %q, %b
  %s = srem i64 %r, %b
  %u = urem i64 %s, %b
  ret i64 %u
}
define float @fp(float %a, float %b) {
entry:
  %c = bitcast float 0x3ff8000000000000 to float
  %x = fadd float %a, %b
  %y = fsub float %x, %c
  %z = fmul float %y, %b
  %w = fdiv float %z, %a
  %n = fneg float %w
  %c2 = fcmp olt float %n, %b
  %q = fcmp une float %n, %a
  %s1 = select i1 %c2, float %n, float %b
  %s2 = select i1 %q, float %s1, float %a
  ret float %s2
}
`)
	if err != nil {
		t.Fatal(err)
	}
	for _, arch := range []string{"rv32", "arm"} {
		var asm string
		if arch == "rv32" {
			asm, err = EmitRV32(m)
		} else {
			asm, err = EmitARM(m, "cortex-m0plus")
		}
		if err != nil {
			t.Fatalf("%s: %v", arch, err)
		}
		for _, want := range []string{
			"__goc32_sdiv64", "__goc32_udiv64",
			"__goc32_srem64", "__goc32_urem64",
			"__addsf3", "__subsf3", "__mulsf3", "__divsf3",
			"__negsf2", "__ltsf2", "__eqsf2",
		} {
			if !strings.Contains(asm, want) {
				t.Errorf("%s: missing lower call %s:\n%s", arch, want, asm)
			}
		}
	}
	want := uint32(0x3fc00000)
	got, ok := floatBitcastConst(&Inst{
		Op: "bitcast", Ty: &Type{Kind: KFloat}, SrcTy: &Type{Kind: KFloat},
		Ops: []Value{{Kind: VInt, U: 0x3ff8000000000000}},
	})
	if !ok || got != want {
		t.Fatalf("floatBitcastConst(1.5f) = %#x ok=%v, want %#x", got, ok, want)
	}
}

func TestFloatConstantBitcastNotFoldedAway(t *testing.T) {
	// 1.5f is spelled as bitcast float 0x3ff8000000000000 to float.
	// Its materialised word must be 0x3fc00000 (1069547520), not the low
	// half (zero) of the double encoding.
	m, err := ParseModule(`@x = global float 0x3ff8000000000000
define i32 @f() {
entry:
  %t = bitcast float 0x3ff8000000000000 to float
  %a = alloca float, align 4
  store float %t, ptr %a, align 4
  %r = load i32, ptr %a, align 4
  ret i32 %r
}
`)
	if err != nil {
		t.Fatal(err)
	}
	rv, err := EmitRV32(m)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(rv, "1069547520") || strings.Contains(rv, "4609434218613702656") {
		t.Fatalf("RV32 float literal materialised wrongly:\n%s", rv)
	}
	if !strings.Contains(rv, ".word 1069547520") {
		t.Fatalf("RV32 global float initialiser wrong:\n%s", rv)
	}
	m2, err := ParseModule(`@x = global float 0x3ff8000000000000
define i32 @f() {
entry:
  %t = bitcast float 0x3ff8000000000000 to float
  %a = alloca float, align 4
  store float %t, ptr %a, align 4
  %r = load i32, ptr %a, align 4
  ret i32 %r
}
`)
	if err != nil {
		t.Fatal(err)
	}
	ar, err := EmitARM(m2, "cortex-m0plus")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(ar, ".word 1069547520") || strings.Contains(ar, "4609434218613702656") {
		t.Fatalf("ARM float literal materialised wrongly:\n%s", ar)
	}
}
