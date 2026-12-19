package native32

import "testing"

func TestFusedGEPOperandOutlivesGEPInstruction(t *testing.T) {
	i32 := &Type{Kind: KInt, Bits: 32}
	loc := func(n string) Value { return Value{Kind: VLocal, Name: n} }
	arr := Value{Kind: VGlobal, Name: "arr"}
	blk := &Block{Label: "entry", Insts: []*Inst{
		{Op: "add", Dst: "idx", Ty: i32, Ops: []Value{loc("i"), Value{Kind: VInt, I: 1}}},
		{Op: "getelementptr", Dst: "addr", Ty: i32, Ops: []Value{arr, loc("idx")}},
		{Op: "load", Dst: "val", Ty: i32, Ops: []Value{loc("addr")}},
		{Op: "ret", Ops: []Value{loc("val")}},
	}}
	if got := blockLastUses(blk)["idx"]; got != 1 {
		t.Fatalf("plain blockLastUses[idx] = %d, want 1 (the GEP)", got)
	}
	if got := blockLastUsesGEP(blk)["idx"]; got != 2 {
		t.Fatalf("blockLastUsesGEP[idx] = %d, want 2 (the fused load)", got)
	}
}

func TestLayoutSlotsKeepsFusedGEPOperandSlotLive(t *testing.T) {
	// The GEP consumes idx and feeds the load at i3. A value defined at i2
	// (between the GEP and the fused load) must not reuse idx's pool slot.
	i32 := &Type{Kind: KInt, Bits: 32}
	loc := func(n string) Value { return Value{Kind: VLocal, Name: n} }
	arr := Value{Kind: VGlobal, Name: "arr"}
	f := &Func{Name: "f", Blocks: []*Block{{
		Label: "entry",
		Insts: []*Inst{
			{Op: "add", Dst: "idx", Ty: i32, Ops: []Value{loc("i"), Value{Kind: VInt, I: 1}}},
			{Op: "getelementptr", Dst: "addr", Ty: i32, Ops: []Value{arr, loc("idx")}},
			{Op: "add", Dst: "other", Ty: i32, Ops: []Value{loc("a"), loc("b")}},
			{Op: "load", Dst: "val", Ty: i32, Ops: []Value{loc("addr")}},
			{Op: "add", Dst: "sum", Ty: i32, Ops: []Value{loc("other"), loc("val")}},
			{Op: "ret", Ops: []Value{loc("sum")}},
		},
	}}}
	L := layoutSlots(f, 0, 4, nil, true)
	if L.slots["idx"] == L.slots["other"] {
		t.Fatalf("fused GEP index slot reused by intervening value: idx=%d other=%d",
			L.slots["idx"], L.slots["other"])
	}
}

func TestPlanARMBlockAllocKeepsFusedGEPOperandLive(t *testing.T) {
	i32 := &Type{Kind: KInt, Bits: 32}
	loc := func(n string) Value { return Value{Kind: VLocal, Name: n} }
	arr := Value{Kind: VGlobal, Name: "arr"}
	f := &Func{Name: "f", Blocks: []*Block{{
		Label: "entry",
		Insts: []*Inst{
			{Op: "add", Dst: "idx", Ty: i32, Ops: []Value{loc("i"), Value{Kind: VInt, I: 1}}},
			{Op: "getelementptr", Dst: "addr", Ty: i32, Ops: []Value{arr, loc("idx")}},
			{Op: "add", Dst: "v2", Ty: i32, Ops: []Value{loc("c"), loc("d")}},
			{Op: "add", Dst: "sum", Ty: i32, Ops: []Value{loc("x"), loc("v2")}},
			{Op: "load", Dst: "val", Ty: i32, Ops: []Value{loc("addr")}},
			{Op: "ret", Ops: []Value{loc("val")}},
		},
	}}}
	alloc := planARMBlockAlloc(f, nil, map[string]string{})
	if alloc["idx"] != "r2" {
		t.Fatalf("idx allocated to %q, want r2 (%v)", alloc["idx"], alloc)
	}
	if r, ok := alloc["v2"]; ok {
		t.Fatalf("intervening value got %s while fused GEP operand is live (%v)", r, alloc)
	}
}
