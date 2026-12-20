package native32

import (
	"reflect"
	"strings"
	"testing"
)

func TestFuseSetcc(t *testing.T) {
	in := []string{
		"f:",
		"\txori a4, s2, 0",
		"\tsnez a4, a4",
		"\tbeqz a4, L",
		"\tslt a4, a0, a1",
		"\txori a4, a4, 1",
		"\tbeqz a4, L",
		"\tslt a4, a0, a1",
		"\tbeqz a4, L",
		"\txori a4, a0, 1",
		"\tbnez a4, L",
		"\tret",
	}
	want := []string{
		"f:",
		"\tbeqz s2, L",
		"\tblt a0, a1, L",
		"\tbge a0, a1, L",
		"\tbeqz a0, L",
		"\tret",
	}
	if got := rv32FuseSetcc(in); !reflect.DeepEqual(got, want) {
		t.Fatalf("rv32FuseSetcc:\n got %q\nwant %q", got, want)
	}
}

func TestFoldImmediatesKeepsXorByOneAsEquality(t *testing.T) {
	// `x == 1` lowers to li 1; xor x; seqz; branch. Folding xor-by-1 into
	// xori would let the later boolean-NOT peephole reinterpret `x ^ 1` as
	// `!x` for an arbitrary integer x, turning the branch into `x != 0`.
	in := []string{
		"\tli a5, 1",
		"\txor a4, a4, a5",
		"\tseqz a4, a4",
		"\tbeqz a4, L",
	}
	folded := rv32FoldImmediates(in)
	if strings.Contains(strings.Join(folded, "\n"), "xori") {
		t.Fatalf("xor by 1 folded into xori: %q", folded)
	}
	fused := rv32FuseSetcc(folded)
	got := strings.Join(fused, "\n")
	if !strings.Contains(got, "\tbne a4, a5, L") {
		t.Fatalf("x == 1 branch lost its operand comparison:\n%s", got)
	}
	if strings.Contains(got, "beqz a4") || strings.Contains(got, "bnez a4") {
		t.Fatalf("x == 1 branch became a nonzero test:\n%s", got)
	}
}
