package native32

import (
	"strings"
	"testing"
)

func TestArmPointerizeWriteLoop(t *testing.T) {
	src := strings.Join([]string{
		".Lmain_L11:",
		"\tcmp r5, #256",
		"\tbge .Lmain_L14",
		".Lmain_L12:",
		"\tadds r0, r5, r5, lsl #1",
		"\tadds r0, r0, r9",
		"\tstr r0, [r4, r5, lsl #2]",
		".Lmain_L13:",
		"\tadds r5, r5, #1",
		"\tcmp r5, #256",
		"\tblt .Lmain_L12",
		".Lmain_L14:",
		"\tmovs r0, #0",
	}, "\n")
	got := armPointerizeLoops(src, true)
	for _, want := range []string{
		"\tlsls r2, r5, #2",
		"\tadds r2, r4, r2",
		"\tlsls r0, r5, #1",
		"\tadds r0, r0, r5",
		"\tadds r0, r0, r9",
		".Lmain_L12:",
		"\tmovw r1, #256",
		"\tsubs r1, r1, r5",
		"\tlsrs r5, r1, #5",
		"\tcmp r5, #0",
		"\tbeq .Lmain_L12_pt",
		"\tadds r1, r0, #3",
		"\tadds r3, r1, #3",
		"\tstmia r2!, {r0, r1, r3}",
		"\tadds r0, r3, #3",
		"\tsubs r5, r5, #1",
		"\tbne .Lmain_L12",
		".Lmain_L12_pt:",
		"\tmovw r3, #1024",
		"\tadds r3, r4, r3",
		".Lmain_L12_ptb:",
		".Lmain_L12_ptd:",
		"\tmovw r5, #256",
		".Lmain_L14:",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("pointerized write loop missing %q\n%s", want, got)
		}
	}
	if strings.Contains(got, "[r4, r5, lsl #2]") {
		t.Errorf("indexed store survived\n%s", got)
	}
	if n := strings.Count(got, "\tstmia r2!, {r0, r1, r3}"); n != armPtrUnroll/3 {
		t.Errorf("stmia triple count = %d, want %d\n%s", n, armPtrUnroll/3, got)
	}
	if n := strings.Count(got, "\tstmia r2!, {r0}"); n != armPtrUnroll%3+1 {
		t.Errorf("stmia single count = %d, want %d\n%s", n, armPtrUnroll%3+1, got)
	}
	if armPointerizeLoops(src, false) != src {
		t.Errorf("pointerization must stay disabled for Thumb-1")
	}
}

func TestArmPointerizeWriteLoopSeparateScratch(t *testing.T) {
	// The front end/block allocator may compute i*3 into r3 and the sum with j
	// into r0; the rewrite replaces the whole body and must not require the
	// multiply temporary to be r0.
	src := strings.Join([]string{
		".Lmain_L11:",
		"\tcmp r5, #256",
		"\tbge .Lmain_L14",
		".Lmain_L12:",
		"\tadds r3, r5, r5, lsl #1",
		"\tadds r0, r3, r7",
		"\tstr r0, [r11, r5, lsl #2]",
		".Lmain_L13:",
		"\tadds r5, r5, #1",
		"\tcmp r5, #256",
		"\tblt .Lmain_L12",
		".Lmain_L14:",
		"\tmovs r0, #0",
	}, "\n")
	got := armPointerizeLoops(src, true)
	for _, want := range []string{
		"\tlsls r0, r5, #1",
		"\tadds r0, r0, r5",
		"\tadds r0, r0, r7",
		"\tstmia r2!, {r0, r1, r3}",
		"\tadds r0, r3, #3",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("pointerized entry write loop missing %q\n%s", want, got)
		}
	}
	if strings.Contains(got, "adds r3, r5, r5, lsl #1") || strings.Contains(got, "[r11, r5, lsl #2]") {
		t.Errorf("indexed write body survived\n%s", got)
	}
}

func TestArmPointerizeReadLoop(t *testing.T) {
	src := strings.Join([]string{
		".Lmain_L15:",
		"\tcmp r5, #256",
		"\tbge .Lmain_L18",
		".Lmain_L16:",
		"\tldr r2, [r4, r5, lsl #2]",
		"\tadds r6, r6, r2",
		".Lmain_L17:",
		"\tadds r5, r5, #1",
		"\tcmp r5, #256",
		"\tblt .Lmain_L16",
		".Lmain_L18:",
	}, "\n")
	got := armPointerizeLoops(src, true)
	for _, want := range []string{
		"\tlsls r2, r5, #2",
		"\tmovw r1, #256",
		"\tsubs r1, r1, r5",
		"\tlsrs r5, r1, #5",
		"\tcmp r5, #0",
		"\tbeq .Lmain_L16_pt",
		"\tldmia r2!, {r0, r1, r3}",
		"\tadds r6, r6, r0",
		"\tadds r6, r6, r1",
		"\tadds r6, r6, r3",
		"\tsubs r5, r5, #1",
		"\tbne .Lmain_L16",
		".Lmain_L16_pt:",
		"\tmovw r3, #1024",
		"\tadds r3, r4, r3",
		".Lmain_L16_ptb:",
		".Lmain_L16_ptd:",
		"\tmovw r5, #256",
		".Lmain_L18:",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("pointerized read loop missing %q\n%s", want, got)
		}
	}
	if strings.Contains(got, "[r4, r5, lsl #2]") {
		t.Errorf("indexed load survived\n%s", got)
	}
	if n := strings.Count(got, "\tldmia r2!, {r0, r1, r3}"); n != armPtrUnroll/3 {
		t.Errorf("ldmia triple count = %d, want %d\n%s", n, armPtrUnroll/3, got)
	}
	if n := strings.Count(got, "\tldmia r2!, {r0}"); n != armPtrUnroll%3+1 {
		t.Errorf("ldmia single count = %d, want %d\n%s", n, armPtrUnroll%3+1, got)
	}
}

func TestArmPointerizeHighBase(t *testing.T) {
	src := strings.Join([]string{
		".Lmain_L11:",
		"\tcmp r5, #33",
		"\tbge .Lmain_L14",
		".Lmain_L12:",
		"\tadds r0, r5, r5, lsl #1",
		"\tadds r0, r0, r6",
		"\tstr r0, [r10, r5, lsl #2]",
		".Lmain_L13:",
		"\tadds r5, r5, #1",
		"\tcmp r5, #33",
		"\tblt .Lmain_L12",
		".Lmain_L14:",
	}, "\n")
	got := armPointerizeLoops(src, true)
	for _, want := range []string{
		"\tadds r2, r10, r2",
		"\tadds r3, r10, r3",
		"\tmovw r1, #33",
		"\tsubs r1, r1, r5",
		"\tlsrs r5, r1, #5",
		"\tstmia r2!, {r0, r1, r3}",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("high-base pointerized loop missing %q\n%s", want, got)
		}
	}
	if strings.Contains(got, "[r10, r5, lsl #2]") {
		t.Errorf("indexed store survived\n%s", got)
	}
}

func TestArmPointerizeRejectsLatchReference(t *testing.T) {
	src := strings.Join([]string{
		".Lmain_L11:",
		"\tcmp r5, #256",
		"\tbge .Lmain_L14",
		".Lmain_L12:",
		"\tadds r0, r5, r5, lsl #1",
		"\tadds r0, r0, r9",
		"\tstr r0, [r4, r5, lsl #2]",
		".Lmain_L13:",
		"\tadds r5, r5, #1",
		"\tcmp r5, #256",
		"\tblt .Lmain_L12",
		".Lmain_L14:",
		"\tcmp r5, #3",
		"\tbgt .Lmain_L13",
	}, "\n")
	if got := armPointerizeLoops(src, true); got != src {
		t.Errorf("loop with an external latch entry must not be rewritten\n%s", got)
	}
}

func TestArmPointerizeRejectsNonArrayBody(t *testing.T) {
	src := strings.Join([]string{
		".Lmain_L11:",
		"\tcmp r5, #256",
		"\tbge .Lmain_L14",
		".Lmain_L12:",
		"\tadds r0, r5, r5, lsl #1",
		"\tstr r0, [r4, r5, lsl #2]",
		".Lmain_L13:",
		"\tadds r5, r5, #1",
		"\tcmp r5, #256",
		"\tblt .Lmain_L12",
		".Lmain_L14:",
	}, "\n")
	if got := armPointerizeLoops(src, true); got != src {
		t.Errorf("unmatched body shape must not be rewritten\n%s", got)
	}
}
