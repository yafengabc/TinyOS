package native32

import (
	"strings"
	"testing"
)

func stateFirstFixture() string {
	return strings.Join([]string{
		"core_state_transition:",
		".Lcore_state_transition_entry:",
		"\tldr r8, [r2]",
		"\tmovs r5, #0",
		".Lcore_state_transition_L1:",
		"\tldrb r6, [r8], #1",
		"\tcbz r6, .Lcore_state_transition_L1_near",
		"\tcmp r6, #44",
		"\tbeq .Lcore_state_transition_L8",
		"\tcbz r5, .Lcore_state_transition_L11",
		"\tcmp r5, #5",
		"\tbeq .Lcore_state_transition_L14",
		"\tb .Lcore_state_transition_L3",
		".Lcore_state_transition_L8:",
		"\tb .Lcore_state_transition_L4",
		".Lcore_state_transition_L11:",
		"\tmovs r5, #4",
		"\tb .Lcore_state_transition_L1",
		".Lcore_state_transition_L14:",
		"\tb .Lcore_state_transition_L1",
		".Lcore_state_transition_L1_near:",
		"\tsubs r8, r8, #1",
		"\tb .Lcore_state_transition_L4",
		".Lcore_state_transition_L4:",
		"\tstr r8, [r2]",
		"\tmov r0, r5",
		"\tbx lr",
		"\t.size core_state_transition, .-core_state_transition",
	}, "\n")
}

func stateFirstWant() string {
	return strings.Join([]string{
		"core_state_transition:",
		".Lcore_state_transition_entry:",
		"\tldr r8, [r2]",
		"\tmovs r5, #0",
		".Lcore_state_transition_L1_first:",
		"\tldrb r6, [r8], #1",
		"\tcbz r6, .Lcore_state_transition_L1_near",
		"\tcmp r6, #44",
		"\tbeq .Lcore_state_transition_L8",
		"\tb .Lcore_state_transition_L11",
		".Lcore_state_transition_L1:",
		"\tldrb r6, [r8], #1",
		"\tcbz r6, .Lcore_state_transition_L1_near",
		"\tcmp r6, #44",
		"\tbeq .Lcore_state_transition_L8",
		"\tcmp r5, #5",
		"\tbeq .Lcore_state_transition_L14",
		"\tb .Lcore_state_transition_L3",
		".Lcore_state_transition_L8:",
		"\tb .Lcore_state_transition_L4",
		".Lcore_state_transition_L11:",
		"\tmovs r5, #4",
		"\tb .Lcore_state_transition_L1",
		".Lcore_state_transition_L14:",
		"\tb .Lcore_state_transition_L1",
		".Lcore_state_transition_L1_near:",
		"\tsubs r8, r8, #1",
		"\tb .Lcore_state_transition_L4",
		".Lcore_state_transition_L4:",
		"\tstr r8, [r2]",
		"\tmov r0, r5",
		"\tbx lr",
		"\t.size core_state_transition, .-core_state_transition",
	}, "\n")
}

func TestArmStateFirstChar(t *testing.T) {
	if got := armOptimizeStateFirstChar(stateFirstFixture(), true); got != stateFirstWant() {
		t.Fatalf("state first char:\n got:\n%s\nwant:\n%s", got, stateFirstWant())
	}
}

func TestArmStateFirstCharRejectsBadShape(t *testing.T) {
	bad := strings.Replace(stateFirstFixture(), "\tcmp r5, #5", "\tcmp r5, #4", 1)
	if got := armOptimizeStateFirstChar(bad, true); got != bad {
		t.Fatalf("bad dispatch must block:\n%s", got)
	}
}

func TestArmStateFirstCharKillSwitch(t *testing.T) {
	t.Setenv("TOSCC_NO_ARMSTATEFIRST", "1")
	if got := armOptimizeStateFirstChar(stateFirstFixture(), true); got != stateFirstFixture() {
		t.Fatalf("kill switch ignored:\n%s", got)
	}
	if got := armOptimizeStateFirstChar(stateFirstFixture(), false); got != stateFirstFixture() {
		t.Fatalf("Thumb-1 must stay unchanged:\n%s", got)
	}
}
