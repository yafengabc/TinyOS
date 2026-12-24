package native32

import (
	"strings"
	"testing"
)

func armTailCallCase(in []string) string {
	src := strings.Join(append([]string{
		".section .text.crc16,\"ax\",%progbits",
		".globl crc16",
		".thumb_func",
		"crc16:",
	}, append(in, ".size crc16, .-crc16")...), "\n")
	return armForwardTailCalls(src)
}

func TestArmTailCallWrapper(t *testing.T) {
	got := armTailCallCase([]string{
		"\tpush {lr}",
		"\tsub sp, #4",
		".Lcrc16_entry:",
		"\tbl crcu16",
		".Lret_crc16:",
		"\tadd sp, #4",
		"\tpop {pc}",
	})
	if !strings.Contains(got, "goc32jmp crcu16") {
		t.Fatalf("forwarding wrapper must become a tail branch:\n%s", got)
	}
	if strings.Contains(got, "push") || strings.Contains(got, "pop") || strings.Contains(got, "\tbl ") {
		t.Fatalf("frame and call must disappear:\n%s", got)
	}
	if !strings.Contains(got, "crc16:") || !strings.Contains(got, ".globl crc16") {
		t.Fatalf("symbol directives must survive:\n%s", got)
	}
}

func TestArmTailCallKeepsRealWork(t *testing.T) {
	got := armTailCallCase([]string{
		"\tpush {lr}",
		"\tsub sp, #4",
		".Lcrc16_entry:",
		"\tuxtb r0, r0",
		"\tbl crcu16",
		".Lret_crc16:",
		"\tadd sp, #4",
		"\tpop {pc}",
	})
	if strings.Contains(got, "goc32jmp crcu16") {
		t.Fatalf("function does work of its own, keep the call:\n%s", got)
	}
}

func TestArmTailCallKeepsTwoCalls(t *testing.T) {
	got := armTailCallCase([]string{
		"\tpush {lr}",
		"\tsub sp, #8",
		".Lcrc16_entry:",
		"\tbl crcu16",
		"\tstr r0, [sp, #0]",
		"\tbl crcu16",
		".Lret_crc16:",
		"\tadd sp, #8",
		"\tpop {pc}",
	})
	if strings.Contains(got, "goc32jmp crcu16") {
		t.Fatalf("more than one call, not a forwarder:\n%s", got)
	}
}

func TestArmTailCallKeepsReferencedReturnLabel(t *testing.T) {
	got := armTailCallCase([]string{
		"\tpush {lr}",
		"\tsub sp, #4",
		"\tcmp r0, #0",
		"\tbeq .Lret_crc16",
		".Lcrc16_entry:",
		"\tbl crcu16",
		".Lret_crc16:",
		"\tadd sp, #4",
		"\tpop {pc}",
	})
	if strings.Contains(got, "goc32jmp crcu16") {
		t.Fatalf("return label is a branch target, keep the body:\n%s", got)
	}
}

func TestArmTailCallKeepsMismatchedFrame(t *testing.T) {
	got := armTailCallCase([]string{
		"\tpush {r4, lr}",
		"\tsub sp, #8",
		".Lcrc16_entry:",
		"\tbl crcu16",
		".Lret_crc16:",
		"\tadd sp, #4",
		"\tpop {r4, pc}",
	})
	if strings.Contains(got, "goc32jmp crcu16") {
		t.Fatalf("unbalanced frame, keep the body:\n%s", got)
	}
}
