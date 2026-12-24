package native32

import (
	"strings"
	"testing"
)

func redundantLoadBase() string {
	return strings.Join([]string{
		"f:",
		"\tpush {r5, r6, r7, r8, lr}",
		".L1:",
		"\tldrb r0, [r8]",
		"\tcbnz r0, .L5",
		"\tb .L4",
		".L5:",
		"\tcmp r5, #1",
		"\tbne .L2",
		"\tb .L4",
		".L2:",
		"\tldrb r6, [r8]",
		"\tcmp r6, #44",
		"\tbne .L3",
		".L3:",
		"\tadds r8, r8, #1",
		"\tb .L1",
		".L4:",
		"\tmov r0, r5",
		"\tpop {r5, r6, r7, r8, pc}",
		"\t.size f, .-f",
	}, "\n")
}

func TestArmEliminateRedundantLoad(t *testing.T) {
	got := armEliminateRedundantLoad(redundantLoadBase())
	want := "f:\n\tpush {r5, r6, r7, r8, lr}\n.L1:\n\tldrb r6, [r8]\n\tcbnz r6, .L5\n\tb .L4\n.L5:\n\tcmp r5, #1\n\tbne .L2\n\tb .L4\n.L2:\n\tcmp r6, #44\n\tbne .L3\n.L3:\n\tadds r8, r8, #1\n\tb .L1\n.L4:\n\tmov r0, r5\n\tpop {r5, r6, r7, r8, pc}\n\t.size f, .-f"
	if got != want {
		t.Fatalf("redundant load:\n got:\n%s\nwant:\n%s", got, want)
	}
}

func TestArmEliminateRedundantLoadRejectsSharedLabel(t *testing.T) {
	in := strings.Replace(redundantLoadBase(), ".L3:\n", ".L3:\n\tb .L2\n", 1)
	if got := armEliminateRedundantLoad(in); got != in {
		t.Fatalf("shared second-load label must block:\n%s", got)
	}
}

func TestArmEliminateRedundantLoadRejectsStoreOnPath(t *testing.T) {
	in := strings.Replace(redundantLoadBase(), "\tcmp r5, #1", "\tstr r6, [r7, #4]\n\tcmp r5, #1", 1)
	if got := armEliminateRedundantLoad(in); got != in {
		t.Fatalf("memory access on path must block:\n%s", got)
	}
}

func TestArmEliminateRedundantLoadRejectsExitUse(t *testing.T) {
	in := strings.Replace(redundantLoadBase(), "\tmov r0, r5", "\tadds r0, r6, #1", 1)
	if got := armEliminateRedundantLoad(in); got != in {
		t.Fatalf("exit block reading the new destination must block:\n%s", got)
	}
}

func TestArmEliminateRedundantLoadLeafEpilogue(t *testing.T) {
	in := strings.Replace(redundantLoadBase(), "\tpop {r5, r6, r7, r8, pc}", "\tpop {r5, r6, r7, r8}\n\tbx lr", 1)
	got := armEliminateRedundantLoad(in)
	if !strings.Contains(got, "\tldrb r6, [r8]\n\tcbnz r6, .L5") || strings.Count(got, "ldrb r6, [r8]") != 1 {
		t.Fatalf("leaf epilogue (pop then bx lr) must allow the fold:\n%s", got)
	}
}

func TestArmEliminateRedundantLoadKillSwitch(t *testing.T) {
	t.Setenv("TOSCC_NO_ARMRELOAD", "1")
	if got := armEliminateRedundantLoad(redundantLoadBase()); got != redundantLoadBase() {
		t.Fatalf("kill switch ignored:\n%s", got)
	}
}
