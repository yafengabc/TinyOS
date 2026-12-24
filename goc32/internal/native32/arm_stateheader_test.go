package native32

import (
	"strings"
	"testing"
)

func stateHeaderFixture() string {
	return strings.Join([]string{
		"f:",
		"\tpush {r5, r6, r7, r8}",
		".Lloop:",
		"\tldrb r6, [r8]",
		"\tcbnz r6, .Lend",
		"\tb .Lexit",
		".Lend:",
		"\tcmp r5, #1",
		"\tbeq .Lexit",
		".Lmid:",
		"\tcmp r6, #44",
		"\tbne .Ldispatch",
		".Lcomma:",
		"\tadds r8, r8, #1",
		"\tb .Lexit",
		".Ldispatch:",
		"\tcbz r5, .Lstart",
		"\tcmp r5, #4",
		"\tbeq .Lint",
		"\tcmp r5, #5",
		"\tbeq .Lfloat",
		"\tcmp r5, #7",
		"\tbeq .Lsci",
		"\tcmp r5, #2",
		"\tbeq .Ls1",
		"\tcmp r5, #3",
		"\tbeq .Ls2",
		"\tcmp r5, #6",
		"\tbeq .Lexp",
		"\tb .Lcommon",
		".Lstart:",
		"\tsubs r0, r6, #48",
		"\tcmp r0, #9",
		"\tbhi .Lstartlater",
		"\tmovs r5, #4",
		"\tb .Lstartcount",
		".Lstartlater:",
		"\tmovs r5, #1",
		"\tldr r0, [r7, #4]",
		"\tadds r0, r0, #1",
		"\tstr r0, [r7, #4]",
		".Lstartcount:",
		"\tldr r0, [r7]",
		"\tadds r0, r0, #1",
		"\tstr r0, [r7]",
		"\tb .Lcommon",
		".Lint:",
		"\tsubs r0, r6, #48",
		"\tcmp r0, #9",
		"\tbhi .Lintinv",
		"\tadds r8, r8, #1",
		"\tb .Lloop",
		".Lintinv:",
		"\tmovs r5, #1",
		"\tldr r0, [r7, #16]",
		"\tadds r0, r0, #1",
		"\tstr r0, [r7, #16]",
		"\tadds r8, r8, #1",
		"\tb .Lloop",
		".Ls1:",
		".Ls1inv:",
		"\tmovs r5, #1",
		"\tldr r0, [r7, #8]",
		"\tadds r0, r0, #1",
		"\tstr r0, [r7, #8]",
		"\tb .Lcommon",
		".Lfloat:",
		".Lsci:",
		".Ls2:",
		".Lexp:",
		"\tb .Lcommon",
		".Lcommon:",
		"\tadds r8, r8, #1",
		"\tb .Lloop",
		".Lexit:",
		"\tadd sp, #0",
		"\tpop {r5, r6, r7, r8}",
		"\tbx lr",
		"\t.size f, .-f",
	}, "\n")
}

func stateHeaderWant() string {
	return strings.Join([]string{
		"f:",
		"\tpush {r5, r6, r7, r8}",
		".Lloop:",
		"\tldrb r6, [r8]",
		"\tcbz r6, .Lloop_near",
		"\tcmp r6, #44",
		"\tbeq .Lcomma",
		"\tcbz r5, .Lstart",
		"\tcmp r5, #4",
		"\tbeq .Lint",
		"\tcmp r5, #5",
		"\tbeq .Lfloat",
		"\tcmp r5, #7",
		"\tbeq .Lsci",
		"\tcmp r5, #2",
		"\tbeq .Ls1",
		"\tcmp r5, #3",
		"\tbeq .Ls2",
		"\tcmp r5, #6",
		"\tbeq .Lexp",
		"\tb .Lcommon",
		".Lcomma:",
		"\tadds r8, r8, #1",
		"\tb .Lexit",
		".Lloop_near:",
		"\tb .Lexit",
		".Lstart:",
		"\tsubs r0, r6, #48",
		"\tcmp r0, #9",
		"\tbhi .Lstartlater",
		"\tmovs r5, #4",
		"\tb .Lstartcount",
		".Lstartlater:",
		"\tmovs r5, #1",
		"\tldr r0, [r7, #4]",
		"\tadds r0, r0, #1",
		"\tstr r0, [r7, #4]",
		"\tldr r0, [r7]",
		"\tadds r0, r0, #1",
		"\tstr r0, [r7]",
		"\tadds r8, r8, #1",
		"\tb .Lexit",
		".Lstartcount:",
		"\tldr r0, [r7]",
		"\tadds r0, r0, #1",
		"\tstr r0, [r7]",
		"\tadds r8, r8, #1",
		"\tb .Lloop",
		".Lint:",
		"\tsubs r0, r6, #48",
		"\tcmp r0, #9",
		"\tbhi .Lintinv",
		"\tadds r8, r8, #1",
		"\tb .Lloop",
		".Lintinv:",
		"\tmovs r5, #1",
		"\tldr r0, [r7, #16]",
		"\tadds r0, r0, #1",
		"\tstr r0, [r7, #16]",
		"\tadds r8, r8, #1",
		"\tb .Lexit",
		".Ls1:",
		".Ls1inv:",
		"\tmovs r5, #1",
		"\tldr r0, [r7, #8]",
		"\tadds r0, r0, #1",
		"\tstr r0, [r7, #8]",
		"\tadds r8, r8, #1",
		"\tb .Lexit",
		".Lfloat:",
		".Lsci:",
		".Ls2:",
		".Lexp:",
		"\tb .Lcommon",
		".Lcommon:",
		"\tadds r8, r8, #1",
		"\tb .Lloop",
		".Lexit:",
		"\tadd sp, #0",
		"\tpop {r5, r6, r7, r8}",
		"\tbx lr",
		"\t.size f, .-f",
	}, "\n")
}

func TestArmStateHeaderRewrite(t *testing.T) {
	if got := armOptimizeStateHeader(stateHeaderFixture(), true); got != stateHeaderWant() {
		t.Fatalf("state header:\n got:\n%s\nwant:\n%s", got, stateHeaderWant())
	}
}

func TestArmStateHeaderRejectsExternalRemovedLabel(t *testing.T) {
	bad := strings.Replace(stateHeaderFixture(), "\t.size f", "\tbeq .Ldispatch\n\t.size f", 1)
	if got := armOptimizeStateHeader(bad, true); got != bad {
		t.Fatalf("external removed-label reference must block:\n%s", got)
	}
}

func TestArmStateHeaderRejectsUnexpectedInvalid(t *testing.T) {
	bad := strings.Replace(stateHeaderFixture(), "\tmovs r5, #1\n\tldr r0, [r7, #4]", "\tmovs r5, #1\n\tb .Lweird\n\tldr r0, [r7, #4]", 1)
	bad = strings.Replace(bad, ".Lstartlater:", ".Lweird:\n.Lstartlater:", 1)
	if got := armOptimizeStateHeader(bad, true); got != bad {
		t.Fatalf("unrecognized invalid block must block:\n%s", got)
	}
}

func TestArmStateHeaderKillSwitch(t *testing.T) {
	t.Setenv("TOSCC_NO_ARMSTATEHEADER", "1")
	if got := armOptimizeStateHeader(stateHeaderFixture(), true); got != stateHeaderFixture() {
		t.Fatalf("kill switch ignored:\n%s", got)
	}
	if got := armOptimizeStateHeader(stateHeaderFixture(), false); got != stateHeaderFixture() {
		t.Fatalf("Thumb-1 must stay unchanged:\n%s", got)
	}
}
