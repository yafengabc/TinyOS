package native32

import (
	"strings"
	"testing"
)

const constShift64IR = `define i64 @f(i64 %x) {
entry:
  %a = shl i64 %x, 31
  %b = lshr i64 %a, 32
  %c = ashr i64 %b, 33
  ret i64 %c
}
`

func TestConstShift64LoweringSizeOnly(t *testing.T) {
	m, err := parseModuleRaw(constShift64IR)
	if err != nil {
		t.Fatal(err)
	}
	rv, err := EmitRV32Opt(m, EmitOptions{SizeLevel: 2})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(rv, "andi q1, q1, 63") || strings.Contains(rv, "andi a5, a5, 63") {
		t.Fatalf("constant 64-bit shift used variable shift sequence:\n%s", rv)
	}
	m2, err := parseModuleRaw(constShift64IR)
	if err != nil {
		t.Fatal(err)
	}
	ar, err := EmitARMOpt(m2, "cortex-m33", EmitOptions{SizeLevel: 2})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(ar, "movs r4, #63") {
		t.Fatalf("ARM constant 64-bit shift used variable shift sequence:\n%s", ar)
	}
	m3, err := parseModuleRaw(constShift64IR)
	if err != nil {
		t.Fatal(err)
	}
	rv2, err := EmitRV32Opt(m3, EmitOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(rv2, "andi q1, q1, 63") && !strings.Contains(rv2, "andi a5, a5, 63") {
		t.Fatalf("default pipeline changed constant shift lowering:\n%s", rv2)
	}
}
