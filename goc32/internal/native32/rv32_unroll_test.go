package native32

import (
	"strings"
	"testing"
)

func TestRV32UnrollDirectHeader(t *testing.T) {
	src := "f:\n" +
		".L1:\n" +
		"\tbge s0, t1, .L4\n" +
		".L2:\n" +
		"\tadd s1, s1, s0\n" +
		".L3:\n" +
		"\taddi s0, s0, 1\n" +
		"\tblt s0, t1, .L2\n" +
		".L4:\n" +
		"\tret\n"
	out := strings.Join(rv32UnrollLoops(strings.Split(src, "\n")), "\n")
	if n := strings.Count(out, "\tadd s1, s1, s0\n"); n != 17 {
		t.Fatalf("want 16x body plus scalar tail, got %d:\n%s", n, out)
	}
	// `bound < i + factor` is the whole guard: two instructions, no subtract.
	if strings.Count(out, "\taddi q0, s0, 16\n\tblt t1, q0, .L2_ut\n") != 1 {
		t.Fatalf("missing group guard:\n%s", out)
	}
	if strings.Count(out, "\tj .L2\n") != 1 {
		t.Fatalf("missing group back edge:\n%s", out)
	}
	if strings.Count(out, "\tbge s0, t1, .L4\n") != 2 {
		t.Fatalf("want header and tail exit checks:\n%s", out)
	}
	if !strings.Contains(out, ".L2_ut:\n\tbge s0, t1, .L4\n") ||
		!strings.Contains(out, ".L2_ub:\n\tadd s1, s1, s0\n") {
		t.Fatalf("scalar tail missing:\n%s", out)
	}
}

func TestRV32UnrollSetupHeader(t *testing.T) {
	src := "f:\n" +
		".L10:\n" +
		"\tslti q0, s0, 256\n" +
		"\tbeqz q0, .L13\n" +
		".L11:\n" +
		"\tsw a0, 0(t0)\n" +
		"\taddi t0, t0, 4\n" +
		".L12:\n" +
		"\taddi s0, s0, 1\n" +
		"\tslti q0, s0, 256\n" +
		"\tbnez q0, .L11\n" +
		".L13:\n" +
		"\tret\n"
	out := strings.Join(rv32UnrollLoops(strings.Split(src, "\n")), "\n")
	if n := strings.Count(out, "\tsw a0, "); n != 17 {
		t.Fatalf("want 16x body plus scalar tail, got %d:\n%s", n, out)
	}
	if !strings.Contains(out, "\tsw a0, 0(t0)\n") ||
		!strings.Contains(out, "\tsw a0, 60(t0)\n") ||
		!strings.Contains(out, "\taddi t0, t0, 64\n") {
		t.Fatalf("pointer offsets not folded for the group:\n%s", out)
	}
	if !strings.Contains(out, "\tslti q0, s0, 241\n\tbeqz q0, .L11_ut\n") {
		t.Fatalf("missing folded immediate-bound group guard:\n%s", out)
	}
	if !strings.Contains(out, ".L11_ub:\n\tsw a0, 0(t0)\n") ||
		!strings.Contains(out, "\tbnez q0, .L11_ub\n") {
		t.Fatalf("scalar tail missing:\n%s", out)
	}
}

func TestRV32UnrollSizeLevels(t *testing.T) {
	body := "\tbge s0, t1, .L4\n" +
		".L2:\n" +
		"\tadd s1, s1, s0\n" +
		".L3:\n" +
		"\taddi s0, s0, 1\n" +
		"\tblt s0, t1, .L2\n" +
		".L4:\n" +
		"\tret\n"
	count := func(opt EmitOptions) int {
		out := peepholeRV32Opt(funcText(body), opt)
		return strings.Count(out, "\tadd s1, s1, s0\n")
	}
	if got := count(EmitOptions{}); got != 17 {
		t.Fatalf("default unroll body count = %d, want 17", got)
	}
	if got := count(EmitOptions{SizeLevel: 1}); got != 5 {
		t.Fatalf("-Os unroll body count = %d, want 5", got)
	}
	if got := count(EmitOptions{SizeLevel: 2}); got != 1 {
		t.Fatalf("-Oz unroll body count = %d, want 1 (rolled loop)", got)
	}
}

func TestRV32UnrollPointerFoldRejectsUnsafeUses(t *testing.T) {
	src := "f:\n" +
		".L1:\n" +
		"\tbge s0, t1, .L4\n" +
		".L2:\n" +
		"\taddi t0, t0, 4\n" +
		"\tsw t0, 0(s1)\n" +
		".L3:\n" +
		"\taddi s0, s0, 1\n" +
		"\tblt s0, t1, .L2\n" +
		".L4:\n" +
		"\tret\n"
	out := strings.Join(rv32UnrollLoops(strings.Split(src, "\n")), "\n")
	if strings.Contains(out, "\tsw t0, 4(s1)\n") {
		t.Fatalf("unsafe pointer increment was offset-folded:\n%s", out)
	}
}

func TestRV32UnrollSkipsCallBody(t *testing.T) {
	src := "f:\n" +
		".L1:\n" +
		"\tbge s0, t1, .L4\n" +
		".L2:\n" +
		"\tcall helper\n" +
		".L3:\n" +
		"\taddi s0, s0, 1\n" +
		"\tblt s0, t1, .L2\n" +
		".L4:\n" +
		"\tret\n"
	if out := strings.Join(rv32UnrollLoops(strings.Split(src, "\n")), "\n"); out != src {
		t.Fatalf("loop with call must not be unrolled:\n%s", out)
	}
}
