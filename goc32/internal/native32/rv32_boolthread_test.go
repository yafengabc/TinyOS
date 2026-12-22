package native32

import "testing"

// The flag of an if/else diamond is resolved at each arm, so the two `li` and
// the branch on the flag go away.
func TestThreadBoolBranches(t *testing.T) {
	in := []string{
		"crcu8:",
		"\tbne s4, t1, .L7",
		".L5:",
		"\txor s0, s0, t2",
		"\tli s3, 1",
		"\tj .L6",
		"\t.balign 4",
		".L7:",
		"\tli s3, 0",
		"\t.balign 4",
		".L6:",
		"\tsrli s0, s0, 1",
		"\tbeqz s3, .L10",
		".L8:",
		"\tor s0, s0, t4",
		"\tj .L3",
		"\t.balign 4",
		".L10:",
		"\tand s0, s0, t3",
		"\t.balign 4",
		".L3:",
		"\tret",
	}
	out := rv32ThreadBoolBranches(in)
	want := []string{
		"crcu8:",
		"\tbne s4, t1, .L7",
		".L5:",
		"\txor s0, s0, t2",
		"\tsrli s0, s0, 1",
		"\tj .L8",
		"\t.balign 4",
		".L7:",
		"\tsrli s0, s0, 1",
		"\tj .L10",
		"\t.balign 4",
		".L6:",
		".L8:",
		"\tor s0, s0, t4",
		"\tj .L3",
		"\t.balign 4",
		".L10:",
		"\tand s0, s0, t3",
		"\t.balign 4",
		".L3:",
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

// The flag is still read after the branch, so it has to keep its value and the
// diamond stays.
func TestThreadBoolBranchesKeepsLiveFlag(t *testing.T) {
	in := []string{
		"f:",
		"\tbne s4, t1, .L7",
		".L5:",
		"\tli s3, 1",
		"\tj .L6",
		".L7:",
		"\tli s3, 0",
		".L6:",
		"\tbeqz s3, .L10",
		".L8:",
		"\tadd a0, s3, s0",
		"\tret",
		".L10:",
		"\tret",
	}
	out := rv32ThreadBoolBranches(in)
	for _, l := range out {
		if l == "\tbeqz s3, .L10" {
			return
		}
	}
	t.Fatalf("branch removed although the flag is still read: %v", out)
}

// The merged block clobbers the flag before branching on it, so nothing matches.
func TestThreadBoolBranchesKeepsClobberedFlag(t *testing.T) {
	in := []string{
		"f:",
		"\tbne s4, t1, .L7",
		".L5:",
		"\tli s3, 1",
		"\tj .L6",
		".L7:",
		"\tli s3, 0",
		".L6:",
		"\tli s3, 0",
		"\tbeqz s3, .L10",
		".L8:",
		"\tret",
		".L10:",
		"\tret",
	}
	out := rv32ThreadBoolBranches(in)
	if len(out) != len(in) {
		t.Fatalf("shape accepted although the flag is rewritten: %v", out)
	}
}

// A second reference to the merge label means another path reaches the branch
// with a value this shape knows nothing about.
func TestThreadBoolBranchesKeepsSharedMerge(t *testing.T) {
	in := []string{
		"f:",
		"\tbne s4, t1, .L7",
		".L5:",
		"\tli s3, 1",
		"\tj .L6",
		".L7:",
		"\tli s3, 0",
		".L6:",
		"\tbeqz s3, .L10",
		".L8:",
		"\tret",
		".L10:",
		"\tret",
		".L20:",
		"\tj .L6",
	}
	out := rv32ThreadBoolBranches(in)
	if len(out) != len(in) {
		t.Fatalf("shape accepted although the merge has two references: %v", out)
	}
}
