package native32

import (
	"strings"
	"testing"
)

func slotRtBase() string {
	return strings.Join([]string{
		"f:",
		"\tpush {r4, lr}",
		"\tldr r1, [r7, #4]",
		"\tstr r1, [sp, #20]",
		"\tldr r1, [r5, #4]",
		"\tldr r0, [sp, #20]",
		"\tldr r2, [sp, #40]",
		"\tblx r12",
		"\tpop {r4, pc}",
		"\t.size f, .-f",
	}, "\n")
}

func TestArmSlotRoundtrip(t *testing.T) {
	got := armEliminateSlotRoundtrip(slotRtBase())
	want := "f:\n\tpush {r4, lr}\n\tldr r0, [r7, #4]\n\tldr r1, [r5, #4]\n\tldr r2, [sp, #40]\n\tblx r12\n\tpop {r4, pc}\n\t.size f, .-f"
	if got != want {
		t.Fatalf("slot roundtrip:\n got:\n%s\nwant:\n%s", got, want)
	}
}

func TestArmSlotRoundtripRejectsOtherSlotUse(t *testing.T) {
	in := strings.Replace(slotRtBase(), "\tblx r12", "\tldr r3, [sp, #20]\n\tblx r12", 1)
	if got := armEliminateSlotRoundtrip(in); got != in {
		t.Fatalf("slot read elsewhere must block the rewrite:\n%s", got)
	}
}

func TestArmSlotRoundtripRejectsTouchedDest(t *testing.T) {
	in := strings.Replace(slotRtBase(), "\tldr r1, [r5, #4]", "\tldr r1, [r5, #4]\n\tadds r0, r0, #1", 1)
	if got := armEliminateSlotRoundtrip(in); got != in {
		t.Fatalf("intervening write of the destination must block:\n%s", got)
	}
}

func TestArmSlotRoundtripRejectsBranch(t *testing.T) {
	in := strings.Replace(slotRtBase(), "\tldr r1, [r5, #4]", "\tbl g\n\tldr r1, [r5, #4]", 1)
	if got := armEliminateSlotRoundtrip(in); got != in {
		t.Fatalf("call between store and load must block:\n%s", got)
	}
}

func TestArmSlotRoundtripRejectsEscapedSlot(t *testing.T) {
	in := strings.Replace(slotRtBase(), "\tldr r2, [sp, #40]", "\tadd r3, sp, #20\n\tldr r2, [sp, #40]", 1)
	if got := armEliminateSlotRoundtrip(in); got != in {
		t.Fatalf("escaped slot address must block:\n%s", got)
	}
}

func TestArmSlotRoundtripKillSwitch(t *testing.T) {
	t.Setenv("TOSCC_NO_ARMSLOTRT", "1")
	if got := armEliminateSlotRoundtrip(slotRtBase()); got != slotRtBase() {
		t.Fatalf("kill switch ignored:\n%s", got)
	}
}
