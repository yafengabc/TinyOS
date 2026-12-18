package native32

import "testing"

func TestCSEStoreLoadAndPure(t *testing.T) {
	v, f := retConstant(t, `
  %a = alloca i32, align 4
  store i32 %x, ptr %a, align 4
  %l1 = load i32, ptr %a, align 4
  %l2 = load i32, ptr %a, align 4
  %s1 = add i32 %l1, %l2
  %s2 = add i32 %l2, %l1
  %r = add i32 %s1, %s2
  ret i32 %r
`)
	// The duplicate load merges into the first load after the store; the two
	// commuted adds merge.
	if v.Kind != VLocal || v.Name != "r" {
		t.Fatalf("unexpected result value %+v", v)
	}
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
	if adds != 2 { // s1 = add l1,l1 and r = add s1,s1
		t.Fatalf("remaining adds = %d, want 2", adds)
	}
}

func TestCSEStoreInvalidatesLoad(t *testing.T) {
	v, f := retConstant(t, `
  %a = alloca i32, align 4
  store i32 1, ptr %a, align 4
  %l1 = load i32, ptr %a, align 4
  store i32 2, ptr %a, align 4
  %l2 = load i32, ptr %a, align 4
  %r = add i32 %l1, %l2
  ret i32 %r
`)
	if v.Kind != VLocal || v.Name != "r" {
		t.Fatalf("result = %+v, want %%r", v)
	}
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
	v, _ := retConstant(t, `
  %a = add i32 %x, %x
  %b = sub i32 %a, %a
  ret i32 %b
`)
	if u, ok := irConstU32(v); !ok || u != 0 {
		t.Fatalf("folded result = %v, want 0", v)
	}
}

func TestCSEDoesNotRewriteEscapingPointerLoads(t *testing.T) {
	ir := `define i32 @f(ptr %p) {
entry:
  %x = load i32, ptr %p, align 4
  %y = load i32, ptr %p, align 4
  %r = add i32 %x, %y
  ret i32 %r
}
`
	m, err := ParseModule(ir)
	if err != nil {
		t.Fatal(err)
	}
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
