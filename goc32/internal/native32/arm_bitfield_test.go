package native32

import (
	"strings"
	"testing"
)

func armBitfieldCase(in []string) string {
	src := strings.Join(append([]string{
		".section .text.f,\"ax\",%progbits",
		"f:",
	}, append(in, ".size f, .-f")...), "\n")
	return armShrinkBitfields(src)
}

func TestArmBitfieldFoldsShiftAndMask(t *testing.T) {
	got := armBitfieldCase([]string{
		"\tasrs r0, r10, #2",
		"\tands r4, r0, #15",
		"\tasrs r0, r10, #5",
		"\tands r0, r0, #127",
		"\tadds r8, r8, #1",
	})
	if strings.Contains(got, "asrs") || strings.Contains(got, "ands") {
		t.Fatalf("shift/mask pairs must become extracts:\n%s", got)
	}
	if !strings.Contains(got, "ubfx r4, r10, #2, #4") {
		t.Fatalf("first extract wrong:\n%s", got)
	}
	if !strings.Contains(got, "ubfx r0, r10, #5, #7") {
		t.Fatalf("second extract wrong:\n%s", got)
	}
}

func TestArmBitfieldKeepsLiveShiftedRegister(t *testing.T) {
	got := armBitfieldCase([]string{
		"\tasrs r0, r10, #2",
		"\tands r4, r0, #15",
		"\tstr r0, [r5]",
		"\tadds r8, r8, #1",
	})
	if !strings.Contains(got, "asrs r0, r10, #2") {
		t.Fatalf("shifted value is still live, keep the shift:\n%s", got)
	}
}

func TestArmBitfieldKeepsFlagsConsumer(t *testing.T) {
	got := armBitfieldCase([]string{
		"\tasrs r0, r10, #2",
		"\tands r0, r0, #15",
		"\tbeq .Lx",
		"\tnop",
		".Lx:",
	})
	if strings.Contains(got, "ubfx") {
		t.Fatalf("branch reads the AND's flags, keep the pair:\n%s", got)
	}
}

func TestArmBitfieldRejectsNonContiguousMask(t *testing.T) {
	got := armBitfieldCase([]string{
		"\tasrs r0, r10, #2",
		"\tands r4, r0, #5",
		"\tadds r8, r8, #1",
	})
	if strings.Contains(got, "ubfx") {
		t.Fatalf("0x5 is not a contiguous mask:\n%s", got)
	}
}

func TestArmBitfieldRejectsOverWideMask(t *testing.T) {
	got := armBitfieldCase([]string{
		"\tasrs r0, r10, #31",
		"\tands r4, r0, #3",
		"\tadds r8, r8, #1",
	})
	if strings.Contains(got, "ubfx") {
		t.Fatalf("31+2 bits exceed the register, must not fold:\n%s", got)
	}
}
