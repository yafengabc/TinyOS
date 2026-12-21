package native32

import "testing"

// A copy that only feeds the next conditional branch goes away and the branch
// reads the register that already holds the value.
func TestFoldBranchCopies(t *testing.T) {
	in := []string{
		"\tandi s4, a4, 255",
		"\tmv a4, s4",
		"\tbne a4, t1, .L5",
		".L6:",
		"\tret",
	}
	out := rv32FoldBranchCopies(in)
	want := []string{
		"\tandi s4, a4, 255",
		"\tbne s4, t1, .L5",
		".L6:",
		"\tret",
	}
	if len(out) != len(want) {
		t.Fatalf("got %v", out)
	}
	for i := range want {
		if out[i] != want[i] {
			t.Fatalf("line %d: got %q want %q", i, out[i], want[i])
		}
	}
}

// The copy stays when the register is read again on the fall-through path: the
// fold would leave it holding the old value.
func TestFoldBranchCopiesKeepsLiveDest(t *testing.T) {
	in := []string{
		"\tmv a4, s4",
		"\tbne a4, t1, .L5",
		"\tadd a0, a4, s0",
		"\tret",
	}
	out := rv32FoldBranchCopies(in)
	if len(out) != len(in) || out[0] != in[0] {
		t.Fatalf("copy folded although its destination is still read: %v", out)
	}
}

// A saved register is live across the branch target, so its copy is not a
// block-local temporary and must stay.
func TestFoldBranchCopiesKeepsSavedDest(t *testing.T) {
	in := []string{
		"\tmv s3, a4",
		"\tbne s3, t1, .L5",
		"\tret",
	}
	out := rv32FoldBranchCopies(in)
	if len(out) != len(in) {
		t.Fatalf("saved register copy folded: %v", out)
	}
}

// Two masks in a row collapse into the intersection.
func TestFoldAndiChains(t *testing.T) {
	in := []string{
		"\tandi a4, s0, 255",
		"\tandi a0, a4, 1",
		"\tret",
	}
	out := rv32FoldAndiChains(in)
	if len(out) != 2 || out[0] != "\tandi a0, s0, 1" || out[1] != "\tret" {
		t.Fatalf("got %v", out)
	}
}

// The first mask stays when its result is read elsewhere.
func TestFoldAndiChainsKeepsLiveDest(t *testing.T) {
	in := []string{
		"\tandi a4, s0, 255",
		"\tandi a0, a4, 1",
		"\tadd a1, a4, s1",
		"\tret",
	}
	out := rv32FoldAndiChains(in)
	if len(out) != len(in) {
		t.Fatalf("chain folded although the interim value is read: %v", out)
	}
}

// A mask that does not fit the immediate field is left alone.
func TestFoldAndiChainsWideMask(t *testing.T) {
	in := []string{
		"\tandi a4, s0, -1",
		"\tandi a0, a4, 4095",
		"\tret",
	}
	out := rv32FoldAndiChains(in)
	if len(out) != len(in) {
		t.Fatalf("unencodable mask folded: %v", out)
	}
}

// A save/reload pair whose destination was never overwritten in between is
// pure waste: both instructions go.
func TestRematDropsUselessSave(t *testing.T) {
	in := []string{
		"\tandi a4, s1, 1",
		"\tsw a4, 0(sp)",
		"\tandi a0, s0, 1",
		"\tlw a4, 0(sp)",
		"\txor a4, a4, a0",
	}
	out := rv32RematSpillLoads(in)
	want := []string{
		"\tandi a4, s1, 1",
		"\tandi a0, s0, 1",
		"\txor a4, a4, a0",
	}
	if len(out) != len(want) {
		t.Fatalf("got %q", out)
	}
	for i := range want {
		if out[i] != want[i] {
			t.Fatalf("line %d: got %q want %q", i, out[i], want[i])
		}
	}
}

// When the register is reused before the reload, the value is recomputed
// instead of read back from the frame.
func TestRematRecomputesClobberedValue(t *testing.T) {
	in := []string{
		"\tandi a4, s1, 1",
		"\tsw a4, 0(sp)",
		"\tandi a4, s0, 1",
		"\tadd a0, a4, s2",
		"\tlw a4, 0(sp)",
	}
	out := rv32RematSpillLoads(in)
	want := []string{
		"\tandi a4, s1, 1",
		"\tandi a4, s0, 1",
		"\tadd a0, a4, s2",
		"\tandi a4, s1, 1",
	}
	if len(out) != len(want) {
		t.Fatalf("got %q", out)
	}
	for i := range want {
		if out[i] != want[i] {
			t.Fatalf("line %d: got %q want %q", i, out[i], want[i])
		}
	}
}

// A call in between may reuse the frame slot for its own arguments, so the
// store stays.
func TestRematKeepsStoreAcrossCall(t *testing.T) {
	in := []string{
		"\tandi a4, s1, 1",
		"\tsw a4, 0(sp)",
		"\tcall foo",
		"\tlw a4, 0(sp)",
	}
	if out := rv32RematSpillLoads(in); len(out) != len(in) {
		t.Fatalf("store folded across a call: %q", out)
	}
}

// An address that reaches the slot makes the store observable.
func TestRematKeepsStoreWithEscapingAddress(t *testing.T) {
	in := []string{
		"\tandi a4, s1, 1",
		"\tsw a4, 0(sp)",
		"\taddi a0, sp, 0",
		"\tlw a4, 0(sp)",
	}
	if out := rv32RematSpillLoads(in); len(out) != len(in) {
		t.Fatalf("store folded although its address escapes: %q", out)
	}
}
