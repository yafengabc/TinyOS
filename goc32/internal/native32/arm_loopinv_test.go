package native32

import (
	"strings"
	"testing"
)

func loopInvBase() []string {
	return []string{
		"f:",
		"\tmov r9, r1",
		"\tmov r11, r2",
		".Lf_entry:",
		".Lh:",
		"\tcmp r8, r6",
		"\tbhs .Lx",
		".Lb:",
		"\tmul r2, r7, r6",
		"\tadds r12, r2, r8",
		"\tldrsh r4, [r11, r12, lsl #1]",
		"\tadds r12, r2, r5",
		"\tadds r2, r9, r12, lsl #2",
		"\tldr r12, [r2]",
		"\tstr r0, [r2]",
		"\tadds r8, r8, #1",
		"\tcmp r8, r6",
		"\tblo .Lb",
		".Lx:",
		"\tbx lr",
	}
}

func TestArmLoopHoistMulScratch(t *testing.T) {
	got := armHoistLoopMulScratch(strings.Join(loopInvBase(), "\n"))
	if !strings.Contains(got, "\tmul r1, r7, r6\n") {
		t.Fatalf("mul should move to the free scratch r1:\n%s", got)
	}
	if strings.Contains(got, "mul r2, r7, r6") {
		t.Fatalf("the loop copy of mul must disappear:\n%s", got)
	}
	if !strings.Contains(got, "\tadds r12, r1, r8") || !strings.Contains(got, "\tadds r12, r1, r5") {
		t.Fatalf("both reads of the mul result must use the scratch:\n%s", got)
	}
	if !strings.Contains(got, "\tadds r2, r9, r12, lsl #2") {
		t.Fatalf("the later write of r2 must stay in place:\n%s", got)
	}
	if strings.Index(got, "mul r1, r7, r6") > strings.Index(got, ".Lb:") {
		t.Fatalf("the hoisted mul must sit above the loop label:\n%s", got)
	}
}

func TestArmLoopHoistMulRejectsLiveScratch(t *testing.T) {
	in := loopInvBase()
	in = append(in, "\tmov r0, r3") // keeps r3 live; r1 only prologue, so r1 still free
	// Make every candidate except the destination live/used.
	in = append(in, "\tadds r1, r0, r3", "\tadds r12, r1, r0")
	got := armHoistLoopMulScratch(strings.Join(in, "\n"))
	if strings.Contains(got, "mul r1, r7, r6") || strings.Contains(got, "mul r3, r7, r6") ||
		strings.Contains(got, "mul r12, r7, r6") {
		t.Fatalf("a live scratch register must not be used:\n%s", got)
	}
}

func TestArmLoopHoistMulRejectsCall(t *testing.T) {
	in := loopInvBase()
	in[12] = "\tbl g"
	got := armHoistLoopMulScratch(strings.Join(in, "\n"))
	if got != strings.Join(in, "\n") {
		t.Fatalf("a loop with a call must not hoist:\n%s", got)
	}
}

func TestArmLoopHoistMulRejectsExternalEntry(t *testing.T) {
	in := []string{
		"f:",
		"\tmov r9, r1",
		"\tmov r11, r2",
		".Lf_entry:",
		".Lh:",
		"\tcmp r8, r6",
		"\tbhs .Lx",
		"\tb .Lb",
		".Lb:",
		"\tmul r2, r7, r6",
		"\tadds r12, r2, r8",
		"\tadds r2, r9, r12, lsl #2",
		"\tadds r8, r8, #1",
		"\tcmp r8, r6",
		"\tblo .Lb",
		".Lx:",
		"\tbx lr",
	}
	got := armHoistLoopMulScratch(strings.Join(in, "\n"))
	if got != strings.Join(in, "\n") {
		t.Fatalf("a side entry must block hoisting:\n%s", got)
	}
}

func TestArmLoopHoistAddrSeq(t *testing.T) {
	in := armHoistLoopMulScratch(strings.Join(loopInvBase(), "\n"))
	got := armHoistLoopAddrSeq(in)
	idx := strings.Index(got, ".Lb:")
	if idx < 0 {
		t.Fatalf("loop label missing:\n%s", got)
	}
	head, body := got[:idx], got[idx:]
	if !strings.Contains(head, "\tmul r1, r7, r6") ||
		!strings.Contains(head, "\tadds r12, r1, r5") ||
		!strings.Contains(head, "\tadds r2, r9, r12, lsl #2") {
		t.Fatalf("both invariants must be above the header:\n%s", got)
	}
	if strings.Contains(body, "adds r12, r1, r5") || strings.Contains(body, "adds r2, r9, r12, lsl #2") {
		t.Fatalf("the address sequence must disappear from the body:\n%s", got)
	}
	if !strings.Contains(body, "\tadds r12, r1, r8") || !strings.Contains(body, "\tldr r12, [r2]") {
		t.Fatalf("the remaining body must be intact:\n%s", got)
	}
}

func TestArmLoopHoistAddrSeqRejectsExtraWriter(t *testing.T) {
	in := armHoistLoopMulScratch(strings.Join(loopInvBase(), "\n"))
	in = strings.Replace(in, "\tldr r12, [r2]", "\tadds r2, r2, #1\n\tldr r12, [r2]", 1)
	got := armHoistLoopAddrSeq(in)
	if got != in {
		t.Fatalf("a second writer of the carried register must block hoisting:\n%s", got)
	}
}

func TestArmLoopHoistAddrSeqRejectsFlagReader(t *testing.T) {
	in := armHoistLoopMulScratch(strings.Join(loopInvBase(), "\n"))
	in = strings.Replace(in, "\tldr r12, [r2]", "\tbeq .Lx\n\tldr r12, [r2]", 1)
	got := armHoistLoopAddrSeq(in)
	if got != in {
		t.Fatalf("flags consumed right after the pair must block hoisting:\n%s", got)
	}
}

func TestArmLoopHoistAddrSeqRejectsTempRead(t *testing.T) {
	in := armHoistLoopMulScratch(strings.Join(loopInvBase(), "\n"))
	in = strings.Replace(in, "\tadds r12, r1, r8", "\tadds r0, r12, r8", 1)
	got := armHoistLoopAddrSeq(in)
	if got != in {
		t.Fatalf("a read of the temporary before its write must block hoisting:\n%s", got)
	}
}

func TestArmLoopHoistMulScratchRetWideSkipsR1(t *testing.T) {
	in := append(loopInvBase(), "\tadds r0, r3, #1")
	got := armHoistLoopMulScratchRet(strings.Join(in, "\n"), true)
	if strings.Contains(got, "mul r1, r7, r6") {
		t.Fatalf("r1 is the high word of a 64-bit return, not scratch:\n%s", got)
	}
}

func TestArmLoopHoistAddrSeqRejectsReturnRegs(t *testing.T) {
	in := armHoistLoopMulScratch(strings.Join(loopInvBase(), "\n"))
	// Turn the carried destination into a return register while keeping the
	// shape intact; the pass must not carry r0/r1 across the loop.
	in = strings.ReplaceAll(in, "\tadds r2, r9, r12, lsl #2", "\tadds r0, r9, r12, lsl #2")
	in = strings.ReplaceAll(in, "[r2]", "[r0]")
	got := armHoistLoopAddrSeq(in)
	if got != in {
		t.Fatalf("return registers must not be carried across a loop:\n%s", got)
	}
}

func TestArmLoopHoistKillSwitches(t *testing.T) {
	base := strings.Join(loopInvBase(), "\n")
	t.Setenv("TOSCC_NO_ARMLOOPMUL", "1")
	if got := armHoistLoopMulScratch(base); got != base {
		t.Fatalf("mul kill switch ignored:\n%s", got)
	}
	t.Setenv("TOSCC_NO_ARMLOOPMUL", "")
	mid := armHoistLoopMulScratch(base)
	t.Setenv("TOSCC_NO_ARMLOOPADDR", "1")
	if got := armHoistLoopAddrSeq(mid); got != mid {
		t.Fatalf("addr kill switch ignored:\n%s", got)
	}
}
