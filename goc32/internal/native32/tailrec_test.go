package native32

import (
	"strings"
	"testing"
)

func tailRecCountOp(f *Func, op string) int {
	n := 0
	for _, b := range f.Blocks {
		for _, in := range b.Insts {
			if in.Op == op {
				n++
			}
		}
	}
	return n
}

func tailRecParse(t *testing.T, ir string) *Func {
	t.Helper()
	m, err := ParseModule(ir)
	if err != nil {
		t.Fatal(err)
	}
	return m.Funcs[0]
}

func TestTailRecAddAccumulator(t *testing.T) {
	f := tailRecParse(t, `define i32 @fib(i32 %p0) {
entry:
  %a = alloca i32, align 4
  store i32 %p0, ptr %a, align 4
  %n = load i32, ptr %a, align 4
  %c = icmp slt i32 %n, 2
  br i1 %c, label %base, label %rec
base:
  %b = load i32, ptr %a, align 4
  ret i32 %b
rec:
  %n1 = load i32, ptr %a, align 4
  %x = sub i32 %n1, 1
  %r1 = call i32 @fib(i32 %x)
  %n2 = load i32, ptr %a, align 4
  %y = sub i32 %n2, 2
  %r2 = call i32 @fib(i32 %y)
  %s = add i32 %r1, %r2
  ret i32 %s
}
`)
	if got := tailRecCountOp(f, "call"); got != 1 {
		t.Fatalf("calls after tail-rec transform = %d, want 1", got)
	}
	foundLoop := false
	for _, b := range f.Blocks {
		if strings.HasPrefix(b.Label, "tailopt_loop") {
			foundLoop = true
		}
		for _, in := range b.Insts {
			if in.Op == "br" {
				for _, l := range in.Labels {
					if strings.HasPrefix(l, "tailopt_loop") {
						foundLoop = true
					}
				}
			}
		}
	}
	if !foundLoop {
		t.Fatalf("no accumulator loop label found")
	}
	// The transformed function must still emit valid RV32 code.
	m := &Module{Funcs: []*Func{f}}
	if _, err := EmitRV32(m); err != nil {
		t.Fatal(err)
	}
}

func TestTailRecRejectsNonAssociative(t *testing.T) {
	f := tailRecParse(t, `define i32 @f(i32 %p0) {
entry:
  %a = alloca i32, align 4
  store i32 %p0, ptr %a, align 4
  %c = icmp slt i32 %p0, 2
  br i1 %c, label %base, label %rec
base:
  ret i32 %p0
rec:
  %x = sub i32 %p0, 1
  %r1 = call i32 @f(i32 %x)
  %y = sub i32 %p0, 2
  %r2 = call i32 @f(i32 %y)
  %s = sub i32 %r1, %r2
  ret i32 %s
}
`)
	if got := tailRecCountOp(f, "call"); got != 2 {
		t.Fatalf("non-associative recursion was transformed: calls=%d", got)
	}
}

func TestTailRecRejectsSideEffectCallAndDirectParam(t *testing.T) {
	f := tailRecParse(t, `declare i32 @g(i32)
define i32 @f(i32 %p0) {
entry:
  %a = alloca i32, align 4
  store i32 %p0, ptr %a, align 4
  %c = icmp slt i32 %p0, 2
  br i1 %c, label %base, label %rec
base:
  ret i32 %p0
rec:
  %x = sub i32 %p0, 1
  %r1 = call i32 @f(i32 %x)
  %q = call i32 @g(i32 %p0)
  %y = sub i32 %p0, 2
  %r2 = call i32 @f(i32 %y)
  %s = add i32 %r1, %r2
  ret i32 %s
}
`)
	if got := tailRecCountOp(f, "call"); got != 3 {
		t.Fatalf("impure/direct-param recursion was transformed: calls=%d", got)
	}
}

func TestTailRecMulIdentity(t *testing.T) {
	f := tailRecParse(t, `define i32 @prod(i32 %p0) {
entry:
  %a = alloca i32, align 4
  store i32 %p0, ptr %a, align 4
  %n = load i32, ptr %a, align 4
  %c = icmp slt i32 %n, 2
  br i1 %c, label %base, label %rec
base:
  %b = load i32, ptr %a, align 4
  ret i32 %b
rec:
  %n1 = load i32, ptr %a, align 4
  %x = sub i32 %n1, 1
  %r1 = call i32 @prod(i32 %x)
  %y = sub i32 %n1, 2
  %r2 = call i32 @prod(i32 %y)
  %s = mul i32 %r1, %r2
  ret i32 %s
}
`)
	if got := tailRecCountOp(f, "call"); got != 1 {
		t.Fatalf("mul tail recursion calls = %d, want 1", got)
	}
}
