package native32

import "testing"

func TestFoldRangeChecksUnsignedAndSwapped(t *testing.T) {
	m, err := parseModuleRaw(`define i32 @inrange(i32 %x) {
entry:
  %a = icmp ugt i32 20, %x
  %b = icmp uge i32 %x, 10
  %z1 = zext i1 %a to i32
  %z2 = zext i1 %b to i32
  %andv = and i32 %z1, %z2
  %eq = icmp eq i32 %andv, 0
  br i1 %eq, label %bad, label %good
good:
  ret i32 1
bad:
  ret i32 0
}
`)
	if err != nil {
		t.Fatal(err)
	}
	foldRangeFunc(m.Funcs[0])
	blk := m.Funcs[0].Blocks[0]
	var in *Inst
	for _, i := range blk.Insts {
		if i.Op == "icmp" && (i.Pred == "ule" || i.Pred == "ugt") {
			in = i
		}
	}
	if in == nil || in.Pred != "ugt" {
		t.Fatalf("eq-zero range check not folded to ugt: %+v", blk.Insts)
	}
	if sp, ok := irConstU32(in.Ops[1]); !ok || sp != 9 {
		t.Fatalf("range span = %v, want 9", in.Ops[1])
	}
}

func TestFoldRangeChecks(t *testing.T) {
	m, err := parseModuleRaw(`define i32 @isdigit(i32 %x) {
entry:
  %ge = icmp sge i32 %x, 48
  %le = icmp sle i32 %x, 57
  %z1 = zext i1 %ge to i32
  %z2 = zext i1 %le to i32
  %a = and i32 %z1, %z2
  %n = icmp ne i32 %a, 0
  br i1 %n, label %yes, label %no
yes:
  ret i32 1
no:
  ret i32 0
}
`)
	if err != nil {
		t.Fatal(err)
	}
	foldRangeFunc(m.Funcs[0])
	blk := m.Funcs[0].Blocks[0]
	var sub, in *Inst
	for _, i := range blk.Insts {
		switch i.Op {
		case "sub":
			sub = i
		case "icmp":
			if i.Pred == "ule" {
				in = i
			}
		}
	}
	if sub == nil || in == nil {
		t.Fatalf("range check was not folded: %+v", blk.Insts)
	}
	if lo, ok := irConstU32(sub.Ops[1]); !ok || lo != 48 {
		t.Fatalf("sub lower bound = %v, want 48", sub.Ops[1])
	}
	if sp, ok := irConstU32(in.Ops[1]); !ok || sp != 9 {
		t.Fatalf("range span = %v, want 9", in.Ops[1])
	}
}
