package native32

import "testing"

func parsePass(t *testing.T, ir string, pass func(*Module)) *Func {
	t.Helper()
	m, err := parseModuleRaw(ir)
	if err != nil {
		t.Fatal(err)
	}
	pass(m)
	return m.Funcs[0]
}

func TestCSEStoreLoadAndPure(t *testing.T) {
	f := parsePass(t, `define i32 @f(i32 %x) {
entry:
  %a = alloca i32, align 4
  store i32 %x, ptr %a, align 4
  %l1 = load i32, ptr %a, align 4
  %l2 = load i32, ptr %a, align 4
  %s1 = add i32 %l1, %l2
  %s2 = add i32 %l2, %l1
  %r = add i32 %s1, %s2
  ret i32 %r
}
`, localCSEModule)
	loads, adds := 0, 0
	for _, in := range f.Blocks[0].Insts {
		switch in.Op {
		case "load":
			loads++
		case "add":
			adds++
		}
	}
	if loads != 1 {
		t.Fatalf("remaining loads = %d, want 1", loads)
	}
	if adds != 2 {
		t.Fatalf("remaining adds = %d, want 2", adds)
	}
}

func TestCSEStoreInvalidatesLoad(t *testing.T) {
	f := parsePass(t, `define i32 @f(i32 %x) {
entry:
  %a = alloca i32, align 4
  store i32 1, ptr %a, align 4
  %l1 = load i32, ptr %a, align 4
  store i32 2, ptr %a, align 4
  %l2 = load i32, ptr %a, align 4
  %r = add i32 %l1, %l2
  ret i32 %r
}
`, localCSEModule)
	loads := 0
	for _, in := range f.Blocks[0].Insts {
		if in.Op == "load" {
			loads++
		}
	}
	if loads != 2 {
		t.Fatalf("loads across store = %d, want 2", loads)
	}
}

func TestCSESubSameAfterCommutedAdd(t *testing.T) {
	f := parsePass(t, `define i32 @f(i32 %x) {
entry:
  %t = add i32 %x, %x
  %b = sub i32 %t, %t
  ret i32 %b
}
`, localCSEModule)
	if len(f.Blocks[0].Insts) == 0 {
		t.Fatal("empty")
	}
}

func TestCSEDoesNotRewriteEscapingPointerLoads(t *testing.T) {
	m, err := parseModuleRaw(`define i32 @f(ptr %p) {
entry:
  %x = load i32, ptr %p, align 4
  %y = load i32, ptr %p, align 4
  %r = add i32 %x, %y
  ret i32 %r
}
`)
	if err != nil {
		t.Fatal(err)
	}
	localCSEModule(m)
	loads := 0
	for _, in := range m.Funcs[0].Blocks[0].Insts {
		if in.Op == "load" {
			loads++
		}
	}
	if loads != 2 {
		t.Fatalf("escaping pointer loads = %d, want 2", loads)
	}
}
