package native32

import (
	"strings"
	"testing"
)

func joinLines(lines ...string) []string { return lines }

func outText(lines []string) string { return strings.Join(lines, "\n") }

func TestFoldLatchCopiesRetargetsProducer(t *testing.T) {
	in := joinLines(
		".L12:",
		"\tadd a4, a7, s5",
		"\tmv a7, a4",
		"\tbgeu a4, s6, .Lpad",
		".Lpad:",
		"\tsw a7, 84(sp)",
	)
	got := outText(rv32FoldLatchCopies(in))
	for _, want := range []string{"add a7, a7, s5", "bgeu a7, s6, .Lpad"} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in\n%s", want, got)
		}
	}
	if strings.Contains(got, "mv a7, a4") {
		t.Fatalf("latch copy survived\n%s", got)
	}
}

func TestFoldLatchCopiesKeepsCopyWhenTempLive(t *testing.T) {
	in := joinLines(
		".L12:",
		"\tadd a4, a7, s5",
		"\tmv a7, a4",
		"\tbgeu a4, s6, .Lpad",
		"\tsw a4, 84(sp)", // the temporary is still needed
		".Lpad:",
	)
	got := outText(rv32FoldLatchCopies(in))
	if !strings.Contains(got, "mv a7, a4") {
		t.Fatalf("live temporary must keep the copy\n%s", got)
	}
}

func TestFoldSubsumedMasksFeedsStore(t *testing.T) {
	in := joinLines(
		".L2:",
		"\tandi a3, s4, 255",
		"\tli a5, 65535",
		"\tand a2, a3, a5",
		"\tsh a2, 12(sp)",
	)
	got := outText(rv32FoldSubsumedMasks(in))
	if strings.Contains(got, "and a2") {
		t.Fatalf("subsumed mask survived\n%s", got)
	}
	if !strings.Contains(got, "sh a3, 12(sp)") {
		t.Fatalf("store should read the narrow source\n%s", got)
	}
}

func TestFoldSubsumedMasksKeepsNarrowerSecondMask(t *testing.T) {
	in := joinLines(
		".L2:",
		"\tandi a3, s4, -1",
		"\tli a5, 255",
		"\tand a2, a3, a5",
	)
	got := outText(rv32FoldSubsumedMasks(in))
	if !strings.Contains(got, "and a2, a3, a5") {
		t.Fatalf("the second mask is narrower and must stay\n%s", got)
	}
}

func TestDropDeadLoadImmsDropsUnread(t *testing.T) {
	in := joinLines(
		".L2:",
		"\tli t0, 65535",
		"\taddi a4, a4, 1",
		"\tli t0, 3",
	)
	got := outText(rv32DropDeadLoadImms(in))
	if strings.Contains(got, "li t0, 65535") {
		t.Fatalf("dead constant survived\n%s", got)
	}
	if !strings.Contains(got, "li t0, 3") {
		t.Fatalf("the second load is still live at block end\n%s", got)
	}
}

func TestDropDeadLoadImmsKeepsCallArgument(t *testing.T) {
	in := joinLines(
		".L2:",
		"\tli a1, 7",
		"\tli a0, 3",
		"\tcall foo",
	)
	got := outText(rv32DropDeadLoadImms(in))
	if !strings.Contains(got, "li a1, 7") {
		t.Fatalf("a1 may be an argument and must stay\n%s", got)
	}
}

func TestInvertBranchesLooseSkipsDirective(t *testing.T) {
	in := joinLines(
		".L12:",
		"\tadd a7, a7, s5",
		"\tbgeu a7, s6, .Lpad",
		"\tj .L9",
		"\t.balign 4",
		".Lpad:",
		"\tsw a7, 84(sp)",
		".L9:",
		"\tlbu a4, 0(a7)",
	)
	got := outText(rv32InvertBranchesLoose(in))
	if !strings.Contains(got, "bltu a7, s6, .L9") {
		t.Fatalf("branch not inverted past the directive\n%s", got)
	}
	if strings.Contains(got, "j .L9") {
		t.Fatalf("jump survived\n%s", got)
	}
}
