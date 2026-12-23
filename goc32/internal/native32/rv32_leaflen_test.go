package native32

import (
	"strings"
	"testing"
)

func leafRetSrc(src string) []string {
	return strings.Split(src, "\n")
}

func TestInlineLeafRetRewritesJump(t *testing.T) {
	// The first return jumps out of the middle of the body and gets its own
	// `ret`; the second one falls into the epilogue, so the epilogue stays and
	// the jump is dropped.
	src := leafRetSrc(`f:
	beqz a0, .L2
	addi a1, a1, 1
	j .Lret_f
	.balign 4
.L2:
	li a0, 0
	j .Lret_f
	.balign 4
.Lret_f:
	ret
	.size f, .-f`)
	got := rv32InlineLeafRet(src)
	want := `f:
	beqz a0, .L2
	addi a1, a1, 1
	ret
	.balign 4
.L2:
	li a0, 0
	.balign 4
.Lret_f:
	ret
	.size f, .-f`
	if strings.Join(got, "\n") != want {
		t.Fatalf("want:\n%s\ngot:\n%s", want, strings.Join(got, "\n"))
	}
}

func TestInlineLeafRetKeepsFallThrough(t *testing.T) {
	// The `li a0, 0` arm loses its fall-through jump, so the label and its
	// `ret` have to stay for it.
	src := leafRetSrc(`f:
	beqz a0, .L2
	addi a1, a1, 1
	j .Lret_f
	.balign 4
.L2:
	li a0, 0
	j .Lret_f
	.balign 4
.Lret_f:
	ret
	.size f, .-f`)
	got := rv32InlineLeafRet(src)
	want := `f:
	beqz a0, .L2
	addi a1, a1, 1
	ret
	.balign 4
.L2:
	li a0, 0
	.balign 4
.Lret_f:
	ret
	.size f, .-f`
	if strings.Join(got, "\n") != want {
		t.Fatalf("want:\n%s\ngot:\n%s", want, strings.Join(got, "\n"))
	}
}

func TestInlineLeafRetDropsEpilogue(t *testing.T) {
	// Nothing falls into the epilogue here: the body already ends in a `ret`.
	src := leafRetSrc(`f:
	beqz a0, .L2
	addi a1, a1, 1
	j .Lret_f
	.balign 4
.L2:
	li a0, 0
	ret
	.balign 4
.Lret_f:
	ret
	.size f, .-f`)
	got := rv32InlineLeafRet(src)
	want := `f:
	beqz a0, .L2
	addi a1, a1, 1
	ret
	.balign 4
.L2:
	li a0, 0
	ret
	.size f, .-f`
	if strings.Join(got, "\n") != want {
		t.Fatalf("want:\n%s\ngot:\n%s", want, strings.Join(got, "\n"))
	}
}

func TestInlineLeafRetKeepsFramedEpilogue(t *testing.T) {
	// An epilogue with a frame teardown is not duplicated.
	src := leafRetSrc(`f:
	addi sp, sp, -16
	sw ra, 12(sp)
	j .Lret_f
	.balign 4
.Lret_f:
	lw ra, 12(sp)
	addi sp, sp, 16
	ret
	.size f, .-f`)
	got := rv32InlineLeafRet(src)
	if strings.Join(got, "\n") != strings.Join(src, "\n") {
		t.Fatalf("framed epilogue changed:\n%s", strings.Join(got, "\n"))
	}
}

func TestInlineLeafRetKeepsConditionalBranch(t *testing.T) {
	// A conditional branch to the epilogue keeps it alive; the unconditional
	// `j` right before the epilogue is a fall-through and just goes away.
	src := leafRetSrc(`f:
	bnez a0, .Lret_f
	li a0, 0
	j .Lret_f
	.balign 4
.Lret_f:
	ret
	.size f, .-f`)
	got := rv32InlineLeafRet(src)
	want := `f:
	bnez a0, .Lret_f
	li a0, 0
	.balign 4
.Lret_f:
	ret
	.size f, .-f`
	if strings.Join(got, "\n") != want {
		t.Fatalf("want:\n%s\ngot:\n%s", want, strings.Join(got, "\n"))
	}
}
