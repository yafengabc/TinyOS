package native32

import (
	"strings"
	"testing"
)

func stateCasesFixture() string {
	return strings.Join([]string{
		"f:",
		".Lloop:",
		"\tldrb r6, [r8]",
		"\tb .Ltop",
		".Lint:",
		"\tcmp r6, #46",
		"\tbne .Lnodot",
		".Ldot:",
		"\tmovs r5, #5",
		"\tldr r0, [r7, #16]",
		"\tadds r0, r0, #1",
		"\tstr r0, [r7, #16]",
		"\tb .Llatch",
		".Lnodot:",
		"\tsubs r0, r6, #48",
		"\tcmp r0, #9",
		"\tbls .Llatch",
		".Linvalid:",
		"\tmovs r5, #1",
		"\tldr r0, [r7, #16]",
		"\tadds r0, r0, #1",
		"\tstr r0, [r7, #16]",
		"\tb .Llatch",
		".Lfloat:",
		"\tcmp r6, #69",
		"\tbeq .Lexp",
		".Lmid:",
		"\tcmp r6, #101",
		"\tbne .Lnodigit",
		".Lexp:",
		"\tmovs r5, #3",
		"\tldr r0, [r7, #20]",
		"\tadds r0, r0, #1",
		"\tstr r0, [r7, #20]",
		"\tb .Llatch",
		".Lnodigit:",
		"\tsubs r0, r6, #48",
		"\tcmp r0, #9",
		"\tbls .Llatch",
		".Lfinvalid:",
		"\tmovs r5, #1",
		"\tldr r0, [r7, #20]",
		"\tadds r0, r0, #1",
		"\tstr r0, [r7, #20]",
		"\tb .Llatch",
		".Llatch:",
		"\tadds r8, r8, #1",
		"\tb .Lloop",
		".Ltop:",
		"\tcbz r5, .Lint",
		"\tcmp r5, #4",
		"\tbeq .Lint",
		"\tcmp r5, #5",
		"\tbeq .Lfloat",
		"\tb .Ltop",
		"\t.size f, .-f",
	}, "\n")
}

func stateCasesWant() string {
	return strings.Join([]string{
		"f:",
		".Lloop:",
		"\tldrb r6, [r8]",
		"\tb .Ltop",
		".Lint:",
		"\tsubs r0, r6, #48",
		"\tcmp r0, #9",
		"\tbhi .Lnodot",
		"\tadds r8, r8, #1",
		"\tb .Lloop",
		".Lnodot:",
		"\tcmp r6, #46",
		"\tbeq .Ldot",
		".Linvalid:",
		"\tmovs r5, #1",
		"\tldr r0, [r7, #16]",
		"\tadds r0, r0, #1",
		"\tstr r0, [r7, #16]",
		"\tadds r8, r8, #1",
		"\tb .Lloop",
		".Ldot:",
		"\tmovs r5, #5",
		"\tldr r0, [r7, #16]",
		"\tadds r0, r0, #1",
		"\tstr r0, [r7, #16]",
		"\tadds r8, r8, #1",
		"\tb .Lloop",
		".Lfloat:",
		"\tsubs r0, r6, #48",
		"\tcmp r0, #9",
		"\tbhi .Lnodigit",
		"\tadds r8, r8, #1",
		"\tb .Lloop",
		".Lnodigit:",
		"\tcmp r6, #69",
		"\tbeq .Lexp",
		"\tcmp r6, #101",
		"\tbne .Lfinvalid",
		".Lexp:",
		"\tmovs r5, #3",
		"\tldr r0, [r7, #20]",
		"\tadds r0, r0, #1",
		"\tstr r0, [r7, #20]",
		"\tadds r8, r8, #1",
		"\tb .Lloop",
		".Lfinvalid:",
		"\tmovs r5, #1",
		"\tldr r0, [r7, #20]",
		"\tadds r0, r0, #1",
		"\tstr r0, [r7, #20]",
		"\tadds r8, r8, #1",
		"\tb .Lloop",
		".Llatch:",
		"\tadds r8, r8, #1",
		"\tb .Lloop",
		".Ltop:",
		"\tcbz r5, .Lint",
		"\tcmp r5, #4",
		"\tbeq .Lint",
		"\tcmp r5, #5",
		"\tbeq .Lfloat",
		"\tb .Ltop",
		"\t.size f, .-f",
	}, "\n")
}

func TestArmStateCasesRewrite(t *testing.T) {
	if got := armOptimizeStateCases(stateCasesFixture(), true); got != stateCasesWant() {
		t.Fatalf("state cases:\n got:\n%s\nwant:\n%s", got, stateCasesWant())
	}
}

func TestArmStateCasesRejectsExternalLabel(t *testing.T) {
	bad := strings.Replace(stateCasesFixture(), "\t.size f", "\tb .Ldot\n\tb .Lexp\n\t.size f", 1)
	if got := armOptimizeStateCases(bad, true); got != bad {
		t.Fatalf("external label reference must block:\n%s", got)
	}
}

func TestArmStateCasesRejectsBadLatch(t *testing.T) {
	bad := strings.Replace(stateCasesFixture(), ".Llatch:\n\tadds r8, r8, #1", ".Llatch:\n\tadds r8, r8, #2", 1)
	if got := armOptimizeStateCases(bad, true); got != bad {
		t.Fatalf("bad latch must block:\n%s", got)
	}
}

func TestArmStateCasesKillSwitch(t *testing.T) {
	t.Setenv("TOSCC_NO_ARMSTATECASES", "1")
	if got := armOptimizeStateCases(stateCasesFixture(), true); got != stateCasesFixture() {
		t.Fatalf("kill switch ignored:\n%s", got)
	}
	if got := armOptimizeStateCases(stateCasesFixture(), false); got != stateCasesFixture() {
		t.Fatalf("Thumb-1 must stay unchanged:\n%s", got)
	}
}
