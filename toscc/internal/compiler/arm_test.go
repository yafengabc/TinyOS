package compiler

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func buildARMTestELF(t *testing.T, src string, tag string) string {
	return buildARMTestELFMode(t, src, tag, false)
}

func buildARMTestELFMode(t *testing.T, src string, tag string, thumb1 bool) string {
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
	tgt := "arm"
	if thumb1 {
		tgt = "thumb1"
	}
	m, err := CompileForBackendTarget(src, tgt)
	if err != nil {
		t.Fatalf("compile: %v", err)
	}
	opts := ARMOptions{CPU: "cortex-m3"}
	if thumb1 {
		opts = ARMOptions{CPU: "cortex-m0plus", Thumb1: true}
	}
	asm, _, err := EmitARM(m, opts)
	if err != nil {
		t.Fatalf("emit: %v", err)
	}
	tc := &Toolchain{Clang: "clang", Lld: "ld.lld", ARMThumb1: thumb1}
	codeObj, err := tc.AssembleARMObject(asm, dir, tag)
	if err != nil {
		t.Fatalf("assemble: %v\n%s", err, asm)
	}
	rtObj, err := tc.CompileARMCToObject(filepath.Join(root, "runtime", "arm_runtime.c"), dir, "runtime")
	if err != nil {
		t.Fatalf("runtime: %v", err)
	}
	elf := filepath.Join(dir, tag+".elf")
	if err := tc.LinkARMObjects([]string{codeObj, rtObj}, elf, dir, tag); err != nil {
		t.Fatalf("link: %v", err)
	}
	return elf
}

func TestARMBackendArith(t *testing.T) {
	elf := buildARMTestELF(t, "int main(void) { return 35 + 42; }\n", "arith")
	if _, err := exec.LookPath("qemu-system-arm"); err != nil {
		t.Skip("qemu-system-arm not available")
	}
	res, out, err := RunARMELF(elf)
	if err != nil {
		t.Fatalf("run: %v\n%s", err, out)
	}
	if res != 77 {
		t.Fatalf("result=%d want 77, out=%q", res, out)
	}
}

func TestARMBackendPrintfVarargs(t *testing.T) {
	if _, err := exec.LookPath("qemu-system-arm"); err != nil {
		t.Skip("qemu-system-arm not available")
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
int sum(int n, ...) {
    va_list ap;
    int i, s = 0;
    va_start(ap, n);
    for (i = 0; i < n; i++) s += va_arg(ap, int);
    va_end(ap);
    return s;
}
double avg(int n, ...) {
    va_list ap;
    int i;
    double s = 0.0;
    va_start(ap, n);
    for (i = 0; i < n; i++) s += va_arg(ap, double);
    va_end(ap);
    return s / n;
}
int main(void) {
    printf("sum=%d avg=%.2f hex=%x pad=%05d\n", sum(3, 10, 20, 30), avg(2, 1.0, 3.0), 255, 42);
    return 0;
}
`
	if err := os.WriteFile(srcPath, []byte(src), 0644); err != nil {
		t.Fatal(err)
	}
	text, err := PreprocessFile("clang", srcPath, []string{filepath.Join(root, "compat", "goc")}, nil)
	if err != nil {
		t.Fatalf("preprocess: %v", err)
	}
	elf := buildARMTestELF(t, text, "printf")
	_, out, err := RunARMELF(elf)
	if err != nil {
		t.Fatalf("run: %v\n%s", err, out)
	}
	if !strings.Contains(out, "sum=60 avg=2.00 hex=ff pad=00042\n") {
		t.Fatalf("unexpected output: %q", out)
	}
}

func TestARMBackendFullCBasics(t *testing.T) {
	if _, err := exec.LookPath("qemu-system-arm"); err != nil {
		t.Skip("qemu-system-arm not available")
	}
	src := `
struct P { int x, y; };
int g[3] = { 10, 20, 30 };
int add(int a, int b) { return a + b; }
int fib(int n) { if (n < 2) return n; return fib(n - 1) + fib(n - 2); }
int main(void) {
    int a[2] = { 3, 4 };
    struct P p = { 5, 6 };
    int (*fp)(int, int) = add;
    char s[8] = "abc";
    return g[1] + a[1] + p.y + fp(7, 8) + s[2] + fib(7);
}
`
	elf := buildARMTestELF(t, src, "fullc")
	res, out, err := RunARMELF(elf)
	if err != nil {
		t.Fatalf("run: %v\n%s", err, out)
	}
	if res != 157 {
		t.Fatalf("result=%d want 157, out=%q", res, out)
	}
}

func TestARMBackendFloat(t *testing.T) {
	if _, err := exec.LookPath("qemu-system-arm"); err != nil {
		t.Skip("qemu-system-arm not available")
	}
	src := `
int main(void) {
    float f = 1.5f;
    f = f + 2.25f;
    f = f * 2.0f;
    return (int)f;
}
`
	elf := buildARMTestELF(t, src, "float")
	res, out, err := RunARMELF(elf)
	if err != nil {
		t.Fatalf("run: %v\n%s", err, out)
	}
	if res != 7 {
		t.Fatalf("result=%d want 7, out=%q", res, out)
	}
}

func TestARMBackendLegacyCases(t *testing.T) {
	if _, err := exec.LookPath("qemu-system-arm"); err != nil {
		t.Skip("qemu-system-arm not available")
	}
	want := map[string]int32{
		"arith": 259, "calls": 405, "crc32": 1271955429, "fib": 46368,
		"globals": 651, "ifexpr": 894, "loops": 1484, "matmul": 857034624,
		"sieve": 46, "sort": 53002, "spill": 20559, "unsigned": -16203920,
	}
	for name, w := range want {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join("..", "..", "tests", "cases", name+".c")
			src, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			elf := buildARMTestELF(t, string(src), name)
			res, out, err := RunARMELF(elf)
			if err != nil {
				t.Fatalf("run: %v\n%s", err, out)
			}
			if res != w {
				t.Fatalf("result=%d want %d, out=%q", res, w, out)
			}
		})
	}
}

func TestARMThumb1FullCAndFloat(t *testing.T) {
	if _, err := exec.LookPath("qemu-system-arm"); err != nil {
		t.Skip("qemu-system-arm not available")
	}
	src := `
struct P { int x, y; };
int g[3] = { 10, 20, 30 };
int add(int a, int b) { return a + b; }
int fib(int n) { if (n < 2) return n; return fib(n - 1) + fib(n - 2); }
int main(void) {
    int a[2] = { 3, 4 };
    struct P p = { 5, 6 };
    int (*fp)(int, int) = add;
    char s[8] = "abc";
    float f = 1.5f;
    f = f + 2.25f;
    f = f * 2.0f;
    return g[1] + a[1] + p.y + fp(7, 8) + s[2] + fib(7) + (int)f;
}
`
	elf := buildARMTestELFMode(t, src, "fullc_t1", true)
	res, out, err := RunARMELF(elf)
	if err != nil {
		t.Fatalf("run: %v\n%s", err, out)
	}
	if res != 164 {
		t.Fatalf("result=%d want 164, out=%q", res, out)
	}
}

func TestARMThumb1LegacyCases(t *testing.T) {
	if _, err := exec.LookPath("qemu-system-arm"); err != nil {
		t.Skip("qemu-system-arm not available")
	}
	want := map[string]int32{
		"arith": 259, "calls": 405, "crc32": 1271955429, "fib": 46368,
		"globals": 651, "ifexpr": 894, "loops": 1484, "matmul": 857034624,
		"sieve": 46, "sort": 53002, "spill": 20559, "unsigned": -16203920,
	}
	for name, w := range want {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join("..", "..", "tests", "cases", name+".c")
			src, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			elf := buildARMTestELFMode(t, string(src), name+"_t1", true)
			res, out, err := RunARMELF(elf)
			if err != nil {
				t.Fatalf("run: %v\n%s", err, out)
			}
			if res != w {
				t.Fatalf("result=%d want %d, out=%q", res, w, out)
			}
		})
	}
}
