package native32

import (
	"strings"
	"testing"
)

func TestRV32UnsignedDivMagicRandomDivisors(t *testing.T) {
	state := uint32(0x9e3779b9)
	for i := 0; i < 400; i++ {
		state = state*1664525 + 1013904223
		d := state
		if d < 3 || d&(d-1) == 0 {
			continue
		}
		m, add, shift, ok := rv32UnsignedDivMagic(d)
		if !ok {
			t.Fatalf("no magic for random d=%#x", d)
		}
		for _, x := range []uint32{0, 1, d - 1, d, d + 1, 0x7fffffff, 0x80000000, 0xfffffffe, 0xffffffff} {
			if got, want := rv32UnsignedDivMagicQuotient(x, m, add, shift), x/d; got != want {
				t.Fatalf("d=%#x x=%#x: got %d want %d (m=%#x add=%v s=%d)",
					d, x, got, want, m, add, shift)
			}
		}
	}
}

func TestRV32SignedConstDivNegativeAsm(t *testing.T) {
	ir := `
define i32 @f(i32 %x) {
entry:
  %a = sdiv i32 %x, -1
  %b = srem i32 %x, -1
  %c = sdiv i32 %x, -3
  %d = srem i32 %x, -7
  %e = add i32 %a, %b
  %f = add i32 %c, %d
  %r = add i32 %e, %f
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
	if strings.Contains(asm, "\tdiv ") || strings.Contains(asm, "\trem ") {
		t.Fatalf("negative constant signed div/rem still uses hardware divide:\n%s", asm)
	}
	if !strings.Contains(asm, "mulhsu") || !strings.Contains(asm, "sub ") {
		t.Fatalf("expected magic/negation sequence:\n%s", asm)
	}
}

func TestRV32SignedConstDivNegativeModel(t *testing.T) {
	xs := []int32{0, 1, -1, 7, -7, 100, -100, 0x7fffffff, -0x80000000}
	for _, d := range []int32{-1, -3, -7, -8, -100} {
		pos := uint32(-d)
		for _, x := range xs {
			q, r := rv32ConstDivSignedModel(x, pos)
			q = -q
			if want := x / d; q != want {
				t.Fatalf("x=%d d=%d: got q=%d want %d", x, d, q, want)
			}
			if want := x % d; r != want {
				t.Fatalf("x=%d d=%d: got r=%d want %d", x, d, r, want)
			}
		}
	}
}
