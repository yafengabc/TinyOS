package native32

import (
	"strings"
	"testing"
)

// The mergesort comparison site: the first operand is spilled, the register is
// reused for the second operand, and the spill comes back into another register.
func TestForwardLoadIntoDest(t *testing.T) {
	src := []string{
		"\tlw a5, 4(s2)",
		"\tsw a5, 0(sp) # goc32pool",
		"\tlw a5, 4(s0)",
		"\tlw a0, 0(sp)",
		"\tmv a1, a5",
	}
	out := rv32ForwardPoolLoads(src)
	want := []string{
		"\tlw a0, 4(s2)",
		"\tlw a5, 4(s0)",
		"\tmv a1, a5",
	}
	if strings.Join(out, "\n") != strings.Join(want, "\n") {
		t.Fatalf("got:\n%s", strings.Join(out, "\n"))
	}
}

// With the destination touched in between (and the producer's register reused),
// neither fold may fire: the reload is not redundant.
func TestForwardLoadIntoDestNeedsUntouchedDest(t *testing.T) {
	src := []string{
		"\tlw a5, 4(s2)",
		"\tsw a5, 0(sp) # goc32pool",
		"\tlw a5, 4(s0)",
		"\tandi a0, a0, 7",
		"\tlw a0, 0(sp)",
	}
	if out := rv32ForwardPoolLoads(src); len(out) != len(src) {
		t.Fatalf("rewrote with a live destination: %q", out)
	}
}

// The same slot read back into the register that still holds the value, with a
// producer that is not a load: the reload becomes a move.
func TestForwardPoolLoadSameReg(t *testing.T) {
	src := []string{
		"\tandi a5, s1, 15",
		"\tsw a5, 0(sp) # goc32pool",
		"\taddi a1, a1, 1",
		"\tlw a0, 0(sp)",
		"\tret",
	}
	out := rv32ForwardPoolLoads(src)
	want := []string{
		"\tandi a5, s1, 15",
		"\taddi a1, a1, 1",
		"\tmv a0, a5",
		"\tret",
	}
	if strings.Join(out, "\n") != strings.Join(want, "\n") {
		t.Fatalf("got:\n%s", strings.Join(out, "\n"))
	}
}

// A load whose value is spilled only to reach a different register: load it into
// that register from the start.
func TestForwardLoadIntoDestSkipsTheSpill(t *testing.T) {
	src := []string{
		"\tlw a5, 4(s2)",
		"\tsw a5, 0(sp) # goc32pool",
		"\taddi a1, a1, 1",
		"\tlw a0, 0(sp)",
		"\tret",
	}
	out := rv32ForwardPoolLoads(src)
	want := []string{
		"\tlw a0, 4(s2)",
		"\taddi a1, a1, 1",
		"\tret",
	}
	if strings.Join(out, "\n") != strings.Join(want, "\n") {
		t.Fatalf("got:\n%s", strings.Join(out, "\n"))
	}
}

func TestUseZeroReg(t *testing.T) {
	cases := [][2]string{
		{"\tli a5, 0\n\tblt a5, s1, .L3", "\tblt zero, s1, .L3"},
		{"\tli a5, 0\n\tbge a5, s3, .L3", "\tbge zero, s3, .L3"},
		{"\tli a5, 0\n\tblt s1, a5, .L3", "\tblt s1, zero, .L3"},
		{"\tli a5, 0\n\tbeq a4, a5, .L3", "\tbeqz a4, .L3"},
		{"\tli a5, 0\n\tbne a5, a4, .L3", "\tbnez a4, .L3"},
	}
	for _, c := range cases {
		out := rv32UseZeroReg(strings.Split(c[0], "\n"))
		if strings.Join(out, "\n") != c[1] {
			t.Fatalf("%q -> %q, want %q", c[0], strings.Join(out, "\n"), c[1])
		}
	}
}

// A `li r, 0` that feeds something other than a branch has to stay.
func TestUseZeroRegLeavesOthers(t *testing.T) {
	src := []string{"\tli a5, 0", "\taddi a0, a5, 4"}
	if out := rv32UseZeroReg(src); len(out) != len(src) {
		t.Fatalf("rewrote a non-branch: %q", out)
	}
}
