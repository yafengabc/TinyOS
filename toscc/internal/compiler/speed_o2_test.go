package compiler

import (
	"strings"
	"testing"
)

// TestO2HoistsLoopConstants checks that -O2 materializes large non-trivial
// constants used in a loop once at entry instead of once per iteration, and
// that the hoisted code still computes the right value.
func TestO2HoistsLoopConstants(t *testing.T) {
	src := `
unsigned mix(int n) {
    unsigned x = 1;
    for (int i = 0; i < n; i++) x = x * 1103515245u + 12345u;
    return x;
}
int main(void) { return (int)(mix(5) & 255u); }
`
	for _, speed := range []bool{false, true} {
		elf, asm := buildFullCELFSpeed(t, src, speed)
		res, out, err := RunRV32ELFArgs(elf, []string{"prog"})
		if err != nil || res != 50 {
			t.Fatalf("speed=%v res=%d out=%q err=%v\n%s", speed, res, out, err, asm)
		}
		if !speed {
			continue
		}
		fn := asmFunctionText(asm, "main")
		if fn == "" {
			t.Fatalf("missing main in O2 asm:\n%s", asm)
		}
		constLine, branchLine := -1, -1
		for i, line := range strings.Split(fn, "\n") {
			trim := strings.TrimSpace(line)
			if constLine < 0 && strings.Contains(trim, "1103515245") {
				constLine = i
			}
			if branchLine < 0 {
				f := strings.Fields(trim)
				if len(f) > 0 {
					switch f[0] {
					case "beq", "bne", "blt", "bge", "bltu", "bgeu":
						branchLine = i
					}
				}
			}
		}
		if constLine < 0 || branchLine < 0 || constLine > branchLine {
			t.Fatalf("O2 did not hoist loop constant before first branch (const=%d branch=%d):\n%s", constLine, branchLine, fn)
		}
	}
}

// TestO2SignedPow2DivMod checks -O2 signed constant division/remainder
// strength reduction for positive powers of two, including negative values.
func TestO2SignedPow2DivMod(t *testing.T) {
	src := `
volatile int vin;
int main(void) {
    vin = 1;
    unsigned sum = 0;
    for (int i = -50; i <= 50; i += 7) {
        int x = i * 13 + vin;
        sum += (unsigned)(x / 2) + (unsigned)(x / 4) + (unsigned)(x / 8) +
               (unsigned)(x / 16) + (unsigned)(x / 32) + (unsigned)(x / 64) +
               (unsigned)(x / 128) + (unsigned)(x / 256) + (unsigned)(x / 512) +
               (unsigned)(x / 1024) + (unsigned)(x / 2048) + (unsigned)(x / 4096) +
               (unsigned)(x % 2) + (unsigned)(x % 4) + (unsigned)(x % 8) +
               (unsigned)(x % 16) + (unsigned)(x % 32) + (unsigned)(x % 64) +
               (unsigned)(x % 128) + (unsigned)(x % 256) + (unsigned)(x % 512) +
               (unsigned)(x % 1024) + (unsigned)(x % 2048) + (unsigned)(x % 4096);
    }
    int edge = (-2147483647 - 1) + (vin - 1);
    sum += (unsigned)(edge / 2) + (unsigned)(edge / 8) + (unsigned)(edge % 16);
    return (int)(sum & 255u);
}
`
	var want uint32
	check := func(x int32) {
		for _, k := range []uint{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12} {
			want += uint32(x / int32(1<<k))
		}
		for _, k := range []uint{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12} {
			want += uint32(x % int32(1<<k))
		}
	}
	for i := int32(-50); i <= 50; i += 7 {
		check(i*13 + 1)
	}
	check(-2147483648)
	want &= 255

	elf, asm := buildFullCELFSpeed(t, src, true)
	res, out, err := RunRV32ELFArgs(elf, []string{"prog"})
	if err != nil || res != int32(want) {
		t.Fatalf("res=%d want=%d out=%q err=%v\n%s", res, want, out, err, asm)
	}
	for _, line := range strings.Split(asm, "\n") {
		f := strings.Fields(line)
		if len(f) == 0 {
			continue
		}
		switch f[0] {
		case "div", "divu", "rem", "remu":
			t.Fatalf("O2 still emits %s:\n%s", f[0], asm)
		}
	}
}

// TestRV32ImmediateCompareValues covers materialized comparisons against
// constants (slti/sltiu and scratch addi for eq/ne), including boundaries.
func TestRV32ImmediateCompareValues(t *testing.T) {
	src := `
volatile int vin;
int main(void) {
    vin = 1;
    unsigned sum = 0;
    for (int i = -3100; i <= 3100; i += 37) {
        int x = i + vin - 1;
        unsigned u = (unsigned)x;
        sum += (unsigned)(x == 100) + 2u * (unsigned)(x != 100);
        sum += 3u * (unsigned)(x < 2047) + 5u * (unsigned)(x >= -2048);
        sum += 7u * (unsigned)(x > 2047) + 11u * (unsigned)(x <= -2048);
        sum += 13u * (unsigned)(x < -1) + 17u * (unsigned)(x >= 0);
        sum += 19u * (unsigned)(x > -1) + 23u * (unsigned)(x <= 0);
        sum += 29u * (unsigned)(u < 2047u) + 31u * (unsigned)(u >= 2047u);
        sum += 37u * (unsigned)(u > 2046u) + 41u * (unsigned)(u <= 2046u);
        sum += 43u * (unsigned)(u < 4294967295u) + 47u * (unsigned)(u >= 4294967295u);
        sum += 53u * (unsigned)(u > 0xfffffffeu) + 59u * (unsigned)(u <= 0xfffffffeu);
        sum += 61u * (unsigned)(u == 4294967295u) + 67u * (unsigned)(u != 4294967295u);
    }
    return (int)(sum & 255u);
}
`
	var want uint32
	b2u := func(b bool) uint32 {
		if b {
			return 1
		}
		return 0
	}
	for i := int32(-3100); i <= 3100; i += 37 {
		x := i
		u := uint32(x)
		want += b2u(x == 100) + 2*b2u(x != 100)
		want += 3*b2u(x < 2047) + 5*b2u(x >= -2048)
		want += 7*b2u(x > 2047) + 11*b2u(x <= -2048)
		want += 13*b2u(x < -1) + 17*b2u(x >= 0)
		want += 19*b2u(x > -1) + 23*b2u(x <= 0)
		want += 29*b2u(u < 2047) + 31*b2u(u >= 2047)
		want += 37*b2u(u > 2046) + 41*b2u(u <= 2046)
		want += 43*b2u(u < 4294967295) + 47*b2u(u >= 4294967295)
		want += 53*b2u(u > 0xfffffffe) + 59*b2u(u <= 0xfffffffe)
		want += 61*b2u(u == 4294967295) + 67*b2u(u != 4294967295)
	}
	want &= 255
	for _, speed := range []bool{false, true} {
		elf, asm := buildFullCELFSpeed(t, src, speed)
		res, out, err := RunRV32ELFArgs(elf, []string{"prog"})
		if err != nil || res != int32(want) {
			t.Fatalf("speed=%v res=%d want=%d out=%q err=%v\n%s", speed, res, want, out, err, asm)
		}
	}
}
