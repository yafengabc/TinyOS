package native32

import (
	"strings"
	"testing"
)

// core_list_mergesort's append step: the rare "out list still empty" arm sits
// between the store and the join.
func TestSinkColdArms(t *testing.T) {
	in := []string{
		"\t.type f,@function",
		"f:",
		".Lf_L23:",
		"\tbeqz s5, .Lf_L36",
		"\tsw s4, 0(s5)",
		"\tj .Lf_L35",
		"\t.balign 4",
		".Lf_L36:",
		"\tmv s9, s4",
		"\t.balign 4",
		".Lf_L35:",
		"\tmv s5, s4",
		"\tret",
		"\t.size f, .-f",
	}
	out := strings.Join(rv32SinkColdArms(in), "\n")
	if !strings.Contains(out, "beqz s5, .Lf_sink0") {
		t.Fatalf("branch not pointed at the sunk arm:\n%s", out)
	}
	if strings.Contains(out, "j .Lf_L35\n\t.balign 4\n.Lf_L36:") {
		t.Fatalf("hot path still jumps over the arm:\n%s", out)
	}
	// The store must now fall straight into the join.
	if !strings.Contains(out, "sw s4, 0(s5)\n\t.balign 4\n.Lf_L35:") {
		t.Fatalf("store does not fall through into the join:\n%s", out)
	}
	// The sunk arm keeps its work and gets back to the join.
	if !strings.Contains(out, ".Lf_sink0:\n\tmv s9, s4\n\tj .Lf_L35") {
		t.Fatalf("sunk arm malformed:\n%s", out)
	}
}

// A target with two predecessors is not a rare arm.
func TestSinkColdArmsSharedTarget(t *testing.T) {
	in := []string{
		"\t.type f,@function",
		"f:",
		"\tbeqz s5, .Lf_L36",
		"\tsw s4, 0(s5)",
		"\tj .Lf_L35",
		".Lf_L36:",
		"\tmv s9, s4",
		".Lf_L35:",
		"\tmv s5, s4",
		"\tret",
		"\tbeqz s5, .Lf_L36",
		"\tret",
		"\t.size f, .-f",
	}
	out := strings.Join(rv32SinkColdArms(in), "\n")
	if strings.Contains(out, "_sink0") {
		t.Fatalf("sank a shared arm:\n%s", out)
	}
}

// Without a terminator before .size the sink point would be reachable by
// fallthrough, so the pass must leave the function alone.
func TestSinkColdArmsNoTerminator(t *testing.T) {
	in := []string{
		"\t.type f,@function",
		"f:",
		"\tbeqz s5, .Lf_L36",
		"\tsw s4, 0(s5)",
		"\tj .Lf_L35",
		".Lf_L36:",
		"\tmv s9, s4",
		".Lf_L35:",
		"\tmv s5, s4",
		"\t.size f, .-f",
	}
	out := strings.Join(rv32SinkColdArms(in), "\n")
	if strings.Contains(out, "_sink0") {
		t.Fatalf("sank into a reachable spot:\n%s", out)
	}
}
