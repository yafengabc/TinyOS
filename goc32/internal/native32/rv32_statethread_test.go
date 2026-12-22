package native32

import (
	"strings"
	"testing"
)

// A rotated two-case state machine in the shape the emitter produces: the loop
// condition and the character test sit at the bottom, the preload jumps back
// into them, and both case bodies leave a literal state in a2.
const stateThreadSrc = `	.type f,@function
f:
	addi sp, sp, -16
	sw s0, 0(sp)
	li a2, 0
	li t0, 9
	li t2, 1
	li t4, 5
	li t5, 4
.L1:
	lbu s0, 0(a3)
	beqz s0, .Lexit
.Ltest:
	beq a2, t2, .Lexit
.Lchar:
	xori a4, s0, 44
	bnez a4, .Ldisp
.Lcomma:
	addi a3, a3, 1
	j .Lexit
.Ldisp:
	beq a2, t5, .Lc4
	beq a2, t4, .Lc5
	j .Lq
.Lc4:
	xori a4, s0, 46
	bnez a4, .Lc4b
	li a2, 5
	j .Lq
.Lc4b:
	addi a4, s0, -48
	bgeu t0, a4, .Lq
	li a2, 1
	j .Lq
.Lc5:
	addi a4, s0, -48
	bgeu t0, a4, .Lq
	li a2, 1
	j .Lq
.Lq:
	lbu s0, 1(a3)
	addi a3, a3, 1
	bnez s0, .Ltest
.Lexit:
	lw s0, 0(sp)
	addi sp, sp, 16
	ret
	.size f, .-f
`

func TestThreadStateEdges(t *testing.T) {
	lines := strings.Split(stateThreadSrc, "\n")
	out := rv32ThreadStateEdgesOnce(lines)
	if strings.Join(out, "\n") == strings.Join(lines, "\n") {
		t.Fatal("no rewrite")
	}
	got := strings.Join(out, "\n")

	// Both case bodies that carried a literal now reach their own copy.
	if !strings.Contains(got, "bgeu t0, a4, .Lq_st4") {
		t.Errorf("case 4 edge not threaded:\n%s", got)
	}
	if !strings.Contains(got, "bgeu t0, a4, .Lq_st5") {
		t.Errorf("case 5 edge not threaded:\n%s", got)
	}
	// The copy re-runs the character test and keeps its handler.
	copy4 := blockOf(out, ".Lq_st4:")
	for _, want := range []string{
		"lbu s0, 1(a3)",
		"addi a3, a3, 1",
		"beqz s0, .Lexit",
		"xori a4, s0, 44",
		"bnez a4, .Lc4",
		"j .Lcomma",
	} {
		if !strings.Contains(strings.Join(copy4, "\n"), want) {
			t.Errorf("copy for state 4 lacks %q:\n%s", want, strings.Join(copy4, "\n"))
		}
	}
	// The shared preload and the dispatch are untouched, so the entry still
	// works and states that were not threaded keep using it.
	if !strings.Contains(got, "\tbnez s0, .Ltest") {
		t.Errorf("shared preload changed:\n%s", got)
	}
	if !strings.Contains(got, "\tbeq a2, t5, .Lc4") {
		t.Errorf("dispatch chain changed:\n%s", got)
	}
}

// A preload whose state test is missing is not a rotated state machine, and a
// state machine whose edges carry different literals must not be threaded.
func TestThreadStateEdgesNeedsStateTest(t *testing.T) {
	src := strings.Replace(stateThreadSrc, "beq a2, t2, .Lexit", "nop", 1)
	lines := strings.Split(src, "\n")
	out := rv32ThreadStateEdgesOnce(lines)
	if strings.Join(out, "\n") != strings.Join(lines, "\n") {
		t.Fatalf("rewrote without a state test:\n%s", strings.Join(out, "\n"))
	}
}

func TestThreadStateEdgesAmbiguousEdge(t *testing.T) {
	// Both cases reach the preload through the block .Lshare, with different
	// literals: the edge is ambiguous and must be left alone.
	src := strings.Replace(stateThreadSrc, "\tbgeu t0, a4, .Lq\n", "\tbgeu t0, a4, .Lshare\n", 2)
	src = strings.Replace(src, ".Lq:\n", ".Lshare:\n\tj .Lq\n.Lq:\n", 1)
	lines := strings.Split(src, "\n")
	out := rv32ThreadStateEdgesOnce(lines)
	got := strings.Join(out, "\n")
	if strings.Contains(got, "bgeu t0, a4, .Lq_st4") || strings.Contains(got, "bgeu t0, a4, .Lq_st5") {
		t.Errorf("threaded an ambiguous edge:\n%s", got)
	}
	if !strings.Contains(got, ".Lshare:\n\tj .Lq\n") {
		t.Errorf("ambiguous edge was retargeted:\n%s", got)
	}
}

func blockOf(lines []string, label string) []string {
	start := -1
	for i, l := range lines {
		if l == label {
			start = i
			break
		}
	}
	if start < 0 {
		return nil
	}
	end := start + 1
	for end < len(lines) && !strings.HasSuffix(lines[end], ":") {
		end++
	}
	return lines[start:end]
}
