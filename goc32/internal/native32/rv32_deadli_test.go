package native32

import (
	"strings"
	"testing"
)

func TestDropDeadLi(t *testing.T) {
	src := []string{
		"\tandi a0, s3, 127",
		"\tli a5, 65535",
		"\tj .Lret_calc_func",
		".Lret_calc_func:",
		"\tlw ra, 64(sp)",
		"\tret",
	}
	out := rv32DropDeadLi(src)
	want := "\tandi a0, s3, 127\n\tj .Lret_calc_func\n.Lret_calc_func:\n\tlw ra, 64(sp)\n\tret"
	if strings.Join(out, "\n") != want {
		t.Fatalf("got:\n%s", strings.Join(out, "\n"))
	}
}

func TestDropDeadLiKeepsLiveConstant(t *testing.T) {
	src := []string{
		"\tli a5, 65535",
		"\tand a4, a4, a5",
	}
	if out := rv32DropDeadLi(src); len(out) != len(src) {
		t.Fatalf("dropped a live constant: %q", out)
	}
}

// A branch can land on the constant from elsewhere: leave it alone.
func TestDropDeadLiStopsAtLabel(t *testing.T) {
	src := []string{
		"\tli a5, 65535",
		".L3:",
		"\tret",
	}
	if out := rv32DropDeadLi(src); len(out) != len(src) {
		t.Fatalf("dropped a constant a label can land on: %q", out)
	}
}

func TestDropDeadLiThroughBranch(t *testing.T) {
	src := []string{
		"\tli a5, 7",
		"\tbeqz a0, .L9",
		"\taddi a5, a5, 1",
		"\tret",
	}
	if out := rv32DropDeadLi(src); len(out) != len(src) {
		t.Fatalf("dropped a constant that survives the branch: %q", out)
	}
}

// A jump to another function passes its arguments in a-registers: the constant
// in front of it is very much alive.
func TestDropDeadLiKeepsTailJumpArgument(t *testing.T) {
	src := []string{
		"mkdir:",
		"\tli a0, 57",
		"\tlw a1, 0(sp)",
		"\tj tos_sys1",
		"tos_sys1:",
		"\tec li",
	}
	if out := rv32DropDeadLi(src); len(out) != len(src) {
		t.Fatalf("dropped a tail-call argument: %q", out)
	}
}

func TestDropDeadLiFollowsJump(t *testing.T) {
	src := []string{
		"\tli a5, 65535",
		"\tj .Lret_f",
		".Lret_f:",
		"\tlw ra, 12(sp)",
		"\tret",
	}
	out := rv32DropDeadLi(src)
	want := "\tj .Lret_f\n.Lret_f:\n\tlw ra, 12(sp)\n\tret"
	if strings.Join(out, "\n") != want {
		t.Fatalf("got:\n%s", strings.Join(out, "\n"))
	}
}

// A `ret` is not a free pass either: a0 carries the result out.
func TestDropDeadLiKeepsReturnValue(t *testing.T) {
	src := []string{
		"\tli a0, 0",
		"\tret",
	}
	if out := rv32DropDeadLi(src); len(out) != len(src) {
		t.Fatalf("dropped a return value: %q", out)
	}
}
