package native32

import (
	"strings"
	"testing"
)

func armLoopAccBase(preheader string) string {
	return strings.Join([]string{
		"\t.section .text.mat,\"ax\",%progbits",
		"\t.type mat,%function",
		"\t.thumb_func",
		"mat:",
		"\tpush {r4, r5, r6, r7, r8, r9, r10, r11}",
		preheader,
		".Lk:",
		"\tldrsh r1, [r4], #2",
		"\tldrsh r3, [r2]",
		"\tadds r2, r2, r6, lsl #1",
		"\tldr r12, [r9]",
		"\tmla r0, r1, r3, r12",
		"\tstr r0, [r9]",
		"\tsubs r8, r8, #1",
		"\tbne .Lk",
		"\tadds r9, r9, #4",
		"\tpop {r4, r5, r6, r7, r8, r9, r10, r11}",
		"\tbx lr",
		"\t.size mat, .-mat",
	}, "\n")
}

func TestArmLoopAccumulatorPromotion(t *testing.T) {
	in := armLoopAccBase("\tmovs r0, #0\n\tstr r0, [r9]\n\tmov r4, r10\n\tmov r8, r6")
	got := armPromoteLoopAccumulators(in, true)
	loop := got[strings.Index(got, ".Lk:"):strings.Index(got, "\tbne .Lk")]
	if strings.Contains(got, "\tldr r12, [r9]") || strings.Contains(loop, "\tstr r0, [r9]") {
		t.Fatalf("accumulator loads/stores survived in loop:\n%s", got)
	}
	if !strings.Contains(got, "\tmla r0, r1, r3, r0") {
		t.Fatalf("update did not read accumulator directly:\n%s", got)
	}
	if strings.Contains(got, "\tldr r0, [r9]") {
		t.Fatalf("redundant preheader load was not elided:\n%s", got)
	}
	if !strings.Contains(got, "\tbne .Lk\n\tstr r0, [r9]\n\tadds r9, r9, #4") {
		t.Fatalf("final store missing after loop:\n%s", got)
	}
	if !strings.Contains(got, "mat:\n\tpush") {
		t.Fatalf("prologue damaged:\n%s", got)
	}
}

func TestArmLoopAccumulatorInsertsReloadWithoutInitStore(t *testing.T) {
	in := armLoopAccBase("\tmovs r0, #0\n\tmov r4, r10\n\tmov r8, r6")
	got := armPromoteLoopAccumulators(in, true)
	if !strings.Contains(got, "\tldr r0, [r9]\n.Lk:") {
		t.Fatalf("missing pre-loop accumulator load:\n%s", got)
	}
	if !strings.Contains(got, "\tbne .Lk\n\tstr r0, [r9]\n") {
		t.Fatalf("missing exit store:\n%s", got)
	}
	if strings.Contains(got, "\tldr r12, [r9]") || strings.Contains(got, "\tmla r0, r1, r3, r12") {
		t.Fatalf("old accumulator traffic survived:\n%s", got)
	}
}

func TestArmLoopAccumulatorRejectsUnsafeShapes(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(string) string
	}{
		{"second store", func(s string) string {
			return strings.Replace(s, "\tmla r0, r1, r3, r12\n", "\tstr r1, [r5]\n\tmla r0, r1, r3, r12\n", 1)
		}},
		{"acc clobber", func(s string) string {
			return strings.Replace(s, "\tmla r0, r1, r3, r12\n", "\tmovs r0, #1\n\tmla r0, r1, r3, r12\n", 1)
		}},
		{"tmp used after update", func(s string) string {
			return strings.Replace(s, "\tmla r0, r1, r3, r12\n", "\tmla r0, r1, r3, r12\n\tadds r5, r5, r12\n", 1)
		}},
		{"external branch into header", func(s string) string {
			return strings.Replace(s, "\tmov r4, r10\n", "\tmov r4, r10\n\tbeq .Lk\n", 1)
		}},
		{"tmp live after loop", func(s string) string {
			return strings.Replace(s, "\tadds r9, r9, #4\n", "\tadds r9, r9, r12\n", 1)
		}},
		{"base changed", func(s string) string {
			return strings.Replace(s, "\tadds r2, r2, r6, lsl #1\n", "\tadds r9, r9, #4\n\tadds r2, r2, r6, lsl #1\n", 1)
		}},
	}
	for _, tc := range cases {
		in := tc.mutate(armLoopAccBase("\tmovs r0, #0\n\tstr r0, [r9]\n\tmov r4, r10\n\tmov r8, r6"))
		got := armPromoteLoopAccumulators(in, true)
		if strings.Contains(got, "\tmla r0, r1, r3, r0") {
			t.Fatalf("%s: unsafe loop was promoted:\n%s", tc.name, got)
		}
	}
}

func TestArmLoopAccumulatorInsertsLoadWhenPreheaderClobbered(t *testing.T) {
	// The mov after the preheader store still leaves memory holding the stored
	// value; fall back to reloading it rather than assuming r0 still holds it.
	in := armLoopAccBase("\tmovs r0, #0\n\tstr r0, [r9]\n\tmov r4, r10\n\tmov r8, r6\n\tmovs r0, #5")
	got := armPromoteLoopAccumulators(in, true)
	if !strings.Contains(got, "\tldr r0, [r9]\n.Lk:") {
		t.Fatalf("expected a pre-loop reload after preheader clobber:\n%s", got)
	}
	if !strings.Contains(got, "\tbne .Lk\n\tstr r0, [r9]\n") {
		t.Fatalf("expected exit store:\n%s", got)
	}
}

func TestArmLoopAccumulatorKillSwitch(t *testing.T) {
	t.Setenv("TOSCC_NO_ARMLOOPACC", "1")
	in := armLoopAccBase("\tmovs r0, #0\n\tstr r0, [r9]\n\tmov r4, r10\n\tmov r8, r6")
	if got := armPromoteLoopAccumulators(in, true); got != in {
		t.Fatalf("kill switch ignored:\n%s", got)
	}
	if got := armPromoteLoopAccumulators(strings.Replace(in, ".Lk:", ".Lk:", 1), false); got != in {
		t.Fatalf("narrow target must stay unchanged:\n%s", got)
	}
}
