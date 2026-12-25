package native32

import (
	"strings"
	"testing"
)

const varShift64IR = `define i64 @f(i64 %x, i64 %y) {
entry:
  %a = shl i64 %x, %y
  %b = lshr i64 %a, %y
  %c = ashr i64 %b, %y
  ret i64 %c
}
`

func TestVarShift64LoweringSizeOnly(t *testing.T) {
	m, err := parseModuleRaw(varShift64IR)
	if err != nil {
		t.Fatal(err)
	}
	size, err := EmitRV32Opt(m, EmitOptions{SizeLevel: 2})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(size, "sub t6, zero, a") && !strings.Contains(size, "sub t6, zero, q1") {
		t.Fatalf("size pipeline did not use -count for low-word shift:\n%s", size)
	}
	if strings.Contains(size, "li t6, 32") || strings.Contains(size, "-32") {
		t.Fatalf("size pipeline kept redundant shift-count setup:\n%s", size)
	}
	m2, err := parseModuleRaw(varShift64IR)
	if err != nil {
		t.Fatal(err)
	}
	def, err := EmitRV32Opt(m2, EmitOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(def, "li t6, 32") || !strings.Contains(def, "sub t6, t6, a") ||
		!strings.Contains(def, "-32") {
		t.Fatalf("default pipeline changed variable 64-bit shift lowering:\n%s", def)
	}
}
