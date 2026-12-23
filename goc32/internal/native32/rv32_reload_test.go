package native32

import (
	"strings"
	"testing"
)

// core_bench_list tests a node's link and then loads it again from the same
// address on the fallthrough path.
func TestFoldReloadAfterBranch(t *testing.T) {
	in := strings.Join([]string{
		"\t.type f,@function",
		"f:",
		"\tlw a4, 0(s2)",
		"\tbeqz a4, .Lf_6",
		".Lf_10:",
		"\tlw s0, 0(s2)",
		"\tlw a4, 0(s0)",
		"\tret",
		".Lf_6:",
		"\tret",
		"\t.size f, .-f",
	}, "\n")
	out := strings.Join(rv32FoldReloadAfterBranch(strings.Split(in, "\n")), "\n")
	if !strings.Contains(out, "mv s0, a4") {
		t.Fatalf("reload not folded:\n%s", out)
	}
	if strings.Contains(out, "lw s0, 0(s2)") {
		t.Fatalf("reload kept:\n%s", out)
	}
}

// Two ways into the label: the register need not hold the word there.
func TestFoldReloadAfterBranchExtraPred(t *testing.T) {
	in := strings.Join([]string{
		"\t.type f,@function",
		"f:",
		"\tbeqz a1, .Lf_6",
		"\tlw a4, 0(s2)",
		"\tbeqz a4, .Lf_10",
		".Lf_10:",
		"\tlw s0, 0(s2)",
		"\tret",
		".Lf_6:",
		"\tj .Lf_10",
		"\t.size f, .-f",
	}, "\n")
	out := strings.Join(rv32FoldReloadAfterBranch(strings.Split(in, "\n")), "\n")
	if !strings.Contains(out, "lw s0, 0(s2)") {
		t.Fatalf("reload folded with a second predecessor:\n%s", out)
	}
}

// A different offset must keep the load.
func TestFoldReloadAfterBranchOffset(t *testing.T) {
	in := strings.Join([]string{
		"\t.type f,@function",
		"f:",
		"\tlw a4, 0(s2)",
		"\tbnez a4, .Lf_6",
		".Lf_6:",
		"\tlw s0, 4(s2)",
		"\tret",
		"\t.size f, .-f",
	}, "\n")
	out := strings.Join(rv32FoldReloadAfterBranch(strings.Split(in, "\n")), "\n")
	if !strings.Contains(out, "lw s0, 4(s2)") {
		t.Fatalf("load with another offset folded:\n%s", out)
	}
}
