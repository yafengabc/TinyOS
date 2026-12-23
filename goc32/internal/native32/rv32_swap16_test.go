package native32

import "testing"

// The sequence coremark emits for `x = (x & 0xff00) | (x >> 8)` on a 16-bit
// field, as seen in cmp_idx: five instructions become a byte load and a byte
// store.
func TestFoldHalfwordSwap(t *testing.T) {
	in := []string{
		"cmp_idx:",
		"\tlhu a4, 0(a3)",
		"\tsrli a1, a4, 8",
		"\tandi a4, a4, -256",
		"\tor a4, a4, a1",
		"\tsh a4, 0(a3)",
		"\tlh a5, 2(a3)",
		"\tlh a1, 2(a6)",
		"\tsub a0, a5, a1",
		"\tret",
	}
	out := rv32FoldHalfwordSwap(in)
	want := []string{
		"cmp_idx:",
		"\tlbu a4, 1(a3)",
		"\tsb a4, 0(a3)",
		"\tlh a5, 2(a3)",
		"\tlh a1, 2(a6)",
		"\tsub a0, a5, a1",
		"\tret",
	}
	if len(out) != len(want) {
		t.Fatalf("got %d lines, want %d: %v", len(out), len(want), out)
	}
	for i := range want {
		if out[i] != want[i] {
			t.Fatalf("line %d = %q, want %q", i, out[i], want[i])
		}
	}
}

// A later reader of the merged value sees `(hi << 8) | hi`, the byte left by
// the shortened sequence is just `hi`, so the fold must not happen.
func TestFoldHalfwordSwapKeepsLiveResult(t *testing.T) {
	in := []string{
		"cmp_idx:",
		"\tlhu a4, 0(a3)",
		"\tsrli a1, a4, 8",
		"\tandi a4, a4, -256",
		"\tor a4, a4, a1",
		"\tsh a4, 0(a3)",
		"\tadd a0, a4, a1",
		"\tret",
	}
	if out := rv32FoldHalfwordSwap(in); len(out) != len(in) {
		t.Fatalf("folded a live result: %v", out)
	}
}

// A reader of the loaded halfword on the fall-through path also blocks it.
func TestFoldHalfwordSwapKeepsLiveLoad(t *testing.T) {
	in := []string{
		"cmp_idx:",
		"\tlhu a4, 0(a3)",
		"\tsrli a1, a4, 8",
		"\tandi a4, a4, -256",
		"\tor a4, a4, a1",
		"\tsh a4, 0(a3)",
		"\tadd a0, a1, a1",
		"\tret",
	}
	if out := rv32FoldHalfwordSwap(in); len(out) != len(in) {
		t.Fatalf("folded with a live shift result: %v", out)
	}
}

// A byte-wide store is not the idiom: only `sh` back to the same halfword
// makes the two forms equal.
func TestFoldHalfwordSwapIgnoresOtherWidths(t *testing.T) {
	in := []string{
		"f:",
		"\tlhu a4, 0(a3)",
		"\tsrli a1, a4, 8",
		"\tandi a4, a4, -256",
		"\tor a4, a4, a1",
		"\tsw a4, 0(a3)",
		"\tret",
	}
	if out := rv32FoldHalfwordSwap(in); len(out) != len(in) {
		t.Fatalf("folded a word store: %v", out)
	}
}
