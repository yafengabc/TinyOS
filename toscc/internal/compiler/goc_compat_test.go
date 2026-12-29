package compiler

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestGocC89ExtensionsRV32 covers the C89 pieces used by goc's c89 cases:
// excess positional initializers, variadic function definitions with
// va_start/va_arg, and the freestanding stdio formatting runtime.
func TestGocC89ExtensionsRV32(t *testing.T) {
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
	src := `
#include <stdio.h>
#include <stdarg.h>

int g[2] = { 7, 8, 9 };

int sum(int n, ...) {
    va_list ap;
    int s = 0, i;
    va_start(ap, n);
    for (i = 0; i < n; i++)
        s += va_arg(ap, int);
    va_end(ap);
    return s;
}

double avg(int n, ...) {
    va_list ap;
    int i;
    double s = 0.0;
    va_start(ap, n);
    for (i = 0; i < n; i++)
        s += va_arg(ap, double);
    va_end(ap);
    return s / n;
}

int main(void) {
    int a[2] = { 1, 2, 3 };
    printf("%d %d %d %.2f %x %5d %-5d %05d\n",
           g[0], g[1], sum(3, 10, 20, 30), avg(2, 1.0, 3.0),
           255, 42, 42, 42);
    return a[0] + a[1];
}
`
	if err := os.WriteFile(srcPath, []byte(src), 0644); err != nil {
		t.Fatal(err)
	}
	compat := filepath.Join(root, "compat", "goc")
	elf := buildFullCElf(t, root, srcPath, []string{compat}, nil, dir, "goc_ext")
	res, out, err := RunRV32ELFArgs(elf, []string{"prog"})
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if res != 3 {
		t.Fatalf("result=%d want 3", res)
	}
	want := "7 8 60 2.00 ff    42 42    00042\n"
	if out != want {
		t.Fatalf("stdout=%q want %q", out, want)
	}
}

func TestFullCBuiltinVaArgRV32(t *testing.T) {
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
	srcPath := filepath.Join(dir, "vabuiltin.c")
	src := `
#include <stdio.h>
typedef char *va_list;
int sum(int n, ...) {
    va_list ap, ap2;
    int s = 0, i;
    __builtin_va_start(ap, n);
    __builtin_va_copy(ap2, ap);
    for (i = 0; i < n; i++)
        s += __builtin_va_arg(ap2, int);
    __builtin_va_end(ap2);
    __builtin_va_end(ap);
    return s;
}
int main(void) {
    int x = 7;
    __asm__ __volatile__("" : : "r"(x) : "memory");
    printf("%d\n", sum(3, 10, 20, 30));
    return 0;
}
`
	if err := os.WriteFile(srcPath, []byte(src), 0644); err != nil {
		t.Fatal(err)
	}
	compat := filepath.Join(root, "compat", "goc")
	elf := buildFullCElf(t, root, srcPath, []string{compat}, nil, dir, "va_builtin")
	res, out, err := RunRV32ELFArgs(elf, []string{"prog"})
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if res != 0 || out != "60\n" {
		t.Fatalf("result=%d stdout=%q want 0/60\\n", res, out)
	}
}

func TestFullCInlineAsmEmit(t *testing.T) {
	src := `__asm__(".globl __tos_marker\n__tos_marker:\n");
int main(void) {
    __asm__ volatile(".word 0");
    return 0;
}
`
	m, err := CompileForBackend(src)
	if err != nil {
		t.Fatalf("rv32 compile: %v", err)
	}
	asm, _, err := EmitRV32(m)
	if err != nil {
		t.Fatalf("rv32 emit: %v", err)
	}
	if !strings.Contains(asm, "__tos_marker:") || !strings.Contains(asm, ".word 0") {
		t.Fatalf("rv32 asm missing raw asm text:\n%s", asm)
	}
	m, err = CompileForBackendTarget(src, "arm")
	if err != nil {
		t.Fatalf("arm compile: %v", err)
	}
	asm, _, err = EmitARM(m, ARMOptions{CPU: "cortex-m3"})
	if err != nil {
		t.Fatalf("arm emit: %v", err)
	}
	if !strings.Contains(asm, "__tos_marker:") || !strings.Contains(asm, ".word 0") {
		t.Fatalf("arm asm missing raw asm text:\n%s", asm)
	}
}
