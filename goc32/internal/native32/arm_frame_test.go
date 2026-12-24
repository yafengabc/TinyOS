package native32

import (
	"strings"
	"testing"
)

func TestArmShrinkFrameSpace(t *testing.T) {
	src := "f:\n" +
		"\tpush {r5, lr}\n" +
		"\tsub sp, #32\n" +
		"\tbl foo\n" +
		"\tstr r0, [sp, #12]\n" +
		"\tldr r1, [sp, #12]\n" +
		"\tadd sp, #32\n" +
		"\tpop {r5, pc}\n"
	out := armShrinkFrameSpace(src)
	if !strings.Contains(out, "\tsub sp, #16\n") || !strings.Contains(out, "\tadd sp, #16\n") {
		t.Fatalf("frame not shrunk to cover highest slot:\n%s", out)
	}
	if !strings.Contains(out, "\tstr r0, [sp, #12]\n") {
		t.Fatalf("offsets must stay unchanged:\n%s", out)
	}
}

func TestArmShrinkFrameSpaceAlignmentAndRemoval(t *testing.T) {
	// push {r4,r5,lr} is 12 bytes; the empty body must still pad to 8-byte
	// stack alignment, so 4 bytes remain.
	src := "f:\n" +
		"\tpush {r4, r5, lr}\n" +
		"\tsub sp, #28\n" +
		"\tbl foo\n" +
		"\tadd sp, #28\n" +
		"\tpop {r4, r5, pc}\n"
	out := armShrinkFrameSpace(src)
	if !strings.Contains(out, "\tsub sp, #4\n") || !strings.Contains(out, "\tadd sp, #4\n") {
		t.Fatalf("expected 4-byte alignment pad, got:\n%s", out)
	}
	// With four pushed registers the frame is already 8-byte aligned, so an
	// unused body disappears entirely.
	src2 := "f:\n" +
		"\tpush {r4, r5, r6, lr}\n" +
		"\tsub sp, #24\n" +
		"\tbl foo\n" +
		"\tadd sp, #24\n" +
		"\tpop {r4, r5, r6, pc}\n"
	out2 := armShrinkFrameSpace(src2)
	if strings.Contains(out2, "sub sp,") || strings.Contains(out2, "add sp,") {
		t.Fatalf("empty aligned frame should remove adjust:\n%s", out2)
	}
}

func TestArmShrinkFrameSpaceBailsOnUnknownSP(t *testing.T) {
	cases := []string{
		// Register-indexed access cannot be bounded by a constant offset scan.
		"f:\n\tpush {r4, lr}\n\tsub sp, #32\n\tldr r0, [sp, r1]\n\tadd sp, #32\n\tpop {r4, pc}\n",
		// r4-based large frame addressing is left alone.
		"f:\n\tpush {r4, lr}\n\tsub sp, #32\n\tadd r4, sp, #24\n\tldr r0, [r4]\n\tadd sp, #32\n\tpop {r4, pc}\n",
		// Multiple adjustment pairs (chunked large frame).
		"f:\n\tsub sp, #508\n\tsub sp, #508\n\tadd sp, #508\n\tadd sp, #508\n",
		// Mismatched epilogue adjust.
		"f:\n\tsub sp, #32\n\tadd sp, #28\n",
	}
	for i, src := range cases {
		if out := armShrinkFrameSpace(src); out != src {
			t.Errorf("case %d changed:\n%s", i, out)
		}
	}
}
