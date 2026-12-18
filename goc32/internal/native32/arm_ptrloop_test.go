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
		"\tmovw r3, #1024",
		"\tadds r3, r4, r3",
		"\tlsls r0, r5, #1",
		"\tadds r0, r0, r5",
		"\tadds r0, r0, r9",
		".Lmain_L12:",
		"\tadds r1, r2, #28",
		"\tcmp r1, r3",
		"\tbhs .Lmain_L12_pt",
		"\tstmia r2!, {r0}",
		"\tadds r0, r0, #3",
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
	if n := strings.Count(got, "\tstmia r2!, {r0}"); n != armPtrUnroll+1 {
		t.Errorf("stmia count = %d, want %d\n%s", n, armPtrUnroll+1, got)
	}
	if armPointerizeLoops(src, false) != src {
		t.Errorf("pointerization must stay disabled for Thumb-1")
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
		"\tmovw r3, #1024",
		"\tadds r1, r2, #28",
		"\tbhs .Lmain_L16_pt",
		"\tldmia r2!, {r1}",
		"\tadds r6, r6, r1",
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
	if n := strings.Count(got, "\tldmia r2!, {r1}"); n != armPtrUnroll+1 {
		t.Errorf("ldmia count = %d, want %d\n%s", n, armPtrUnroll+1, got)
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