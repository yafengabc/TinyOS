package native32

import (
	"fmt"
	"strings"
	"testing"
)

func TestArmSignedDivMagicKnown(t *testing.T) {
	cases := []struct {
		d     uint32
		m     uint32
		shift uint
	}{
		{3, 0x55555556, 0},
		{5, 0x66666667, 1},
		{7, 0x92492493, 2},
		{10, 0x66666667, 2},
	}
	for _, c := range cases {
		m, s, ok := armSignedDivMagic(c.d)
		if !ok || m != c.m || s != c.shift {
			t.Errorf("magic(%d) = %#x,%d,%v want %#x,%d", c.d, m, s, ok, c.m, c.shift)
		}
	}
	for _, d := range []uint32{0, 1, 2, 4, 8, 0x80000000, 0xffffffff} {
		if _, _, ok := armSignedDivMagic(d); ok {
			t.Errorf("magic(%d) should be rejected", d)
		}
	}
}

func TestArmSignedConstDivCortexM3AvoidsDSP(t *testing.T) {
	ir := `define i32 @f(i32 %x) {
entry:
  %r = sdiv i32 %x, 37
  ret i32 %r
}
`
	m, err := ParseModule(ir)
	if err != nil {
		t.Fatal(err)
	}
	m3, err := EmitARM(m, "cortex-m3")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(m3, "smmul") || strings.Contains(m3, "smmla") {
		t.Fatalf("Cortex-M3 has no DSP high multiply but got:\n%s", m3)
	}
	if !strings.Contains(m3, "smull ") {
		t.Fatalf("Cortex-M3 signed const division should use SMULL pair:\n%s", m3)
	}
	m33, err := EmitARM(m, "cortex-m33")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(m33, "smmul") && !strings.Contains(m33, "smmla") {
		t.Fatalf("Cortex-M33 should keep DSP high multiply:\n%s", m33)
	}
}

func TestArmSignedConstRemainderMls(t *testing.T) {
	for _, d := range []int{11, 26, 61} {
		ir := fmt.Sprintf(`define i32 @f(i32 %%x) {
entry:
  %%r = srem i32 %%x, %d
  ret i32 %%r
}
`, d)
		m, err := ParseModule(ir)
		if err != nil {
			t.Fatal(err)
		}
		asm, err := EmitARM(m, "cortex-m33")
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(asm, "mls r0, r0, r1,") || strings.Contains(asm, "mls r2") {
			t.Fatalf("srem %d does not use direct MLS remainder:\n%s", d, asm)
		}
	}
}

func TestArmSignedDivMagicQuotients(t *testing.T) {
	divs := []uint32{3, 5, 6, 7, 9, 10, 11, 13, 100, 255, 1000, 1000000007, 0x7fffffff}
	xs := []int32{0, 1, 2, 3, 4, 5, 6, 7, -1, -2, -3, -4, -6, -7, -8, 14, -14, 15, -15,
		1 << 30, -(1 << 30), 1<<31 - 1, -1 << 31, -1<<31 + 1, 12345679, -12345679}
	for _, d := range divs {
		m, s, ok := armSignedDivMagic(d)
		if !ok {
			t.Fatalf("no magic for %d", d)
		}
		for _, x := range xs {
			want := x / int32(d)
			if got := armSignedDivMagicQuotient(x, m, s); got != want {
				t.Fatalf("x=%d d=%d: got q=%d want %d (m=%#x s=%d)", x, d, got, want, m, s)
			}
			// Also verify the remainder is x - q*d.
			q := armSignedDivMagicQuotient(x, m, s)
			if r := x - q*int32(d); r != x%int32(d) {
				t.Fatalf("x=%d d=%d: got rem=%d want %d", x, d, r, x%int32(d))
			}
		}
	}
}

func TestArmUnsignedDivMagicKnown(t *testing.T) {
	cases := []struct {
		d     uint32
		m     uint32
		shift uint
	}{
		{3, 0xaaaaaaab, 1},
		{5, 0xcccccccd, 2},
		{7, 0x92492493, 2},
		{10, 0xcccccccd, 3},
	}
	for _, c := range cases {
		m, s, ok := armUnsignedDivMagic(c.d)
		if !ok || m != c.m || s != c.shift {
			t.Errorf("unsigned magic(%d) = %#x,%d,%v want %#x,%d", c.d, m, s, ok, c.m, c.shift)
		}
	}
	for _, d := range []uint32{0, 1, 2, 4, 8, 0x80000000, 0xffffffff} {
		if _, _, ok := armUnsignedDivMagic(d); ok {
			t.Errorf("unsigned magic(%d) should be rejected", d)
		}
	}
}

func TestArmUnsignedDivMagicQuotients(t *testing.T) {
	divs := []uint32{3, 5, 6, 7, 9, 10, 11, 13, 100, 255, 1000, 1000000007, 0x7fffffff}
	xs := []uint32{0, 1, 2, 3, 4, 5, 6, 7, 8, 14, 15, 100, 1 << 20,
		1<<31 - 2, 1<<31 - 1, 12345679, 0x7ffffff0}
	for _, d := range divs {
		m, s, ok := armUnsignedDivMagic(d)
		if !ok {
			t.Fatalf("no unsigned magic for %d", d)
		}
		for _, x := range xs {
			if got, want := armUnsignedDivMagicQuotient(x, m, s), x/d; got != want {
				t.Fatalf("x=%d d=%d: got q=%d want %d (m=%#x s=%d)", x, d, got, want, m, s)
			}
			// Signed-nonnegative inputs only: x <= 2^31-1.
			if int64(x) <= 0x7fffffff {
				xi := int32(x)
				if got, want := armUnsignedDivMagicQuotient(x, m, s), uint32(xi/int32(d)); got != want {
					t.Fatalf("signed x=%d d=%d: got %d want %d", xi, d, got, want)
				}
			}
		}
	}
}

func TestArmUnsignedDivMagicSweep(t *testing.T) {
	state := uint32(98765)
	next := func() uint32 {
		state = state*1664525 + 1013904223
		return state & 0x7fffffff
	}
	for _, d := range []uint32{3, 7, 11, 97, 65537, 999999937} {
		m, s, _ := armUnsignedDivMagic(d)
		for i := 0; i < 200000; i++ {
			x := next()
			if got, want := armUnsignedDivMagicQuotient(x, m, s), x/d; got != want {
				t.Fatalf("d=%d x=%d got %d want %d", d, x, got, want)
			}
		}
		for k := uint32(0); k < 2000; k++ {
			x := k * d
			for _, off := range []uint32{0, 1, 2, d - 1} {
				v := x + off
				if v > 0x7fffffff {
					continue
				}
				if got, want := armUnsignedDivMagicQuotient(v, m, s), v/d; got != want {
					t.Fatalf("d=%d x=%d got %d want %d", d, v, got, want)
				}
			}
		}
	}
}

func TestArmSignedDivMagicSweep(t *testing.T) {
	// Deterministic sweep around multiples for several divisors plus random
	// values.
	state := uint32(12345)
	next := func() int32 {
		state = state*1664525 + 1013904223
		return int32(state)
	}
	for _, d := range []uint32{3, 7, 11, 97, 65537, 999999937} {
		m, s, _ := armSignedDivMagic(d)
		for i := 0; i < 200000; i++ {
			x := next()
			if got, want := armSignedDivMagicQuotient(x, m, s), x/int32(d); got != want {
				t.Fatalf("d=%d x=%d got %d want %d", d, x, got, want)
			}
		}
		for k := int32(-2000); k <= 2000; k++ {
			x := k * int32(d)
			for _, off := range []int32{-2, -1, 0, 1, 2} {
				v := x + off
				if got, want := armSignedDivMagicQuotient(v, m, s), v/int32(d); got != want {
					t.Fatalf("d=%d x=%d got %d want %d", d, v, got, want)
				}
			}
		}
	}
}
