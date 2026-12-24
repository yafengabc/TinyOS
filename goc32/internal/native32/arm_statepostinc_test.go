package native32

import (
	"strings"
	"testing"
)

func statePostIncFixture() string {
	return strings.Join([]string{
		"core_state_transition:",
		"\tpush {r5, r6, r7, r8}",
		"\tmov r2, r0",
		"\tmov r7, r1",
		".Lcore_state_transition_entry:",
		"\tldr r8, [r2]",
		".Lcore_state_transition_L1:",
		"\tldrb r6, [r8]",
		"\tcbz r6, .Lcore_state_transition_L1_near",
		"\tcmp r6, #44",
		"\tbeq .Lcore_state_transition_L8",
		"\tadds r8, r8, #1",
		"\tb .Lcore_state_transition_L1",
		".Lcore_state_transition_L8:",
		"\tadds r8, r8, #1",
		"\tb .Lcore_state_transition_L4",
		".Lcore_state_transition_L1_near:",
		"\tb .Lcore_state_transition_L4",
		".Lcore_state_transition_L4:",
		"\tstr r8, [r2]",
		"\tmov r0, r5",
		"\tpop {r5, r6, r7, r8}",
		"\tbx lr",
		"\t.size core_state_transition, .-core_state_transition",
	}, "\n")
}

func statePostIncWant() string {
	return strings.Join([]string{
		"core_state_transition:",
		"\tpush {r5, r6, r7, r8}",
		"\tmov r2, r0",
		"\tmov r7, r1",
		".Lcore_state_transition_entry:",
		"\tldr r8, [r2]",
		".Lcore_state_transition_L1:",
		"\tldrb r6, [r8], #1",
		"\tcbz r6, .Lcore_state_transition_L1_near",
		"\tcmp r6, #44",
		"\tbeq .Lcore_state_transition_L8",
		"\tb .Lcore_state_transition_L1",
		".Lcore_state_transition_L8:",
		"\tb .Lcore_state_transition_L4",
		".Lcore_state_transition_L1_near:",
		"\tsubs r8, r8, #1",
		"\tb .Lcore_state_transition_L4",
		".Lcore_state_transition_L4:",
		"\tstr r8, [r2]",
		"\tmov r0, r5",
		"\tpop {r5, r6, r7, r8}",
		"\tbx lr",
		"\t.size core_state_transition, .-core_state_transition",
	}, "\n")
}

func TestArmStatePostInc(t *testing.T) {
	if got := armOptimizeStatePostInc(statePostIncFixture(), true); got != statePostIncWant() {
		t.Fatalf("state postinc:\n got:\n%s\nwant:\n%s", got, statePostIncWant())
	}
}

func TestArmStatePostIncRejectsBadShape(t *testing.T) {
	bad := strings.Replace(statePostIncFixture(), "\tldrb r6, [r8]", "\tldrb r5, [r8]", 1)
	if got := armOptimizeStatePostInc(bad, true); got != bad {
		t.Fatalf("bad header must block:\n%s", got)
	}
}

func TestArmStatePostIncKillSwitch(t *testing.T) {
	t.Setenv("TOSCC_NO_ARMSTATEPOSTINC", "1")
	if got := armOptimizeStatePostInc(statePostIncFixture(), true); got != statePostIncFixture() {
		t.Fatalf("kill switch ignored:\n%s", got)
	}
	if got := armOptimizeStatePostInc(statePostIncFixture(), false); got != statePostIncFixture() {
		t.Fatalf("Thumb-1 must stay unchanged:\n%s", got)
	}
}
