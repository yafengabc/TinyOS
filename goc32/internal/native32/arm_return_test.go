package native32

import (
	"strings"
	"testing"
)

func TestARMReturnRegisterNotFoldedAcrossStore(t *testing.T) {
	// The emitter stores a block-local result to its slot before the ret
	// sequence, and the epilogue branch carries the return value in r0.
	// Folding `mov r0, r2` into the store dropped r0's value and made every
	// reader of this shape return whatever happened to be in r0.
	src := strings.Join([]string{
		"\t.thumb",
		"f:",
		"\tudiv r2, r6, r1",
		"\tmov r0, r2",
		"\tstr r0, [sp, #8]",
		"\tb .Lret_f",
		".Lret_f:",
		"\tadd sp, #16",
		"\tbx lr",
	}, "\n")
	out := armFoldToFixpointRet(src, true, true)
	if !strings.Contains(out, "mov r0, r2") {
		t.Fatalf("mov r0, r2 was folded away:\n%s", out)
	}
}

func TestARMReaderPatternReturnsDivResult(t *testing.T) {
	m, err := parseModuleRaw(`define i32 @f(i32 %x) {
entry:
  %a = alloca i32, align 4
  store i32 %x, ptr %a, align 4
  br label %body
body:
  %v = load i32, ptr %a, align 4
  %q = udiv i32 %v, 1024
  ret i32 %q
}
`)
	if err != nil {
		t.Fatal(err)
	}
	asm, err := EmitARM(m, "cortex-m33")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(asm, "mov r0, r2") {
		t.Fatalf("return value move missing:\n%s", asm)
	}
}
