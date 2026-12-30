package compiler

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func buildFullCELFTarget(t *testing.T, src string, speed bool, march string, opts RV32Options) (string, string) {
	t.Helper()
	if _, err := exec.LookPath("clang"); err != nil {
		t.Skip("clang not available")
	}
	if _, err := exec.LookPath("ld.lld"); err != nil {
		t.Skip("ld.lld not available")
	}
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	srcPath := filepath.Join(dir, "prog.c")
	if err := os.WriteFile(srcPath, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	text, err := PreprocessFile("clang", srcPath, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	m, err := CompileForBackendTargetOptionsSpeed(text, "rv32", false, speed)
	if err != nil {
		t.Fatal(err)
	}
	opts.Speed = speed
	asm, _, err := EmitRV32Opts(m, opts)
	if err != nil {
		t.Fatal(err)
	}
	tc := &Toolchain{Clang: "clang", Lld: "ld.lld", March: march}
	codeObj, err := tc.AssembleObject(asm, dir, "code")
	if err != nil {
		t.Fatal(err)
	}
	rtObj, err := tc.CompileCToObject(filepath.Join(root, "runtime", "rv32_runtime.c"), dir, "runtime")
	if err != nil {
		t.Fatal(err)
	}
	elf := filepath.Join(dir, "prog.elf")
	if err := tc.LinkRV32Objects([]string{codeObj, rtObj}, elf, dir, "prog"); err != nil {
		t.Fatal(err)
	}
	return elf, asm
}

// TestRV32ZbaShiftAdd checks that Zba selection replaces scaled index plus
// base sequences with sh1add/sh2add/sh3add and that the result executes on
// the built-in RV32 emulator (which models the Zba encodings).
func TestRV32ZbaShiftAdd(t *testing.T) {
	src := `
struct S { int x; int y; };
int sw(int x) {
    switch (x) {
    case 0: return 7;
    case 1: return 11;
    case 2: return 13;
    case 3: return 17;
    case 4: return 19;
    case 5: return 29;
    case 6: return 31;
    case 7: return 37;
    case 8: return 41;
    case 9: return 43;
    default: return 23;
    }
}
int main(int argc, char **argv) {
    volatile int vi = argc + 3;
    int idx = vi;
    int a[32];
    short h[32];
    struct S s[32];
    a[idx] = 10;
    h[idx] = 20;
    s[idx].x = 30;
    s[idx].y = 40;
    return a[idx] + h[idx] + s[idx].x + s[idx].y + sw(idx + 1);
}
`
	for _, speed := range []bool{false, true} {
		for _, zba := range []bool{false, true} {
			march := "rv32imc"
			if zba {
				march = "rv32imc_zba"
			}
			elf, asm := buildFullCELFTarget(t, src, speed, march, RV32Options{
				Compressed: true,
				Zba:        zba,
			})
			res, out, err := RunRV32ELFArgs(elf, []string{"prog"})
			if err != nil || res != 129 {
				t.Fatalf("speed=%v zba=%v res=%d out=%q err=%v\n%s", speed, zba, res, out, err, asm)
			}
			for _, op := range []string{"sh1add", "sh2add", "sh3add"} {
				got := strings.Contains(asm, "\t"+op+" ")
				if got != zba {
					t.Fatalf("speed=%v zba=%v contains %s=%v, want %v\n%s", speed, zba, op, got, zba, asm)
				}
			}
			if zba {
				want := "sh2add"
				if !speed {
					want = "sh1add" // size mode uses 16-bit jump-table entries
				}
				if !strings.Contains(asm, "\t"+want+" t3, ") {
					t.Fatalf("speed=%v zba switch jump table did not use %s:\n%s", speed, want, asm)
				}
			}
		}
	}
}

func TestRV32MarchHasZba(t *testing.T) {
	cases := []struct {
		march string
		want  bool
	}{
		{"rv32imc", false},
		{"rv32imac", false},
		{"rv32imac_zbb", false},
		{"rv32imac_zbkb", false},
		{"rv32imac_zba", true},
		{"rv32imac_zba_zbb_zbs", true},
		{"rv32imac_zbb_zba", true},
		{"rv32b", true},
		{"", false},
	}
	for _, tc := range cases {
		if got := RV32MarchHasZba(tc.march); got != tc.want {
			t.Errorf("RV32MarchHasZba(%q)=%v, want %v", tc.march, got, tc.want)
		}
	}
}
