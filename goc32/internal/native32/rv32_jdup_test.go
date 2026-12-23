package native32

import (
	"strings"
	"testing"
)

// The merge tail of core_list_mergesort: the hot path jumps to a two-test block.
func TestDupJumpTail(t *testing.T) {
	in := []string{
		"\t.type f,@function",
		"f:",
		".Lf_L35:",
		"\tmv s5, s4",
		"\tbge zero, s1, .Lf_L16",
		"\tj .Lf_L24",
		".Lf_L16:",
		"\tret",
		".Lf_L24:",
		"\tbeqz s3, .Lf_L28",
		".Lf_L25:",
		"\tbnez s0, .Lf_L30",
		".Lf_L28:",
		"\tret",
		".Lf_L30:",
		"\tret",
		"\t.size f, .-f",
	}
	out := strings.Join(rv32DupJumpTail(in), "\n")
	if strings.Contains(out, "\tj .Lf_L24") {
		t.Fatalf("hot jump kept:\n%s", out)
	}
	if !strings.Contains(out, "bge zero, s1, .Lf_L16\n\tbeqz s3, .Lf_L28\n\tbnez s0, .Lf_L30\n\tj .Lf_L28") {
		t.Fatalf("tests not copied into the jump site:\n%s", out)
	}
}

// A block that starts with real work is not a test prefix.
func TestDupJumpTailNoPrefix(t *testing.T) {
	in := []string{
		"\t.type f,@function",
		"f:",
		"\tj .Lf_L24",
		".Lf_L24:",
		"\tlw a0, 0(s0)",
		"\tbnez s0, .Lf_L30",
		".Lf_L28:",
		"\tret",
		".Lf_L30:",
		"\tret",
		"\t.size f, .-f",
	}
	out := strings.Join(rv32DupJumpTail(in), "\n")
	if !strings.Contains(out, "\tj .Lf_L24") {
		t.Fatalf("copied a block with work in it:\n%s", out)
	}
}
