package native32

import (
	"strings"
	"testing"
)

// A shift pair that only feeds a narrower mask is a no-op for the mask: the
// mask keeps low bits, and slli/srli (or srai) restore them unchanged.  The
// pair is dropped when nothing else reads the extended value.
func TestFoldMaskBeforeZextRetargetsNarrowMask(t *testing.T) {
	out := rv32FoldMaskBeforeZext(lines(
		"\tslli a2, s4, 16",
		"\tsrai a2, a2, 16",
		"\tandi a3, a2, 255",
		"\tmv a2, a3",
		"\tret"))
	if strings.Contains(text(out), "slli a2, s4, 16") || strings.Contains(text(out), "srai a2, a2, 16") {
		t.Fatalf("extension pair survived:\n%s", out)
	}
	if !strings.Contains(text(out), "andi a3, s4, 255") {
		t.Fatalf("mask not retargeted:\n%s", out)
	}
}

// A zero-extending pair behaves the same way.
func TestFoldMaskBeforeZextRetargetsNarrowMaskZext(t *testing.T) {
	out := rv32FoldMaskBeforeZext(lines(
		"\tslli s1, a4, 16",
		"\tsrli s1, s1, 16",
		"\tandi a0, s1, 1",
		"\tret"))
	if !strings.Contains(text(out), "andi a0, a4, 1") {
		t.Fatalf("mask not retargeted:\n%s", out)
	}
}

// The extended value stays when something else reads it.
func TestFoldMaskBeforeZextKeepsPairWhenResultLive(t *testing.T) {
	out := rv32FoldMaskBeforeZext(lines(
		"\tslli a2, s4, 16",
		"\tsrai a2, a2, 16",
		"\tandi a3, a2, 255",
		"\tsw a2, 8(sp)",
		"\tret"))
	if !strings.Contains(text(out), "slli a2, s4, 16") {
		t.Fatalf("live extension pair was dropped:\n%s", out)
	}
	if !strings.Contains(text(out), "andi a3, s4, 255") {
		t.Fatalf("mask not retargeted:\n%s", out)
	}
}

// A mask wider than the shifted field still depends on the extension.
func TestFoldMaskBeforeZextKeepsWiderMask(t *testing.T) {
	out := rv32FoldMaskBeforeZext(lines(
		"\tslli a2, s4, 24",
		"\tsrai a2, a2, 24",
		"\tandi a3, a2, 65535",
		"\tmv a2, a3",
		"\tret"))
	if !strings.Contains(text(out), "slli a2, s4, 24") {
		t.Fatalf("pair feeding a wider mask was dropped:\n%s", out)
	}
	if !strings.Contains(text(out), "andi a3, a2, 65535") {
		t.Fatalf("mask source changed although the extension matters:\n%s", out)
	}
}

// The original rule: `and s, c(=0xffff)` followed by the shift pair folds into
// a single shift and the constant load goes away.
func TestFoldMaskBeforeZextDropsDeadMask(t *testing.T) {
	out := rv32FoldMaskBeforeZext(lines(
		"\tli a5, 65535",
		"\tand s6, a4, a5",
		"\tslli s6, s6, 16",
		"\tsrli s6, s6, 16",
		"\tret"))
	if strings.Contains(text(out), "and s6") || strings.Contains(text(out), "li a5") {
		t.Fatalf("dead mask survived:\n%s", out)
	}
	if !strings.Contains(text(out), "slli s6, a4, 16") {
		t.Fatalf("shift pair not fused:\n%s", out)
	}
}

func lines(l ...string) []string {
	return l
}


func text(ls []string) string { return strings.Join(ls, "\n") }
