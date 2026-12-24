package native32

import (
	"strings"
	"testing"
)

func postIdxBase() string {
	return strings.Join([]string{
		"matrix_mul:",
		"\tpush {r4, r5, r6, r7, r8, r9, r10, r11}",
		"\tmov r11, r2",
		".Lentry:",
		"\tmovs r7, #0",
		".L1:",
		"\tcmp r7, r6",
		"\tblo .L2",
		"\tb .Lret",
		".L2:",
		"\tmovs r5, #0",
		".L5:",
		"\tcmp r5, r6",
		"\tbhs .L3",
		".L6:",
		"\tmovw r8, #0",
		".L9:",
		"\tcmp r8, r6",
		"\tbhs .L7",
		"\tmul r1, r7, r6",
		"\tadds r12, r1, r5",
		"\tadds r2, r9, r12, lsl #2",
		".L10:",
		"\tadds r12, r1, r8",
		"\tldrsh r4, [r11, r12, lsl #1]",
		"\tmla r0, r8, r6, r5",
		"\tldrsh r12, [r3, r0, lsl #1]",
		"\tmul r10, r4, r12",
		"\tldr r12, [r2]",
		"\tadds r8, r8, #1",
		"\tcmp r8, r6",
		"\tbhs .L7",
		"\tadds r12, r1, r8",
		"\tldrsh r4, [r11, r12, lsl #1]",
		"\tmla r0, r8, r6, r5",
		"\tldrsh r12, [r3, r0, lsl #1]",
		"\tmul r10, r4, r12",
		"\tldr r12, [r2]",
		"\tadds r8, r8, #1",
		"\tcmp r8, r6",
		"\tblo .L10",
		".L7:",
		"\tadds r5, r5, #1",
		"\tcmp r5, r6",
		"\tblo .L6",
		".L3:",
		"\tadds r7, r7, #1",
		"\tb .L1",
		".Lret:",
		"\tadd sp, #40",
		"\tpop {r4, r5, r6, r7, r8, r9, r10, r11}",
		"\tbx lr",
		"\t.size matrix_mul, .-matrix_mul",
	}, "\n")
}

func TestArmPostIncArrayLoads(t *testing.T) {
	got := armPostIncArrayLoads(postIdxBase(), true)
	if strings.Contains(got, "adds r12, r1, r8") {
		t.Fatalf("indexed A address add should disappear:\n%s", got)
	}
	if strings.Count(got, "\tldrsh r4, [r11], #2") != 2 {
		t.Fatalf("both A loads must post-increment:\n%s", got)
	}
	lex := strings.Index(got, ".L7:")
	l3 := strings.Index(got, ".L3:")
	if lex < 0 || l3 < 0 {
		t.Fatalf("labels missing:\n%s", got)
	}
	if !strings.Contains(got[lex:l3], "\tsubs r11, r11, r6, lsl #1") {
		t.Fatalf("row base restore missing after inner exit:\n%s", got)
	}
	if !strings.Contains(got[l3:], "\tadds r11, r11, r6, lsl #1") {
		t.Fatalf("row advance missing after outer loop:\n%s", got)
	}
}

func TestArmCountdownLoop(t *testing.T) {
	mid := armPostIncArrayLoads(postIdxBase(), true)
	got := armCountdownLoops(mid, true)
	for _, want := range []string{
		"\tmov r8, r6",
		"\tcmp r8, #0",
		"\tbeq .L7",
		"\tmov r1, r5",
		"\tldrsh r12, [r3, r1, lsl #1]",
		"\tadds r1, r1, r6",
		"\tsubs r8, r8, #1",
		"\tbne .L10",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in:\n%s", want, got)
		}
	}
	for _, bad := range []string{
		"mla r0, r8, r6, r5",
		"adds r8, r8, #1",
		"cmp r8, r6",
		"movw r8, #0",
	} {
		if strings.Contains(got, bad) {
			t.Fatalf("old instruction %q should disappear:\n%s", bad, got)
		}
	}
}

func TestArmCountdownRejectsMissingGuard(t *testing.T) {
	mid := armPostIncArrayLoads(postIdxBase(), true)
	in := strings.Replace(mid, "\tmovw r8, #0\n", "", 1)
	if got := armCountdownLoops(in, true); got != in {
		t.Fatalf("missing counter init must block:\n%s", got)
	}
}

func TestArmPostIdxRejectsEscapedBase(t *testing.T) {
	in := strings.Replace(postIdxBase(), "\tadds r5, r5, #1", "\tadds r5, r5, #1\n\tmov r0, r11", 1)
	if got := armPostIncArrayLoads(in, true); got != in {
		t.Fatalf("later base use must block:\n%s", got)
	}
}

func TestArmPostIdxKillSwitches(t *testing.T) {
	t.Setenv("TOSCC_NO_ARMPOSTIDX", "1")
	if got := armPostIncArrayLoads(postIdxBase(), true); got != postIdxBase() {
		t.Fatalf("postidx kill switch ignored:\n%s", got)
	}
	t.Setenv("TOSCC_NO_ARMPOSTIDX", "")
	mid := armPostIncArrayLoads(postIdxBase(), true)
	t.Setenv("TOSCC_NO_ARMCOUNTDOWN", "1")
	if got := armCountdownLoops(mid, true); got != mid {
		t.Fatalf("countdown kill switch ignored:\n%s", got)
	}
}
