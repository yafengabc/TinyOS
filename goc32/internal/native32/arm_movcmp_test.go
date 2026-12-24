package native32

import (
	"strings"
	"testing"
)

func movCmpFixture() string {
	return strings.Join([]string{
		"core_list_reverse:",
		"\tmov r3, r0",
		".L2:",
		"\tldr r1, [r3]",
		"\tstr r2, [r3]",
		"\tmov r2, r3",
		"\tmov r3, r1",
		"\tcmp r3, #0",
		"\tbne .L2",
		"\tmov r0, r2",
		"\tbx lr",
		"\t.size core_list_reverse, .-core_list_reverse",
	}, "\n")
}

func TestArmMovCmpFold(t *testing.T) {
	want := strings.Replace(movCmpFixture(), "\tmov r3, r1\n\tcmp r3, #0\n", "\tmovs r3, r1\n", 1)
	if got := armFoldMovCmpBranches(movCmpFixture(), true); got != want {
		t.Fatalf("mov/cmp fold:\n got:\n%s\nwant:\n%s", got, want)
	}
}

func TestArmMovCmpRejectsFlagsLive(t *testing.T) {
	bad := strings.Join([]string{
		"f:",
		"\tmov r2, r1",
		"\tcmp r2, #0",
		"\tbne .Lt",
		"\taddcs r0, r0, #1",
		".Lt:",
		"\tbx lr",
		"\t.size f, .-f",
	}, "\n")
	if got := armFoldMovCmpBranches(bad, true); got != bad {
		t.Fatalf("carry consumer must block:\n%s", got)
	}
}

func TestArmMovCmpKillSwitch(t *testing.T) {
	t.Setenv("TOSCC_NO_ARMMOVCMP", "1")
	if got := armFoldMovCmpBranches(movCmpFixture(), true); got != movCmpFixture() {
		t.Fatalf("kill switch ignored:\n%s", got)
	}
	if got := armFoldMovCmpBranches(movCmpFixture(), false); got != movCmpFixture() {
		t.Fatalf("Thumb-1 must stay unchanged:\n%s", got)
	}
}
