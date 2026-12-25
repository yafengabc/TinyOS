package native32

import (
	"strings"
	"testing"
)

func TestDropDeadPureLiveAcrossBranch(t *testing.T) {
	src := []string{
		"f:",
		"\tli a5, 7",
		"\tadd a4, a0, a1",
		"\tbeqz a0, .L1",
		"\tli a5, 1",
		"\tj .L2",
		".L1:",
		"\tli a5, 2",
		".L2:",
		"\tadd a0, a5, zero",
		"\tret",
	}
	out := rv32DropDeadPureLive(src)
	got := strings.Join(out, "\n")
	for _, dead := range []string{"li a5, 7", "add a4, a0, a1"} {
		if strings.Contains(got, dead) {
			t.Fatalf("dead %q survived:\n%s", dead, got)
		}
	}
	for _, live := range []string{"li a5, 1", "li a5, 2", "add a0, a5, zero"} {
		if !strings.Contains(got, live) {
			t.Fatalf("live %q was dropped:\n%s", live, got)
		}
	}
}

func TestDropDeadPureLiveKeepsFrameAndReturn(t *testing.T) {
	src := []string{
		"f:",
		"\taddi sp, sp, -16",
		"\tmv ra, t0",
		"\tret",
	}
	out := rv32DropDeadPureLive(src)
	if len(out) != len(src) {
		t.Fatalf("dropped frame or return address:\n%s", strings.Join(out, "\n"))
	}
}

func TestDropDeadPureLiveLa(t *testing.T) {
	src := []string{
		"f:",
		"\tla t0, foo",
		"\tret",
	}
	out := rv32DropDeadPureLive(src)
	if strings.Contains(strings.Join(out, "\n"), "la t0, foo") {
		t.Fatalf("dead la survived:\n%s", strings.Join(out, "\n"))
	}
	src = []string{
		"f:",
		"\tla a0, bar",
		"\tret",
	}
	out = rv32DropDeadPureLive(src)
	if !strings.Contains(strings.Join(out, "\n"), "la a0, bar") {
		t.Fatalf("live return-value la was dropped:\n%s", strings.Join(out, "\n"))
	}
}
