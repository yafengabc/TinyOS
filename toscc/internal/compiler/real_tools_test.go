package compiler

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func buildFullCElf(t *testing.T, root, srcPath string, incDirs, defines []string, dir, tag string) string {
	t.Helper()
	text, err := PreprocessFile("clang", srcPath, incDirs, defines)
	if err != nil {
		t.Fatalf("preprocess %s: %v", srcPath, err)
	}
	m, err := CompileForBackend(text)
	if err != nil {
		t.Fatalf("compile %s: %v", srcPath, err)
	}
	asm, _, err := EmitRV32Opts(m, RV32Options{Compressed: true})
	if err != nil {
		t.Fatalf("emit %s: %v", srcPath, err)
	}
	tc := &Toolchain{Clang: "clang", Lld: "ld.lld", March: "rv32imc"}
	codeObj, err := tc.AssembleObject(asm, dir, tag+"_code")
	if err != nil {
		t.Fatalf("assemble %s: %v", srcPath, err)
	}
	rtObj, err := tc.CompileCToObject(filepath.Join(root, "runtime", "rv32_runtime.c"), dir, "runtime_"+tag)
	if err != nil {
		t.Fatalf("compile runtime: %v", err)
	}
	elf := filepath.Join(dir, tag+".elf")
	if err := tc.LinkRV32Objects([]string{codeObj, rtObj}, elf, dir, tag); err != nil {
		t.Fatalf("link %s: %v", srcPath, err)
	}
	return elf
}

// TestFullCCSCAndRCC compiles csc.c and rcc.c with the full-C path and runs a
// tiny end-to-end pipeline: C source -> csc -> RIR8 image -> rcc -> LZ4TOS.
func TestFullCCSCAndRCC(t *testing.T) {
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
	tiny := filepath.Join(root, "..", "tinyos-script")
	cscSrc := filepath.Join(tiny, "src", "csc.c")
	rccSrc := filepath.Join(tiny, "src", "rcc", "rcc.c")
	if _, err := os.Stat(cscSrc); err != nil {
		t.Skip("tinyos-script sources not available")
	}
	if _, err := os.Stat(rccSrc); err != nil {
		t.Skip("tinyos-script sources not available")
	}
	inc := []string{filepath.Join(root, "compat", "rvm"), filepath.Join(tiny, "src")}
	dir := t.TempDir()

	cscElf := buildFullCElf(t, root, cscSrc, inc, nil, dir, "csc")
	res, out, err := RunRV32ELFArgs(cscElf, []string{"csc", "-S"})
	if err != nil || res != 0 {
		t.Fatalf("csc -S: res=%d err=%v out=%q", res, err, out)
	}
	if !strings.Contains(out, "Node=24 Sym=10 IR=16") {
		t.Fatalf("csc -S layout mismatch: %q", out)
	}

	srcPath := filepath.Join(dir, "prog.c")
	if err := os.WriteFile(srcPath, []byte("int main() { int a; a = 35 + 2; return a; }\n"), 0644); err != nil {
		t.Fatal(err)
	}
	rirPath := filepath.Join(dir, "prog.rir")
	res, out, err = RunRV32ELFArgs(cscElf, []string{"csc", srcPath, rirPath})
	if err != nil || res != 0 {
		t.Fatalf("csc compile: res=%d err=%v out=%q", res, err, out)
	}
	rir, err := os.ReadFile(rirPath)
	if err != nil {
		t.Fatal(err)
	}
	if len(rir) < 4 || string(rir[:4]) != "RIR8" {
		t.Fatalf("csc output is not an RIR8 image (len %d)", len(rir))
	}

	rccElf := buildFullCElf(t, root, rccSrc, append(inc, filepath.Join(tiny, "src", "rcc")), []string{"RCC_ARCH_RV32"}, dir, "rcc")
	tosPath := filepath.Join(dir, "prog.tos")
	res, out, err = RunRV32ELFArgs(rccElf, []string{"rcc", rirPath, tosPath})
	if err != nil || res != 0 {
		t.Fatalf("rcc compile: res=%d err=%v out=%q", res, err, out)
	}
	tos, err := os.ReadFile(tosPath)
	if err != nil {
		t.Fatal(err)
	}
	if len(tos) < 6 || string(tos[:6]) != "LZ4TOS" {
		t.Fatalf("rcc output is not an LZ4TOS image (len %d)", len(tos))
	}
}
