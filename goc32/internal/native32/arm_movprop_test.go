package native32

import (
	"strings"
	"testing"
)

func armMovPropCase(in []string) string {
	src := strings.Join(append([]string{
		".section .text.f,\"ax\",%progbits",
		"f:",
	}, append(in, ".size f, .-f")...), "\n")
	return armPropagateMoves(src)
}

func TestArmMovPropIntoIndex(t *testing.T) {
	got := armMovPropCase([]string{
		"\tmov r1, r0",
		"\tldrsh r12, [r3, r1, lsl #1]",
		"\tmul r0, r4, r12",
	})
	if strings.Contains(got, "mov r1, r0") {
		t.Fatalf("copy before the access must disappear:\n%s", got)
	}
	if !strings.Contains(got, "ldrsh r12, [r3, r0, lsl #1]") {
		t.Fatalf("access must index with the original register:\n%s", got)
	}
}

func TestArmMovPropRenameProducer(t *testing.T) {
	got := armMovPropCase([]string{
		"\tmul r0, r4, r12",
		"\tmov r10, r0",
		"\tadds r2, r2, #1",
		"\tstr r10, [r2]",
	})
	if strings.Contains(got, "mov r10, r0") {
		t.Fatalf("copy of a fresh product must fold into the mul:\n%s", got)
	}
	if !strings.Contains(got, "mul r10, r4, r12") {
		t.Fatalf("product must be computed straight into its home:\n%s", got)
	}
}

func TestArmMovPropKeepsLiveCopy(t *testing.T) {
	got := armMovPropCase([]string{
		"\tmov r1, r0",
		"\tldrsh r12, [r3, r1, lsl #1]",
		"\tadds r5, r1, #1",
	})
	if !strings.Contains(got, "mov r1, r0") {
		t.Fatalf("the copy is still read afterwards:\n%s", got)
	}
}

func TestArmMovPropKeepsCalleeSavedAcrossLabel(t *testing.T) {
	got := armMovPropCase([]string{
		"\tmov r7, r0",
		"\tldr r1, [r3, r7, lsl #2]",
		".Lx:",
		"\tstr r7, [sp]",
	})
	if !strings.Contains(got, "mov r7, r0") {
		t.Fatalf("r7 may be live across the label:\n%s", got)
	}
}

func TestArmMovPropKeepsSelfOverwrite(t *testing.T) {
	got := armMovPropCase([]string{
		"\tmov r1, r0",
		"\tldr r1, [r3, r1, lsl #2]",
	})
	if !strings.Contains(got, "mov r1, r0") {
		t.Fatalf("the access would read and overwrite the same register:\n%s", got)
	}
}

func TestArmMovPropKeepsOverlappingMul(t *testing.T) {
	got := armMovPropCase([]string{
		"\tmul r0, r0, r12",
		"\tmov r10, r0",
		"\tadds r2, r2, #1",
	})
	if !strings.Contains(got, "mov r10, r0") {
		t.Fatalf("the product reads its own destination:\n%s", got)
	}
}

func TestArmMovPropFoldsVolatileAtLabel(t *testing.T) {
	got := armMovPropCase([]string{
		"\tmov r1, r0",
		"\tldr r2, [r3, r1, lsl #2]",
		".Lx:",
	})
	if strings.Contains(got, "mov r1, r0") {
		t.Fatalf("a volatile value does not survive a label:\n%s", got)
	}
}
