package native32

import "testing"

func TestPlanARMBlockAlloc(t *testing.T) {
	i32 := &Type{Kind: KInt, Bits: 32}
	loc := func(n string) Value { return Value{Kind: VLocal, Name: n} }
	mk := func(op, dst string, ty *Type, args ...Value) *Inst {
		return &Inst{Op: op, Dst: dst, Ty: ty, Ops: args}
	}
	f := &Func{Name: "f", Blocks: []*Block{{
		Label: "entry",
		Insts: []*Inst{
			// v1 is used as a second operand twice.
			mk("add", "v1", i32, loc("a"), loc("b")),
			mk("add", "v2", i32, loc("c"), loc("v1")),
			mk("add", "v3", i32, loc("d"), loc("v1")),
			// v4 is only ever the first operand, which r0 already holds.
			mk("add", "v4", i32, loc("e"), loc("f")),
			mk("add", "v5", i32, loc("v4"), loc("g")),
			{Op: "ret", Ops: []Value{loc("v2")}},
		},
	}}}
	alloc := planARMBlockAlloc(f, nil, map[string]string{})
	if alloc["v1"] != "r2" {
		t.Fatalf("v1 = %q, want r2 (%v)", alloc["v1"], alloc)
	}
	if _, ok := alloc["v4"]; ok {
		t.Fatalf("v4 allocated: %v", alloc)
	}

	// Division calls a helper that clobbers r2, so the block is skipped.
	fd := &Func{Name: "g", Blocks: []*Block{{
		Label: "entry",
		Insts: []*Inst{
			mk("add", "v1", i32, loc("a"), loc("b")),
			mk("sdiv", "v2", i32, loc("v1"), loc("c")),
			mk("add", "v3", i32, loc("d"), loc("v1")),
			{Op: "ret", Ops: []Value{loc("v3")}},
		},
	}}}
	if got := planARMBlockAlloc(fd, nil, map[string]string{}); len(got) != 0 {
		t.Fatalf("division block allocated: %v", got)
	}

	// A 64-bit operation uses r2 as its second scratch register.
	fw := &Func{Name: "h", Blocks: []*Block{{
		Label: "entry",
		Insts: []*Inst{
			mk("add", "v1", i32, loc("a"), loc("b")),
			mk("add", "w1", &Type{Kind: KInt, Bits: 64}, loc("x"), loc("y")),
			mk("add", "v3", i32, loc("d"), loc("v1")),
			{Op: "ret", Ops: []Value{loc("v3")}},
		},
	}}}
	if got := planARMBlockAlloc(fw, nil, map[string]string{}); len(got) != 0 {
		t.Fatalf("wide block allocated: %v", got)
	}
}

func TestPlanARMBlockAllocGEP(t *testing.T) {
	i32 := &Type{Kind: KInt, Bits: 32}
	loc := func(n string) Value { return Value{Kind: VLocal, Name: n} }
	arr := Value{Kind: VGlobal, Name: "a"}
	mk := func(op, dst string, ty *Type, args ...Value) *Inst {
		return &Inst{Op: op, Dst: dst, Ty: ty, Ops: args}
	}

	// A GEP used as a store address is live across the value computation
	// (mul/add).  It should occupy r2 instead of being spilled and reloaded.
	fw := &Func{Name: "store", Blocks: []*Block{{
		Label: "entry",
		Insts: []*Inst{
			mk("getelementptr", "addr", i32, arr, loc("i")),
			mk("mul", "t3", i32, loc("i"), loc("three")),
			mk("add", "val", i32, loc("t3"), loc("j")),
			{Op: "store", Ty: i32, Ops: []Value{loc("val"), loc("addr")}},
			{Op: "ret"},
		},
	}}}
	alloc := planARMBlockAlloc(fw, nil, map[string]string{})
	if alloc["addr"] != "r2" {
		t.Fatalf("store-address GEP = %q, want r2 (%v)", alloc["addr"], alloc)
	}

	// A GEP used only as a load base is already in the load's base register
	// and has no costly use, so it must not take an extra r2 copy.
	fl := &Func{Name: "load", Blocks: []*Block{{
		Label: "entry",
		Insts: []*Inst{
			mk("getelementptr", "addr", i32, arr, loc("i")),
			mk("load", "v", i32, loc("addr")),
			{Op: "ret", Ops: []Value{loc("v")}},
		},
	}}}
	if got := planARMBlockAlloc(fl, nil, map[string]string{}); len(got) != 0 {
		t.Fatalf("load-base GEP should not be allocated: %v", got)
	}
}

func TestPlanARMBlockAllocCalleeSavedPool(t *testing.T) {
	i32 := &Type{Kind: KInt, Bits: 32}
	loc := func(n string) Value { return Value{Kind: VLocal, Name: n} }
	mk := func(op, dst string, args ...Value) *Inst {
		return &Inst{Op: op, Dst: dst, Ty: i32, Ops: args}
	}
	// The division clobbers the caller-saved scratch registers, but a free
	// callee-saved register can still keep the live add result out of a slot.
	// The division destination itself stays in r0 so the constant-division
	// magic sequence (which requires out == r0) is still selected.
	f := &Func{Name: "cb", Blocks: []*Block{{
		Label: "entry",
		Insts: []*Inst{
			mk("add", "v1", loc("a"), loc("b")),
			mk("sdiv", "q", loc("v1"), loc("k")),
			mk("add", "v3", loc("q"), loc("v1")),
			{Op: "ret", Ops: []Value{loc("v3")}},
		},
	}}}
	alloc := planARMBlockAllocOpts(f, nil, map[string]string{}, nil, nil, nil, []string{"r9"})
	if alloc["v1"] != "r9" {
		t.Fatalf("callee-saved block allocation = %v, want v1=r9", alloc)
	}
	if _, ok := alloc["q"]; ok {
		t.Fatalf("sdiv destination allocated (%v), would disable r0 constant-division path", alloc)
	}
}

func TestPlanARMGlobalSSARegs(t *testing.T) {
	i32 := &Type{Kind: KInt, Bits: 32}
	i64 := &Type{Kind: KInt, Bits: 64}
	loc := func(n string) Value { return Value{Kind: VLocal, Name: n} }
	f := &Func{Name: "g", Blocks: []*Block{
		{Label: "entry", Insts: []*Inst{{Op: "br", Labels: []string{"loop"}}}},
		{Label: "loop", Insts: []*Inst{
			{Op: "phi", Dst: "p", Ty: i32, Ops: []Value{loc("x")}, Labels: []string{"entry"}},
			{Op: "add", Dst: "q", Ty: i32, Ops: []Value{loc("p"), loc("p")}},
			{Op: "add", Dst: "rvar", Ty: i32, Ops: []Value{loc("a"), loc("b")}},
			{Op: "add", Dst: "pvar", Ty: i32, Ops: []Value{loc("a"), loc("b")}},
			{Op: "call", Dst: "callv", Ty: i32, Callee: "helper"},
			{Op: "getelementptr", Dst: "gep", Ty: i32, Ops: []Value{loc("p"), loc("q")}},
			{Op: "sdiv", Dst: "div", Ty: i32, Ops: []Value{loc("p"), loc("q")}},
			{Op: "add", Dst: "wide", Ty: i64, Ops: []Value{loc("p"), loc("q")}},
			{Op: "add", Dst: "cold", Ty: i32, Ops: []Value{loc("a"), loc("b")}},
			{Op: "br", Labels: []string{"loop"}},
		}},
	}}
	cross := map[string]bool{
		"q": true, "rvar": true, "pvar": true, "callv": true,
		"gep": true, "div": true, "wide": true, "cold": true,
	}
	alloc := planARMGlobalSSARegs(f, cross,
		map[string]string{"rvar": "r5"}, map[string]string{"pvar": "r6"},
		[]string{"r4", "r8"})
	if alloc["p"] != "r4" || alloc["q"] != "r8" {
		t.Fatalf("global SSA allocation = %v, want p=r4 q=r8", alloc)
	}
	if len(alloc) != 2 {
		t.Fatalf("unexpected global SSA allocations: %v", alloc)
	}
}

func TestPlanARMBlockAllocCallerSavedPool(t *testing.T) {
	i32 := &Type{Kind: KInt, Bits: 32}
	loc := func(n string) Value { return Value{Kind: VLocal, Name: n} }
	mk := func(op, dst string, args ...Value) *Inst {
		return &Inst{Op: op, Dst: dst, Ty: i32, Ops: args}
	}
	f := &Func{Name: "pool", Blocks: []*Block{{
		Label: "entry",
		Insts: []*Inst{
			mk("add", "v1", loc("a"), loc("b")),
			mk("add", "v2", loc("c"), loc("d")),
			mk("add", "v3", loc("v1"), loc("v2")),
			mk("add", "v4", loc("v1"), loc("v3")),
			{Op: "ret", Ops: []Value{loc("v4")}},
		},
	}}}
	alloc := planARMBlockAllocOpts(f, nil, map[string]string{}, nil, nil, nil, nil)
	if alloc["v1"] != "r2" || alloc["v2"] != "r12" || alloc["v3"] != "r3" {
		t.Fatalf("caller-saved pool allocation = %v, want v1=r2 v2=r12 v3=r3", alloc)
	}
	reserved := planARMBlockAllocOpts(f, nil, map[string]string{}, nil, nil, map[string]bool{"r12": true}, nil)
	if reserved["v2"] != "r3" || reserved["v3"] == "r3" {
		t.Fatalf("reserved r12 allocation = %v, want v2=r3 and v3 not r3", reserved)
	}
	// A GEP whose base is not in a known register uses r3 as an address
	// scratch, so r3 must stay out of the local pool for that block.
	gf := &Func{Name: "gep", Blocks: []*Block{{
		Label: "entry",
		Insts: []*Inst{
			mk("getelementptr", "g", loc("base"), loc("idx")),
			mk("load", "v1", loc("g")),
			{Op: "ret", Ops: []Value{loc("v1")}},
		},
	}}}
	if got := planARMBlockAllocOpts(gf, nil, map[string]string{}, nil, nil, nil, nil); len(got) != 0 {
		t.Fatalf("unsafe GEP block allocated: %v", got)
	}
}
