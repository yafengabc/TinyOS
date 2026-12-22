package native32

import "testing"

// The temporary of a shift dies in the copy right after it, so the shift can
// write the copy's register directly.
func TestCoalesceCopiesIntoProducer(t *testing.T) {
	in := []string{
		"f:",
		"\tsrli a2, s1, 1",
		"\tmv s1, a2",
		"\tret",
	}
	out := rv32CoalesceCopies(in)
	want := []string{"f:", "\tsrli s1, s1, 1", "\tret"}
	if len(out) != len(want) {
		t.Fatalf("got %v", out)
	}
	for i := range want {
		if out[i] != want[i] {
			t.Fatalf("line %d: got %q want %q", i, out[i], want[i])
		}
	}
}

// The source is still read after the copy, so it has to keep its value.
func TestCoalesceCopiesKeepsLiveSource(t *testing.T) {
	in := []string{
		"f:",
		"\tsrli a2, s1, 1",
		"\tmv s1, a2",
		"\tadd a0, a2, s1",
		"\tret",
	}
	out := rv32CoalesceCopies(in)
	for _, l := range out {
		if l == "\tmv s1, a2" {
			return
		}
	}
	t.Fatalf("coalesced although the source is still read: %v", out)
}

// The copy's destination is also an operand of the producer: the value it held
// is read before the write, so the rewrite is still correct and expected.
func TestCoalesceCopiesSelfOperand(t *testing.T) {
	in := []string{
		"f:",
		"\taddi a2, a2, 1",
		"\tmv s2, a2",
		"\tret",
	}
	out := rv32CoalesceCopies(in)
	if len(out) != 3 || out[0] != "f:" || out[1] != "\taddi s2, a2, 1" {
		t.Fatalf("got %v", out)
	}
}

// A copy without a blank line before it, for the multi-pair tests below.
//
// A call between the producer and the copy means the copy may be reading the
// return value, not the producer's result.  Folding this one turned
// `addi a0, sp, 84` + `call f` + `mv s2, a0` into `addi s2, sp, 84`, which
// miscompiled core_state on the board.
func TestCoalesceCopiesStopsAtCall(t *testing.T) {
	in := []string{
		"f:",
		"\taddi a0, sp, 84",
		"\taddi a1, sp, 48",
		"\tcall core_state_transition",
		"\tmv s2, a0",
		"\tret",
	}
	out := rv32CoalesceCopies(in)
	if len(out) != len(in) {
		t.Fatalf("folded across a call: %v", out)
	}
}

// A load may produce the value: the instruction keeps its position and only
// takes the copy's register, which is what a call's argument setup wants.
func TestCoalesceCopiesFromLoad(t *testing.T) {
	in := []string{
		"f:",
		"\tlw s11, 24(s2)",
		"\taddi a2, s2, 8",
		"\tlw s10, 12(a2)",
		"\tmv a0, s11",
		"\tcall g",
		"\tret",
	}
	out := rv32CoalesceCopies(in)
	want := []string{"f:", "\tlw a0, 24(s2)", "\taddi a2, s2, 8", "\tlw s10, 12(a2)", "\tcall g", "\tret"}
	if len(out) != len(want) {
		t.Fatalf("got %v", out)
	}
	for i := range want {
		if out[i] != want[i] {
			t.Fatalf("line %d: got %q want %q", i, out[i], want[i])
		}
	}
}

// Six argument copies in one setup: each fold skips over the lines it keeps, so
// every pair needs its own pass.
func TestCoalesceCopiesAllArguments(t *testing.T) {
	in := []string{
		"f:",
		"\tlw s11, 24(s2)",
		"\tlw s10, 12(s2)",
		"\tlhu s9, 0(s2)",
		"\tmv a0, s11",
		"\tmv a1, s10",
		"\tmv a2, s9",
		"\tcall g",
		"\tret",
	}
	out := rv32CoalesceCopies(in)
	want := []string{"f:", "\tlw a0, 24(s2)", "\tlw a1, 12(s2)", "\tlhu a2, 0(s2)", "\tcall g", "\tret"}
	if len(out) != len(want) {
		t.Fatalf("got %v", out)
	}
	for i := range want {
		if out[i] != want[i] {
			t.Fatalf("line %d: got %q want %q", i, out[i], want[i])
		}
	}
}

// A save and restore with no other reference: the register is dead, both go.
func TestDropUnusedSaves(t *testing.T) {
	in := []string{
		"f:",
		"\taddi sp, sp, -32",
		"\tsw s0, 28(sp)",
		"\tsw s3, 24(sp)",
		"\taddi s0, s0, 1",
		"\taddi sp, sp, 32",
		"\tlw s0, 28(sp)",
		"\tlw s3, 24(sp)",
		"\tret",
	}
	out := rv32DropUnusedSaves(in)
	keptLive := false
	for _, l := range out {
		if l == "\tsw s3, 24(sp)" || l == "\tlw s3, 24(sp)" {
			t.Fatalf("kept an unused save: %v", out)
		}
		if l == "\tsw s0, 28(sp)" {
			keptLive = true
		}
	}
	if !keptLive {
		t.Fatalf("dropped a live save: %v", out)
	}
}

// (x & 1) ^ (y & 1) is (x ^ y) & 1, which drops one instruction.
func TestFoldBitXor(t *testing.T) {
	in := []string{
		"f:",
		"\tandi a4, s1, 1",
		"\tandi a0, s0, 1",
		"\txor s4, a4, a0",
		"\tret",
	}
	out := rv32FoldBitXor(in)
	want := []string{"f:", "\txor s4, s1, s0", "\tandi s4, s4, 1", "\tret"}
	if len(out) != len(want) {
		t.Fatalf("got %v", out)
	}
	for i := range want {
		if out[i] != want[i] {
			t.Fatalf("line %d: got %q want %q", i, out[i], want[i])
		}
	}
}

// One of the masked operands is read again after the xor.
func TestFoldBitXorKeepsLiveMask(t *testing.T) {
	in := []string{
		"f:",
		"\tandi a4, s1, 1",
		"\tandi a0, s0, 1",
		"\txor s4, a4, a0",
		"\tadd a0, a4, s2",
		"\tret",
	}
	out := rv32FoldBitXor(in)
	if len(out) != len(in) {
		t.Fatalf("folded although a masked value is still read: %v", out)
	}
}

// A mask other than 1 does not distribute over the xor the same way.
func TestFoldBitXorKeepsOtherMasks(t *testing.T) {
	in := []string{
		"f:",
		"\tandi a4, s1, 255",
		"\tandi a0, s0, 255",
		"\txor s4, a4, a0",
		"\tret",
	}
	out := rv32FoldBitXor(in)
	if len(out) != len(in) {
		t.Fatalf("folded a mask other than 1: %v", out)
	}
}
