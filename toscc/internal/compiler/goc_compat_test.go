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

func TestFullCUint64ABIAndShiftsRV32(t *testing.T) {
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
	srcPath := filepath.Join(dir, "u64.c")
	src := `
typedef unsigned long long uint64_t;
typedef union { uint64_t u; unsigned w[2]; } U;

uint64_t __ashldi3(uint64_t v, int n) {
    U a, r;
    a.u = v;
    if (n <= 0) r = a;
    else if (n >= 64) { r.w[0] = 0; r.w[1] = 0; }
    else if (n >= 32) { r.w[1] = a.w[0] << (n - 32); r.w[0] = 0; }
    else { r.w[1] = (a.w[1] << n) | (a.w[0] >> (32 - n)); r.w[0] = a.w[0] << n; }
    return r.u;
}
uint64_t __lshrdi3(uint64_t v, int n) {
    U a, r;
    a.u = v;
    if (n <= 0) r = a;
    else if (n >= 64) { r.w[0] = 0; r.w[1] = 0; }
    else if (n >= 32) { r.w[0] = a.w[1] >> (n - 32); r.w[1] = 0; }
    else { r.w[0] = (a.w[0] >> n) | (a.w[1] << (32 - n)); r.w[1] = a.w[1] >> n; }
    return r.u;
}
uint64_t rot(uint64_t v, int n) {
    return (v << n) | (v >> (64 - n));
}
int main(void) {
    uint64_t x = ((uint64_t)0x12345678u << 32) | (uint64_t)0x9abcdef0u;
    uint64_t y = rot(x, 8);
    if ((unsigned)(y >> 32) != 0x3456789au) return 1;
    if ((unsigned)y != 0xbcdef012u) return 2;
    return 0;
}
`
	if err := os.WriteFile(srcPath, []byte(src), 0644); err != nil {
		t.Fatal(err)
	}
	elf := buildFullCElf(t, root, srcPath, nil, nil, dir, "u64abi")
	res, out, err := RunRV32ELFArgs(elf, []string{"u64"})
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if res != 0 {
		t.Fatalf("u64 abi result=%d want 0 (stdout=%q)", res, out)
	}
}

func TestFullCTinyOSPIEAndNotesEmit(t *testing.T) {
	src := `
struct note {
    unsigned namesz, descsz, type;
    char name[8];
    unsigned value;
};
void die(void) __attribute__((noreturn));
static const struct note tos_stack_note __attribute__((section(".note.tos"), used, aligned(4))) =
    { 7u, 4u, 1u, "TinyOS", 16384u };
int g = 7, g2 = 8, g3 = 9;
static unsigned char big[5000];
static unsigned char big2[5000];
int main(void) { big[4096] = 3; big2[4096] = 4; return g + g2 + g3 + big[4096] + big2[4096]; }
`
	m, err := CompileForBackendTargetOptions(src, "rv32", false)
	if err != nil {
		t.Fatalf("compile: %v", err)
	}
	asm, _, err := EmitRV32Opts(m, RV32Options{Compressed: true, TinyOSPIE: true})
	if err != nil {
		t.Fatalf("emit: %v", err)
	}
	for _, want := range []string{
		".section .text.main,\"ax\",@progbits",
		".note.tos,\"a\",@note",
		"auipc tp, %pcrel_hi(.Lrv_globals)",
		"sw tp,",
		"auipc",
		"pcrel_hi(big2)",
	} {
		if !strings.Contains(asm, want) {
			t.Fatalf("TinyOSPIE asm missing %q:\n%s", want, asm)
		}
	}
	// Library mode compiles a no-main translation unit.
	if _, err := CompileForBackendTargetOptions("int helper(int x) { return x + 1; }\n", "rv32", true); err != nil {
		t.Fatalf("allow-no-main library compile: %v", err)
	}
}

func TestFullCUint64MulDivModEmit(t *testing.T) {
	src := `
typedef unsigned long long uint64_t;
uint64_t calc(uint64_t a, uint64_t b) {
    return a * b + a / b + a % b;
}
int main(int argc, char **argv) { return (int)calc((uint64_t)argc, (uint64_t)3); }
`
	m, err := CompileForBackend(src)
	if err != nil {
		t.Fatalf("compile: %v", err)
	}
	asm, _, err := EmitRV32(m)
	if err != nil {
		t.Fatalf("emit: %v", err)
	}
	for _, want := range []string{"call __udivdi3", "call __umoddi3"} {
		if !strings.Contains(asm, want) {
			t.Fatalf("asm missing %q:\n%s", want, asm)
		}
	}
}

func TestRV32Uint64MulUsesMulhu(t *testing.T) {
	src := `
enum { FORCE_FULLC = 1 };
typedef unsigned long long u64;
typedef union { u64 u; unsigned w[2]; } U;
volatile unsigned int va = 0x12345678u;
volatile unsigned int vb = 0x9abcdef0u;
volatile u64 vc = 1099511628211ULL;
int main(void) {
    U x, y, z, w, q;
    x.w[0] = vb;
    x.w[1] = va;
    y.u = x.u * 1099511628211ULL;
    z.u = x.u * vc;
    w.u = (u64)va * (u64)vb;
    q.u = x.u * 305419896u;
    unsigned r = y.w[0] ^ y.w[1] ^ z.w[0] ^ z.w[1] ^
                 w.w[0] ^ w.w[1] ^ q.w[0] ^ q.w[1];
    return (int)(r & 255);
}
`
	a, b := uint32(0x12345678), uint32(0x9abcdef0)
	x := uint64(a)<<32 | uint64(b)
	y := x * 1099511628211
	z := x * 1099511628211
	w := uint64(a) * uint64(b)
	q := x * 305419896
	r := uint32(y>>32) ^ uint32(y) ^ uint32(z>>32) ^ uint32(z) ^
		uint32(w>>32) ^ uint32(w) ^ uint32(q>>32) ^ uint32(q)
	want := int32(r & 255)

	for _, speed := range []bool{false, true} {
		elf, asm := buildFullCELFTarget(t, src, speed, "rv32imc_zba_zbb_zbs_zcb_zcmp", RV32Options{
			Compressed: true, Zba: true, Zcmp: true, Zbb: true, Zbs: true,
		})
		res, out, err := RunRV32ELFArgs(elf, []string{"prog"})
		if err != nil || res != want {
			t.Fatalf("speed=%v res=%d want=%d out=%q err=%v\n%s",
				speed, res, want, out, err, asm)
		}
		if !strings.Contains(asm, "\tmulhu ") {
			t.Fatalf("speed=%v: 64-bit multiply did not use mulhu\n%s", speed, asm)
		}
	}
}

func TestFullCVLARejected(t *testing.T) {
	if _, err := CompileForBackend("int main(int n) { char buf[n]; buf[0] = 1; return buf[0]; }\n"); err == nil {
		t.Fatal("variable-length array should be rejected")
	}
}

func TestFullCWideIntLiteralStaticAndExpr(t *testing.T) {
	src := `
typedef unsigned long long uint64_t;
uint64_t seed = 0x123456789abcdef0ULL;
uint64_t fold(uint64_t x) { return (x ^ 0x123456789abcdef0ULL) + seed; }
int main(int argc, char **argv) {
    uint64_t r = fold((uint64_t)argc);
    return (int)(r >> 32);
}
`
	m, err := CompileForBackend(src)
	if err != nil {
		t.Fatalf("compile: %v", err)
	}
	asm, _, err := EmitRV32(m)
	if err != nil {
		t.Fatalf("emit: %v", err)
	}
	for _, want := range []string{
		".byte 240, 222, 188, 154, 120, 86, 52, 18",
		"-1698898192", // low half 0x9abcdef0
		"305419896",   // high half 0x12345678
	} {
		if !strings.Contains(asm, want) {
			t.Fatalf("wide literal asm missing %q:\n%s", want, asm)
		}
	}
}

func TestFullCNegativeTPWindowStaysInRVVData(t *testing.T) {
	src := `
char a[1500] = { 1 };
char b[600] = { 2 };
int main(int argc, char **argv) { return a[argc] + b[argc]; }
`
	m, err := CompileForBackendTargetOptions(src, "rv32", false)
	if err != nil {
		t.Fatalf("compile: %v", err)
	}
	asm, _, err := EmitRV32Opts(m, RV32Options{Compressed: true, TinyOSPIE: true})
	if err != nil {
		t.Fatalf("emit: %v", err)
	}
	if strings.Contains(asm, ".pushsection .rvneg") {
		t.Fatalf("negative tp-window globals must not use a separate .rvneg section:\n%s", asm)
	}
	start := strings.Index(asm, `.pushsection .rvdata,"aw",@progbits`)
	if start < 0 {
		t.Fatalf("missing .rvdata section:\n%s", asm)
	}
	endRel := strings.Index(asm[start:], ".popsection")
	if endRel < 0 {
		t.Fatalf("unterminated .rvdata section:\n%s", asm)
	}
	sec := asm[start : start+endRel]
	la := strings.Index(sec, "\na:")
	lb := strings.Index(sec, "\nb:")
	lbl := strings.Index(sec, ".Lrv_globals:")
	if la < 0 || lb < 0 || lbl < 0 {
		t.Fatalf("expected a, b and .Lrv_globals in one .rvdata section:\n%s", sec)
	}
	// One of the two globals must be in the negative-window portion (before
	// the local tp base label) and the other in the positive portion.
	if !((la < lbl && lb > lbl) || (lb < lbl && la > lbl)) {
		t.Fatalf("expected one global before and one after .Lrv_globals:\n%s", sec)
	}
}
