package native32

import (
	"strings"
	"testing"
)

// The mergesort compare sets up its call through a scratch copy; the jalr can
// name the saved register directly.
func TestFoldCallArgs(t *testing.T) {
	src := []string{
		"\tlw a0, 4(s2)",
		"\tlw a5, 4(s0)",
		"\tmv a1, a5",
		"\tmv a2, s11",
		"\tmv t2, s10",
		"\tjalr ra, t2, 0",
		"\tblt zero, a0, .L33",
	}
	out := rv32FoldCallArgs(src)
	want := []string{
		"\tlw a0, 4(s2)",
		"\tlw a5, 4(s0)",
		"\tmv a1, a5",
		"\tmv a2, s11",
		"\tjalr ra, s10, 0",
		"\tblt zero, a0, .L33",
	}
	if strings.Join(out, "\n") != strings.Join(want, "\n") {
		t.Fatalf("got:\n%s", strings.Join(out, "\n"))
	}
}

// The scratch register is read again after the call, so the copy is the only
// form that keeps the value reachable.
func TestFoldCallArgsKeepsLiveCopy(t *testing.T) {
	src := []string{
		"\tmv t2, s10",
		"\tjalr ra, t2, 0",
		"\tmv a0, t2",
	}
	if out := rv32FoldCallArgs(src); len(out) != len(src) {
		t.Fatalf("folded a live copy: %q", out)
	}
}

// A saved-register target is not a call at all; leave it alone.
func TestFoldCallArgsLeavesSavedTarget(t *testing.T) {
	src := []string{
		"\tmv s5, s10",
		"\tjalr ra, s5, 0",
	}
	if out := rv32FoldCallArgs(src); len(out) != len(src) {
		t.Fatalf("folded a saved target: %q", out)
	}
}
