package native32

import (
	"strings"
	"testing"
)

func TestRV32FoldNeg(t *testing.T) {
	in := []string{"\tli a4, 0", "\tsub a4, a4, a0"}
	got := rv32FoldNeg(in)
	want := []string{"\tsub a4, zero, a0"}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("got %q want %q", got, want)
	}
}

func TestRV32FoldNegSkipsSelfSource(t *testing.T) {
	in := []string{"\tli a4, 0", "\tsub a4, a4, a4"}
	if got := rv32FoldNeg(in); strings.Join(got, "\n") != strings.Join(in, "\n") {
		t.Fatalf("self source rewritten: %q", got)
	}
}

func TestRV32FoldNegSkipsComment(t *testing.T) {
	in := []string{"\tli a4, 0", "\tsub a4, a4, a0 # keep"}
	if got := rv32FoldNeg(in); strings.Join(got, "\n") != strings.Join(in, "\n") {
		t.Fatalf("commented instruction rewritten: %q", got)
	}
}
