package native32

import "testing"

func TestSimplifyKeepsCalleeLocalForConstantCast(t *testing.T) {
	iw := &Type{Kind: KInt, Bits: 32}
	ptr := &Type{Kind: KPtr}

	for _, tc := range []struct {
		name  string
		build func(add func(*Inst))
	}{
		{
			name: "direct",
			build: func(add func(*Inst)) {
				add(&Inst{Op: "inttoptr", Dst: "a", Ty: ptr, SrcTy: iw,
					Ops: []Value{{Kind: VInt, I: 0}}})
				add(&Inst{Op: "call", Dst: "r", Ty: iw, Indirect: true, Callee: "a"})
			},
		},
		{
			name: "through-cast-chain",
			build: func(add func(*Inst)) {
				add(&Inst{Op: "inttoptr", Dst: "a", Ty: ptr, SrcTy: iw,
					Ops: []Value{{Kind: VInt, I: 0}}})
				add(&Inst{Op: "bitcast", Dst: "b", Ty: ptr, SrcTy: ptr,
					Ops: []Value{{Kind: VLocal, Name: "a"}}})
				add(&Inst{Op: "call", Dst: "r", Ty: iw, Indirect: true, Callee: "b"})
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := &Func{Blocks: []*Block{{Label: "entry"}}}
			add := func(in *Inst) { f.Blocks[0].Insts = append(f.Blocks[0].Insts, in) }
			tc.build(add)
			simplifyFunc(f)

			var call *Inst
			def := map[string]bool{}
			for _, in := range f.Blocks[0].Insts {
				if in.Dst != "" {
					def[in.Dst] = true
				}
				if in.Op == "call" {
					call = in
				}
			}
			if call == nil {
				t.Fatal("call missing")
			}
			if !call.Indirect || call.Callee == "" {
				t.Fatalf("call = %+v, want an indirect call with a local callee", call)
			}
			if !def[call.Callee] {
				t.Fatalf("call callee %q has no definition: %+v", call.Callee, f.Blocks[0].Insts)
			}
		})
	}
}

func TestFunctionPointerLocalStaysValidThroughOptimizer(t *testing.T) {
	m, err := ParseModule(`define i32 @foo(i32 %x) {
entry:
  %r = add i32 %x, 1
  ret i32 %r
}
define i32 @main() {
entry:
  %p = alloca ptr, align 8
  store ptr @foo, ptr %p, align 8
  %f = load ptr, ptr %p, align 8
  %r = call i32 %f(i32 41)
  ret i32 %r
}
`)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := EmitRV32(m); err != nil {
		t.Fatalf("RV32 emit: %v", err)
	}
	if _, err := EmitARM(m, ""); err != nil {
		t.Fatalf("ARM emit: %v", err)
	}
}
