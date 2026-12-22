package native32

import (
	"strings"
	"testing"
)

// `andi a4, s3, 7` immediately overwritten by `srli a4, s3, 3` is what the fold
// passes leave behind in calc_func.
func TestDropDeadAlu(t *testing.T) {
	src := []string{
		"\tandi a4, s3, 7",
		"\tsrli a4, s3, 3",
		"\tandi s1, a4, 15",
	}
	out := rv32DropDeadAlu(src)
	want := "\tsrli a4, s3, 3\n\tandi s1, a4, 15"
	if strings.Join(out, "\n") != want {
		t.Fatalf("got:\n%s", strings.Join(out, "\n"))
	}
}

func TestDropDeadAluKeepsLiveOp(t *testing.T) {
	src := []string{
		"\taddi a4, a4, 4",
		"\tlw a0, 0(a4)",
	}
	if out := rv32DropDeadAlu(src); len(out) != len(src) {
		t.Fatalf("dropped a live op: %q", out)
	}
}

// The frame release in front of `ret` is the case that hung the board: sp is
// live out of the return whatever the text says, so a write to it is never dead.
func TestDropDeadAluKeepsFrameRelease(t *testing.T) {
	src := []string{
		"\taddi sp, sp, 80",
		"\tret",
	}
	if out := rv32DropDeadAlu(src); len(out) != len(src) {
		t.Fatalf("dropped the frame release: %q", out)
	}
}

// Same for the return address, which `ret` reads implicitly.
func TestDropDeadAluKeepsReturnAddress(t *testing.T) {
	src := []string{
		"\tmv ra, t0",
		"\tret",
	}
	if out := rv32DropDeadAlu(src); len(out) != len(src) {
		t.Fatalf("dropped the return address: %q", out)
	}
}

// An op that reads its own destination can still go: only the updated value has
// to be dead.  This is `addi a4, a4, 4` right before `lh a4, 0(a0)`.
func TestDropDeadAluDropsSelfReadingOpWithDeadResult(t *testing.T) {
	src := []string{
		"\tlw a4, 0(s3)",
		"\taddi a4, a4, 4",
		"\tlh a4, 0(a0)",
	}
	out := rv32DropDeadAlu(src)
	want := "\tlw a4, 0(s3)\n\tlh a4, 0(a0)"
	if strings.Join(out, "\n") != want {
		t.Fatalf("got:\n%s", strings.Join(out, "\n"))
	}
}

// A branch may land on the label from anywhere, so the search ends there.
func TestDropDeadAluStopsAtLabel(t *testing.T) {
	src := []string{
		"\tandi a4, s3, 7",
		".L3:",
		"\tandi a4, s3, 15",
	}
	if out := rv32DropDeadAlu(src); len(out) != len(src) {
		t.Fatalf("dropped an op a branch can reach: %q", out)
	}
}
