package native32

import (
	"strings"
	"testing"
)

func TestRV32TailCallDirectReturn(t *testing.T) {
	m, err := ParseModule(`define i32 @f(i32 %x) {
entry:
  %a = alloca i32, align 4
  store i32 %x, ptr %a, align 4
  %v = load i32, ptr %a, align 4
  %r = call i32 @g(i32 %v)
  ret i32 %r
}
`)
	if err != nil {
		t.Fatal(err)
	}
	asm, err := EmitRV32(m)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(asm, "\tj g\n") || strings.Contains(asm, "\tcall g") {
		t.Fatalf("want tail jump to g:\n%s", asm)
	}
	if strings.Contains(asm, ".Lret_f:") {
		t.Fatalf("function with only a tail call should not emit an epilogue:\n%s", asm)
	}
}

func TestRV32TailCallVoidWrapper(t *testing.T) {
	m, err := ParseModule(`define void @f(ptr %p) {
entry:
  %t1 = alloca ptr, align 4
  store ptr %p, ptr %t1, align 4
  %t2 = load ptr, ptr %t1, align 4
  %r = call i32 @g(ptr %t2)
  ret void
}
`)
	if err != nil {
		t.Fatal(err)
	}
	asm, err := EmitRV32(m)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(asm, "\tj g\n") || strings.Contains(asm, "\tcall g") {
		t.Fatalf("want tail jump in void wrapper:\n%s", asm)
	}
}

func TestRV32TailCallRejectsSretCall(t *testing.T) {
	m, err := ParseModule(`%S = type { i32, i32, i32 }
define %S @f() {
entry:
  %r = call %S @g()
  ret %S %r
}
declare %S @g()
`)
	if err != nil {
		t.Fatal(err)
	}
	asm, err := EmitRV32(m)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(asm, "\tcall g\n") || strings.Contains(asm, "\tj g\n") {
		t.Fatalf("sret call must not be tail-called:\n%s", asm)
	}
}

func TestRV32TailCallRejectsStackPointerArg(t *testing.T) {
	m, err := ParseModule(`define i32 @f(i32 %x) {
entry:
  %a = alloca i32, align 4
  store i32 %x, ptr %a, align 4
  %r = call i32 @g(ptr %a)
  ret i32 %r
}
`)
	if err != nil {
		t.Fatal(err)
	}
	asm, err := EmitRV32(m)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(asm, "\tcall g\n") || strings.Contains(asm, "\tj g\n") {
		t.Fatalf("stack pointer argument must not be tail-called:\n%s", asm)
	}
}

func TestRV32TailCallRejectsNonReturnedResult(t *testing.T) {
	m, err := ParseModule(`define i32 @f() {
entry:
  %r = call i32 @g()
  ret i32 0
}
`)
	if err != nil {
		t.Fatal(err)
	}
	asm, err := EmitRV32(m)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(asm, "\tcall g\n") || strings.Contains(asm, "\tj g\n") {
		t.Fatalf("call whose result is not returned must not be tail-called:\n%s", asm)
	}
}
