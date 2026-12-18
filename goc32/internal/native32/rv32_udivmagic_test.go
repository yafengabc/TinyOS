package native32

import (
	"strings"
	"testing"
)

func TestRV32UnsignedDivMagicFullRange(t *testing.T) {
	divs := []uint32{
		3, 5, 6, 7, 9, 10, 11, 13, 17, 31, 33, 100, 255, 1000, 65537,
		999999937, 0x7fffffff, 0x80000001, 0xfffffffd, 0xffffffff,
	}
	for _, d := range divs {
		m, add, shift, ok := rv32UnsignedDivMagic(d)
		if !ok {
			t.Fatalf("no full-range magic for d=%d", d)
		}
		xs := []uint32{0, 1, 2, d - 1, d, d + 1, d / 2, 0x7fffffff,
			0x80000000, 0x80000001, 0xfffffffe, 0xffffffff}
		qmax := uint64(0xffffffff) / uint64(d)
		for k := uint64(0); k < 4 && k <= qmax; k++ {
			v := (qmax - k) * uint64(d)
			for _, off := range []uint64{0, 1, uint64(d) - 1} {
				if v+off <= 0xffffffff {
					xs = append(xs, uint32(v+off))
				}
			}
		}
		for _, x := range xs {
			got := rv32UnsignedDivMagicQuotient(x, m, add, shift)
			if want := x / d; got != want {
				t.Fatalf("d=%d x=%#x: got q=%d want %d (m=%#x add=%v s=%d)",
					d, x, got, want, m, add, shift)
			}
			q := got
			if r := x - q*d; r != x%d {
				t.Fatalf("d=%d x=%#x: rem=%d want %d", d, x, r, x%d)
			}
		}
		state := uint32(0x12345678) + d
		for i := 0; i < 100000; i++ {
			state = state*1664525 + 1013904223
			got := rv32UnsignedDivMagicQuotient(state, m, add, shift)
			if want := state / d; got != want {
				t.Fatalf("random d=%d x=%#x: got %d want %d (m=%#x add=%v s=%d)",
					d, state, got, want, m, add, shift)
			}
		}
	}
	// Every small divisor must find a valid magic.
	for d := uint32(2); d <= 2000; d++ {
		if d&(d-1) == 0 {
			continue
		}
		m, add, shift, ok := rv32UnsignedDivMagic(d)
		if !ok {
			t.Fatalf("no magic for small d=%d", d)
		}
		for _, x := range []uint32{0, d - 1, d, d + 1, 0x7fffffff, 0x80000000, 0xffffffff} {
			if got, want := rv32UnsignedDivMagicQuotient(x, m, add, shift), x/d; got != want {
				t.Fatalf("small d=%d x=%#x: got %d want %d (m=%#x add=%v s=%d)",
					d, x, got, want, m, add, shift)
			}
		}
	}
	for _, d := range []uint32{0, 1, 2, 4, 8, 0x80000000} {
		if _, _, _, ok := rv32UnsignedDivMagic(d); ok {
			t.Errorf("d=%d should not get a magic", d)
		}
	}
}

func TestRV32UnsignedConstDivAsm(t *testing.T) {
	ir := `
define i32 @f(i32 %x) {
entry:
  %q = udiv i32 %x, 7
  %r = urem i32 %x, 10
  %s = add i32 %q, %r
  ret i32 %s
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
	if strings.Contains(asm, "\tdivu ") || strings.Contains(asm, "\tremu ") {
		t.Fatalf("unsigned constant div/rem still uses hardware divide:\n%s", asm)
	}
	if strings.Count(asm, "mulhu ") < 2 || !strings.Contains(asm, "sub ") ||
		!strings.Contains(asm, "srli ") {
		t.Fatalf("expected magic multiply sequence:\n%s", asm)
	}
}
