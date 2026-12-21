package native32

import "testing"

const boolPhiInlineIR = `
define internal i8 @isdigit(i8 %p0) {
entry:
  %z = zext i8 %p0 to i32
  %s = sub i32 %z, 48
  %c = icmp ule i32 %s, 9
  br i1 %c, label %t, label %f
t:
  br label %join
f:
  br label %join
join:
  %p = phi i32 [ 1, %t ], [ 0, %f ]
  %v = trunc i32 %p to i8
  ret i8 %v
}
define i32 @main(i32 %p0, ptr %p1) {
entry:
  %x = trunc i32 %p0 to i8
  %r = call i8 @isdigit(i8 %x)
  %c = icmp %PRED% i8 %r, 0
  br i1 %c, label %yes, label %no
yes:
  ret i32 1
no:
  ret i32 2
}
`

func boolPhiModule(t *testing.T, pred string) *Module {
	t.Helper()
	src := boolPhiInlineIR
	if pred == "ne" {
		src = replaceOnce(src, "%PRED%", "ne")
	} else {
		src = replaceOnce(src, "%PRED%", "eq")
	}
	m, err := ParseModule(src)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func replaceOnce(s, old, new string) string {
	for i := 0; i+len(old) <= len(s); i++ {
		if s[i:i+len(old)] == old {
			return s[:i] + new + s[i+len(old):]
		}
	}
	return s
}

func TestInlineBoolPhiThreadsBranch(t *testing.T) {
	for _, tc := range []struct {
		pred string
		// truth of icmp ule (digit) selects this branch target
		digitTrue, digitFalse string
	}{
		{"ne", "yes", "no"},
		{"eq", "no", "yes"},
	} {
		t.Run(tc.pred, func(t *testing.T) {
			m := boolPhiModule(t, tc.pred)
			InlineSmall(m, 40)
			if len(m.Funcs) != 1 {
				t.Fatalf("helper not inlined away: %v", funcNames(m))
			}
			f := m.Funcs[0]
			defs := map[string]*Inst{}
			for _, blk := range f.Blocks {
				for _, in := range blk.Insts {
					if in.Dst != "" {
						defs[in.Dst] = in
					}
				}
			}
			phiCount := 0
			branches := 0
			for _, blk := range f.Blocks {
				if len(blk.Insts) == 1 && blk.Insts[0].Op == "br" && len(blk.Insts[0].Labels) == 1 {
					t.Fatalf("empty trampoline block left: %s -> %v", blk.Label, blk.Insts[0].Labels)
				}
				for _, in := range blk.Insts {
					if in.Op == "phi" {
						phiCount++
					}
					if in.Op == "br" && len(in.Labels) == 2 {
						branches++
						if len(in.Ops) != 1 || in.Ops[0].Kind != VLocal {
							t.Fatalf("branch condition = %v", in.Ops)
						}
						cond := defs[in.Ops[0].Name]
						if cond == nil || cond.Op != "icmp" || cond.Pred != "ule" {
							t.Fatalf("branch condition = %+v, want the original ule range check", cond)
						}
						if in.Labels[0] != tc.digitTrue || in.Labels[1] != tc.digitFalse {
							t.Fatalf("branch targets = %v, want [%s %s]", in.Labels, tc.digitTrue, tc.digitFalse)
						}
					}
				}
			}
			if phiCount != 0 {
				t.Fatalf("boolean phi survived: %d", phiCount)
			}
			if branches != 1 {
				t.Fatalf("conditional branches = %d, want 1", branches)
			}
		})
	}
}

func TestThreadBoolPhisKeepsMultiUsePhi(t *testing.T) {
	m, err := ParseModule(`
define i32 @g(i32 %p0) {
entry:
  %c = icmp eq i32 %p0, 0
  br i1 %c, label %t, label %f
t:
  br label %join
f:
  br label %join
join:
  %p = phi i32 [ 1, %t ], [ 0, %f ]
  %z = icmp ne i32 %p, 0
  br i1 %z, label %yes, label %no
yes:
  ret i32 %p
no:
  ret i32 0
}
`)
	if err != nil {
		t.Fatal(err)
	}
	before := len(m.Funcs[0].Blocks)
	threadBoolPhis(m)
	if len(m.Funcs[0].Blocks) != before {
		t.Fatalf("multi-use phi module was threaded: blocks %d -> %d", before, len(m.Funcs[0].Blocks))
	}
}
