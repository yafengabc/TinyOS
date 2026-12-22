package native32

import (
	"strings"
	"testing"
)

// The mergesort walk: the run length sits in s6, is spilled once, and the loop
// reloads it only to compare against it.
func TestForwardLiveSpillIntoCompare(t *testing.T) {
	src := []string{
		"\tsw s6, 24(sp)",
		"\tli s7, 0",
		".L8:",
		"\tlw s0, 0(s0)",
		"\taddi s1, s1, 1",
		"\tbeqz s0, .L10",
		"\tlw a5, 24(sp)",
		"\taddi s7, s7, 1",
		"\tblt s7, a5, .L8",
		".L10:",
		"\tret",
	}
	out := rv32ForwardLiveSpills(src)
	want := []string{
		"\tli s7, 0",
		".L8:",
		"\tlw s0, 0(s0)",
		"\taddi s1, s1, 1",
		"\tbeqz s0, .L10",
		"\tmv a5, s6",
		"\taddi s7, s7, 1",
		"\tblt s7, a5, .L8",
		".L10:",
		"\tret",
	}
	if strings.Join(out, "\n") != strings.Join(want, "\n") {
		t.Fatalf("got:\n%s", strings.Join(out, "\n"))
	}
}

// When the reload feeds something with two uses, only the load becomes a move:
// the store still has to stay.
func TestForwardLiveSpillKeepsStoreForExtraUse(t *testing.T) {
	src := []string{
		"\tsw s6, 24(sp)",
		"\tlw a5, 24(sp)",
		"\tadd a0, a5, a5",
		"\tret",
	}
	out := rv32ForwardLiveSpills(src)
	want := []string{
		"\tmv a5, s6",
		"\tadd a0, a5, a5",
		"\tret",
	}
	if strings.Join(out, "\n") != strings.Join(want, "\n") {
		t.Fatalf("got:\n%s", strings.Join(out, "\n"))
	}
}

// A second store to the slot means one of the two writers may be the live one.
func TestForwardLiveSpillNeedsSingleStore(t *testing.T) {
	src := []string{
		"\tsw s6, 24(sp)",
		"\tsw s7, 24(sp)",
		"\tlw a5, 24(sp)",
		"\tblt s7, a5, .L8",
	}
	if out := rv32ForwardLiveSpills(src); len(out) != len(src) {
		t.Fatalf("rewrote a slot with two stores: %q", out)
	}
}

// The register is written between the store and the reload, so the slot is the
// only place that still holds the old value.
func TestForwardLiveSpillNeedsStableSource(t *testing.T) {
	src := []string{
		"\tsw s6, 24(sp)",
		"\tslli s6, s6, 1",
		"\taddi s7, s7, 1",
		"\tlw a5, 24(sp)",
		"\tblt s7, a5, .L8",
	}
	if out := rv32ForwardLiveSpills(src); len(out) != len(src) {
		t.Fatalf("rewrote past a write to the source: %q", out)
	}
}

// A jump from before the store into the window can reach the reload without
// having written the slot, so the store has to be assumed dead there.
func TestForwardLiveSpillNeedsDominatingStore(t *testing.T) {
	src := []string{
		"\tbeqz a0, .L8",
		"\tsw s6, 24(sp)",
		".L8:",
		"\taddi s7, s7, 1",
		"\tlw a5, 24(sp)",
		"\tblt s7, a5, .L8",
	}
	if out := rv32ForwardLiveSpills(src); len(out) != len(src) {
		t.Fatalf("rewrote a store that does not dominate the reload: %q", out)
	}
}

// The reload still has to become a move when the source is rewritten later: the
// move is the last point that sees the stored value.
func TestForwardLiveSpillAfterSourceRewrite(t *testing.T) {
	src := []string{
		"\tsw s6, 24(sp)",
		"\tlw a5, 24(sp)",
		"\taddi s6, s6, 1",
		"\tblt s7, a5, .L8",
	}
	out := rv32ForwardLiveSpills(src)
	want := []string{
		"\tmv a5, s6",
		"\taddi s6, s6, 1",
		"\tblt s7, a5, .L8",
	}
	if strings.Join(out, "\n") != strings.Join(want, "\n") {
		t.Fatalf("got:\n%s", strings.Join(out, "\n"))
	}
}

// Between the store and the reload the source is rewritten, so the slot is the
// only copy of the old value and neither rewrite may fire.
func TestForwardLiveSpillNeedsStableSourceInWindow(t *testing.T) {
	src := []string{
		"\tsw s6, 24(sp)",
		"\taddi s6, s6, 1",
		"\tlw a5, 24(sp)",
		"\tblt s7, a5, .L8",
	}
	if out := rv32ForwardLiveSpills(src); len(out) != len(src) {
		t.Fatalf("rewrote past a write to the source: %q", out)
	}
}

// A reload that is loaded with something wider is a different slot access.
func TestForwardLiveSpillIgnoresWiderAccess(t *testing.T) {
	src := []string{
		"\tsw s6, 24(sp)",
		"\tlhu a5, 24(sp)",
		"\tblt s7, a5, .L8",
	}
	if out := rv32ForwardLiveSpills(src); len(out) != len(src) {
		t.Fatalf("rewrote a slot read as a halfword: %q", out)
	}
}
