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

func TestRV32HoistLoopDoesNotClobberOuterLiveReg(t *testing.T) {
	// t0 holds 3 for the outer loop and is read in its body before the inner
	// loop.  The inner loop's hoisted constant must not reuse t0: on the next
	// outer iteration the read would see the inner constant instead of 3.
	in := []string{
		"f:",
		"\tli t0, 3",
		"\tli s0, 0",
		".Louter:",
		"\tslti a4, s0, 10",
		"\tbeqz a4, .LouterE",
		"\tadd a0, s0, t0",
		".LinnerH:",
		"\tli q0, 100",
		"\tbge s5, q0, .LinnerE",
		".LinnerF:",
		"\taddi s1, s1, 1",
		".LinnerL:",
		"\taddi s5, s5, 1",
		"\tli q0, 100",
		"\tblt s5, q0, .LinnerF",
		".LinnerE:",
		"\taddi s0, s0, 1",
		"\tj .Louter",
		".LouterE:",
		"\tret",
	}
	got := strings.Join(rv32HoistLoopConstants(in), "\n")
	if strings.Contains(got, "li t0, 100") {
		t.Fatalf("inner constant hoisted into live outer register t0:\n%s", got)
	}
	if !strings.Contains(got, "\tli t1, 100\n.LinnerH:") {
		t.Fatalf("inner constant not hoisted into free register t1:\n%s", got)
	}
	if !strings.Contains(got, "\tli t0, 3\n") || !strings.Contains(got, "add a0, s0, t0") {
		t.Fatalf("outer register t0 was disturbed:\n%s", got)
	}
}

func TestRV32HoistLoopLaAndInvariantEmits(t *testing.T) {
	in := []string{
		"f:",
		"\tli t0, 4000000",
		"\tli s5, 0",
		"\tli s9, 1",
		"\tli s0, 0",
		"\tli s1, 0",
		".Lhead:",
		"\tadd a0, t0, s5",
		"\tbge s0, a0, .Lexit",
		".Lbody:",
		"\tla q0, G_chase",
		"\tslli q1, s9, 2",
		"\tadd q0, q0, q1",
		"\tlw s9, 0(q0)",
		"\tadd s1, s1, s9",
		".Llatch:",
		"\taddi s0, s0, 1",
		"\tadd a0, t0, s5",
		"\tblt s0, a0, .Lbody",
		".Lexit:",
		"\tret",
	}
	got := strings.Join(rv32HoistLoopConstants(in), "\n")
	got = strings.Join(rv32HoistLoopInvariants(strings.Split(got, "\n")), "\n")
	head := strings.Index(got, ".Lhead:")
	if head < 0 ||
		!strings.Contains(got[:head], "\tla t1, G_chase\n") ||
		!strings.Contains(got[:head], "\tadd t2, t0, s5\n") {
		t.Fatalf("la/bound not hoisted before header:\n%s", got)
	}
	if strings.Contains(got, "\tla q0") || strings.Contains(got, "\tadd a0, t0, s5") {
		t.Fatalf("loop still contains hoisted instructions:\n%s", got)
	}
	if !strings.Contains(got, "\tbge s0, t2, .Lexit") || !strings.Contains(got, "\tblt s0, t2, .Lbody") {
		t.Fatalf("condition branches not retargeted:\n%s", got)
	}
}

func TestRV32HoistInvariantInPlaceWhenTRegBusy(t *testing.T) {
	// All t registers are busy in the loop body (t1..t6 constants/scratch);
	// t0 is used only by the invariant bound add, so it can be updated in
	// place before the header and the loop bound becomes a direct compare.
	in := []string{
		"f:",
		"\tli t0, 3000000",
		"\tli t1, 10",
		"\tli t4, 1321528399",
		"\tli t5, 3435973837",
		"\tli t6, 613566757",
		"\tli s5, 0",
		"\tli s6, 0",
		".Lhead:",
		"\tadd a0, t0, s5",
		"\tbgeu s6, a0, .Lexit",
		".Lbody:",
		"\tmulhu t2, s6, t6",
		"\tadd t3, t2, t1",
		"\tmul a4, s6, t5",
		"\tadd a4, a4, t4",
		".Llatch:",
		"\taddi s6, s6, 1",
		"\tadd a0, t0, s5",
		"\tbltu s6, a0, .Lbody",
		".Lexit:",
		"\tret",
	}
	got := strings.Join(rv32HoistLoopInvariants(in), "\n")
	if !strings.Contains(got, "\tadd t0, t0, s5\n.Lhead:") {
		t.Fatalf("invariant expression not updated in place into t0:\n%s", got)
	}
	if strings.Contains(got, "\tadd a0, t0, s5") {
		t.Fatalf("bound add still inside loop:\n%s", got)
	}
	if !strings.Contains(got, "\tbgeu s6, t0, .Lexit") || !strings.Contains(got, "\tbltu s6, t0, .Lbody") {
		t.Fatalf("branches not retargeted to t0:\n%s", got)
	}
}

// A lowered 64-bit shift branches to internal labels that read q0, so the
// block-local constant materialisation must not be removed and rewritten only
// up to the next label.
func TestRV32HoistLoopConstantsKeepsBranchLiveQ0(t *testing.T) {
	in := []string{
		"f:",
		".Lhead:",
		"\tli q0, 1",
		"\tandi a5, a2, 63",
		"\tbeqz a5, .Lzero",
		"\tbge a5, t5, .Lhigh",
		"\tsll t3, q0, a5",
		"\tj .Ljoin",
		".Lhigh:",
		"\tsll t4, q0, a5",
		"\tj .Ljoin",
		".Lzero:",
		"\tmv t3, q0",
		".Ljoin:",
		"\taddi a2, a2, -1",
		"\tbne a2, zero, .Lhead",
		"\tret",
	}
	got := strings.Join(rv32HoistLoopConstants(in), "\n")
	if !strings.Contains(got, "\tli q0, 1\n") {
		t.Fatalf("branch-live q0 constant removed:\n%s", got)
	}
	if strings.Contains(got, "\tli t0, 1") {
		t.Fatalf("unsafe q0 constant hoisted:\n%s", got)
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
