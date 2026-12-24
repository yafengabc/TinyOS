package native32

import (
	"strings"
	"testing"
)

func hoistBody(lines ...string) string {
	return strings.Join(lines, "\n")
}

func TestHoistLoopInvariantMul(t *testing.T) {
	src := hoistBody(
		"matrix_mul:",
		"\tpush {r4, r5}",
		".Lh:",
		"\tcmp r8, r6",
		"\tbhs .Lx",
		".Lb:",
		"\tmul r2, r7, r6",
		"\tadd r3, r9, r2",
		"\tldr r12, [r3]",
		"\tadds r8, r8, #1",
		"\tcmp r8, r6",
		"\tblo .Lb",
		".Lx:",
		"\tpop {r4, r5}",
		"\tbx lr",
	)
	got := armHoistLoopInvariants(src)
	if strings.Count(got, "mul r2, r7, r6") != 1 {
		t.Fatalf("mul should appear once:\n%s", got)
	}
	// In a rotated loop the body label is the back-edge target, so the hoisted
	// definition lands just above it and runs once per entry, not per trip.
	if strings.Index(got, "mul r2, r7, r6") > strings.Index(got, ".Lb:") {
		t.Fatalf("mul should run outside the loop body:\n%s", got)
	}
}

func TestHoistKeepsClobberedDest(t *testing.T) {
	// The matrix inner loop reuses r2 for the ldrsh result, so the mul can not
	// be hoisted into it.
	src := hoistBody(
		"f:",
		".Lh:",
		"\tcmp r8, r6",
		"\tbhs .Lx",
		".Lb:",
		"\tmul r2, r7, r6",
		"\tadd r3, r9, r2",
		"\tldrsh r2, [r10, r4, lsl #1]",
		"\tadds r8, r8, #1",
		"\tcmp r8, r6",
		"\tblo .Lb",
		".Lx:",
		"\tbx lr",
	)
	if got := armHoistLoopInvariants(src); got != src {
		t.Fatalf("clobbered destination must not hoist:\n%s", got)
	}
}

func TestHoistRefusesSideEntry(t *testing.T) {
	src := hoistBody(
		"f:",
		"\tb .Lb",
		".Lh:",
		"\tcmp r8, r6",
		"\tbhs .Lx",
		".Lb:",
		"\tmul r2, r7, r6",
		"\tadd r3, r9, r2",
		"\tadds r8, r8, #1",
		"\tcmp r8, r6",
		"\tblo .Lb",
		".Lx:",
		"\tbx lr",
	)
	if got := armHoistLoopInvariants(src); got != src {
		t.Fatalf("loop with a side entry must not hoist:\n%s", got)
	}
}

func TestHoistRefusesCall(t *testing.T) {
	src := hoistBody(
		"f:",
		".Lh:",
		"\tcmp r8, r6",
		"\tbhs .Lx",
		".Lb:",
		"\tmul r2, r7, r6",
		"\tbl g",
		"\tadd r3, r9, r2",
		"\tadds r8, r8, #1",
		"\tcmp r8, r6",
		"\tblo .Lb",
		".Lx:",
		"\tbx lr",
	)
	if got := armHoistLoopInvariants(src); got != src {
		t.Fatalf("loop with a call must not hoist:\n%s", got)
	}
}

func TestHoistAddsNeedsFlagKill(t *testing.T) {
	withCmp := hoistBody(
		"f:",
		".Lh:",
		"\tcmp r8, r6",
		"\tbhs .Lx",
		".Lb:",
		"\tadds r3, r9, r7",
		"\tldr r12, [r3]",
		"\tadds r8, r8, #1",
		"\tcmp r8, r6",
		"\tblo .Lb",
		".Lx:",
		"\tbx lr",
	)
	if got := armHoistLoopInvariants(withCmp); strings.Count(got, "adds r3, r9, r7") != 1 ||
		strings.Index(got, "adds r3, r9, r7") > strings.Index(got, ".Lb:") {
		t.Fatalf("adds should hoist when the header kills flags:\n%s", got)
	}
	noCmp := hoistBody(
		"f:",
		".Lh:",
		"\tldr r0, [r1]",
		"\tbhs .Lx",
		".Lb:",
		"\tbne .Lz",
		"\tadds r3, r9, r7",
		"\tldr r12, [r3]",
		"\tadds r8, r8, #1",
		"\tcmp r8, r6",
		"\tblo .Lb",
		".Lx:",
		"\tbx lr",
	)
	if got := armHoistLoopInvariants(noCmp); got != noCmp {
		t.Fatalf("adds must stay when it would clobber live flags:\n%s", got)
	}
}

func TestHoistAddsKeepsFlagReader(t *testing.T) {
	src := hoistBody(
		"f:",
		".Lh:",
		"\tcmp r8, r6",
		"\tbhs .Lx",
		".Lb:",
		"\tadds r3, r9, r7",
		"\tbne .Lx",
		"\tldr r12, [r3]",
		"\tadds r8, r8, #1",
		"\tcmp r8, r6",
		"\tblo .Lb",
		".Lx:",
		"\tbx lr",
	)
	if got := armHoistLoopInvariants(src); got != src {
		t.Fatalf("adds flags are read by the following branch; it must stay:\n%s", got)
	}
}

func TestHoistKillSwitch(t *testing.T) {
	t.Setenv("TOSCC_NO_ARMLOOPHOIST", "1")
	src := hoistBody(
		"f:",
		".Lh:",
		"\tcmp r8, r6",
		"\tbhs .Lx",
		".Lb:",
		"\tmul r2, r7, r6",
		"\tadd r3, r9, r2",
		"\tadds r8, r8, #1",
		"\tcmp r8, r6",
		"\tblo .Lb",
		".Lx:",
		"\tbx lr",
	)
	if got := armHoistLoopInvariants(src); got != src {
		t.Fatalf("kill switch ignored:\n%s", got)
	}
}
