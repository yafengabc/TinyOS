package native32

import (
	"strings"
	"testing"
)

func TestArmPromoteLeafDropsWholeFrame(t *testing.T) {
	src := strings.Join([]string{
		".section .text.f,\"ax\",%progbits",
		"f:",
		"\tpush {r6, r7, lr}",
		"\tsub sp, #8",
		"\tmov r6, r0",
		"\tmovs r7, #0",
		".L2:",
		"\tldr r0, [r6]",
		"\tcbz r0, .L3",
		"\tadds r6, r6, #4",
		"\tb .L2",
		".L3:",
		"\tmov r0, r7",
		"\tadd sp, #8",
		"\tpop {r6, r7, pc}",
		".size f, .-f",
	}, "\n")
	got := armPromoteLeafRegs(src)
	if strings.Contains(got, "push") || strings.Contains(got, "pop {") {
		t.Fatalf("frame must be gone:\n%s", got)
	}
	if !strings.Contains(got, "bx lr") {
		t.Fatalf("return must become bx lr:\n%s", got)
	}
	if strings.Contains(got, "r6") || strings.Contains(got, "r7") {
		t.Fatalf("saved registers must be renamed away:\n%s", got)
	}
	if strings.Contains(got, "sub sp") || strings.Contains(got, "add sp") {
		t.Fatalf("dead frame adjust must be removed:\n%s", got)
	}
}

func TestArmPromoteLeafKeepsFrameWhenSlotsUsed(t *testing.T) {
	src := strings.Join([]string{
		"f:",
		"\tpush {r5, lr}",
		"\tmov r5, r0",
		"\tstr r5, [sp, #4]",
		"\tldr r0, [sp, #4]",
		"\tpop {r5, pc}",
	}, "\n")
	// Renaming r5 would move every slot offset the emitter already fixed, so a
	// function with stack traffic is left exactly as it is.
	if got := armPromoteLeafRegs(src); got != src {
		t.Fatalf("a function that uses stack slots must not be promoted:\n%s", got)
	}
}

func TestArmPromoteLeafSkipsCaller(t *testing.T) {
	src := strings.Join([]string{
		"f:",
		"\tpush {r5, lr}",
		"\tbl g",
		"\tpop {r5, pc}",
	}, "\n")
	if got := armPromoteLeafRegs(src); got != src {
		t.Fatalf("a function with a call must not be promoted:\n%s", got)
	}
}

func TestArmPromoteLeafSkipsMentionedRegister(t *testing.T) {
	src := strings.Join([]string{
		"f:",
		"\tpush {r5, r6, lr}",
		"\tmov r5, r0",
		"\tmov r12, r5",
		"\tmov r3, r12",
		"\tmov r2, r3",
		"\tmov r1, r2",
		"\tpop {r5, r6, pc}",
	}, "\n")
	got := armPromoteLeafRegs(src)
	// r5 and r6 both want a free caller-saved register; the body mentions r12,
	// r3, r2 and r1, so nothing may be renamed.
	if got != src {
		t.Fatalf("all candidates are in use, so nothing may change:\n%s", got)
	}
}

func TestArmPromoteLeafKeepsParity(t *testing.T) {
	src := strings.Join([]string{
		"f:",
		"\tpush {r5, r6, lr}",
		"\tmov r5, r0",
		"\tmov r6, r0",
		"\tadd r0, r5, r6",
		"\tpop {r5, r6, pc}",
	}, "\n")
	got := armPromoteLeafRegs(src)
	if strings.Contains(got, "push") || strings.Contains(got, "r5") || strings.Contains(got, "r6") {
		t.Fatalf("both saved registers must move to caller-saved ones:\n%s", got)
	}
	if !strings.Contains(got, "\tbx lr") {
		t.Fatalf("return must become bx lr:\n%s", got)
	}
}

func TestArmPromoteLeafTokenBoundary(t *testing.T) {
	src := strings.Join([]string{
		"f:",
		"\tpush {r5, lr}",
		"\tmov r5, r10",
		"\tmov r0, r5",
		"\tpop {r5, pc}",
	}, "\n")
	got := armPromoteLeafRegs(src)
	if strings.Contains(got, "push {r5") {
		t.Fatalf("r5 is not mentioned (r10 is), so it should be renamed:\n%s", got)
	}
	if !strings.Contains(got, "r10") {
		t.Fatalf("r10 must survive untouched:\n%s", got)
	}
}
