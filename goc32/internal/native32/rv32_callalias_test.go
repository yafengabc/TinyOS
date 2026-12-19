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

func TestRV32AggregateCallResultNotAliasedInA0(t *testing.T) {
	// A three-byte struct returned in a0 must be spilled to its SSA slot: the
	// aggregate store path reads that slot by word rather than going through
	// loadValTo, so keeping the result only in a0 left the destination with
	// stale frame data.
	ir := `%S = type { [3 x i8] }
declare %S @make(i32)
define i32 @f() {
entry:
  %a = alloca %S, align 1
  %r = call %S @make(i32 0)
  store %S %r, ptr %a, align 1
  %p = getelementptr inbounds i8, ptr %a, i32 0
  %v = load i8, ptr %p, align 1
  %z = zext i8 %v to i32
  ret i32 %z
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
	i := strings.Index(asm, "call make")
	j := strings.Index(asm[i:], "lbu a0")
	if i < 0 || j < 0 {
		t.Fatalf("expected call and load in:\n%s", asm)
	}
	seg := asm[i : i+j]
	if strings.Contains(seg, "lw ") {
		t.Fatalf("aggregate store loaded its source from a stale slot:\n%s", seg)
	}
	if !strings.Contains(seg, "sw ") {
		t.Fatalf("aggregate store did not write the call result:\n%s", seg)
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
