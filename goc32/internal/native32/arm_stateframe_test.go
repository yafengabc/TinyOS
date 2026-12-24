package native32

import (
	"strings"
	"testing"
)

func stateFrameFixture() string {
	return strings.Join([]string{
		"f:",
		"\tpush {r5, r6, r7, r8}",
		"\tsub sp, #24",
		"\tstr r0, [sp, #16]",
		"\tmov r7, r1",
		".Lentry:",
		"\tldr r0, [sp, #16]",
		"\tldr r8, [r0]",
		"\tmovs r5, #0",
		".Lloop:",
		"\tldrb r6, [r8]",
		"\tb .Lloop",
		".Lexit:",
		"\tldr r1, [sp, #16]",
		"\tstr r8, [r1]",
		"\tmov r0, r5",
		".Lret:",
		"\tadd sp, #24",
		"\tpop {r5, r6, r7, r8}",
		"\tbx lr",
		".Lcold:",
		"\tb .Lexit",
		"\t.size f, .-f",
	}, "\n")
}

func stateFrameWant() string {
	return strings.Join([]string{
		"f:",
		"\tpush {r5, r6, r7, r8}",
		"\tmov r2, r0",
		"\tmov r7, r1",
		".Lentry:",
		"\tldr r8, [r2]",
		"\tmovs r5, #0",
		".Lloop:",
		"\tldrb r6, [r8]",
		"\tb .Lloop",
		".Lexit:",
		"\tstr r8, [r2]",
		"\tmov r0, r5",
		".Lret:",
		"\tpop {r5, r6, r7, r8}",
		"\tbx lr",
		".Lcold:",
		"\tb .Lexit",
		"\t.size f, .-f",
	}, "\n")
}

func TestArmStateFrameRewrite(t *testing.T) {
	if got := armOptimizeStateFrame(stateFrameFixture(), true); got != stateFrameWant() {
		t.Fatalf("state frame:\n got:\n%s\nwant:\n%s", got, stateFrameWant())
	}
}

func TestArmStateFrameRejectsCallOrR2(t *testing.T) {
	call := strings.Replace(stateFrameFixture(), "\tb .Lloop", "\tbl g\n\tb .Lloop", 1)
	if got := armOptimizeStateFrame(call, true); got != call {
		t.Fatalf("call must block:\n%s", got)
	}
	r2 := strings.Replace(stateFrameFixture(), "\tb .Lloop", "\tadds r2, r2, #1\n\tb .Lloop", 1)
	if got := armOptimizeStateFrame(r2, true); got != r2 {
		t.Fatalf("r2 use must block:\n%s", got)
	}
	sp := strings.Replace(stateFrameFixture(), "\tb .Lloop", "\tstr r0, [sp]\n\tb .Lloop", 1)
	if got := armOptimizeStateFrame(sp, true); got != sp {
		t.Fatalf("extra sp slot must block:\n%s", got)
	}
}

func TestArmStateFrameKillSwitch(t *testing.T) {
	t.Setenv("TOSCC_NO_ARMSTATEFRAME", "1")
	if got := armOptimizeStateFrame(stateFrameFixture(), true); got != stateFrameFixture() {
		t.Fatalf("kill switch ignored:\n%s", got)
	}
	if got := armOptimizeStateFrame(stateFrameFixture(), false); got != stateFrameFixture() {
		t.Fatalf("Thumb-1 must stay unchanged:\n%s", got)
	}
}
