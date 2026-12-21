package native32

import "testing"

func TestPlanBlockAlloc(t *testing.T) {
	i32 := &Type{Kind: KInt, Bits: 32}
	loc := func(n string) Value { return Value{Kind: VLocal, Name: n} }
	mk := func(op, dst string, ty *Type, args ...Value) *Inst {
		return &Inst{Op: op, Dst: dst, Ty: ty, Ops: args}
	}
	f := &Func{Name: "f", Blocks: []*Block{{
		Label: "entry",
		Insts: []*Inst{
			// v1 is used twice as a second operand, so q0 forwarding would
			// leave two copies; it should get a register.
			mk("add", "v1", i32, loc("a"), loc("b")),
			// v2 is only stored; the stack machine reads it from q0 for free.
			mk("add", "v2", i32, loc("c"), loc("d")),
			mk("add", "v3", i32, loc("e"), loc("v1")),
			mk("add", "v4", i32, loc("f"), loc("v1")),
			// v3 feeds a return, which needs a fixed register.
			mk("store", "", i32, loc("v2"), loc("p")),
			mk("store", "", i32, loc("v4"), loc("p")),
			mk("zext", "v6", i32, loc("v1")),
			{Op: "ret", Ops: []Value{loc("v3")}},
		},
	}}}
	alloc := planBlockAlloc(f, nil, map[string]string{}, map[string]string{})
	if alloc["v1"] != "a0" {
		t.Fatalf("v1 = %q, want a0 (%v)", alloc["v1"], alloc)
	}
	if alloc["v3"] != "a1" {
		t.Fatalf("v3 = %q, want a1 (%v)", alloc["v3"], alloc)
	}
	if _, ok := alloc["v2"]; ok {
		t.Fatalf("v2 allocated: %v", alloc)
	}
	if _, ok := alloc["v4"]; ok {
		t.Fatalf("v4 allocated: %v", alloc)
	}
	if _, ok := alloc["v6"]; ok {
		t.Fatalf("zext allocated: %v", alloc)
	}

	// A block containing a call is skipped: the call clobbers the pool, and
	// its result may be aliased to a0 for the next instruction.
	fc := &Func{Name: "g", Blocks: []*Block{{
		Label: "entry",
		Insts: []*Inst{
			mk("add", "v1", i32, loc("a"), loc("b")),
			{Op: "call", Callee: "h", Ops: []Value{loc("v1")}},
			mk("add", "v3", i32, loc("e"), loc("v1")),
			{Op: "ret", Ops: []Value{loc("v3")}},
		},
	}}}
	// A block containing a call used to be skipped outright.  With the
	// call-free stretch rule the values that never reach a call still get a
	// caller-saved register; the one read as an argument does not.
	if got := planBlockAlloc(fc, nil, map[string]string{}, map[string]string{}); got["v3"] != "a2" || got["v1"] != "" {
		t.Fatalf("call block allocation = %v, want v3=a2 and no v1", got)
	}
}

func TestPlanBlockAllocCallSafe(t *testing.T) {
	i32 := &Type{Kind: KInt, Bits: 32}
	loc := func(n string) Value { return Value{Kind: VLocal, Name: n} }
	mk := func(op, dst string, ty *Type, args ...Value) *Inst {
		return &Inst{Op: op, Dst: dst, Ty: ty, Ops: args}
	}
	f := &Func{Name: "f", Blocks: []*Block{{
		Label: "entry",
		Insts: []*Inst{
			mk("add", "before", i32, loc("a"), loc("b")),
			{Op: "call", Callee: "h", Ty: i32, Dst: "cr", Ops: []Value{loc("before")}},
			mk("add", "after", i32, loc("e"), loc("before")),
			{Op: "ret", Ops: []Value{loc("after")}},
		},
	}}}
	if got := planBlockAlloc(f, nil, map[string]string{}, map[string]string{}); got["before"] != "" || got["after"] != "a2" {
		t.Fatalf("call block without call-safe regs = %v, want only after=a2", got)
	}
	alloc := planBlockAllocCallSafe(f, nil, map[string]string{}, map[string]string{}, []string{"s10"})
	if alloc["before"] != "s10" {
		t.Fatalf("before = %q, want s10 (%v)", alloc["before"], alloc)
	}
	// A value whose live range stops short of every call no longer spills:
	// nothing it needs clobbers a caller-saved register, so it takes one
	// instead of paying a pool store plus a reload for each use.
	if alloc["after"] != "a2" {
		t.Fatalf("after = %q, want a2 (%v)", alloc["after"], alloc)
	}

	// A value read *at* a call is an argument: the argument setup writes
	// a0-a7 in order, so it must not live in those registers.
	fc := &Func{Name: "g", Blocks: []*Block{{
		Label: "entry",
		Insts: []*Inst{
			mk("add", "arg", i32, loc("a"), loc("b")),
			{Op: "call", Callee: "h", Ty: i32, Dst: "cr", Ops: []Value{loc("arg")}},
			{Op: "ret", Ops: []Value{loc("cr")}},
		},
	}}}
	across := planBlockAllocCallSafe(fc, nil, map[string]string{}, map[string]string{}, []string{"s10"})
	if across["arg"] != "s10" {
		t.Fatalf("call operand = %q, want s10 (%v)", across["arg"], across)
	}
}

// TestPlanBlockAllocCallSafeCallerSaved pins the split between the two pools:
// a call-free stretch inside a call block gets caller-saved registers, and a
// value that starts before a call and is read afterwards gets the spare
// callee-saved one.
func TestPlanBlockAllocCallSafeCallerSaved(t *testing.T) {
	i32 := &Type{Kind: KInt, Bits: 32}
	loc := func(n string) Value { return Value{Kind: VLocal, Name: n} }
	f := &Func{Name: "f", Blocks: []*Block{{
		Label: "entry",
		Insts: []*Inst{
			{Op: "call", Callee: "h", Ty: i32, Dst: "r1", Ops: nil},
			{Op: "add", Dst: "a", Ty: i32, Ops: []Value{loc("r1"), loc("x")}},
			{Op: "add", Dst: "b", Ty: i32, Ops: []Value{loc("a"), loc("y")}},
			{Op: "add", Dst: "c", Ty: i32, Ops: []Value{loc("b"), loc("z")}},
			{Op: "store", Ty: i32, Ops: []Value{loc("c"), loc("p")}},
			{Op: "store", Ty: i32, Ops: []Value{loc("b"), loc("p")}},
			{Op: "store", Ty: i32, Ops: []Value{loc("a"), loc("p")}},
		},
	}}}
	alloc := planBlockAllocCallSafe(f, nil, map[string]string{}, map[string]string{}, nil)
	if alloc["a"] != "a2" || alloc["b"] != "a3" || alloc["c"] != "a6" {
		t.Fatalf("call-free stretch allocation = %v, want a2/a3/a6", alloc)
	}
}

func TestPlanBlockAllocValueNotAllocated(t *testing.T) {
	i32 := &Type{Kind: KInt, Bits: 32}
	loc := func(n string) Value { return Value{Kind: VLocal, Name: n} }
	f := &Func{Name: "small", Blocks: []*Block{{
		Label: "entry",
		Insts: []*Inst{
			{Op: "add", Dst: "v1", Ty: i32, Ops: []Value{loc("a"), loc("b")}},
			{Op: "ret", Ops: []Value{loc("v1")}},
		},
	}}}
	// The single return use is a move, so v1 is worth allocating.
	alloc := planBlockAlloc(f, nil, map[string]string{}, map[string]string{})
	if alloc["v1"] == "" {
		t.Fatalf("v1 not allocated: %v", alloc)
	}
}
