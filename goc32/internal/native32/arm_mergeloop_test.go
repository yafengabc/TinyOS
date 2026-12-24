package native32

import (
	"strings"
	"testing"
)

func mergeLoopFixture() string {
	return strings.Join([]string{
		"f:",
		"\tmov r8, r11",
		".Ltop:",
		"\tcmp r6, #0",
		"\tbgt .Lbody",
		".Lnext:",
		"\tcmp r8, #0",
		"\tbgt .Lqnz",
		"\tb .Lexit",
		".Lqnz:",
		"\tcbnz r5, .Lbody",
		"\tb .Lexit",
		".Lbody:",
		"\tcbnz r6, .Lcmp",
		".Lpzero:",
		"\tmov r9, r5",
		"\tldr r5, [r5]",
		"\tsubs r8, r8, #1",
		"\tb .Lappend",
		".Lcmp:",
		"\tcmp r8, #0",
		"\tbeq .Lptake",
		".Lqnzbody:",
		"\tcbnz r5, .Lcall",
		".Lptake:",
		"\tmov r9, r7",
		"\tldr r7, [r7]",
		"\tsubs r6, r6, #1",
		"\tb .Lappend",
		".Lcall:",
		"\tldr r0, [r7, #4]",
		"\tldr r1, [r5, #4]",
		"\tldr r2, [sp, #40]",
		"\tldr r12, [sp, #36]",
		"\tblx r12",
		"\tcmp r0, #0",
		"\tbgt .Lqtake",
		".Lptake2:",
		"\tmov r9, r7",
		"\tldr r7, [r7]",
		"\tsubs r6, r6, #1",
		"\tb .Lappend",
		".Lqtake:",
		"\tmov r9, r5",
		"\tldr r5, [r5]",
		"\tsubs r8, r8, #1",
		".Lappend:",
		"\tcmp r10, #0",
		"\tite eq",
		"\tstreq r9, [sp, #4]",
		"\tstrne r9, [r10]",
		".Lappendjoin:",
		"\tmov r10, r9",
		"\tcmp r6, #0",
		"\tble .Lnext",
		"\tb .Lbody",
		".Lexit:",
		"\tmov r7, r5",
		"\tb .L4",
		"\t.size f, .-f",
	}, "\n")
}

func mergeLoopWant() string {
	return strings.Join([]string{
		"f:",
		"\tmov r8, r11",
		".Ltop:",
		"\tcmp r6, #0",
		"\tbeq .Ltop_pzero",
		"\tcmp r8, #0",
		"\tbeq .Ltop_drainp",
		"\tcmp r5, #0",
		"\tbeq .Ltop_drainp",
		".Ltop_cmp:",
		"\tldr r0, [r7, #4]",
		"\tldr r1, [r5, #4]",
		"\tldr r2, [sp, #40]",
		"\tldr r12, [sp, #36]",
		"\tblx r12",
		"\tcmp r0, #0",
		"\tbgt .Ltop_takeq",
		"\tmov r9, r7",
		"\tldr r7, [r7]",
		"\tsubs r6, r6, #1",
		"\tcmp r10, #0",
		"\tite eq",
		"\tstreq r9, [sp, #4]",
		"\tstrne r9, [r10]",
		"\tmov r10, r9",
		"\tcmp r6, #0",
		"\tbeq .Ltop_takeq",
		"\tb .Ltop_cmp",
		".Ltop_takeq:",
		"\tmov r9, r5",
		"\tldr r5, [r5]",
		"\tsubs r8, r8, #1",
		"\tcmp r10, #0",
		"\tite eq",
		"\tstreq r9, [sp, #4]",
		"\tstrne r9, [r10]",
		"\tmov r10, r9",
		"\tcmp r6, #0",
		"\tbeq .Ltop_pzero",
		"\tcmp r8, #0",
		"\tbeq .Ltop_drainp",
		"\tcmp r5, #0",
		"\tbeq .Ltop_drainp",
		"\tb .Ltop_cmp",
		".Ltop_pzero:",
		"\tcmp r8, #0",
		"\tbeq .Lexit",
		"\tcmp r5, #0",
		"\tbeq .Lexit",
		"\tb .Ltop_takeq",
		".Ltop_drainp:",
		"\tmov r9, r7",
		"\tldr r7, [r7]",
		"\tsubs r6, r6, #1",
		"\tcmp r10, #0",
		"\tite eq",
		"\tstreq r9, [sp, #4]",
		"\tstrne r9, [r10]",
		"\tmov r10, r9",
		"\tcmp r6, #0",
		"\tbne .Ltop_drainp",
		"\tb .Lexit",
		".Lexit:",
		"\tmov r7, r5",
		"\tb .L4",
		"\t.size f, .-f",
	}, "\n")
}

func TestArmMergeLoopRewrite(t *testing.T) {
	if got := armOptimizeMergeLoops(mergeLoopFixture(), true); got != mergeLoopWant() {
		t.Fatalf("merge loop rewrite:\n got:\n%s\nwant:\n%s", got, mergeLoopWant())
	}
}

func TestArmMergeLoopRejectsExternalEntry(t *testing.T) {
	// A branch into an internal loop label from outside the loop must block
	// the rewrite (the new CFG changed the meaning of that label).
	bad := strings.Replace(mergeLoopFixture(), "\t.size f, .-f", "\tbeq .Lcmp\n\t.size f, .-f", 1)
	if got := armOptimizeMergeLoops(bad, true); got != bad {
		t.Fatalf("external reference must block:\n%s", got)
	}
	// An external branch to the exit label is also rejected because flags at
	// the exit differ after the rewrite.
	badExit := strings.Replace(mergeLoopFixture(), "\t.size f, .-f", "\tbeq .Lexit\n\t.size f, .-f", 1)
	if got := armOptimizeMergeLoops(badExit, true); got != badExit {
		t.Fatalf("external exit reference must block:\n%s", got)
	}
}

func TestArmMergeLoopRejectsBadShape(t *testing.T) {
	bad := strings.Replace(mergeLoopFixture(), "\tsubs r8, r8, #1", "\tsubs r8, r6, #1", 1)
	if got := armOptimizeMergeLoops(bad, true); got != bad {
		t.Fatalf("inconsistent counter update must block:\n%s", got)
	}
	badExit := strings.Replace(mergeLoopFixture(), ".Lexit:\n\tmov r7, r5\n\tb .L4", ".Lexit:\n\tmov r7, r5\n\tbx lr", 1)
	if got := armOptimizeMergeLoops(badExit, true); got != badExit {
		t.Fatalf("unexpected exit tail must block:\n%s", got)
	}
}

func TestArmMergeLoopKillSwitch(t *testing.T) {
	t.Setenv("TOSCC_NO_ARMMERGELOOP", "1")
	if got := armOptimizeMergeLoops(mergeLoopFixture(), true); got != mergeLoopFixture() {
		t.Fatalf("kill switch ignored:\n%s", got)
	}
	if got := armOptimizeMergeLoops(mergeLoopFixture(), false); got != mergeLoopFixture() {
		t.Fatalf("Thumb-1 must stay unchanged:\n%s", got)
	}
}
