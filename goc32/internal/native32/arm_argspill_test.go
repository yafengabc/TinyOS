package native32

import (
	"strings"
	"testing"
)

func armArgSpillCase(in []string) string {
	src := strings.Join(append([]string{
		".section .text.f,\"ax\",%progbits",
		".globl f",
		".thumb_func",
		"f:",
	}, append(in, ".size f, .-f")...), "\n")
	return armDropDeadArgSpills(src)
}

func TestArmArgSpillWrapper(t *testing.T) {
	got := armArgSpillCase([]string{
		"\tpush {lr}",
		"\tsub sp, #20",
		"\tstr r0, [sp, #8]",
		"\tstr r1, [sp, #12]",
		".Lf_entry:",
		"\tldr r0, [sp, #8]",
		"\tldr r1, [sp, #12]",
		"\tbl g",
		"\tadd sp, #20",
		"\tpop {pc}",
	})
	if strings.Contains(got, "[sp, #8]") || strings.Contains(got, "[sp, #12]") {
		t.Fatalf("dead argument spills must disappear:\n%s", got)
	}
	if !strings.Contains(got, "bl g") {
		t.Fatalf("call must survive:\n%s", got)
	}
}

func TestArmArgSpillKeepsBranchTarget(t *testing.T) {
	got := armArgSpillCase([]string{
		"\tsub sp, #20",
		"\tstr r0, [sp, #8]",
		".Lf_entry:",
		"\tldr r0, [sp, #8]",
		"\tb .Lf_entry",
	})
	if !strings.Contains(got, "[sp, #8]") {
		t.Fatalf("entry label is a branch target, keep the slot:\n%s", got)
	}
}

func TestArmArgSpillKeepsReusedSlot(t *testing.T) {
	got := armArgSpillCase([]string{
		"\tsub sp, #20",
		"\tstr r0, [sp, #8]",
		".Lf_entry:",
		"\tldr r0, [sp, #8]",
		"\tbl g",
		"\tldr r0, [sp, #8]",
	})
	if !strings.Contains(got, "str r0, [sp, #8]") {
		t.Fatalf("slot is read twice, keep the store:\n%s", got)
	}
	if strings.Count(got, "ldr r0, [sp, #8]") != 1 {
		t.Fatalf("the entry reload is still dead, only the later read stays:\n%s", got)
	}
}

func TestArmArgSpillKeepsClobberedRegister(t *testing.T) {
	got := armArgSpillCase([]string{
		"\tsub sp, #20",
		"\tstr r0, [sp, #8]",
		"\tmovs r0, #0",
		".Lf_entry:",
		"\tldr r0, [sp, #8]",
		"\tbl g",
	})
	if !strings.Contains(got, "[sp, #8]") {
		t.Fatalf("register changed between store and load, keep both:\n%s", got)
	}
}

func TestArmArgSpillKeepsEscapedFrame(t *testing.T) {
	got := armArgSpillCase([]string{
		"\tsub sp, #20",
		"\tstr r0, [sp, #8]",
		"\tadd r0, sp, #8",
		".Lf_entry:",
		"\tldr r0, [sp, #8]",
		"\tbl g",
	})
	if !strings.Contains(got, "[sp, #8]") {
		t.Fatalf("frame address escaped, keep the slot:\n%s", got)
	}
}

func TestArmArgSpillKeepsDifferentRegister(t *testing.T) {
	got := armArgSpillCase([]string{
		"\tsub sp, #20",
		"\tstr r0, [sp, #8]",
		".Lf_entry:",
		"\tldr r5, [sp, #8]",
		"\tbl g",
	})
	if !strings.Contains(got, "[sp, #8]") {
		t.Fatalf("load reads into another register, keep both:\n%s", got)
	}
}
