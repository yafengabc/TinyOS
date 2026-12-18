package native32

import (
	"strings"
	"testing"
)

func TestRV32CallResultStaysInA0AcrossPureOps(t *testing.T) {
	ir := `declare i32 @g(i32)
define i32 @f(i32 %x, i1 %c) {
entry:
  br i1 %c, label %a, label %b
a:
  %r = call i32 @g(i32 %x)
  %y = add i32 %x, 1
  %s = add i32 %r, %y
  ret i32 %s
b:
  ret i32 %x
}
`
	m, err := ParseModule(ir)
	if err != nil {
		t.Fatal(err)
	}
	asm, err := EmitRV32(m)
	if err != nil {
		t.Fatal(err)
	}
	// The call result should be used directly from a0 in the following add,
	// without spilling a0 to the frame.
	if strings.Contains(asm, "\tsw a0,") {
		t.Fatalf("call result still spilled:\n%s", asm)
	}
	if !strings.Contains(asm, "call g") {
		t.Fatalf("missing call g:\n%s", asm)
	}
}

func TestRV32CallResultSpillsBeforeAnotherCall(t *testing.T) {
	ir := `declare i32 @g(i32)
define i32 @f(i32 %x, i1 %c) {
entry:
  br i1 %c, label %a, label %b
a:
  %r = call i32 @g(i32 %x)
  %y = add i32 %x, 1
  %q = call i32 @g(i32 %y)
  %s = add i32 %r, %q
  ret i32 %s
b:
  ret i32 %x
}
`
	m, err := ParseModule(ir)
	if err != nil {
		t.Fatal(err)
	}
	asm, err := EmitRV32(m)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(asm, "\tsw a0,") {
		t.Fatalf("call result must be saved across the second call:\n%s", asm)
	}
}
