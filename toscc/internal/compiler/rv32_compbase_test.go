package compiler

import (
	"strings"
	"testing"
)

// TestRV32ShiftedCompressedGlobalBase checks that a cluster of gp-relative
// word globals can use s0 as a shifted compressed base (c.sw/c.lw), including
// both the setup instruction and runtime execution through TinyOSPIE.
func TestRV32ShiftedCompressedGlobalBase(t *testing.T) {
	const bodySrc = `
char pad;
int g0, g1, g2, g3, g4, g5, g6, g7;
void set_all(int x) {
    g0 = x; g1 = x; g2 = x; g3 = x;
    g4 = x; g5 = x; g6 = x; g7 = x;
}
`
	const src = bodySrc + `
void (*volatile fn)(int) = set_all;
int main(void) {
    fn(2);
    return g0 + g1 + g2 + g3 + g4 + g5 + g6 + g7;
}
`
	m, err := CompileForBackendTargetOptions(src, "rv32", true)
	if err != nil {
		t.Fatalf("compile: %v", err)
	}
	asm, _, err := EmitRV32Opts(m, RV32Options{
		Compressed: true, TinyOSPIE: true, Zba: true, Zcmp: true, Zbb: true, Zbs: true,
	})
	if err != nil {
		t.Fatalf("emit: %v", err)
	}
	body := asmFunctionText(asm, "set_all")
	if body == "" {
		t.Fatalf("missing set_all:\n%s", asm)
	}
	for _, want := range []string{"addi s0, gp, -2048", "\tsw a0, 0(s0)", "\tsw a0, 28(s0)"} {
		if !strings.Contains(body, want) {
			t.Fatalf("set_all missing %q (shifted compressed global base):\n%s", want, body)
		}
	}

	elf, fullAsm := buildFullCELFTarget(t, src, false, "rv32imc_zba_zbb_zbs_zcb_zcmp", RV32Options{
		Compressed: true, TinyOSPIE: true, Zba: true, Zcmp: true, Zbb: true, Zbs: true,
	})
	res, out, err := RunRV32ELFArgs(elf, []string{"prog"})
	if err != nil || res != 16 {
		t.Fatalf("runtime res=%d out=%q err=%v\n%s", res, out, err, fullAsm)
	}
}

// TestRV32NonLeafReservedCompressedGlobalBase checks that the reserve-s0
// candidate keeps s0 for a shifted gp base in a non-leaf function and does not
// let compressBenefit hand the reserved s0 color to an ordinary value. The
// call-crossing value (x) should instead use s1, so the global stores become
// compressed c.sw operations.
func TestRV32NonLeafReservedCompressedGlobalBase(t *testing.T) {
	const src = `
int g0,g1,g2,g3,g4,g5,g6,g7,g8,g9,g10,g11,g12,g13,g14,g15;
void (*volatile op)(int);
void dummy(int x) { g15 += x; }
void update(int x) {
    op(x);
    g0=x; g1=x; g2=x; g3=x; g4=x; g5=x; g6=x; g7=x;
    g8=x; g9=x; g10=x; g11=x; g12=x; g13=x; g14=x; g15=x;
}
void (*volatile fp)(int) = update;
int main(void) {
    op = dummy;
    fp(3);
    if (g0+g1+g2+g3+g4+g5+g6+g7+g8+g9+g10+g11+g12+g13+g14+g15 != 48)
        return 1;
    return 0;
}
`
	m, err := CompileForBackendTargetOptions(src, "rv32", false)
	if err != nil {
		t.Fatalf("compile: %v", err)
	}
	asm, _, err := EmitRV32Opts(m, RV32Options{
		Compressed: true, TinyOSPIE: true, Zba: true, Zcmp: true, Zbb: true, Zbs: true,
	})
	if err != nil {
		t.Fatalf("emit: %v", err)
	}
	body := asmFunctionText(asm, "update")
	if body == "" {
		t.Fatalf("missing update:\n%s", asm)
	}
	for _, want := range []string{
		"addi s0, gp, -2048",
		"\tsw s1, 0(s0)",
		"\tsw s1, 60(s0)",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("update missing %q (reserved global base):\n%s", want, body)
		}
	}

	elf, fullAsm := buildFullCELFTarget(t, src, false, "rv32imac_zba_zbb_zbs_zcb_zcmp", RV32Options{
		Compressed: true, TinyOSPIE: true, Zba: true, Zcmp: true, Zbb: true, Zbs: true,
	})
	res, out, err := RunRV32ELFArgs(elf, []string{"prog"})
	if err != nil || res != 0 {
		t.Fatalf("runtime res=%d out=%q err=%v\n%s", res, out, err, fullAsm)
	}
}

// TestRV32EstimateBodyBytesPrecise checks the RVC-aware size estimate used to
// choose between compressed code-generation candidates in size mode.
func TestRV32EstimateBodyBytesPrecise(t *testing.T) {
	const byteUnit = 10
	two, four := 2*byteUnit, 4*byteUnit
	tests := []struct {
		line string
		want int
	}{
		{"\tlw a0, 8(s0)", two},
		{"\tlw a0, 8(s5)", four},
		{"\tlw s5, 0(s0)", four},
		{"\tlw a0, 8(sp)", two},
		{"\tlw s5, 8(sp)", four},
		{"\tsw a0, 0(s0)", two},
		{"\tsw s5, 0(s0)", four},
		{"\tlbu a5, 0(a2)", two},
		{"\tlbu a5, 4(a2)", four},
		{"\tli s3, 0", two},
		{"\tli a0, 100", four},
		{"\taddi sp, sp, -16", two},
		{"\taddi sp, sp, -8", four},
		{"\taddi s0, gp, -2048", four},
		{"\tmv a0, s0", two},
		{"\tadd a0, a1, a2", two},
		{"\tadd a0, a1, t0", four},
	}
	for _, tc := range tests {
		if got := estimateBodyBytes(tc.line + "\n"); got != tc.want {
			t.Errorf("estimateBodyBytes(%q) = %d, want %d", tc.line, got, tc.want)
		}
	}
	if got := estimateBodyBytesLegacy("\tlw a0, 8(s0)\n"); got != 3*byteUnit {
		t.Errorf("legacy estimateBodyBytes = %d, want %d", got, 3*byteUnit)
	}
}
