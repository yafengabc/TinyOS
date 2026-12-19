package native32

import "testing"

func TestLayoutSlotsRoundsAggregateSizesToWholeWords(t *testing.T) {
	i8 := &Type{Kind: KInt, Bits: 8}
	s3 := &Type{Kind: KStruct, Fields: []*Type{{Kind: KArray, Elem: i8, N: 3}}}
	s9 := &Type{Kind: KStruct, Fields: []*Type{{Kind: KArray, Elem: i8, N: 9}}}
	f := &Func{Name: "f", Blocks: []*Block{{Label: "entry", Insts: []*Inst{
		{Op: "call", Dst: "r", Ty: s9, Callee: "g"},
		{Op: "alloca", Dst: "a", Ty: s3},
		{Op: "alloca", Dst: "b", Ty: s3},
		{Op: "ret"},
	}}}}
	// Thumb places aggregate allocas last, after the permanent slot holding
	// the 9-byte call result.
	L := layoutSlots(f, 0, 0, nil, true)
	if L.allocas["a"] < L.slots["r"]+12 {
		t.Fatalf("alloca starts inside 9-byte word-rounded slot: alloca=%d slot=%d",
			L.allocas["a"], L.slots["r"])
	}
	if L.allocas["b"] < L.allocas["a"]+4 {
		t.Fatalf("first 3-byte alloca overlaps next alloca: a=%d b=%d",
			L.allocas["a"], L.allocas["b"])
	}
}
