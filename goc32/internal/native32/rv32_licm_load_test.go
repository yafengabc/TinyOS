package native32

import (
	"strings"
	"testing"
)

func licmText(lines []string) string { return strings.Join(lines, "\n") + "\n" }

func TestHoistInvariantLoad(t *testing.T) {
	lines := []string{
		"core_list_find:",
		"\taddi sp, sp, -32",
		"\tsw s0, 16(sp)",
		"\tmv s0, a0",
		"\tmv s1, a1",
		"\taddi a2, s1, 2",
		".L4:",
		"\tbeqz s0, .L6",
		".L7:",
		"\tlw a4, 4(s0)",
		"\tlh a5, 2(a4)",
		"\tlh a0, 0(a2)",
		"\tbeq a5, a0, .L6",
		"\tlw s0, 0(s0)",
		"\tbnez s0, .L7",
		".L6:",
		"\tmv a0, s0",
		"\tret",
	}
	out := rv32HoistInvariantLoads(lines)
	text := licmText(out)
	if n := countSub(text, "\tlh a0, 0(a2)\n"); n != 0 {
		t.Fatalf("in-loop load still present:\n%s", text)
	}
	if n := countSub(text, "\tlh t0, 0(a2)\n"); n != 1 {
		t.Fatalf("hoisted load missing:\n%s", text)
	}
	if n := countSub(text, "\tbeq a5, t0, .L6\n"); n != 1 {
		t.Fatalf("branch not rewritten:\n%s", text)
	}
	hi, h4 := -1, -1
	for i, l := range out {
		if l == "\tlh t0, 0(a2)" {
			hi = i
		}
		if l == ".L4:" {
			h4 = i
		}
	}
	if hi < 0 || h4 < 0 || hi > h4 {
		t.Fatalf("hoisted load at %d, header at %d\n%s", hi, h4, text)
	}
}

func TestHoistInvariantLoadBlockedByStore(t *testing.T) {
	lines := []string{
		"f:",
		"\tmv s0, a0",
		"\tmv s1, a1",
		"\taddi a2, s1, 2",
		".L4:",
		"\tbeqz s0, .L6",
		".L7:",
		"\tlh a0, 0(a2)",
		"\tbeq a5, a0, .L6",
		"\tsw s0, 0(a2)",
		"\tlw s0, 0(s0)",
		"\tbnez s0, .L7",
		".L6:",
		"\tret",
	}
	out := rv32HoistInvariantLoads(lines)
	if countSub(licmText(out), "\tlh a0, 0(a2)\n") != 1 {
		t.Fatalf("load hoisted across a store:\n%s", licmText(out))
	}
}

func TestHoistInvariantLoadBlockedByBaseWrite(t *testing.T) {
	lines := []string{
		"f:",
		"\tmv s0, a0",
		"\tmv s1, a1",
		".L4:",
		"\tbeqz s0, .L6",
		".L7:",
		"\tlh a0, 0(s1)",
		"\tbeq a5, a0, .L6",
		"\tlw s0, 0(s0)",
		"\taddi s1, s1, 2",
		"\tbnez s0, .L7",
		".L6:",
		"\tret",
	}
	out := rv32HoistInvariantLoads(lines)
	if countSub(licmText(out), "\tlh a0, 0(s1)\n") != 1 {
		t.Fatalf("load hoisted while its base moves:\n%s", licmText(out))
	}
}

func TestHoistInvariantLoadBlockedByLaterRead(t *testing.T) {
	lines := []string{
		"f:",
		"\tmv s0, a0",
		"\tmv s1, a1",
		".L4:",
		"\tbeqz s0, .L6",
		".L7:",
		"\tlh a0, 0(s1)",
		"\tbeq a5, a0, .L6",
		"\tlw s0, 0(s0)",
		"\tbnez s0, .L7",
		".L6:",
		"\tadd a1, a1, a0",
		"\tret",
	}
	out := rv32HoistInvariantLoads(lines)
	if countSub(licmText(out), "\tlh a0, 0(s1)\n") != 1 {
		t.Fatalf("load hoisted although a0 is read after the loop:\n%s",
			licmText(out))
	}
}

func countSub(s, sub string) int {
	n := 0
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			n++
		}
	}
	return n
}
