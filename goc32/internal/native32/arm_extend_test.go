package native32

import (
	"strings"
	"testing"
)

func armExtendCase(name string, in []string) string {
	src := strings.Join(append([]string{
		".section .text.f,\"ax\",%progbits",
		"f:",
	}, append(in, ".size f, .-f")...), "\n")
	return armDropRedundantExtend(src)
}

func TestArmDropExtendAfterMask(t *testing.T) {
	got := armExtendCase("mask", []string{
		"\tands r0, r8, #127",
		"\tuxth r0, r0",
	})
	if strings.Contains(got, "uxth") {
		t.Fatalf("uxth after a 7-bit mask is redundant:\n%s", got)
	}
}

func TestArmDropExtendAfterWiderMask(t *testing.T) {
	got := armExtendCase("wide", []string{
		"\tands r0, r0, #511",
		"\tuxtb r0, r0",
	})
	if !strings.Contains(got, "uxtb") {
		t.Fatalf("511 does not fit a byte:\n%s", got)
	}
}

func TestArmDropExtendWidenChain(t *testing.T) {
	got := armExtendCase("chain", []string{
		"\tuxtb r0, r1",
		"\tuxth r0, r0",
	})
	if strings.Contains(got, "uxth") {
		t.Fatalf("uxth after uxtb is redundant:\n%s", got)
	}
	got = armExtendCase("narrow", []string{
		"\tuxth r0, r1",
		"\tuxtb r0, r0",
	})
	if !strings.Contains(got, "uxtb") {
		t.Fatalf("uxtb must survive after uxth: the value is 16-bit wide:\n%s", got)
	}
}

func TestArmDropExtendAfterSignLoad(t *testing.T) {
	got := armExtendCase("sxth", []string{
		"\tldrsb r2, [r3]",
		"\tsxth r2, r2",
	})
	if strings.Contains(got, "sxth") {
		t.Fatalf("sxth after ldrsb is redundant:\n%s", got)
	}
	got = armExtendCase("ldrh", []string{
		"\tldrh r2, [r3]",
		"\tuxtb r2, r2",
	})
	if !strings.Contains(got, "uxtb") {
		t.Fatalf("uxtb must survive after ldrh:\n%s", got)
	}
}

func TestArmDropExtendStopsAtLabel(t *testing.T) {
	got := armExtendCase("label", []string{
		"\tands r0, r8, #127",
		".Linside:",
		"\tuxth r0, r0",
	})
	if !strings.Contains(got, "uxth") {
		t.Fatalf("a label can be entered from elsewhere; the mask does not reach it:\n%s", got)
	}
}

func TestArmDropExtendStopsAtWrite(t *testing.T) {
	got := armExtendCase("write", []string{
		"\tands r0, r8, #127",
		"\tmov r0, r1",
		"\tuxth r0, r0",
	})
	if !strings.Contains(got, "uxth") {
		t.Fatalf("the mask was overwritten:\n%s", got)
	}
}

func TestArmDropExtendLooksPastOtherRegisters(t *testing.T) {
	got := armExtendCase("others", []string{
		"\tands r0, r8, #127",
		"\tstr r1, [sp, #4]",
		"\tmov r6, r2",
		"\tuxth r0, r0",
	})
	if strings.Contains(got, "uxth") {
		t.Fatalf("unrelated instructions must not hide the mask:\n%s", got)
	}
}

func TestArmDropExtendStopsAtBranch(t *testing.T) {
	got := armExtendCase("branch", []string{
		"\tands r0, r8, #127",
		"\tbeq .Lx",
		"\tuxth r0, r0",
		".Lx:",
	})
	if !strings.Contains(got, "uxth") {
		t.Fatalf("a branch ends the straight-line block:\n%s", got)
	}
}
