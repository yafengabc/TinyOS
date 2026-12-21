package native32

import (
	"strings"
	"testing"
)

func TestPromoteLoopAccumulatorSelfLoop(t *testing.T) {
	in := []string{
		"\taddi s9, s9, 4",
		".L10:",
		"\tsub a4, s3, s2",
		"\tslti a4, a4, 4",
		"\tbnez a4, .L10_ut",
		"\tlw a7, 0(s9)",
		"\tlh a6, 0(t0)",
		"\tlh a1, 0(t1)",
		"\tadd t1, t1, t2",
		"\tmul a0, a6, a1",
		"\tadd a7, a7, a0",
		"\tsw a7, 0(s9)",
		"\taddi s2, s2, 4",
		"\tj .L10",
		".L10_ut:",
		"\tret",
	}
	got := rv32PromoteLoopAccumulators(in)
	text := strings.Join(got, "\n")
	// One load in front of the label, one store right after it, and no memory
	// traffic left inside the body.
	if strings.Count(text, "lw a7, 0(s9)") != 1 {
		t.Fatalf("want exactly one load:\n%s", text)
	}
	if strings.Count(text, "sw a7, 0(s9)") != 1 {
		t.Fatalf("want exactly one store:\n%s", text)
	}
	lines := strings.Split(text, "\n")
	labelAt := -1
	for i, l := range lines {
		if l == ".L10:" {
			labelAt = i
		}
	}
	if labelAt < 1 || lines[labelAt-1] != "\tlw a7, 0(s9)" {
		t.Fatalf("load not in the preheader:\n%s", text)
	}
	if labelAt+1 >= len(lines) || lines[labelAt+1] != "\tsw a7, 0(s9)" {
		t.Fatalf("write-back not at the top of the block:\n%s", text)
	}
}

func TestPromoteLoopAccumulatorRejectsSecondStore(t *testing.T) {
	in := []string{
		".L10:",
		"\tlw a7, 0(s9)",
		"\tadd a7, a7, a0",
		"\tsw a7, 0(s9)",
		"\tsw a7, 4(s9)",
		"\tj .L10",
	}
	got := rv32PromoteLoopAccumulators(in)
	if strings.Join(got, "\n") != strings.Join(in, "\n") {
		t.Fatalf("expected no change:\n%s", strings.Join(got, "\n"))
	}
}

func TestPromoteLoopAccumulatorRejectsMovedBase(t *testing.T) {
	in := []string{
		".L10:",
		"\tlw a7, 0(s9)",
		"\tadd a7, a7, a0",
		"\tsw a7, 0(s9)",
		"\taddi s9, s9, 4",
		"\tj .L10",
	}
	got := rv32PromoteLoopAccumulators(in)
	if strings.Join(got, "\n") != strings.Join(in, "\n") {
		t.Fatalf("expected no change:\n%s", strings.Join(got, "\n"))
	}
}
