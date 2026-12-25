package native32

import "testing"

func TestThreadBoolLoads(t *testing.T) {
	m, err := parseModuleRaw(`define i32 @f(ptr %p) {
entry:
  %cell = alloca i1, align 8
  %a = icmp ne ptr %p, null
  br i1 %a, label %test_b, label %false_blk
false_blk:
  store i1 false, ptr %cell, align 1
  br label %join
test_b:
  %b = icmp eq i32 1, 2
  store i1 %b, ptr %cell, align 1
  br label %join
join:
  %v = load i1, ptr %cell, align 1
  br i1 %v, label %yes, label %no
yes:
  ret i32 1
no:
  ret i32 0
}
`)
	if err != nil {
		t.Fatal(err)
	}
	f := m.Funcs[0]
	threadBoolFunc(f)
	for _, b := range f.Blocks {
		if b.Label == "join" {
			t.Fatal("boolean join block was not threaded away")
		}
		for _, in := range b.Insts {
			if in.Op == "store" && len(in.Ops) == 2 &&
				in.Ops[1].Kind == VLocal && in.Ops[1].Name == "cell" {
				t.Fatalf("boolean cell still stored in %s", b.Label)
			}
		}
	}
	found := false
	for _, b := range f.Blocks {
		if b.Label == "false_blk" {
			last := b.Insts[len(b.Insts)-1]
			if last.Op == "br" && len(last.Labels) == 1 && last.Labels[0] == "no" {
				found = true
			}
		}
	}
	if !found {
		t.Fatal("false predecessor was not redirected to the false target")
	}
}

// A short-circuit chain stores the loaded boolean into the next temporary.
// The join threading pass must replace that use with the edge's known value.
func TestThreadBoolLoadsReplacesDominatedChainUse(t *testing.T) {
	m, err := parseModuleRaw(`define i32 @f(ptr %p) {
entry:
  %cell = alloca i1, align 8
  %cell2 = alloca i1, align 8
  %a = icmp ne ptr %p, null
  br i1 %a, label %set_b, label %false_blk
false_blk:
  store i1 false, ptr %cell, align 1
  br label %join
set_b:
  %b = icmp eq i32 1, 2
  store i1 %b, ptr %cell, align 1
  br label %join
join:
  %v = load i1, ptr %cell, align 1
  br i1 %v, label %true_arm, label %false_arm
true_arm:
  store i1 %v, ptr %cell2, align 1
  br label %done
false_arm:
  store i1 false, ptr %cell2, align 1
  br label %done
done:
  %w = load i1, ptr %cell2, align 1
  br i1 %w, label %yes, label %no
yes:
  ret i32 1
no:
  ret i32 0
}
`)
	if err != nil {
		t.Fatal(err)
	}
	f := m.Funcs[0]
	if !threadBoolOnceMode(f, true) {
		t.Fatal("join was not threaded")
	}
	found := false
	for _, b := range f.Blocks {
		if b.Label != "true_arm" {
			continue
		}
		for _, in := range b.Insts {
			if in.Op == "store" && len(in.Ops) == 2 && in.Ops[0].Kind == VBool && in.Ops[0].U == 1 {
				found = true
			}
		}
	}
	if !found {
		t.Fatalf("dominated use of loaded bool was not replaced by constant true")
	}
	for _, b := range f.Blocks {
		if b.Label == "join" {
			t.Fatal("join block was not threaded away")
		}
	}
}
