package native32

import (
	"strings"
	"testing"
)

func TestArmRotateLoopHeaderToLatch(t *testing.T) {
	src := "f:\n" +
		"\tmovs r5, #0\n" +
		".L1:\n" +
		"\tcmp r5, r11\n" +
		"\tbge .L4\n" +
		".L2:\n" +
		"\tadds r6, r6, r5\n" +
		"\tadds r5, r5, #1\n" +
		"\tb .L1\n" +
		".L4:\n" +
		"\tbx lr\n" +
		"\t.size f, .-f\n"
	out := armRotateLoops(src, true)
	if strings.Contains(out, "b .L1") {
		t.Fatalf("back edge to header not rotated:\n%s", out)
	}
	if !strings.Contains(out, "\tcmp r5, r11\n\tblt .L2\n") {
		t.Fatalf("latch condition not cloned with inverted branch to body:\n%s", out)
	}
	if !strings.Contains(out, ".L1:\n\tcmp r5, r11\n\tbge .L4\n") {
		t.Fatalf("entry guard must stay intact:\n%s", out)
	}
}

func TestArmRotateLeavesSharedHeaderAlone(t *testing.T) {
	src := "f:\n" +
		".L1:\n" +
		"\tcmp r5, r11\n" +
		"\tbge .L4\n" +
		".L2:\n" +
		"\tadds r5, r5, #1\n" +
		"\tb .L1\n" +
		".L3:\n" +
		"\tb .L1\n" +
		".L4:\n" +
		"\tbx lr\n"
	out := armRotateLoops(src, true)
	if out != src {
		t.Fatalf("header with two branches to it must not be rotated:\n%s", out)
	}
}

func TestArmDeferColdArm(t *testing.T) {
	src := "f:\n" +
		"\tcmp r6, r10\n" +
		"\tblt .L3\n" +
		".L5:\n" +
		"\tsubs r6, r6, r10\n" +
		".L3:\n" +
		"\tadds r5, r5, #1\n" +
		"\tbx lr\n" +
		"\t.size f, .-f\n"
	out := armDeferColdArms(src, true)
	if !strings.Contains(out, "\tbge .L5\n.L3:\n") {
		t.Fatalf("branch not retargeted to the cold arm:\n%s", out)
	}
	if !strings.Contains(out, ".L5:\n\tsubs r6, r6, r10\n\tb .L3\n") {
		t.Fatalf("cold arm not moved out of line with a jump back:\n%s", out)
	}
	// Join must precede the cold arm.
	if strings.Index(out, ".L3:") > strings.Index(out, ".L5:") {
		t.Fatalf("cold arm still before the join:\n%s", out)
	}
}
