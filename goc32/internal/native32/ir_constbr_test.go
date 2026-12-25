package native32

import "testing"

func TestFoldConstantBranchPrunesDeadEdge(t *testing.T) {
	m, err := parseModuleRaw(`define i32 @f(i32 %x) {
entry:
  br label %test
body:
  br label %exit
test:
  %c = icmp ne i32 0, 0
  br i1 %c, label %body, label %exit
exit:
  %r = phi i32 [ %x, %test ], [ 7, %body ]
  ret i32 %r
}
`)
	if err != nil {
		t.Fatal(err)
	}
	foldModule(m)
	FoldConstantBranches(m)
	f := m.Funcs[0]
	if len(f.Blocks) != 3 {
		t.Fatalf("want unreachable body removed, blocks = %d", len(f.Blocks))
	}
	for _, b := range f.Blocks {
		if b.Label == "body" {
			t.Fatalf("unreachable body block kept")
		}
		if b.Label == "test" {
			br := b.Insts[len(b.Insts)-1]
			if br.Op != "br" || len(br.Ops) != 0 || len(br.Labels) != 1 || br.Labels[0] != "exit" {
				t.Fatalf("constant branch not folded: %+v", br)
			}
		}
		if b.Label == "exit" {
			phi := b.Insts[0]
			if phi.Op != "phi" || len(phi.Labels) != 1 || phi.Labels[0] != "test" {
				t.Fatalf("phi edge from removed body kept: %+v", phi)
			}
		}
	}
}
