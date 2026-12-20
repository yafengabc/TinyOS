package native32

import "testing"

func TestLICMHoistsPureAndUnwrittenLoad(t *testing.T) {
	m, err := parseModuleRaw(`define i32 @f(i32 %n) {
entry:
  %cell = alloca i32, align 4
  store i32 %n, ptr %cell, align 4
  br label %loop
loop:
  %i = phi i32 [ 0, %entry ], [ %next, %body ]
  %v = load i32, ptr %cell, align 4
  %p = add i32 %v, 3
  %k = mul i32 %p, %n
  %next = add i32 %i, 1
  %c = icmp slt i32 %next, %n
  br i1 %c, label %body, label %exit
body:
  br label %loop
exit:
  ret i32 %k
}
`)
	if err != nil {
		t.Fatal(err)
	}
	f := m.Funcs[0]
	licmFunc(f)
	entry := f.Blocks[0]
	// The load of cell, add and mul are all invariant in the loop; the mul
	// must end up in entry (the loop preheader) before its terminator.
	seenMul := false
	for _, in := range entry.Insts {
		if in.Op == "mul" {
			seenMul = true
		}
		if in.Op == "br" && seenMul == false {
			// branch stays last; the check below catches missing hoist
		}
	}
	if !seenMul {
		t.Fatalf("invariant mul was not hoisted into preheader: %+v", entry.Insts)
	}
	if last := entry.Insts[len(entry.Insts)-1]; last.Op != "br" {
		t.Fatalf("preheader terminator not last: %s", last.Op)
	}
	loop := f.Blocks[1]
	for _, in := range loop.Insts {
		if in.Op == "mul" {
			t.Fatalf("invariant mul left in loop")
		}
		if in.Op == "load" && in.Ops[0].Name == "cell" {
			t.Fatal("unwritten direct-alloca load left in loop")
		}
		// The loop's own induction step uses the phi and must stay.
		if in.Op == "add" && in.Dst != "next" {
			t.Fatalf("invariant add left in loop: %%%s", in.Dst)
		}
	}
	_ = loop
}

func TestLICMSkipDirectAllocaLoads(t *testing.T) {
	m, err := parseModuleRaw(`define i32 @f(i32 %n) {
entry:
  %cell = alloca i32, align 4
  store i32 %n, ptr %cell, align 4
  br label %loop
loop:
  %i = phi i32 [ 0, %entry ], [ %next, %body ]
  %v = load i32, ptr %cell, align 4
  %p = add i32 %v, 3
  %k = mul i32 %p, %n
  %inv = mul i32 %n, 3
  %next = add i32 %i, 1
  %c = icmp slt i32 %next, %n
  br i1 %c, label %body, label %exit
body:
  br label %loop
exit:
  ret i32 %k
}
`)
	if err != nil {
		t.Fatal(err)
	}
	f := m.Funcs[0]
	licmFuncOpts(f, false)
	// The direct-alloca load stays in the loop; a genuinely loop-invariant
	// arithmetic expression (and its dependants) is still hoisted.
	seenMul := false
	for _, in := range f.Blocks[0].Insts {
		if in.Op == "mul" && len(in.Ops) == 2 && in.Ops[0].Name == "n" {
			seenMul = true
		}
	}
	if !seenMul {
		t.Fatalf("pure invariant mul was not hoisted: %+v", f.Blocks[0].Insts)
	}
	seenLoad := false
	for _, in := range f.Blocks[1].Insts {
		if in.Op == "load" && len(in.Ops) == 1 && in.Ops[0].Name == "cell" {
			seenLoad = true
		}
	}
	if !seenLoad {
		t.Fatalf("direct-alloca load was hoisted despite hoistAllocaLoads=false")
	}
}

func TestLICMKeepsStoredLoadInLoop(t *testing.T) {
	m, err := parseModuleRaw(`define i32 @f(i32 %n) {
entry:
  %cell = alloca i32, align 4
  store i32 0, ptr %cell, align 4
  br label %loop
loop:
  %i = phi i32 [ 0, %entry ], [ %next, %body ]
  %v = load i32, ptr %cell, align 4
  %next = add i32 %i, 1
  store i32 %next, ptr %cell, align 4
  %c = icmp slt i32 %next, %n
  br i1 %c, label %body, label %exit
body:
  br label %loop
exit:
  ret i32 %v
}
`)
	if err != nil {
		t.Fatal(err)
	}
	f := m.Funcs[0]
	licmFunc(f)
	found := false
	for _, in := range f.Blocks[1].Insts {
		if in.Op == "load" && in.Ops[0].Name == "cell" {
			found = true
		}
	}
	if !found {
		t.Fatal("load from a cell written in the loop was hoisted")
	}
}
