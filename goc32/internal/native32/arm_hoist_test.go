package native32

import "testing"

// hoistTestFunc builds:
//
//	entry -> header --cond--> exit
//	                  \-> body -+
//	                     ^------/
//
// extraConsts are dropped into a compare operand inside the loop body.
func hoistTestFunc(extraConsts ...uint64) *Func {
	entry := &Block{Label: "entry", Insts: []*Inst{
		{Op: "br", Labels: []string{"header"}},
	}}
	header := &Block{Label: "header", Insts: []*Inst{
		{Op: "icmp", Ops: []Value{{Kind: VLocal, Name: "i"}, {Kind: VInt, U: 6000000}}},
		{Op: "br", Labels: []string{"exit", "body"}, Ops: []Value{{Kind: VLocal, Name: "c"}}},
	}}
	bodyInsts := []*Inst{}
	for _, c := range extraConsts {
		bodyInsts = append(bodyInsts, &Inst{Op: "add", Ops: []Value{
			{Kind: VLocal, Name: "x"}, {Kind: VInt, U: c},
		}})
	}
	bodyInsts = append(bodyInsts, &Inst{Op: "br", Labels: []string{"header"}})
	body := &Block{Label: "body", Insts: bodyInsts}
	exit := &Block{Label: "exit", Insts: []*Inst{{Op: "ret"}}}
	return &Func{Name: "f", Blocks: []*Block{entry, header, body, exit}}
}

func TestArmLoopHotConstsOnlyCycles(t *testing.T) {
	f := hoistTestFunc(1000000000)
	// A large constant in the acyclic entry block must not be counted.
	f.Blocks[0].Insts = append([]*Inst{
		{Op: "mov", Ops: []Value{{Kind: VInt, U: 999000000}}},
	}, f.Blocks[0].Insts...)

	counts := armLoopHotConsts(f)
	if counts[6000000] != 1 {
		t.Fatalf("loop header bound not counted: %v", counts)
	}
	if counts[1000000000] != 1 {
		t.Fatalf("loop body constant not counted: %v", counts)
	}
	if _, ok := counts[999000000]; ok {
		t.Fatalf("acyclic entry constant must not be counted: %v", counts)
	}
}

func TestSelectHoistOrderLimitAndRegisters(t *testing.T) {
	// 1e9 appears twice in the body plus the header's 6e6; 2e9 appears once.
	f := hoistTestFunc(1000000000, 1000000000, 2000000000)
	sel := selectHoist(f, true, nil)
	if len(sel) != 2 {
		t.Fatalf("want at most 2 reserved registers, got %+v", sel)
	}
	// Most frequent first, register order r10 then r11.
	if sel[0] != (hoistSel{reg: "r10", val: 1000000000}) {
		t.Fatalf("first pick = %+v, want r10/1e9", sel[0])
	}
	if sel[1].reg != "r11" {
		t.Fatalf("second register = %q, want r11", sel[1].reg)
	}
}

func TestSelectHoistReservesUsedRegsAndArch(t *testing.T) {
	f := hoistTestFunc(1000000000)

	if sel := selectHoist(f, false, nil); sel != nil {
		t.Fatalf("Thumb-1 must not hoist into r10/r11: %+v", sel)
	}
	if sel := selectHoist(f, true, map[string]bool{"r10": true}); len(sel) != 1 || sel[0].reg != "r11" {
		t.Fatalf("r10 used should fall back to r11: %+v", sel)
	}
	if sel := selectHoist(f, true, map[string]bool{"r10": true, "r11": true}); sel != nil {
		t.Fatalf("no free high register should yield nil: %+v", sel)
	}
}

func TestSelectHoistSkipsR12WhenFunctionHasCall(t *testing.T) {
	f := hoistTestFunc(1000000000, 2000000000, 3000000000)
	sel, _ := selectHoistAlloc(f, true, nil, nil, nil, false, nil, 2)
	hasR12 := false
	for _, h := range sel {
		if h.reg == "r12" {
			hasR12 = true
		}
	}
	if !hasR12 {
		t.Fatalf("call-free function did not use caller-saved r12: %+v", sel)
	}
	f.Blocks[2].Insts = append([]*Inst{{Op: "call"}}, f.Blocks[2].Insts...)
	sel, _ = selectHoistAlloc(f, true, nil, nil, nil, false, nil, 2)
	for _, h := range sel {
		if h.reg == "r12" {
			t.Fatalf("size-mode function with a call still hoisted into r12: %+v", sel)
		}
	}
	sel, _ = selectHoistAlloc(f, true, nil, nil, nil, false, nil, 0)
	hasR12 = false
	for _, h := range sel {
		if h.reg == "r12" {
			hasR12 = true
		}
	}
	if !hasR12 {
		t.Fatalf("default pipeline changed r12 hoisting: %+v", sel)
	}
}

func TestHoistableConstRange(t *testing.T) {
	cases := []struct {
		u    uint64
		want bool
	}{
		{0, false},
		{256, false},    // single MOVW / shifted byte
		{0xffff, false}, // still one MOVW
		{0x10000, true}, // needs MOVW+MOVT
		{6000000, true}, // benchmark bound
		{0xffffffff, true},
		{0x100000000, false},        // wider than 32 bits
		{0xffffffffffffffff, false}, // sign-extended negative
	}
	for _, c := range cases {
		_, ok := hoistableConst(Value{Kind: VInt, U: c.u})
		if ok != c.want {
			t.Errorf("hoistableConst(%#x) = %v, want %v", c.u, ok, c.want)
		}
	}
}
