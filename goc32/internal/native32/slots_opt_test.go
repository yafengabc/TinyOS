package native32

import "testing"

func parseLayoutFunc(t *testing.T, ir string) *Func {
	t.Helper()
	m, err := parseModuleRaw(ir)
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Funcs) != 1 {
		t.Fatalf("expected one function, got %d", len(m.Funcs))
	}
	return m.Funcs[0]
}

func TestGEPResultSlotIsPointerSized(t *testing.T) {
	f := parseLayoutFunc(t, `define i32 @f(i32 %x) {
entry:
  %arr = alloca [64 x i32], align 4
  %p = getelementptr inbounds [64 x i32], ptr %arr, i32 0, i32 %x
  store i32 1, ptr %p, align 4
  br label %done
done:
  ret i32 0
}
`)
	L := layoutSlots(f, 0, 0, nil, false)
	if ty := L.slotTy["p"]; ty == nil || ty.Size() != 4 {
		t.Fatalf("GEP result slot type = %v, want 4-byte pointer", ty)
	}
}

func TestDirectAllocaNeedsNoSlot(t *testing.T) {
	f := parseLayoutFunc(t, `define i32 @f(i32 %x) {
entry:
  %b = alloca i1, align 8
  store i1 true, ptr %b, align 1
  br label %join
join:
  %v = load i1, ptr %b, align 1
  ret i32 0
}
`)
	L := layoutSlots(f, 0, 0, nil, false)
	if _, ok := L.slots["b"]; ok {
		t.Fatalf("direct alloca got a dead pointer slot at %d", L.slots["b"])
	}
	if _, ok := L.allocas["b"]; !ok {
		t.Fatalf("direct alloca storage missing")
	}
}

func TestSubwordScalarAllocasPack(t *testing.T) {
	f := parseLayoutFunc(t, `define i32 @f(i32 %x) {
entry:
  %w = alloca i32, align 4
  %a = alloca i1, align 8
  %b = alloca i1, align 8
  %c = alloca i16, align 2
  store i16 1, ptr %c, align 2
  %v = load i16, ptr %c, align 2
  ret i32 0
}
`)
	L := layoutSlots(f, 0, 0, nil, false)
	if L.allocas["b"] != L.allocas["a"]+1 {
		t.Fatalf("i1 allocas not packed: a=%d b=%d all=%v",
			L.allocas["a"], L.allocas["b"], L.allocas)
	}
	if L.allocas["c"] != L.allocas["b"]+1 {
		t.Fatalf("i16 alloca not packed after i1: b=%d c=%d",
			L.allocas["b"], L.allocas["c"])
	}
}

func TestRegVarAllocaSkipsStackSlot(t *testing.T) {
	f := parseLayoutFunc(t, `define i32 @f(i32 %x) {
entry:
  %v = alloca i32, align 4
  store i32 %x, ptr %v, align 4
  %a = load i32, ptr %v, align 4
  ret i32 %a
}
`)
	L := layoutSlots(f, 0, 0, map[string]string{"v": "reg"}, false)
	if _, ok := L.allocas["v"]; ok {
		t.Fatalf("register-promoted alloca still has stack storage at %d",
			L.allocas["v"])
	}
}

func TestPermanentSlotsReuseDisjointScalars(t *testing.T) {
	disjoint := `define i32 @f(i32 %x) {
entry:
  %a = add i32 %x, 1
  br label %mid
mid:
  store i32 %a, ptr @g, align 4
  %b = add i32 %x, 2
  br label %end
end:
  store i32 %b, ptr @g, align 4
  ret i32 0
}
@g = global i32 0
`
	f := parseLayoutFunc(t, disjoint)
	L := layoutSlots(f, 0, 0, nil, false)
	sla, ok := L.slots["a"]
	slb, ok2 := L.slots["b"]
	if !ok || !ok2 {
		t.Fatalf("cross-block scalar slots missing: a=%v(%v) b=%v(%v)",
			sla, ok, slb, ok2)
	}
	if sla != slb {
		t.Fatalf("disjoint live ranges got distinct slots: a=%d b=%d", sla, slb)
	}

	overlap := `define i32 @f(i32 %x) {
entry:
  %a = add i32 %x, 1
  br label %mid
mid:
  %b = add i32 %x, 2
  store i32 %a, ptr @g, align 4
  store i32 %b, ptr @g, align 4
  ret i32 0
}
@g = global i32 0
`
	f2 := parseLayoutFunc(t, overlap)
	L2 := layoutSlots(f2, 0, 0, nil, false)
	if L2.slots["a"] == L2.slots["b"] {
		t.Fatalf("overlapping cross-block values share slot %d", L2.slots["a"])
	}
}
