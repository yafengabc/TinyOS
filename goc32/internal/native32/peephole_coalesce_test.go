package native32

import (
	"strings"
	"testing"
)

// The emitter evaluates into a volatile scratch and copies the result to the
// home register; the coalescer retargets the ALU and drops the move.

func TestArmCoalesceRegCopyHomeThumb2(t *testing.T) {
	src := "f:\n" +
		"\tadds r0, r6, r5\n" +
		"\tmov r6, r0\n" +
		"\tbx lr\n"
	out := armFoldMoves(src, true)
	if strings.Contains(out, "mov r6, r0") {
		t.Fatalf("register-form home copy not coalesced:\n%s", out)
	}
	if !strings.Contains(out, "adds r6, r6, r5") {
		t.Fatalf("ALU destination not retargeted (sources must stay):\n%s", out)
	}
}

func TestArmCoalesceImmCopyHome(t *testing.T) {
	src := "f:\n" +
		"\tadds r0, r5, #1\n" +
		"\tmov r5, r0\n" +
		"\tbx lr\n"
	out := armFoldMoves(src, true)
	if strings.Contains(out, "mov r5, r0") {
		t.Fatalf("immediate-form home copy not coalesced:\n%s", out)
	}
	if !strings.Contains(out, "adds r5, r5, #1") {
		t.Fatalf("immediate ALU not retargeted:\n%s", out)
	}
}

func TestArmCoalesceKeepsScratchReadAfterMove(t *testing.T) {
	// r0 is read after the copy before being redefined, so rewriting the ALU
	// destination would leave r0 holding its old value.
	src := "f:\n" +
		"\tadds r0, r6, r5\n" +
		"\tmov r6, r0\n" +
		"\tcmp r0, #0\n" +
		"\tbx lr\n"
	out := armFoldMoves(src, true)
	if !strings.Contains(out, "mov r6, r0") ||
		!strings.Contains(out, "adds r0, r6, r5") {
		t.Fatalf("live scratch copy incorrectly folded:\n%s", out)
	}
}

func TestArmCoalesceThumb1HighDestination(t *testing.T) {
	src := "f:\n" +
		"\tadds r0, r6, r5\n" +
		"\tmov r8, r0\n" +
		"\tbx lr\n"
	if out := armFoldMoves(src, false); !strings.Contains(out, "mov r8, r0") {
		t.Fatalf("ARMv6-M high destination ALU encoding is not encodable:\n%s", out)
	}
	if out := armFoldMoves(src, true); strings.Contains(out, "mov r8, r0") ||
		!strings.Contains(out, "adds r8, r6, r5") {
		t.Fatalf("Thumb-2 should accept the high destination:\n%s", out)
	}
}

func TestArmCoalesceAfterConstantMaterialization(t *testing.T) {
	// The emitter can materialize a small immediate in a scratch register:
	//
	//	movs r1, #1
	//	adds r0, r5, r1
	//	mov  r5, r0
	//
	// The first sweep folds movs+adds into an immediate add while skipping the
	// original ALU line; the home copy only becomes adjacent afterwards, so the
	// fixed-point driver must merge it on a later sweep.
	src := ".L3:\n" +
		"\tmovs r1, #1\n" +
		"\tadds r0, r5, r1\n" +
		"\tmov r5, r0\n" +
		"\tb .L1\n"
	out := armFoldToFixpoint(src, true)
	if strings.Contains(out, "mov r5, r0") {
		t.Fatalf("home copy left after fixed-point folds:\n%s", out)
	}
	if strings.Contains(out, "movs r1") {
		t.Fatalf("dead constant materialization left behind:\n%s", out)
	}
	if !strings.Contains(out, "adds r5, r5, #1") {
		t.Fatalf("expected immediate add retargeted to its home:\n%s", out)
	}
}

func TestArmCoalesceDoesNotFoldMovsFlags(t *testing.T) {
	// movs updates the flags; a later conditional branch may depend on that,
	// so only plain mov is eligible.
	src := "f:\n" +
		"\tadds r0, r6, r5\n" +
		"\tmovs r6, r0\n" +
		"\tbne .Lx\n" +
		"\tbx lr\n" +
		".Lx:\n" +
		"\tbx lr\n"
	out := armFoldMoves(src, true)
	if !strings.Contains(out, "movs r6, r0") {
		t.Fatalf("flag-setting movs incorrectly folded:\n%s", out)
	}
}
