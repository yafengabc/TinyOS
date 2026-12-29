package compiler

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func buildFullCELFSpeed(t *testing.T, src string, speed bool) (string, string) {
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
	if err := os.WriteFile(srcPath, []byte(src), 0644); err != nil {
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
	asm, _, err := EmitRV32Opts(m, RV32Options{Compressed: true, Speed: speed})
	if err != nil {
		t.Fatal(err)
	}
	tc := &Toolchain{Clang: "clang", Lld: "ld.lld", March: "rv32imc"}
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

// TestRV32CoalescedPhiCopyNotClobberedByCmpFold guards the destructive
// `x == imm` -> `addi x, x, -imm; bne x, zero` peephole.  After register
// allocation coalesces a phi-edge copy and pruneNoopMoves deletes the
// now-redundant move, the pre-phi value's only remaining explicit use is the
// compare, but its register still carries the value into the join block.
// Mutating it in place turned '\' (92) comparisons into garbage (e.g. 'A'
// became 'A' - 92 = -27 when csc lexed state.c on RV32).
func TestRV32CoalescedPhiCopyNotClobberedByCmpFold(t *testing.T) {
	src := `
volatile int srcv;
volatile int out;
int get(void) {
    int a = srcv;
    int b = a + 1;
    int c = b - 1;
    int d = c ^ 0;
    int e = d | 0;
    int f = e & 255;
    if (f < 0) return 0;
    return f;
}
int main(void) {
    int v;
    srcv = 65;
    get();
    v = (unsigned char)get();
    if (v == '\\') {
        int e = get();
        if (e == 'n') v = '\n';
        else if (e == 't') v = '\t';
        else if (e >= 0) v = e;
    }
    out = v;
    return out == 65 ? 0 : 1;
}
`
	for _, speed := range []bool{false, true} {
		elf, asm := buildFullCELFSpeed(t, src, speed)
		res, out, err := RunRV32ELFArgs(elf, []string{"prog"})
		if err != nil || res != 0 {
			t.Fatalf("speed=%v res=%d out=%q err=%v\n%s", speed, res, out, err, asm)
		}
	}
}
