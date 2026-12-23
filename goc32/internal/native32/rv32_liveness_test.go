package native32

import "testing"

func liveRegs(live []uint32, i int, regs ...string) []bool {
	out := make([]bool, len(regs))
	for k, r := range regs {
		out[k] = !rv32RegDeadAt(live, i, r)
	}
	return out
}

// A value redefined after a branch target is dead before that target: the
// textual scan the older peephole passes use stops at the label and would call
// it live.
func TestLiveAfterCrossesLabel(t *testing.T) {
	lines := []string{
		"f:",
		"\tli t0, 1",
		"\taddi a0, a0, 1",
		".L2:",
		"\tli t0, 2",
		"\tadd a0, a0, t0",
		"\tret",
	}
	live := rv32LiveAfter(lines)
	got := liveRegs(live, 1, "t0")
	if got[0] {
		t.Fatalf("t0 still live after li t0, 1 although it is redefined at .L2")
	}
	got = liveRegs(live, 4, "t0")
	if !got[0] {
		t.Fatalf("t0 not live after li t0, 2, it is read by the add")
	}
}

// A value carried around a loop is live across the back edge.
func TestLiveAfterLoopCarry(t *testing.T) {
	lines := []string{
		"f:",
		"\tli t0, 0",
		".L1:",
		"\taddi t0, t0, 1",
		"\tblt t0, a0, .L1",
		"\tret",
	}
	live := rv32LiveAfter(lines)
	if got := liveRegs(live, 1, "t0"); !got[0] {
		t.Fatalf("loop counter not live after its definition")
	}
	if got := liveRegs(live, 3, "t0"); !got[0] {
		t.Fatalf("loop counter not live after its update")
	}
}

// The memory base register is an operand of the load, not just the
// destination.
func TestLiveAfterSeesMemoryBase(t *testing.T) {
	lines := []string{
		"f:",
		"\tli a0, 0",
		".L1:",
		"\tlw a1, 0(a0)",
		"\tret",
	}
	live := rv32LiveAfter(lines)
	if got := liveRegs(live, 1, "a0"); !got[0] {
		t.Fatalf("base register of lw not seen as used")
	}
}
