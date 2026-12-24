package native32

import (
	"strings"
	"testing"
)

func brFoldBase() string {
	return strings.Join([]string{
		"f:",
		"\tcmp r0, #0",
		"\tbeq .Lskip",
		"\tb .Ltarget",
		".Lskip:",
		"\tmov r0, #1",
		"\tb .Lret",
		".Ltarget:",
		"\tmov r0, #2",
		".Lret:",
		"\tbx lr",
		"\t.size f, .-f",
	}, "\n")
}

func TestArmBranchFoldCond(t *testing.T) {
	want := strings.Join([]string{
		"f:",
		"\tcmp r0, #0",
		"\tbne .Ltarget",
		".Lskip:",
		"\tmov r0, #1",
		"\tb .Lret",
		".Ltarget:",
		"\tmov r0, #2",
		".Lret:",
		"\tbx lr",
		"\t.size f, .-f",
	}, "\n")
	if got := armFoldBranchPairs(brFoldBase(), true); got != want {
		t.Fatalf("branch fold:\n got:\n%s\nwant:\n%s", got, want)
	}
}

func TestArmBranchFoldRejectsCbz(t *testing.T) {
	src := strings.Join([]string{
		"f:",
		"\tcbnz r3, .Lskip",
		"\tb .Ltarget",
		".Lskip:",
		"\tmov r0, #1",
		".Ltarget:",
		"\tmov r0, #2",
		"\t.size f, .-f",
	}, "\n")
	if got := armFoldBranchPairs(src, true); got != src {
		t.Fatalf("cbz/cbnz must not fold:\n%s", got)
	}
}

func TestArmBranchFoldRejectsNonAdjacentLabel(t *testing.T) {
	src := strings.Join([]string{
		"f:",
		"\tbeq .Lskip",
		"\tb .Ltarget",
		".Lother:",
		".Lskip:",
		"\tbx lr",
		".Ltarget:",
		"\tbx lr",
		"\t.size f, .-f",
	}, "\n")
	if got := armFoldBranchPairs(src, true); got != src {
		t.Fatalf("non-adjacent label must block:\n%s", got)
	}
}

func TestArmBranchFoldKillSwitch(t *testing.T) {
	t.Setenv("TOSCC_NO_ARMBRFOLD", "1")
	if got := armFoldBranchPairs(brFoldBase(), true); got != brFoldBase() {
		t.Fatalf("kill switch ignored:\n%s", got)
	}
	if got := armFoldBranchPairs(brFoldBase(), false); got != brFoldBase() {
		t.Fatalf("Thumb-1 must stay unchanged:\n%s", got)
	}
}
