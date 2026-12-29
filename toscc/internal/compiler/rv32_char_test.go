package compiler

import (
	"strings"
	"testing"
)

// TestRV32PlainCharUnsigned checks that RV32 follows the RISC-V ABI default
// (plain char is unsigned) while explicit signed char and non-RV32 targets
// keep their existing behavior.
func TestRV32PlainCharUnsigned(t *testing.T) {
	const src = `char g; signed char sg; int f(char *p, signed char *q) { return g + p[0] + sg + q[0]; }`
	cases := []struct {
		target      string
		wantZeroExt int
		wantSignExt int
		wantAsmLBU  bool
	}{
		{"rv32", 2, 2, true},
		{"rir8", 0, 4, false},
		{"arm", 0, 4, false},
	}
	for _, tc := range cases {
		t.Run(tc.target, func(t *testing.T) {
			m, err := CompileForBackendTargetOptions(src, tc.target, true)
			if err != nil {
				t.Fatalf("compile: %v", err)
			}
			ir := DumpIR(m)
			if got := strings.Count(ir, "load1z"); got != tc.wantZeroExt {
				t.Fatalf("load1z count=%d want %d:\n%s", got, tc.wantZeroExt, ir)
			}
			if got := strings.Count(ir, "load1s"); got != tc.wantSignExt {
				t.Fatalf("load1s count=%d want %d:\n%s", got, tc.wantSignExt, ir)
			}
			if tc.target == "rv32" {
				asm, _, err := EmitRV32(m)
				if err != nil {
					t.Fatalf("emit: %v", err)
				}
				if got := strings.Contains(asm, "\tlbu "); got != tc.wantAsmLBU {
					t.Fatalf("asm contains lbu=%v want %v:\n%s", got, tc.wantAsmLBU, asm)
				}
			}
		})
	}
}

func TestRV32PlainCharUnsignedRuntime(t *testing.T) {
	const src = `
char g = 250;
char gbuf[2] = {200, 7};
int bump(char *p) { return p[0]; }
int main(void) {
    char c = 200;
    if (c != 200) return 1;
    if ((char)-56 != 200) return 2;
    if ((signed char)200 != -56) return 3;
    if ((unsigned char)-56 != 200) return 4;
    char buf[2];
    buf[0] = 200;
    if (buf[0] != 200) return 5;
    if (g != 250) return 6;
    g = -1;
    if (g != 255) return 7;
    if (gbuf[0] != 200) return 8;
    if (bump(buf) != 200) return 9;
    char s[] = "ok";
    if (s[0] != 'o') return 10;
    char *p = s;
    if (p[1] != 'k') return 11;
    return 0;
}
`
	if got := runRV32Source(t, src); got != 0 {
		t.Fatalf("plain char runtime program failed with code %d", got)
	}
}
