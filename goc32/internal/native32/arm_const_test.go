package native32

import (
	"strings"
	"testing"
)

func TestArmModImmOK(t *testing.T) {
	cases := []struct {
		v    uint32
		want bool
	}{
		{0, true}, {1, true}, {255, true},
		{256, true}, // 0x80 ROR 31
		{512, true}, // 0x80 ROR 30
		{0x80000000, true},
		{15000, false}, // not a rotated 8-bit value
		{0x12345678, false},
	}
	for _, c := range cases {
		if got := armModImmOK(c.v); got != c.want {
			t.Errorf("armModImmOK(%#x) = %v, want %v", c.v, got, c.want)
		}
	}
}

func TestArmSwapCond(t *testing.T) {
	pairs := [][2]string{
		{"lt", "gt"}, {"gt", "lt"}, {"le", "ge"}, {"ge", "le"},
		{"lo", "hi"}, {"hi", "lo"}, {"ls", "hs"}, {"hs", "ls"},
		{"eq", "eq"}, {"ne", "ne"},
	}
	for _, p := range pairs {
		if got := armSwapCond(p[0]); got != p[1] {
			t.Errorf("armSwapCond(%s) = %s, want %s", p[0], got, p[1])
		}
		if got := armSwapCond(p[1]); got != p[0] {
			t.Errorf("armSwapCond(%s) = %s, want %s", p[1], got, p[0])
		}
	}
}

func TestArmMulShape(t *testing.T) {
	if k, ok := armMulPow2(8); !ok || k != 3 {
		t.Fatalf("8 should be 2^3: k=%d ok=%v", k, ok)
	}
	if _, ok := armMulPow2(6); ok {
		t.Fatal("6 is not a power of two")
	}
	if a, b, ok := armMulTwoPower(3, false); !ok || a != 1 || b != 0 {
		t.Fatalf("3 = 2+1: %d %d %v", a, b, ok)
	}
	if a, b, ok := armMulTwoPower(7, true); !ok || a != 3 || b != 0 {
		t.Fatalf("7 = 8-1: %d %d %v", a, b, ok)
	}
	if _, _, ok := armMulTwoPower(11, false); ok {
		t.Fatal("11 is not a sum or difference of two powers of two")
	}
}

func TestArmMulConstThumb1AvoidsShiftedAddSub(t *testing.T) {
	ir := `
define i32 @f(i32 %x) {
entry:
  %a = mul i32 %x, 5
  %b = mul i32 %x, 10
  %c = mul i32 %x, 14
  %ab = add i32 %a, %b
  %r = add i32 %ab, %c
  ret i32 %r
}
`
	m, err := ParseModule(ir)
	if err != nil {
		t.Fatal(err)
	}
	asm, err := EmitARM(m, "cortex-m0plus")
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(asm, "\n") {
		tr := strings.TrimSpace(line)
		if (strings.HasPrefix(tr, "adds ") || strings.HasPrefix(tr, "subs ")) && strings.Contains(tr, "lsl #") {
			t.Fatalf("Thumb-1 must not use shifted-register add/sub: %s\n%s", tr, asm)
		}
	}
}

func TestArmCoalesceShiftedRegHome(t *testing.T) {
	src := "f:\n" +
		"\tadds r0, r5, r5, lsl #1\n" +
		"\tmov r6, r0\n" +
		"\tbx lr\n"
	out := armFoldMoves(src, true)
	if strings.Contains(out, "mov r6, r0") {
		t.Fatalf("shifted ALU home copy not coalesced:\n%s", out)
	}
	if !strings.Contains(out, "adds r6, r5, r5, lsl #1") {
		t.Fatalf("shifted ALU destination not retargeted:\n%s", out)
	}
}
