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
	// Fast unroll: eight body copies plus one scalar tail copy, and no
// per-copy compares inside the unrolled group.
	if strings.Count(out, "str r0, [r4, r5, lsl #2]") != 9 {
		t.Fatalf("want 8x body plus scalar tail:\n%s", out)
	}
	if strings.Count(out, "\tadds r3, r5, #7\n") != 1 {
		t.Fatalf("missing full-group guard:\n%s", out)
	}
	if strings.Count(out, "\tcmp r5, #256\n") != 4 {
		t.Fatalf("want header + group post + tail header + tail post cmps:\n%s", out)
	}
	if strings.Count(out, "\tbge .L4\n") != 2 || strings.Count(out, "\tblt .L2\n") != 1 {
		t.Fatalf("exit/back branches missing:\n%s", out)
	}
	if strings.Count(out, "\tbge .L2_ut\n") != 1 || strings.Count(out, "\tblt .L2_ub\n") != 1 {
		t.Fatalf("guard/tail branches missing:\n%s", out)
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
