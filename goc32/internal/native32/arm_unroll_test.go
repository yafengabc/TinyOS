package native32

import (
	"strings"
	"testing"
)

func TestArmUnrollSimpleRotatedLoop(t *testing.T) {
	src := "f:\n" +
		".L1:\n" +
		"\tcmp r5, #256\n" +
		"\tbge .L4\n" +
		".L2:\n" +
		"\tadds r0, r5, r5, lsl #1\n" +
		"\tstr r0, [r4, r5, lsl #2]\n" +
		".L3:\n" +
		"\tadds r5, r5, #1\n" +
		"\tcmp r5, #256\n" +
		"\tblt .L2\n" +
		".L4:\n" +
		"\tbx lr\n"
	out := armUnrollLoops(src, true)
	if strings.Count(out, "str r0, [r4, r5, lsl #2]") != 4 {
		t.Fatalf("body not unrolled 4x:\n%s", out)
	}
	if strings.Count(out, "\tcmp r5, #256\n") != 5 {
		t.Fatalf("want header cmp + four latch cmps:\n%s", out)
	}
	if strings.Count(out, "\tbge .L4\n") != 4 || strings.Count(out, "\tblt .L2\n") != 1 {
		t.Fatalf("exit/back branches missing:\n%s", out)
	}
}

func TestArmUnrollSkipsBodyWithCall(t *testing.T) {
	src := "f:\n" +
		".L1:\n" +
		"\tcmp r5, r11\n" +
		"\tbge .L4\n" +
		".L2:\n" +
		"\tbl helper\n" +
		".L3:\n" +
		"\tadds r5, r5, #1\n" +
		"\tcmp r5, r11\n" +
		"\tblt .L2\n" +
		".L4:\n" +
		"\tbx lr\n"
	if out := armUnrollLoops(src, true); out != src {
		t.Fatalf("loop with call must not be unrolled:\n%s", out)
	}
}
