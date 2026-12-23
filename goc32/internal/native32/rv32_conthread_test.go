package native32

import (
	"strings"
	"testing"
)

func threadLines(t *testing.T, in ...string) string {
	t.Helper()
	return strings.Join(rv32ThreadCondJumps(in), "\n")
}

// core_list_mergesort's merge loop: `blt zero,s1` is taken only when s1 > 0, so
// the `bnez s1` it jumps to is decided and the branch can name its target.
func TestThreadTakenEdge(t *testing.T) {
	out := threadLines(t,
		"\t.type f,@function",
		"f:",
		".Lf_L13:",
		"\tblt zero, s1, .Lf_L14",
		"\t.balign 4",
		".Lf_L14:",
		"\tbnez s1, .Lf_L24",
		"\tret",
		".Lf_L24:",
		"\tret",
		"\t.size f, .-f",
	)
	if !strings.Contains(out, "blt zero, s1, .Lf_L24") {
		t.Fatalf("taken edge not threaded:\n%s", out)
	}
}

// The first branch asks about s1, the target block about s3: no threading.
func TestThreadTakenEdgeOtherSubject(t *testing.T) {
	out := threadLines(t,
		"\t.type f,@function",
		"f:",
		"\tbge zero, s1, .Lf_L16",
		"\tj .Lf_L24",
		".Lf_L16:",
		"\tbge zero, s3, .Lf_L15",
		".Lf_L14:",
		"\tbnez s1, .Lf_L24",
		"\tret",
		".Lf_L15:",
		"\tret",
		".Lf_L24:",
		"\tret",
		"\t.size f, .-f",
	)
	if !strings.Contains(out, "bge zero, s1, .Lf_L16") {
		t.Fatalf("threaded across different registers:\n%s", out)
	}
}

// Fallthrough of `bge zero,s1` means s1 > 0, so the `j` can skip the test.
func TestThreadFallthrough(t *testing.T) {
	out := threadLines(t,
		"\t.type f,@function",
		"f:",
		".Lf_L35:",
		"\tmv s5, s4",
		"\tbge zero, s1, .Lf_L16",
		"\tj .Lf_L14",
		"\t.balign 4",
		".Lf_L15:",
		"\tmv s2, s0",
		".Lf_L14:",
		"\tbnez s1, .Lf_L24",
		".Lf_L24:",
		"\tret",
		".Lf_L16:",
		"\tret",
		"\t.size f, .-f",
	)
	if !strings.Contains(out, "j .Lf_L24") {
		t.Fatalf("fallthrough not threaded:\n%s", out)
	}
	if strings.Contains(out, "j .Lf_L14") {
		t.Fatalf("old jump kept:\n%s", out)
	}
}

// Fallthrough of `bnez a0` means a0 == 0, so a `bnez a0` at the target never
// fires and there is nothing to thread.
func TestThreadFallthroughOpposite(t *testing.T) {
	out := threadLines(t,
		"\t.type f,@function",
		"f:",
		"\tbnez a0, .Lf_L1",
		"\tj .Lf_L2",
		".Lf_L2:",
		"\tbnez a0, .Lf_L3",
		"\tret",
		".Lf_L1:",
		"\tret",
		".Lf_L3:",
		"\tret",
		"\t.size f, .-f",
	)
	if !strings.Contains(out, "j .Lf_L2") {
		t.Fatalf("threaded on a test that cannot be implied:\n%s", out)
	}
}
