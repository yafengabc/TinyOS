package native32

import (
	"fmt"
	"strings"
	"testing"
)

func rv32MulConstAsm(t *testing.T, c string) string {
	t.Helper()
	ir := fmt.Sprintf(`
define i32 @f(i32 %%x) {
entry:
  %%r = mul i32 %%x, %s
  ret i32 %%r
}
`, c)
	m, err := ParseModule(ir)
	if err != nil {
		t.Fatal(err)
	}
	asm, err := EmitRV32(m)
	if err != nil {
		t.Fatal(err)
	}
	return asm
}

func rv32MulConstValue(x, c uint32) (uint32, bool) {
	neg := false
	kind, a, b, ok := rv32MulShape(c)
	if !ok {
		m := uint32(0) - c
		kind, a, b, ok = rv32MulShape(m)
		if !ok {
			return 0, false
		}
		neg = true
	}
	var r uint32
	switch kind {
	case 'z':
		r = 0
	case 'o':
		r = x
	case 'p':
		r = x << uint(a)
	case 's':
		r = (x << uint(a)) + (x << uint(b))
	case 'd':
		r = (x << uint(a)) - (x << uint(b))
	}
	if neg {
		r = uint32(0) - r
	}
	return r, true
}

func TestRV32MulByConstShapes(t *testing.T) {
	consts := []string{
		"0", "1", "2", "3", "4", "5", "7", "8", "9", "10", "15", "16", "17",
		"31", "32", "33", "1073741824", "-1", "-2", "-3", "-5", "-7",
	}
	for _, c := range consts {
		asm := rv32MulConstAsm(t, c)
		if strings.Contains(asm, "\tmul ") {
			t.Fatalf("mul by %s still uses MUL:\n%s", c, asm)
		}
	}
	// 11 = 8+2+1 is not a two-term shape; leave the hardware multiply.
	if asm := rv32MulConstAsm(t, "11"); !strings.Contains(asm, "\tmul ") {
		t.Fatalf("mul by 11 should keep MUL:\n%s", asm)
	}
}

func TestRV32MulByConstCommutative(t *testing.T) {
	ir := `
define i32 @f(i32 %x) {
entry:
  %r = mul i32 3, %x
  ret i32 %r
}
`
	m, err := ParseModule(ir)
	if err != nil {
		t.Fatal(err)
	}
	asm, err := EmitRV32(m)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(asm, "\tmul ") || !strings.Contains(asm, "slli") {
		t.Fatalf("constant on the left not reduced:\n%s", asm)
	}
}

func TestRV32MulByConstLoopKeepsMul(t *testing.T) {
	ir := `
define i32 @f(i32 %x) {
entry:
  br label %loop
loop:
  %r = mul i32 %x, 3
  %c = icmp eq i32 %x, 0
  br i1 %c, label %done, label %loop
done:
  ret i32 %r
}
`
	m, err := ParseModule(ir)
	if err != nil {
		t.Fatal(err)
	}
	asm, err := EmitRV32(m)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(asm, "\tmul ") {
		t.Fatalf("mul by 3 inside a loop should keep MUL (hoist+1 instruction):\n%s", asm)
	}
	// A power-of-two loop multiply is still one shift and should reduce.
	ir = strings.Replace(ir, "mul i32 %x, 3", "mul i32 %x, 8", 1)
	m, err = ParseModule(ir)
	if err != nil {
		t.Fatal(err)
	}
	asm, err = EmitRV32(m)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(asm, "\tmul ") {
		t.Fatalf("mul by 8 inside a loop should become a shift:\n%s", asm)
	}
}

func TestRV32MulByConstModel(t *testing.T) {
	cs := []uint32{
		0, 1, 2, 3, 4, 5, 7, 8, 9, 10, 15, 16, 17, 31, 32, 33,
		0x40000000, 0xffffffff, 0xfffffffe, 0xfffffffd, 0xfffffffb,
	}
	xs := []uint32{0, 1, 2, 3, 7, 17, 0x12345678, 0x7fffffff, 0x80000000, 0xffffffff}
	for _, c := range cs {
		for _, x := range xs {
			got, ok := rv32MulConstValue(x, c)
			if !ok {
				t.Fatalf("shape missing for c=%#x", c)
			}
			if want := x * c; got != want {
				t.Fatalf("x=%#x c=%#x: got %#x want %#x", x, c, got, want)
			}
		}
	}
	// Both operand orders of the constant must be recognised.
	in := &Inst{Op: "mul", Ops: []Value{
		{Kind: VLocal, Name: "x"},
		{Kind: VInt, U: 7},
	}}
	if _, c, ok := rv32MulConstOperand(in); !ok || c != 7 {
		t.Fatalf("rhs constant not recognised: %d %v", c, ok)
	}
	in = &Inst{Op: "mul", Ops: []Value{
		{Kind: VInt, U: 9},
		{Kind: VLocal, Name: "x"},
	}}
	if _, c, ok := rv32MulConstOperand(in); !ok || c != 9 {
		t.Fatalf("lhs constant not recognised: %d %v", c, ok)
	}
}
