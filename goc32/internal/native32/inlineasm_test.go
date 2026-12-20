package native32

import (
	"strings"
	"testing"
)

const inlineAsmModule = `@.str.0 = global [8 x i8] c"nop\0A\09nop", align 1
define i32 @f(i32 %x) {
entry:
  call void @llvm.goc.inlineasm(ptr @.str.0)
  %r = add i32 %x, 1
  ret i32 %r
}
`

func TestInlineAsmEmittedVerbatimRV32(t *testing.T) {
	m, err := ParseModule(inlineAsmModule)
	if err != nil {
		t.Fatal(err)
	}
	asm, err := EmitRV32(m)
	if err != nil {
		t.Fatal(err)
	}
	want := "\t# goc32 inline-asm begin\nnop\n\tnop\n\t# goc32 inline-asm end\n"
	if !strings.Contains(asm, want) {
		t.Fatalf("inline asm template missing or rewritten; want %q in:\n%s", want, asm)
	}
	if !strings.Contains(asm, "addi a0, a0, 1") && !strings.Contains(asm, "add") {
		t.Fatalf("code after inline asm was dropped:\n%s", asm)
	}
}

func TestInlineAsmEmittedVerbatimARM(t *testing.T) {
	m, err := ParseModule(inlineAsmModule)
	if err != nil {
		t.Fatal(err)
	}
	asm, err := EmitARM(m, "cortex-m0plus")
	if err != nil {
		t.Fatal(err)
	}
	want := "\t# goc32 inline-asm begin\nnop\n\tnop\n\t# goc32 inline-asm end\n"
	if !strings.Contains(asm, want) {
		t.Fatalf("inline asm template missing or rewritten; want %q in:\n%s", want, asm)
	}
	if !strings.Contains(asm, "adds r0") && !strings.Contains(asm, "add r0") {
		t.Fatalf("code after inline asm was dropped:\n%s", asm)
	}
}

func TestInlineAsmKeepsScratchNamesInTemplate(t *testing.T) {
	m, err := ParseModule(`@.str.0 = global [3 x i8] c"q0\0Aq1", align 1
define i32 @f(i32 %x) {
entry:
  call void @llvm.goc.inlineasm(ptr @.str.0)
  ret i32 %x
}
`)
	if err != nil {
		t.Fatal(err)
	}
	asm, err := EmitRV32(m)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(asm, "q0\nq1\n") {
		t.Fatalf("template scratch names were rewritten:\n%s", asm)
	}
}

func TestInlineAsmSkipsInliningCallee(t *testing.T) {
	m, err := ParseModule(`@.str.0 = global [4 x i8] c"nop\00", align 1
define internal i32 @helper(i32 %x) {
entry:
  call void @llvm.goc.inlineasm(ptr @.str.0)
  ret i32 %x
}
define i32 @main() {
entry:
  %r = call i32 @helper(i32 7)
  ret i32 %r
}
`)
	if err != nil {
		t.Fatal(err)
	}
	if !funcHasInlineAsm(m.Funcs[0]) {
		t.Fatal("inline asm call not recognised")
	}
	InlineSmall(m, 1000)
	if countCalls(m, "helper") == 0 {
		t.Fatalf("helper with inline asm was inlined away; funcs=%v", funcNames(m))
	}
}

func TestInlineAsmMissingTemplateErrors(t *testing.T) {
	m, err := ParseModule(`define void @f() {
entry:
  call void @llvm.goc.inlineasm()
  ret void
}
`)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := EmitRV32(m); err == nil {
		t.Fatal("RV32 accepted inline asm without a template")
	}
	if _, err := EmitARM(m, "cortex-m0plus"); err == nil {
		t.Fatal("ARM accepted inline asm without a template")
	}
}
