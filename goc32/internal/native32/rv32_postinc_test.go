package native32

import (
	"strings"
	"testing"
)

func TestRV32FoldPostInc(t *testing.T) {
	in := []string{
		"f:",
		"\taddi a4, a6, 1",
		"\tmv a5, a6",
		"\tmv a6, a4",
		"\tli a4, 45",
		"\tret",
	}
	got := strings.Join(rv32FoldPostInc(in), "\n")
	want := "f:\n\tmv a5, a6\n\taddi a6, a6, 1\n\tli a4, 45\n\tret"
	if got != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestRV32FoldPostIncKeepsLiveTmp(t *testing.T) {
	in := []string{
		"f:",
		"\taddi a4, a6, 1",
		"\tmv a5, a6",
		"\tmv a6, a4",
		"\tadd a0, a0, a4",
		"\tret",
	}
	if got := rv32FoldPostInc(in); strings.Join(got, "\n") != strings.Join(in, "\n") {
		t.Fatalf("live tmp rewritten:\n%s", strings.Join(got, "\n"))
	}
}
