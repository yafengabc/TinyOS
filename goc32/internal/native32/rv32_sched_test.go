package native32

import (
	"strings"
	"testing"
)

func TestRV32ScheduleLoadUseRenamesAndMoves(t *testing.T) {
	in := []string{
		"f:",
		"\tlw a0, 0(t1)",
		"\taddi t1, t1, 4",
		"\tadd a4, s1, a0",
		"\tmul a0, s0, t2",
		"\tadd s1, a4, a0",
		"\taddi s0, s0, 1",
		"\tret",
	}
	got := strings.Join(rv32ScheduleLoadUse(in), "\n")
	if strings.Contains(got, "\tmul a0, s0, t2\n") || !strings.Contains(got, "\tmul a2, s0, t2\n") {
		t.Fatalf("candidate destination not renamed to free a2:\n%s", got)
	}
	if !strings.Contains(got, "\tadd s1, a4, a2\n") {
		t.Fatalf("candidate use not renamed:\n%s", got)
	}
	lw := strings.Index(got, "\tlw a0, 0(t1)\n")
	mul := strings.Index(got, "\tmul a2, s0, t2\n")
	use := strings.Index(got, "\tadd a4, s1, a0\n")
	if !(lw >= 0 && mul > lw && mul < use) {
		t.Fatalf("candidate not moved between load and consumer:\n%s", got)
	}
}

func TestRV32ScheduleLoadUseSkipsWhenNoFreeReg(t *testing.T) {
	in := []string{
		"f:",
		"\tlw a0, 0(t1)",
		"\taddi t1, t1, 4",
		"\tadd a4, s1, a0",
		"\tmul a0, s0, t2",
		"\tadd s1, a4, a0",
		"\taddi s0, s0, 1",
		".L2:",
		"\tmv a2, s0",
		"\tmv a3, s0",
		"\tmv a6, s0",
		"\tmv a7, s0",
		"\tmv a1, s0",
		"\tret",
	}
	want := strings.Join(in, "\n")
	got := strings.Join(rv32ScheduleLoadUse(in), "\n")
	if got != want {
		t.Fatalf("scheduled without a free caller-saved register:\n%s", got)
	}
}

func TestRV32ScheduleLoadUseRejectsDependency(t *testing.T) {
	// The candidate reads the loaded value (cannot be moved before its
	// consumer and renamed independently).
	in := []string{
		"f:",
		"\tlw a0, 0(t1)",
		"\tadd a4, s1, a0",
		"\taddi a0, a0, 7",
		"\tadd s1, a4, a0",
		"\tret",
	}
	want := strings.Join(in, "\n")
	got := strings.Join(rv32ScheduleLoadUse(in), "\n")
	if got != want {
		t.Fatalf("dependent candidate was moved:\n%s", got)
	}
}
