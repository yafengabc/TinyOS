package native32

import (
	"reflect"
	"strings"
	"testing"
)

func TestRV32InvertBranchesGeneral(t *testing.T) {
	in := []string{
		"\tblt s0, a5, .L2",
		"\tj .L4",
		".L2:",
		"\taddi s0, s0, 1",
		".L4:",
	}
	want := []string{
		"\tbge s0, a5, .L4",
		".L2:",
		"\taddi s0, s0, 1",
		".L4:",
	}
	if got := rv32InvertBranches(in); !reflect.DeepEqual(got, want) {
		t.Fatalf("rv32InvertBranches:\n got %q\nwant %q", got, want)
	}
}

func TestRV32RotateLoop(t *testing.T) {
	in := []string{
		"f:",
		"\tli s0, 0",
		".L1:",
		"\tli a5, 10",
		"\tbge s0, a5, .L4",
		".L2:",
		"\taddi s0, s0, 1",
		"\tj .L1",
		".L4:",
		"\tret",
	}
	got := strings.Join(rv32RotateLoops(in), "\n")
	want := strings.Join([]string{
		"f:",
		"\tli s0, 0",
		".L1:",
		"\tli a5, 10",
		"\tbge s0, a5, .L4",
		".L2:",
		"\taddi s0, s0, 1",
		"\tli a5, 10",
		"\tblt s0, a5, .L2",
		".L4:",
		"\tret",
	}, "\n")
	if got != want {
		t.Fatalf("rv32RotateLoops:\n got:\n%s\nwant:\n%s", got, want)
	}
}

func TestRV32PointerizeArrayLoop(t *testing.T) {
	in := []string{
		"f:",
		"\tli s0, 0",
		"\tla a4, arr",
		".L1:",
		"\tslti a4, s0, 16",
		"\tbeqz a4, .L4",
		".L2:",
		"\tla a4, arr",
		"\tslli a5, s0, 2",
		"\tadd a0, a4, a5",
		"\tsw s1, 0(a0)",
		".L3:",
		"\taddi s0, s0, 1",
		"\tslti a4, s0, 16",
		"\tbnez a4, .L2",
		".L4:",
		"\tret",
	}
	// The extra `la a4, arr` before .L1 prevents unrotated entry checks from
	// matching; pointerize only inserts the pointer init there and removes the
	// body prologue.
	got := strings.Join(rv32TryPointerizeFunc(in), "\n")
	if !strings.Contains(got, "\tla t0, arr\n.L1:") &&
		!strings.Contains(got, "\tla t0, arr\n.L2:") {
		t.Fatalf("pointer init not inserted:\n%s", got)
	}
	if strings.Contains(got, "\tslli a5, s0, 2") || strings.Contains(got, "\tadd a0, a4, a5") {
		t.Fatalf("address prologue not removed:\n%s", got)
	}
	if !strings.Contains(got, "\tsw s1, 0(t0)") || !strings.Contains(got, "\taddi t0, t0, 4") {
		t.Fatalf("pointer store not rewritten:\n%s", got)
	}
}

func TestRV32PointerizeRejectsNonLinearIndex(t *testing.T) {
	// p = chase[p]: the load overwrites the index register, so the address is
	// not an affine induction and rewriting it to a linear pointer walk would
	// read unrelated memory.
	in := []string{
		"f:",
		"\tli s9, 1",
		"\tli s1, 0",
		"\tla t5, G_chase",
		"\tli s0, 0",
		".L1:",
		"\tadd a0, t0, s6",
		"\tbge s0, a0, .L4",
		".L2:",
		"\tla a4, G_chase",
		"\tslli a5, s9, 2",
		"\tadd a0, a4, a5",
		"\tlw s9, 0(a0)",
		"\tadd s1, s1, s9",
		".L3:",
		"\taddi s0, s0, 1",
		"\tadd a0, t0, s6",
		"\tblt s0, a0, .L2",
		".L4:",
		"\tret",
	}
	got := strings.Join(rv32TryPointerizeFunc(in), "\n")
	if got != strings.Join(in, "\n") {
		t.Fatalf("non-linear index loop was rewritten:\n%s", got)
	}
}

func TestRV32PointerizeRejectsMissingIndexIncrement(t *testing.T) {
	in := []string{
		"f:",
		"\tli s0, 0",
		".L1:",
		"\tslti a4, s0, 16",
		"\tbeqz a4, .L4",
		".L2:",
		"\tla a4, arr",
		"\tslli a5, s0, 2",
		"\tadd a0, a4, a5",
		"\tsw s1, 0(a0)",
		".L3:",
		"\tslti a4, s0, 16",
		"\tbnez a4, .L2",
		".L4:",
		"\tret",
	}
	got := strings.Join(rv32TryPointerizeFunc(in), "\n")
	if got != strings.Join(in, "\n") {
		t.Fatalf("loop without index increment was rewritten:\n%s", got)
	}
}

func TestRV32PointerizeNonZeroInit(t *testing.T) {
	in := []string{
		"f:",
		"\tli s0, 1",
		".L1:",
		"\tslti a4, s0, 16",
		"\tbeqz a4, .L4",
		".L2:",
		"\tla a4, arr",
		"\tslli a5, s0, 2",
		"\tadd a0, a4, a5",
		"\tsw s1, 0(a0)",
		".L3:",
		"\taddi s0, s0, 1",
		"\tslti a4, s0, 16",
		"\tbnez a4, .L2",
		".L4:",
		"\tret",
	}
	got := strings.Join(rv32TryPointerizeFunc(in), "\n")
	if !strings.Contains(got, "\tla t0, arr\n\taddi t0, t0, 4\n.L1:") {
		t.Fatalf("pointer init does not account for i=1:\n%s", got)
	}
	if !strings.Contains(got, "\tsw s1, 0(t0)") || !strings.Contains(got, "\taddi t0, t0, 4") {
		t.Fatalf("pointer store not rewritten:\n%s", got)
	}
}

func TestRV32HoistLoopConstants(t *testing.T) {
	in := []string{
		"f:",
		"\tli s0, 0",
		".L1:",
		"\tli q0, 100",
		"\tbge s0, q0, .L4",
		".L2:",
		"\taddi s1, s1, 1",
		".L3:",
		"\taddi s0, s0, 1",
		"\tli q0, 100",
		"\tblt s0, q0, .L2",
		".L4:",
		"\tret",
	}
	got := strings.Join(rv32HoistLoopConstants(in), "\n")
	if !strings.Contains(got, "\tli t0, 100\n.L1:") {
		t.Fatalf("constant init not hoisted:\n%s", got)
	}
	if strings.Contains(got, "li q0") || !strings.Contains(got, "bge s0, t0, .L4") ||
		!strings.Contains(got, "blt s0, t0, .L2") {
		t.Fatalf("constant uses not rewritten:\n%s", got)
	}
}
