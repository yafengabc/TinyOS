package compiler

import (
	"os"
	"os/exec"
	"path/filepath"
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
