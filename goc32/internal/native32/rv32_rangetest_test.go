package native32

import (
	"strings"
	"testing"
)

// The state machine of rv32_statethread_test.go, after threading: case 4 tests
// '.' first and the digit range second, with the '.' body in between.
func TestPromoteRangeTests(t *testing.T) {
	lines := strings.Split(stateThreadSrc, "\n")
	out := rv32PromoteRangeTests(lines)
	got := strings.Join(out, "\n")
	if got == strings.Join(lines, "\n") {
		t.Fatal("no rewrite")
	}
	// The digit range now runs before the equality test and jumps straight into
	// the threaded body.
	block := blockOf(out, ".Lc4:")
	want := []string{
		".Lc4:",
		"\taddi a4, s0, -48",
		"\tbgeu t0, a4, .Lq",
		"\txori a4, s0, 46",
		"\tbnez a4, .Lc4b",
	}
	for i, w := range want {
		if i >= len(block) || block[i] != w {
			t.Fatalf("promoted block line %d = %q, want %q\n%s", i, block[i], w, strings.Join(block, "\n"))
		}
	}
	// The original pair stays behind for the non-digit path, and the equality
	// body is untouched.
	if !strings.Contains(got, ".Lc4b:\n\taddi a4, s0, -48\n\tbgeu t0, a4, .Lq\n") {
		t.Errorf("range block lost:\n%s", got)
	}
	if strings.Count(got, "\taddi a4, s0, -48\n") != 3 {
		t.Errorf("expected one copied pair, got:\n%s", got)
	}
}

// A range block with a second entry cannot be promoted: the copy would claim a
// path that also has to reach the original.
func TestPromoteRangeTestsNeedsSingleEntry(t *testing.T) {
	src := strings.Replace(stateThreadSrc, "\tli a2, 1\n\tj .Lq\n.Lc5:", "\tbeqz s0, .Lc4b\n\tli a2, 1\n\tj .Lq\n.Lc5:", 1)
	lines := strings.Split(src, "\n")
	out := rv32PromoteRangeTests(lines)
	if strings.Join(out, "\n") != strings.Join(lines, "\n") {
		t.Fatalf("promoted a block with two entries:\n%s", strings.Join(out, "\n"))
	}
}
