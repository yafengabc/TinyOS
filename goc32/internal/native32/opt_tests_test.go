package native32

import (
	"strings"
	"testing"
)

func TestLoopWeightedRegisterPriority(t *testing.T) {
	m, err := parseModuleRaw(`define i32 @f(i32 %n) {
entry:
  %cold = alloca i32, align 4
  %hot = alloca i32, align 4
  store i32 %n, ptr %cold, align 4
  store i32 0, ptr %hot, align 4
  %c1 = load i32, ptr %cold, align 4
  %c2 = load i32, ptr %cold, align 4
  %c3 = load i32, ptr %cold, align 4
  %c4 = load i32, ptr %cold, align 4
  %c5 = load i32, ptr %cold, align 4
  br label %loop
loop:
  %h = load i32, ptr %hot, align 4
  store i32 %h, ptr %hot, align 4
  %c = icmp ne i32 %h, 0
  br i1 %c, label %loop, label %exit
exit:
  ret i32 %c5
}
`)
	if err != nil {
		t.Fatal(err)
	}
	f := m.Funcs[0]
	cs := allocaCandidates(f, 3)
	if len(cs) < 2 {
		t.Fatalf("candidates = %v", cs)
	}
	if cs[0].name != "hot" {
		t.Fatalf("loop-carried local not ranked first: %v", cs)
	}
}

func TestFoldSextLoads(t *testing.T) {
	m, err := parseModuleRaw(`define i32 @f(ptr %p) {
entry:
  %v = load i16, ptr %p, align 2
  %s = sext i16 %v to i32
  ret i32 %s
}
`)
	if err != nil {
		t.Fatal(err)
	}
	foldSextLoadsRV32(m)
	f := m.Funcs[0]
	sext := false
	sextload := false
	var dst string
	for _, b := range f.Blocks {
		for _, in := range b.Insts {
			if in.Op == "sext" {
				sext = true
			}
			if in.Op == "sextload" {
				sextload = true
				dst = in.Dst
				if in.Ty == nil || in.Ty.Size() != 4 {
					t.Fatalf("sextload result type = %v", in.Ty)
				}
			}
		}
	}
	if sext || !sextload || dst != "s" {
		t.Fatalf("sext=%v sextload=%v dst=%q", sext, sextload, dst)
	}
}

func TestThreadBoolLoadsKeepsMultiUseLoad(t *testing.T) {
	m, err := parseModuleRaw(`define i32 @f(ptr %p) {
entry:
  %cell = alloca i1, align 8
  %a = icmp ne ptr %p, null
  br i1 %a, label %t, label %fblk
fblk:
  store i1 false, ptr %cell, align 1
  br label %join
t:
  store i1 true, ptr %cell, align 1
  br label %join
join:
  %v = load i1, ptr %cell, align 1
  br i1 %v, label %yes, label %no
yes:
  store i1 %v, ptr %cell, align 1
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
			return
		}
	}
	t.Fatal("multi-use boolean load join was removed")
}

func TestRV32ReadBeforeWriteCallReadsAliasedArgs(t *testing.T) {
	lines := []string{
		"\tli a0, 0",
		"\tli a1, 0",
		"\tcall emit",
	}
	for _, reg := range []string{"q0", "q1", "a4", "a5", "a2"} {
		if !rv32ReadBeforeWrite(lines, reg) {
			t.Fatalf("%s should be live at call", reg)
		}
	}
	if rv32ReadBeforeWrite([]string{"\tmv q0, zero", "\tcall emit"}, "q0") {
		t.Fatalf("redefined q0 should not be live at call")
	}
}

func TestRV32PeepholeKeepsCallArgCopyAcrossStore(t *testing.T) {
	src := "\t.type f,@function\nf:\n" +
		"\tcall new_temp\n" +
		"\tsw a0, 0(sp)\n" +
		"\tlw q0, 0(sp)\n" +
		"\tsw q0, 84(sp)\n" +
		"\tli a0, 0\n" +
		"\tli a1, 0\n" +
		"\tli a2, 0\n" +
		"\tli a3, 0\n" +
		"\tlw a4, 0(sp)\n" +
		"\tcall emit\n" +
		"\t.size f, .-f\n"
	got := peepholeRV32Opt(src, EmitOptions{})
	if !strings.Contains(got, "\tmv q0, a0\n") {
		t.Fatalf("call argument copy was folded away:\n%s", got)
	}
}

func TestBlockAllocSkipsPhiInput(t *testing.T) {
	m, err := parseModuleRaw(`define i32 @f(i32 %n) {
entry:
  br label %loop
loop:
  %i = phi i32 [ 0, %entry ], [ %next, %loop ]
  %next = add i32 %i, 1
  %c = icmp slt i32 %next, %n
  br i1 %c, label %loop, label %exit
exit:
  ret i32 %next
}
`)
	if err != nil {
		t.Fatal(err)
	}
	f := m.Funcs[0]
	cross := map[string]bool{}
	got := planBlockAllocCallSafe(f, cross, nil, nil, nil)
	if _, ok := got["next"]; ok {
		t.Fatalf("phi input got block register %q: %v", got["next"], got)
	}
}

func TestARMParamRegTruncUsesRegister(t *testing.T) {
	m, err := ParseModule(`define void @f(ptr %p0, i32 %p1) {
entry:
  %a = trunc i32 %p1 to i8
  %s = add i32 %p1, %p1
  %t = add i32 %s, %p1
  store i8 %a, ptr %p0, align 1
  %q = getelementptr i8, ptr %p0, i32 1
  store i8 %a, ptr %q, align 1
  store i32 %t, ptr %p0, align 4
  ret void
}
`)
	if err != nil {
		t.Fatal(err)
	}
	asm, err := EmitARM(m, "cortex-m33")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(asm, "str r1, [sp") {
		t.Fatalf("hot parameter was spilled instead of kept in a register:\n%s", asm)
	}
	if !strings.Contains(asm, "\tuxtb r0, r0\n") {
		t.Fatalf("missing truncated parameter materialisation:\n%s", asm)
	}
}
