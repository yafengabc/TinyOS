package native32

import (
	"strings"
	"testing"
)

func stateFastFixture() string {
	return strings.Join([]string{
		"core_state_transition:",
		".Lcore_state_transition_L1:",
		"\tldrb r6, [r8], #1",
		"\tcbz r6, .Lnear",
		"\tcmp r6, #44",
		"\tbeq .Lcomma",
		"\tb .Lcore_state_transition_L1",
		".Lint:",
		"\tsubs r0, r6, #48",
		"\tcmp r0, #9",
		"\tbhi .Lintinv",
		"\tb .Lcore_state_transition_L1",
		".Lintinv:",
		"\tmovs r5, #1",
		"\tb .Lexit",
		".Lfloat:",
		"\tsubs r0, r6, #48",
		"\tcmp r0, #9",
		"\tbhi .Lfloatinv",
		"\tb .Lcore_state_transition_L1",
		".Lfloatinv:",
		"\tmovs r5, #1",
		"\tb .Lexit",
		".Lsci:",
		"\tsubs r0, r6, #48",
		"\tcmp r0, #9",
		"\tbhi .Lsciinv",
		".Lshared:",
		"\tb .Lcore_state_transition_L1",
		".Lsciinv:",
		"\tmovs r5, #1",
		".Lcomma:",
		"\tb .Lexit",
		".Lnear:",
		"\tsubs r8, r8, #1",
		"\tb .Lexit",
		".Lexit:",
		"\tstr r8, [r2]",
		"\tbx lr",
		"\t.size core_state_transition, .-core_state_transition",
	}, "\n")
}

func stateFastWant() string {
	return strings.Join([]string{
		"core_state_transition:",
		".Lcore_state_transition_L1:",
		"\tldrb r6, [r8], #1",
		"\tcbz r6, .Lnear",
		"\tcmp r6, #44",
		"\tbeq .Lcomma",
		"\tb .Lcore_state_transition_L1",
		".Lint:",
		"\tsubs r0, r6, #48",
		"\tcmp r0, #9",
		"\tbhi .Lintinv",
		".Lint_fast:",
		"\tldrb r6, [r8], #1",
		"\tcbz r6, .Lint_fast_near",
		"\tcmp r6, #44",
		"\tbeq .Lcomma",
		"\tsubs r0, r6, #48",
		"\tcmp r0, #9",
		"\tbhi .Lintinv",
		"\tb .Lint_fast",
		".Lint_fast_near:",
		"\tsubs r8, r8, #1",
		"\tb .Lexit",
		".Lintinv:",
		"\tmovs r5, #1",
		"\tb .Lexit",
		".Lfloat:",
		"\tsubs r0, r6, #48",
		"\tcmp r0, #9",
		"\tbhi .Lfloatinv",
		".Lfloat_fast:",
		"\tldrb r6, [r8], #1",
		"\tcbz r6, .Lfloat_fast_near",
		"\tcmp r6, #44",
		"\tbeq .Lcomma",
		"\tsubs r0, r6, #48",
		"\tcmp r0, #9",
		"\tbhi .Lfloatinv",
		"\tb .Lfloat_fast",
		".Lfloat_fast_near:",
		"\tsubs r8, r8, #1",
		"\tb .Lexit",
		".Lfloatinv:",
		"\tmovs r5, #1",
		"\tb .Lexit",
		".Lsci:",
		"\tsubs r0, r6, #48",
		"\tcmp r0, #9",
		"\tbhi .Lsciinv",
		".Lsci_fast:",
		"\tldrb r6, [r8], #1",
		"\tcbz r6, .Lsci_fast_near",
		"\tcmp r6, #44",
		"\tbeq .Lcomma",
		"\tsubs r0, r6, #48",
		"\tcmp r0, #9",
		"\tbhi .Lsciinv",
		"\tb .Lsci_fast",
		".Lsci_fast_near:",
		"\tsubs r8, r8, #1",
		"\tb .Lexit",
		".Lshared:",
		"\tb .Lcore_state_transition_L1",
		".Lsciinv:",
		"\tmovs r5, #1",
		".Lcomma:",
		"\tb .Lexit",
		".Lnear:",
		"\tsubs r8, r8, #1",
		"\tb .Lexit",
		".Lexit:",
		"\tstr r8, [r2]",
		"\tbx lr",
		"\t.size core_state_transition, .-core_state_transition",
	}, "\n")
}

func TestArmStateFastLoops(t *testing.T) {
	if got := armOptimizeStateFastLoops(stateFastFixture(), true); got != stateFastWant() {
		t.Fatalf("state fast loops:\n got:\n%s\nwant:\n%s", got, stateFastWant())
	}
}

func TestArmStateFastLoopsRejectsUnexpected(t *testing.T) {
	bad := strings.Replace(stateFastFixture(), "\tbhi .Lsciinv\n", "\tbhi .Lsciinv\n\tmovs r5, #0\n", 1)
	if got := armOptimizeStateFastLoops(bad, true); got != bad {
		t.Fatalf("unexpected continuation must block:\n%s", got)
	}
}

func TestArmStateFastLoopsKillSwitch(t *testing.T) {
	t.Setenv("TOSCC_NO_ARMSTATEFAST", "1")
	if got := armOptimizeStateFastLoops(stateFastFixture(), true); got != stateFastFixture() {
		t.Fatalf("kill switch ignored:\n%s", got)
	}
	if got := armOptimizeStateFastLoops(stateFastFixture(), false); got != stateFastFixture() {
		t.Fatalf("Thumb-1 must stay unchanged:\n%s", got)
	}
}
