package native32

import (
	"strings"
	"testing"
)

const keepTestSrc = `	.type f,@function
f:
	mv a7, a1
	li s7, 3
.L1:
	lbu a4, 0(a7)
	xori a4, a4, 44
	beqz a4, .L3
.L2:
	lbu a4, 0(a7)
	xor a4, a4, s7
	sb a4, 0(a7)
.L3:
	addi a7, a7, 1
	j .L1
	.size f, .-f
`

func TestKeepTestValue(t *testing.T) {
	out := rv32KeepTestValue(strings.Split(keepTestSrc, "\n"))
	got := strings.Join(out, "\n")
	if strings.Count(got, "\tlbu a4, 0(a7)\n") != 1 {
		t.Fatalf("reload not dropped:\n%s", got)
	}
	// a2 is the first spare register this function leaves untouched.
	if !strings.Contains(got, "\txori a2, a4, 44\n\tbeqz a2, .L3\n") {
		t.Errorf("comparison not retargeted:\n%s", got)
	}
	if !strings.Contains(got, "\txor a4, a4, s7\n") {
		t.Errorf("value no longer available behind the branch:\n%s", got)
	}
}

// A store between the load and the test makes the reload necessary, and a
// register that is live elsewhere cannot be spared.
func TestKeepTestValueNeedsCleanBlock(t *testing.T) {
	src := strings.Replace(keepTestSrc, "\txori a4, a4, 44\n", "\tsb a4, 0(a7)\n\txori a4, a4, 44\n", 1)
	lines := strings.Split(src, "\n")
	out := rv32KeepTestValue(lines)
	if strings.Join(out, "\n") != strings.Join(lines, "\n") {
		t.Fatalf("rewrote across a store:\n%s", strings.Join(out, "\n"))
	}
}
