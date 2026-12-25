package native32

import (
	"strings"
	"testing"
)

// The mergesort advance: `p != NULL` compared against 1.
func TestFoldBoolCompare(t *testing.T) {
	src := []string{
		"\tlw s0, 0(s0)",
		"\tsnez a4, s0",
		"\tli a5, 1",
		"\tbne a4, a5, .Lcore_list_mergesort_L10",
		"\taddi s1, s1, 1",
	}
	out := rv32FoldBoolCompare(src)
	want := "\tlw s0, 0(s0)\n\tbeqz s0, .Lcore_list_mergesort_L10\n\taddi s1, s1, 1"
	if strings.Join(out, "\n") != want {
		t.Fatalf("got:\n%s", strings.Join(out, "\n"))
	}
}

func TestFoldBoolCompareAllForms(t *testing.T) {
	cases := []struct{ set, lit, br, want string }{
		{"snez a4, s0", "1", "bne a4, a5, L", "beqz s0, L"},
		{"snez a4, s0", "1", "beq a4, a5, L", "bnez s0, L"},
		{"snez a4, s0", "0", "bne a4, a5, L", "bnez s0, L"},
		{"snez a4, s0", "0", "beq a4, a5, L", "beqz s0, L"},
		{"seqz a4, s0", "1", "bne a4, a5, L", "bnez s0, L"},
		{"seqz a4, s0", "1", "beq a4, a5, L", "beqz s0, L"},
		{"seqz a4, s0", "0", "bne a4, a5, L", "beqz s0, L"},
		{"seqz a4, s0", "0", "beq a4, a5, L", "bnez s0, L"},
	}
	for _, c := range cases {
		src := []string{"\t" + c.set, "\tli a5, " + c.lit, "\t" + c.br}
		out := rv32FoldBoolCompare(src)
		if len(out) != 1 || strings.TrimSpace(out[0]) != c.want {
			t.Fatalf("%s / li %s / %s -> %q, want %q", c.set, c.lit, c.br, out, c.want)
		}
	}
}

// In size mode a plain ALU write is a kill for the folded register.
func TestFoldBoolCompareSeesLaterDestOnlyOverwrite(t *testing.T) {
	src := []string{
		"\tsnez a4, s3",
		"\tli a5, 1",
		"\tbeq a4, a5, .L2",
		"L1:",
		"\tmul a5, s1, t2",
		"\tret",
	}
	out := rv32FoldBoolCompareSize(src)
	want := "bnez s3, .L2"
	if len(out) != 4 || strings.TrimSpace(out[0]) != want {
		t.Fatalf("got %q, want first %q", out, want)
	}
}

// A boolean that something else still reads has to keep its value.
func TestFoldBoolCompareKeepsLiveBoolean(t *testing.T) {
	src := []string{
		"\tsnez a4, s0",
		"\tli a5, 1",
		"\tbne a4, a5, .L3",
		".L3:",
		"\tsw a4, 0(s2)",
	}
	if out := rv32FoldBoolCompare(src); len(out) != len(src) {
		t.Fatalf("folded a live boolean: %q", out)
	}
}

func TestFoldBoolCompareNeedsSmallConstant(t *testing.T) {
	src := []string{
		"\tsnez a4, s0",
		"\tli a5, 2",
		"\tbne a4, a5, .L3",
	}
	if out := rv32FoldBoolCompare(src); len(out) != len(src) {
		t.Fatalf("folded a non-boolean constant: %q", out)
	}
}
