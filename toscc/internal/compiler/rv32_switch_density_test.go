package compiler

import (
	"strings"
	"testing"
)

// TestRV32SparseSwitchStaysCompareChain checks that sparse switches remain
// compare chains (no jump table) while dense switches still use jump tables.
func TestRV32ShortSwitchJumpTable(t *testing.T) {
	const src = `
volatile int sink;
int dense(int x) {
    switch (x) {
    case 0: sink += 1; break;
    case 1: sink += 2; break;
    case 2: sink += 3; break;
    case 3: sink += 4; break;
    case 4: sink += 5; break;
    case 5: sink += 6; break;
    case 6: sink += 7; break;
    case 7: sink += 8; break;
    case 8: sink += 9; break;
    case 9: sink += 10; break;
    default: sink += 11; break;
    }
    return sink;
}
int main(void) {
    sink = 0;
    dense(0); dense(1); dense(2); dense(3); dense(4);
    dense(5); dense(6); dense(7); dense(8); dense(9); dense(10);
    return sink == 66 ? 0 : 1;
}
`
	for _, speed := range []bool{false, true} {
		elf, asm := buildFullCELFTarget(t, src, speed, "rv32imac_zba_zbb_zbs_zcb_zcmp", RV32Options{
			Compressed: true, Zba: true, Zcmp: true, Zbb: true, Zbs: true,
		})
		res, out, err := RunRV32ELFArgs(elf, []string{"prog"})
		if err != nil || res != 0 {
			t.Fatalf("speed=%v runtime res=%d out=%q err=%v\n%s", speed, res, out, err, asm)
		}
		if speed {
			continue
		}
		body := asmFunctionText(asm, "dense")
		if body == "" || !strings.Contains(body, "_swtbl") || !strings.Contains(body, "\tauipc t4, 0") ||
			!strings.Contains(body, "\tlh ") {
			t.Fatalf("dense switch missing short jump-table dispatch:\n%s", body)
		}
		if !strings.Contains(asm, "\t.short ") {
			t.Fatalf("short jump table missing .short entries:\n%s", asm)
		}
	}
}

func TestRV32SparseSwitchStaysCompareChain(t *testing.T) {
	const bodySrc = `
volatile int sink;
int sparse(int x) {
    switch (x) {
    case 0: return 11;
    case 4: return 22;
    case 8: return 33;
    case 12: return 44;
    case 16: return 55;
    case 20: return 77;
    default: return 99;
    }
}
void dense(int x) {
    switch (x) {
    case 0: sink += 1; break;
    case 1: sink += 2; break;
    case 2: sink += 3; break;
    case 3: sink += 4; break;
    case 4: sink += 5; break;
    case 5: sink += 6; break;
    case 6: sink += 7; break;
    case 7: sink += 8; break;
    case 8: sink += 9; break;
    case 9: sink += 10; break;
    default: sink += 11; break;
    }
}
`
	const src = bodySrc + `
int main(void) {
    int a = sparse(0) + sparse(4) + sparse(8) + sparse(12) + sparse(16) + sparse(20) + sparse(1);
    dense(0); dense(1); dense(2); dense(3); dense(4);
    dense(5); dense(6); dense(7); dense(8); dense(9); dense(10);
    return a + sink == 407 ? 0 : 1;
}
`
	for _, speed := range []bool{false, true} {
		m, err := CompileForBackendTargetOptionsSpeed(bodySrc, "rv32", true, speed)
		if err != nil {
			t.Fatalf("speed=%v compile: %v", speed, err)
		}
		asm, _, err := EmitRV32Opts(m, RV32Options{Compressed: true, Speed: speed})
		if err != nil {
			t.Fatalf("speed=%v emit: %v", speed, err)
		}
		sparseBody := asmFunctionText(asm, "sparse")
		if sparseBody == "" {
			t.Fatalf("speed=%v missing sparse function:\n%s", speed, asm)
		}
		if strings.Contains(sparseBody, "_swtbl") {
			t.Fatalf("speed=%v sparse switch should stay a compare chain:\n%s", speed, sparseBody)
		}
		if strings.Contains(sparseBody, "_lut") {
			t.Fatalf("speed=%v sparse switch should not use a lookup table:\n%s", speed, sparseBody)
		}
		denseBody := asmFunctionText(asm, "dense")
		if denseBody == "" || !strings.Contains(denseBody, "_swtbl") {
			t.Fatalf("speed=%v dense switch should keep its jump table:\n%s", speed, denseBody)
		}

		elf, asm := buildFullCELFTarget(t, src, speed, "rv32imc_zba_zbb_zbs_zcb_zcmp", RV32Options{
			Compressed: true, Zba: true, Zcmp: true, Zbb: true, Zbs: true,
		})
		res, out, err := RunRV32ELFArgs(elf, []string{"prog"})
		if err != nil || res != 0 {
			t.Fatalf("speed=%v runtime res=%d out=%q err=%v\n%s", speed, res, out, err, asm)
		}
	}
}
