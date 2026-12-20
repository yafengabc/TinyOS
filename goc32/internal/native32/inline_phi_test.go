package native32

import "testing"

func TestInlineRewritesPhiPredecessorLabel(t *testing.T) {
	m, err := ParseModule(`define internal i32 @inc(i32 %p0) {
entry:
  %r = add i32 %p0, 1
  ret i32 %r
}
define i32 @f(i32 %n) {
entry:
  br label %loop
loop:
  %i = phi i32 [ 0, %entry ], [ %next, %body ]
  %c = icmp slt i32 %i, %n
  br i1 %c, label %body, label %done
body:
  %v = call i32 @inc(i32 %i)
  %next = add i32 %v, 1
  br label %loop
done:
  ret i32 %i
}
`)
	if err != nil {
		t.Fatal(err)
	}
	InlineSmall(m, 1000)
	f := m.Funcs[0]
	if f.Name != "f" {
		t.Fatalf("functions after inline: %v", funcNames(m))
	}
	var loop *Block
	for _, b := range f.Blocks {
		if b.Label == "loop" {
			loop = b
		}
	}
	if loop == nil {
		t.Fatal("loop block missing")
	}
	var phi *Inst
	for _, in := range loop.Insts {
		if in.Op == "phi" {
			phi = in
			break
		}
	}
	if phi == nil {
		t.Fatal("loop phi missing")
	}
	foundCont := false
	for _, l := range phi.Labels {
		if l == "body" {
			t.Fatalf("phi still names split predecessor body: %v", phi.Labels)
		}
		if l != "entry" {
			foundCont = true
		}
	}
	if !foundCont {
		t.Fatalf("phi has no continuation predecessor: %v", phi.Labels)
	}
}
