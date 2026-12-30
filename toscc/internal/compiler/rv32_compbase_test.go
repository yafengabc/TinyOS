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
