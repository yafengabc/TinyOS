package native32

import (
	"strings"
	"testing"
)

// core_list_find's shape: two saved registers, a frame with nothing else in it.
const leafSavedFunc = `
find:
	addi sp, sp, -32
	sw s0, 16(sp)
	sw s1, 20(sp)
	mv s0, a0
	mv s1, a1
.Lloop:
	lw a4, 4(s0)
	lh a5, 2(s1)
	beq a5, a4, .Ldone
	lw s0, 0(s0)
	bnez s0, .Lloop
.Ldone:
	mv a0, s0
	lw s0, 16(sp)
	lw s1, 20(sp)
	addi sp, sp, 32
	ret
`

func TestPromoteLeafSavedDropsFrame(t *testing.T) {
	out := rv32PromoteLeafSaved(splitASM(leafSavedFunc))
	text := strings.Join(out, "\n")
	for _, gone := range []string{"addi sp, sp", "sw s0", "sw s1", "lw s0", "lw s1"} {
		if strings.Contains(text, gone) {
			t.Fatalf("%q survived:\n%s", gone, text)
		}
	}
	// The values moved into caller-saved registers the body did not name.  Which
	// one is the pass's choice, so follow the rename through its uses instead of
	// naming it here.
	if strings.Contains(text, "s0") || strings.Contains(text, "s1") {
		t.Fatalf("saved registers still named:\n%s", text)
	}
	const from = "mv "
	found := false
	for _, line := range out {
		body := strings.TrimSpace(line)
		if !strings.HasPrefix(body, from) {
			continue
		}
		f := strings.SplitN(strings.TrimPrefix(body, from), ",", 2)
		if len(f) != 2 || strings.TrimSpace(f[1]) != "a0" {
			continue
		}
		reg := strings.TrimSpace(f[0])
		if !strings.Contains(text, "lw a4, 4("+reg+")") || !strings.Contains(text, "lw "+reg+", 0("+reg+")") {
			t.Fatalf("%q did not replace s0 at every use:\n%s", reg, text)
		}
		found = true
	}
	if !found {
		t.Fatalf("no rename of s0 from a0:\n%s", text)
	}
}

// A call lets the callee clobber whatever we would rename into.
func TestPromoteLeafSavedSkipsCalls(t *testing.T) {
	src := leafSavedFunc + "\tcall helper\n"
	out := rv32PromoteLeafSaved(splitASM(src))
	if len(out) != len(splitASM(src)) {
		t.Fatalf("inlined a calling function:\n%s", strings.Join(out, "\n"))
	}
}

// The saves still go when the frame holds something else, but the frame stays.
func TestPromoteLeafSavedKeepsFrameWithSlots(t *testing.T) {
	src := `
find:
	addi sp, sp, -32
	sw s0, 16(sp)
	sw a0, 24(sp)
	mv s0, a0
	lw a4, 24(sp)
	lw s0, 16(sp)
	addi sp, sp, 32
	ret
`
	out := rv32PromoteLeafSaved(splitASM(src))
	text := strings.Join(out, "\n")
	if strings.Contains(text, "sw s0") || strings.Contains(text, "lw s0") {
		t.Fatalf("saves survived:\n%s", text)
	}
	if !strings.Contains(text, "addi sp, sp, -32") || !strings.Contains(text, "lw a4, 24(sp)") {
		t.Fatalf("frame was dropped with a live slot:\n%s", text)
	}
}

// splitASM turns a block of text into the line slice the peephole sees.
func splitASM(src string) []string {
	var out []string
	for _, line := range strings.Split(src, "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		out = append(out, line)
	}
	return out
}
