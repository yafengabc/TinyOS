package native32

import (
	"strings"
	"testing"
)

func rotLines(lines ...string) []string { return append([]string(nil), lines...) }

// A rotated `for (; *p; p++)` loads the next byte at the bottom and the body
// reloads the same byte; the reload must go and both loads must write the
// register the body scans.
func TestFoldRotatedReload(t *testing.T) {
	in := rotLines(
		".L1:",
		"\tlbu a4, 0(a3)",
		"\tbeqz a4, .L4",
		".balign 4",
		".L5:",
		"\tbeq a2, t2, .L4",
		".L2:",
		"\tlbu s0, 0(a3)",
		"\txori a4, s0, 44",
		"\tbnez a4, .L9",
		".L9:",
		"\taddi a4, s0, -48",
		"\tj .L3",
		".balign 4",
		".L3:",
		"\tlbu a4, 1(a3)",
		"\taddi a3, a3, 1",
		"\tbnez a4, .L5",
		".balign 4",
		".L4:",
		"\tret",
	)
	got := strings.Join(rv32FoldRotatedReloads(in), "\n")
	// The reload at .L2 is gone; the entry load and the preload now write s0.
	if n := strings.Count(got, "lbu "); n != 2 {
		t.Fatalf("want 2 loads (entry + preload), got %d:\n%s", n, got)
	}
	if n := strings.Count(got, "lbu s0, 1(a3)"); n != 1 {
		t.Fatalf("preload not renamed:\n%s", got)
	}
	if n := strings.Count(got, "lbu s0, 0(a3)"); n != 1 {
		t.Fatalf("entry load not renamed:\n%s", got)
	}
	if strings.Contains(got, ".L2:\n\tlbu") {
		t.Fatalf("reload kept:\n%s", got)
	}
	if !strings.Contains(got, "bnez s0, .L5") {
		t.Fatalf("back edge not renamed:\n%s", got)
	}
	if !strings.Contains(got, "xori a4, s0, 44") {
		t.Fatalf("body scratch changed:\n%s", got)
	}
}

// The preload register must be dead: if the body reads it, the rename would
// hand it a stale value.
func TestRotatedReloadBlockedByPreloadRead(t *testing.T) {
	in := rotLines(
		".L1:",
		"\tlbu a4, 0(a3)",
		"\tbeqz a4, .L4",
		".L5:",
		"\tbeq a2, t2, .L4",
		".L2:",
		"\tlbu s0, 0(a3)",
		"\tbnez a4, .L9",
		".L9:",
		"\tj .L3",
		".L3:",
		"\tlbu a4, 1(a3)",
		"\taddi a3, a3, 1",
		"\tbnez a4, .L5",
		".L4:",
		"\tret",
	)
	got := strings.Join(rv32FoldRotatedReloads(in), "\n")
	if !strings.Contains(got, "lbu s0, 0(a3)") {
		t.Fatalf("folded although the preload value is read:\n%s", got)
	}
}

// A join reachable from a third place cannot take the renamed register.
func TestRotatedReloadBlockedByExtraEntry(t *testing.T) {
	in := rotLines(
		".L1:",
		"\tlbu a4, 0(a3)",
		"\tbeqz a4, .L4",
		".L5:",
		"\tbeqz s1, .L2",
		".L2:",
		"\tlbu s0, 0(a3)",
		"\txori a4, s0, 44",
		"\tj .L3",
		".L3:",
		"\tlbu a4, 1(a3)",
		"\taddi a3, a3, 1",
		"\tbnez a4, .L5",
		".L4:",
		"\tret",
	)
	got := strings.Join(rv32FoldRotatedReloads(in), "\n")
	if !strings.Contains(got, "lbu s0, 0(a3)") {
		t.Fatalf("folded across an extra entry into the reload block:\n%s", got)
	}
}
