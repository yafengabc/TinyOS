package native32

import (
	"strings"
	"testing"
)

func sphBody(lines ...string) string {
	return strings.Join(lines, "\n")
}

func TestArmSpHoistLiftsSlotLoad(t *testing.T) {
	src := sphBody(
		"f:",
		"\tpush {r4, r5, lr}",
		"\tstr r0, [sp, #4]",
		"\tmovs r5, #0",
		".Lh:",
		"\tcmp r5, #8",
		"\tbhs .Lx",
		".Lb:",
		"\tldr r3, [sp, #4]",
		"\tldrsh r4, [r3, r5, lsl #1]",
		"\tadds r5, r5, #1",
		"\tcmp r5, #8",
		"\tblo .Lb",
		".Lx:",
		"\tpop {r4, r5, pc}",
	)
	got := armSpHoistTest(src)
	// The load moves above the back-edge target, so one copy runs per entry.
	if strings.Index(got, "\tldr r3, [sp, #4]") > strings.Index(got, ".Lb:") {
		t.Fatalf("slot load should be hoisted above the loop body:\n%s", got)
	}
	if strings.Count(got, "\tldr r3, [sp, #4]") != 1 {
		t.Fatalf("the loop copy must be gone:\n%s", got)
	}
}

func TestArmSpHoistKeepsStoredSlot(t *testing.T) {
	src := sphBody(
		"f:",
		"\tpush {r4, r5, lr}",
		"\tstr r0, [sp, #4]",
		"\tmovs r5, #0",
		".Lh:",
		"\tcmp r5, #8",
		"\tbhs .Lx",
		".Lb:",
		"\tldr r3, [sp, #4]",
		"\tstr r4, [sp, #4]",
		"\tldrsh r4, [r3, r5, lsl #1]",
		"\tadds r5, r5, #1",
		"\tcmp r5, #8",
		"\tblo .Lb",
		".Lx:",
		"\tpop {r4, r5, pc}",
	)
	got := armSpHoistTest(src)
	if !strings.Contains(got, "\tldr r3, [sp, #4]\n\tstr r4, [sp, #4]") {
		t.Fatalf("a slot written in the loop is not invariant:\n%s", got)
	}
}

func TestArmSpHoistKeepsReusedRegister(t *testing.T) {
	src := sphBody(
		"f:",
		"\tpush {r4, r5, lr}",
		"\tstr r0, [sp, #4]",
		"\tmovs r5, #0",
		".Lh:",
		"\tcmp r5, #8",
		"\tbhs .Lx",
		".Lb:",
		"\tldr r3, [sp, #4]",
		"\tldr r3, [r3]",
		"\tadds r5, r5, #1",
		"\tcmp r5, #8",
		"\tblo .Lb",
		".Lx:",
		"\tpop {r4, r5, pc}",
	)
	got := armSpHoistTest(src)
	if strings.Count(got, "\tldr r3, [sp, #4]") != 1 {
		t.Fatalf("a register reused inside the loop is not a private cache:\n%s", got)
	}
	if strings.Count(got, "\tldr r3, [r3]") != 1 {
		t.Fatalf("the body must stay intact:\n%s", got)
	}
}

func TestArmSpHoistKeepsSideEntry(t *testing.T) {
	src := sphBody(
		"f:",
		"\tpush {r4, r5, lr}",
		"\tstr r0, [sp, #4]",
		"\tb .Lmid",
		"\tmovs r5, #0",
		".Lh:",
		"\tcmp r5, #8",
		"\tbhs .Lx",
		".Lb:",
		"\tldr r3, [sp, #4]",
		".Lmid:",
		"\tldrsh r4, [r3, r5, lsl #1]",
		"\tadds r5, r5, #1",
		"\tcmp r5, #8",
		"\tblo .Lb",
		".Lx:",
		"\tpop {r4, r5, pc}",
	)
	got := armSpHoistTest(src)
	if strings.Count(got, "\tldr r3, [sp, #4]") != 1 {
		t.Fatalf("a side entry past the load forbids hoisting:\n%s", got)
	}
}

func TestArmSpHoistKeepsCall(t *testing.T) {
	src := sphBody(
		"f:",
		"\tpush {r4, r5, lr}",
		"\tstr r0, [sp, #4]",
		"\tmovs r5, #0",
		".Lh:",
		"\tcmp r5, #8",
		"\tbhs .Lx",
		".Lb:",
		"\tldr r3, [sp, #4]",
		"\tldr r0, [r3]",
		"\tbl g",
		"\tadds r5, r5, #1",
		"\tcmp r5, #8",
		"\tblo .Lb",
		".Lx:",
		"\tpop {r4, r5, pc}",
	)
	got := armSpHoistTest(src)
	if strings.Count(got, "\tldr r3, [sp, #4]") != 1 {
		t.Fatalf("a call in the loop forbids hoisting:\n%s", got)
	}
}

// armSpHoistTest runs the pass over a single hand-written function body.
func armSpHoistTest(src string) string {
	full := strings.Join([]string{
		".section .text.f,\"ax\",%progbits",
		src,
		".size f, .-f",
	}, "\n")
	return armHoistLoopSlotLoads(full)
}
