package native32

import (
	"strings"
	"testing"
)

func stateDispatchFixture() string {
	return strings.Join([]string{
		"f:",
		".Ltop:",
		"\tcbz r5, .Lstart",
		"\tcmp r5, #2",
		"\tbeq .Ls2",
		"\tcmp r5, #4",
		"\tbeq .Ls4",
		"\tcmp r5, #5",
		"\tbeq .Ls5",
		"\tcmp r5, #3",
		"\tbeq .Ls3",
		"\tcmp r5, #6",
		"\tbeq .Ls6",
		"\tcmp r5, #7",
		"\tbeq .Ls7",
		"\tb .Lfall",
		".Lstart:",
		"\tsubs r0, r6, #48",
		"\tb .Ltop",
		".Ls2:",
		"\tsubs r0, r6, #48",
		"\tb .Ltop",
		".Ls4:",
		"\tcmp r6, #46",
		"\tb .Ltop",
		".Ls5:",
		"\tcmp r6, #69",
		"\tb .Ltop",
		".Ls3:",
		"\tcmp r6, #43",
		"\tb .Ltop",
		".Ls6:",
		"\tsubs r0, r6, #48",
		"\tb .Ltop",
		".Ls7:",
		"\tcmp r6, #48",
		"\tb .Ltop",
		".Lfall:",
		"\tb .Ltop",
		"\tbx lr",
		"\t.size f, .-f",
	}, "\n")
}

func TestArmStateDispatchRewrite(t *testing.T) {
	want := stateDispatchFixture()
	want = strings.Replace(want,
		"\tcbz r5, .Lstart\n"+
			"\tcmp r5, #2\n\tbeq .Ls2\n"+
			"\tcmp r5, #4\n\tbeq .Ls4\n"+
			"\tcmp r5, #5\n\tbeq .Ls5\n"+
			"\tcmp r5, #3\n\tbeq .Ls3\n"+
			"\tcmp r5, #6\n\tbeq .Ls6\n"+
			"\tcmp r5, #7\n\tbeq .Ls7\n",
		"\tcbz r5, .Lstart\n"+
			"\tcmp r5, #5\n\tbeq .Ls5\n"+
			"\tcmp r5, #4\n\tbeq .Ls4\n"+
			"\tcmp r5, #2\n\tbeq .Ls2\n"+
			"\tcmp r5, #3\n\tbeq .Ls3\n"+
			"\tcmp r5, #7\n\tbeq .Ls7\n"+
			"\tcmp r5, #6\n\tbeq .Ls6\n", 1)
	if got := armOptimizeStateDispatch(stateDispatchFixture(), true); got != want {
		t.Fatalf("state dispatch:\n got:\n%s\nwant:\n%s", got, want)
	}
}

func TestArmStateDispatchRejectsFlagConsumer(t *testing.T) {
	bad := strings.Replace(stateDispatchFixture(), ".Ls4:\n\tcmp r6, #46", ".Ls4:\n\tbeq .Ldone", 1)
	if got := armOptimizeStateDispatch(bad, true); got != bad {
		t.Fatalf("flag-reading target must block:\n%s", got)
	}
}

func TestArmStateDispatchKillSwitch(t *testing.T) {
	t.Setenv("TOSCC_NO_ARMSTATEDISPATCH", "1")
	if got := armOptimizeStateDispatch(stateDispatchFixture(), true); got != stateDispatchFixture() {
		t.Fatalf("kill switch ignored:\n%s", got)
	}
	if got := armOptimizeStateDispatch(stateDispatchFixture(), false); got != stateDispatchFixture() {
		t.Fatalf("Thumb-1 must stay unchanged:\n%s", got)
	}
}
