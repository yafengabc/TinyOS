package native32

import "testing"

func TestMem2RegBlockLocal(t *testing.T) {
	f := parseSingleFunc(t, `
  %a = alloca i32, align 4
  store i32 %x, ptr %a, align 4
  %v = load i32, ptr %a, align 4
  %w = add i32 %v, 1
  ret i32 %w
`)
	for _, in := range f.Blocks[0].Insts {
		switch in.Op {
		case "alloca", "load", "store":
			t.Fatalf("block-local alloca access survived: %+v", in)
		}
	}
}

func TestMem2RegSkipsLoopCarriedBlock(t *testing.T) {
	ir := `define i32 @f(i32 %n) {
entry:
  %a = alloca i32, align 4
  store i32 %n, ptr %a, align 4
  br label %loop
loop:
  %v = load i32, ptr %a, align 4
  %m = add i32 %v, 1
  store i32 %m, ptr %a, align 4
  %c = icmp slt i32 %m, 10
  br i1 %c, label %loop, label %done
done:
  %r = load i32, ptr %a, align 4
  ret i32 %r
}
`
	m, err := ParseModule(ir)
	if err != nil {
		t.Fatal(err)
	}
	// The loop-carried cell must keep its alloca/load/store.
	foundAlloca := false
	for _, in := range m.Funcs[0].Blocks[0].Insts {
		if in.Op == "alloca" {
			foundAlloca = true
		}
	}
	if !foundAlloca {
		t.Fatalf("loop-carried alloca was promoted without phi")
	}
}

func TestGlobalCVNMergesDominatedExpression(t *testing.T) {
	ir := `define i32 @f(i32 %x, i1 %c) {
entry:
  %a = add i32 %x, 7
  br i1 %c, label %then, label %else
then:
  %b = add i32 %x, 7
  ret i32 %b
else:
  ret i32 %a
}
`
	m, err := ParseModule(ir)
	if err != nil {
		t.Fatal(err)
	}
	adds := 0
	for _, b := range m.Funcs[0].Blocks {
		for _, in := range b.Insts {
			if in.Op == "add" {
				adds++
			}
		}
	}
	if adds != 1 {
		t.Fatalf("dominated duplicate add not merged: adds=%d", adds)
	}
}
