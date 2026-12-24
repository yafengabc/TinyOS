package native32

import (
	"strings"
	"testing"
)

func armUnrolledLoopFixture() string {
	return strings.Join([]string{
		"\t.section .text.mat,\"ax\",%progbits",
		"\t.type mat,%function",
		"\t.thumb_func",
		"mat:",
		"\tpush {r4, r5, r6, r7, r8, r9, r10, r11}",
		"\tmovs r0, #0",
		"\tstr r0, [r9]",
		".L10:",
		"\tldrsh r4, [r11], #2",
		"\tldrsh r12, [r3, r1, lsl #1]",
		"\tadds r1, r1, r6",
		"\tmul r10, r4, r12",
		"\tldr r12, [r2]",
		"\tubfx r4, r10, #2, #4",
		"\tubfx r0, r10, #5, #7",
		"\tmla r0, r4, r0, r12",
		"\tstr r0, [r2]",
		"\tsubs r8, r8, #1",
		"\tbeq .L7",
		"\tldrsh r4, [r11], #2",
		"\tldrsh r12, [r3, r1, lsl #1]",
		"\tadds r1, r1, r6",
		"\tmul r10, r4, r12",
		"\tldr r12, [r2]",
		"\tubfx r4, r10, #2, #4",
		"\tubfx r0, r10, #5, #7",
		"\tmla r0, r4, r0, r12",
		"\tstr r0, [r2]",
		"\tsubs r8, r8, #1",
		"\tbne .L10",
		".L7:",
		"\tsubs r11, r11, r6, lsl #1",
		"\tpop {r4, r5, r6, r7, r8, r9, r10, r11}",
		"\tbx lr",
		"\t.size mat, .-mat",
	}, "\n")
}

func TestArmUnrolledLoopAccumulatorPromotion(t *testing.T) {
	in := armUnrolledLoopFixture()
	got := armPromoteLoopAccumulators(in, true)
	if got == in {
		t.Fatalf("unrolled loop was not promoted:\n%s", got)
	}
	if !strings.Contains(got, "\tldr r0, [r2]\n.L10:") {
		t.Fatalf("missing loop-entry accumulator load:\n%s", got)
	}
	if strings.Contains(got, "\tldr r12, [r2]") || strings.Contains(got, "\tstr r0, [r2]\n\tsubs") {
		t.Fatalf("old accumulator traffic survived in loop:\n%s", got)
	}
	if n := strings.Count(got, "\tubfx r10, r10, #5, #7"); n != 2 {
		t.Fatalf("clobbered temp was not renamed in both copies (%d):\n%s", n, got)
	}
	if n := strings.Count(got, "\tmla r0, r4, r10, r0"); n != 2 {
		t.Fatalf("update does not carry the accumulator in r0 (%d):\n%s", n, got)
	}
	if !strings.Contains(got, "\tbeq .L7_accst\n") {
		t.Fatalf("early exit was not routed through the final store:\n%s", got)
	}
	if !strings.Contains(got, "\tbne .L10\n.L7_accst:\n\tstr r0, [r2]\n.L7:") {
		t.Fatalf("final store is not on the common loop exit path:\n%s", got)
	}
	if !strings.Contains(got, "\tpush {r4, r5, r6, r7, r8, r9, r10, r11}") ||
		!strings.Contains(got, "\tpop {r4, r5, r6, r7, r8, r9, r10, r11}") {
		t.Fatalf("callee-saved prologue/epilogue changed:\n%s", got)
	}
}

func TestArmUnrolledLoopAccumulatorRejectsUnsafe(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(string) string
	}{
		{"ren live outside loop", func(s string) string {
			return strings.Replace(s, "\t.section .text.mat", "\tadds r3, r10, #1\n\t.section .text.mat", 1)
		}},
		{"extra store", func(s string) string {
			return strings.Replace(s, "\tldr r12, [r2]\n", "\tstr r1, [r4]\n\tldr r12, [r2]\n", 1)
		}},
		{"second copy different acc", func(s string) string {
			s = strings.Replace(s, "\tstr r0, [r2]\n\tsubs", "\tstr r0, [r2]\n\tsubs", 1)
			idx := strings.LastIndex(s, "\tmla r0, r4, r0, r12")
			if idx < 0 {
				return s
			}
			return s[:idx] + "\tmla r1, r4, r0, r12" + s[idx+len("\tmla r0, r4, r0, r12"):]
		}},
		{"early branch elsewhere", func(s string) string {
			return strings.Replace(s, "\tbeq .L7\n", "\tbeq .L8\n", 1) + "\n.L8:\n\tbx lr"
		}},
		{"update not adjacent to store", func(s string) string {
			return strings.Replace(s, "\tmla r0, r4, r0, r12\n\tstr r0, [r2]", "\tmla r0, r4, r0, r12\n\tnop\n\tstr r0, [r2]", 1)
		}},
	}
	for _, tc := range cases {
		in := tc.mutate(armUnrolledLoopFixture())
		got := armPromoteLoopAccumulators(in, true)
		if strings.Contains(got, "\tmla r0, r4, r10, r0") {
			t.Fatalf("%s: unsafe unrolled loop was promoted:\n%s", tc.name, got)
		}
	}
}

func TestArmUnrolledLoopAccumulatorKillSwitch(t *testing.T) {
	t.Setenv("TOSCC_NO_ARMLOOPACC", "1")
	in := armUnrolledLoopFixture()
	if got := armPromoteLoopAccumulators(in, true); got != in {
		t.Fatalf("kill switch ignored:\n%s", got)
	}
}
