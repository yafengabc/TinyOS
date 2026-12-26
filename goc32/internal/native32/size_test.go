package native32

import (
	"strings"
	"testing"
)

func TestLayoutKeepsPermanentSlotsBeforeLargeAllocas(t *testing.T) {
	f := parseLayoutFunc(t, `define i32 @f(i32 %x) {
entry:
  %big = alloca [1024 x i8], align 1
  %small = alloca %S, align 1
  %p = getelementptr i8, ptr %big, i32 512
  store i8 1, ptr %p
  store i32 %x, ptr %small, align 4
  br label %next
next:
  %v = add i32 %x, 1
  store i32 %v, ptr @g, align 4
  ret i32 %v
}
%S = type { i32, i32 }
@g = global i32 0
`)
	L := layoutSlots(f, 0, 0, nil, false)
	big, ok := L.allocas["big"]
	if !ok {
		t.Fatal("large alloca missing")
	}
	small, ok := L.allocas["small"]
	if !ok {
		t.Fatal("small alloca missing")
	}
	v, ok := L.slots["v"]
	if !ok {
		t.Fatal("permanent slot v missing")
	}
	if v >= big {
		t.Fatalf("permanent slot %d not below large alloca %d", v, big)
	}
	if small >= big {
		t.Fatalf("small struct alloca %d not below large alloca %d", small, big)
	}
}

func TestRV32SaveSlotsStayAtLowOffsets(t *testing.T) {
	m, err := ParseModule(`define i32 @f() {
entry:
  %big = alloca [6000 x i8], align 1
  %p = getelementptr i8, ptr %big, i32 5000
  store i8 1, ptr %p
  call void @g()
  ret i32 0
}
declare void @g()
`)
	if err != nil {
		t.Fatal(err)
	}
	asm, err := EmitRV32(m)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(asm, "sw ra, 0(sp)") {
		t.Fatalf("return address not saved at the low frame offset:\n%s", asm)
	}
}

func TestArmAddrOfUsesMovwForLargeOffsets(t *testing.T) {
	e := &arm{wide: true, b: &strings.Builder{}}
	e.addrOf(5000, "r0")
	out := e.b.String()
	if !strings.Contains(out, "movw r0, #5000") || !strings.Contains(out, "add r0, sp") {
		t.Fatalf("large offset not materialised with movw+add:\n%s", out)
	}
	if strings.Contains(out, ".Llit") {
		t.Fatalf("large offset used an inline literal:\n%s", out)
	}
}

func TestArmPeepholeSizeLevelSkipsUnroll(t *testing.T) {
	src := "f:\n" +
		".L1:\n" +
		"\tcmp r5, #256\n" +
		"\tbge .L4\n" +
		".L2:\n" +
		"\tadds r0, r5, r5, lsl #1\n" +
		"\tstr r0, [r4, r5, lsl #2]\n" +
		".L3:\n" +
		"\tadds r5, r5, #1\n" +
		"\tcmp r5, #256\n" +
		"\tblt .L2\n" +
		".L4:\n" +
		"\tbx lr\n"
	speed := armPeepholeRetSize(src, true, false, 0)
	size := armPeepholeRetSize(src, true, false, 2)
	if strings.Count(speed, "str r0, [r4, r5, lsl #2]") <= 1 {
		t.Fatalf("default pipeline did not unroll:\n%s", speed)
	}
	if strings.Count(size, "str r0, [r4, r5, lsl #2]") != 1 {
		t.Fatalf("-Oz pipeline unrolled the loop:\n%s", size)
	}
}

func TestRV32SizeModesOmitBranchAlignment(t *testing.T) {
	src := `define i32 @f(i32 %x) {
entry:
  %c = icmp eq i32 %x, 0
  br i1 %c, label %a, label %b
a:
  ret i32 1
b:
  ret i32 2
}
`
	for _, tc := range []struct {
		level int
		want  bool
	}{{0, true}, {1, false}, {2, false}} {
		m, err := parseModuleRaw(src)
		if err != nil {
			t.Fatal(err)
		}
		asm, err := EmitRV32Opt(m, EmitOptions{SizeLevel: tc.level})
		if err != nil {
			t.Fatal(err)
		}
		if got := strings.Contains(asm, ".balign 4"); got != tc.want {
			t.Errorf("SizeLevel %d: has .balign 4 = %v, want %v:\n%s", tc.level, got, tc.want, asm)
		}
	}
}

func TestArmWideConstUsesModifiedImmediateInSizeModes(t *testing.T) {
	e := &arm{wide: true, sizeLevel: 2, b: &strings.Builder{}}
	e.wideConst("r0", 0xffffffff)
	e.wideConst("r8", 0x80000000)
	e.wideConst("r1", 0x38524952)
	got := e.b.String()
	for _, want := range []string{"\tmvn r0, #0\n", "\tmov r8, #2147483648\n", "\tmovw r1, #18770\n\tmovt r1, #14418\n"} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in:\n%s", want, got)
		}
	}
	speed := &arm{wide: true, b: &strings.Builder{}}
	speed.wideConst("r0", 0xffffffff)
	if strings.Contains(speed.b.String(), "mvn") {
		t.Fatalf("default pipeline changed constant materialisation:\n%s", speed.b.String())
	}
}

func TestArmCondSetSizeReordersLowFalseInit(t *testing.T) {
	got := armExpandCondSetSize("\tgoc32itset r0 r1 r2 lt\n", 2)
	want := "\tmovs r0, #0\n\tcmp r1, r2\n\tit lt\n\tmovs r0, #1"
	if strings.TrimRight(got, "\n") != want {
		t.Fatalf("size cond-set:\n got %q\nwant %q", got, want)
	}
	// If the destination is also a compare operand, the zero initialisation
	// must stay after the compare.
	got = armExpandCondSetSize("\tgoc32itset r0 r0 r2 lt\n", 2)
	want = "\tcmp r0, r2\n\tmovw r0, #0\n\tit lt\n\tmovs r0, #1"
	if strings.TrimRight(got, "\n") != want {
		t.Fatalf("aliasing cond-set:\n got %q\nwant %q", got, want)
	}
}

func TestFoldNoopGEPsSameBlockAndCrossBlock(t *testing.T) {
	src := `define i32 @f(i32 %x) {
entry:
  %a = getelementptr i8, ptr @g, i64 0
  %v = load i32, ptr %a
  %c = getelementptr i8, ptr @g, i64 0
  br label %next
next:
  %v2 = load i32, ptr %c
  store i32 %x, ptr @g
  %r = add i32 %v, %v2
  ret i32 %r
}
@g = global i32 0
`
	for _, tc := range []struct {
		name       string
		crossBlock bool
		want       int
	}{
		{"same-block-only", false, 1},
		{"cross-block", true, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, err := parseModuleRaw(src)
			if err != nil {
				t.Fatal(err)
			}
			foldNoopGEPs(m, tc.crossBlock)
			n := 0
			for _, b := range m.Funcs[0].Blocks {
				for _, in := range b.Insts {
					if in.Op == "getelementptr" {
						n++
					}
				}
			}
			if n != tc.want {
				t.Fatalf("remaining GEPs = %d, want %d", n, tc.want)
			}
		})
	}
}

func TestUseZeroRegDropsDeadLiSource(t *testing.T) {
	in := []string{
		"f:",
		"\tli a5, 0",
		"\tslt a4, a5, a2",
		"\tret",
	}
	out := rv32UseZeroRegSize(in, 2)
	joined := strings.Join(out, "\n")
	if strings.Contains(joined, "li a5, 0") || !strings.Contains(joined, "slt a4, zero, a2") {
		t.Fatalf("zero source not folded:\n%s", joined)
	}
	keep := []string{"f:", "\tli a0, 0", "\tret"}
	if out := rv32UseZeroRegSize(keep, 2); len(out) != len(keep) {
		t.Fatalf("dropped return-value zero:\n%s", strings.Join(out, "\n"))
	}
}

func TestFoldImmediatesSizeFoldsArgumentRegister(t *testing.T) {
	in := []string{
		"f:",
		"\tli a5, 45",
		"\txor a4, a4, a5",
		"\tsnez a4, a4",
		"\tret",
	}
	out := rv32FoldImmediatesSize(in, 2)
	joined := strings.Join(out, "\n")
	if strings.Contains(joined, "li a5, 45") || !strings.Contains(joined, "xori a4, a4, 45") {
		t.Fatalf("argument-register immediate not folded:\n%s", joined)
	}
	saved := []string{"f:", "\tli s1, 45", "\tadd s1, s1, s0", "\tret"}
	if got := rv32FoldImmediatesSize(saved, 2); strings.Contains(strings.Join(got, "\n"), "li s1") || !strings.Contains(strings.Join(got, "\n"), "addi s1, s0, 45") {
		t.Fatalf("size mode did not fold callee-saved constant:\n%s", strings.Join(got, "\n"))
	}
	if def := rv32FoldImmediatesSize(saved, 0); len(def) != len(saved) {
		t.Fatalf("default pipeline folded callee-saved constant:\n%s", strings.Join(def, "\n"))
	}
	keep := []string{"f:", "\tli a5, 45", "\tadd a4, a4, a5", "\tmv a0, a5", "\tret"}
	if out := rv32FoldImmediatesSize(keep, 2); len(out) != len(keep) {
		t.Fatalf("folded a live constant register:\n%s", strings.Join(out, "\n"))
	}
}

func TestFoldGEPOffsetsIntoLoad(t *testing.T) {
	m, err := parseModuleRaw(`define i32 @f(ptr %p) {
entry:
  %a = getelementptr i8, ptr %p, i64 4
  %v = load i32, ptr %a, align 4
  ret i32 %v
}
`)
	if err != nil {
		t.Fatal(err)
	}
	foldGEPOffsets(m, -2048, 2047)
	var load *Inst
	for _, in := range m.Funcs[0].Blocks[0].Insts {
		if in.Op == "getelementptr" {
			t.Fatalf("GEP not folded: %+v", in)
		}
		if in.Op == "load" {
			load = in
		}
	}
	if load == nil || load.Off != 4 || load.Ops[0].Kind != VLocal || load.Ops[0].Name != "p" {
		t.Fatalf("load after fold = %+v", load)
	}
}

func TestHotSymbolAddressesCachedInSizeModes(t *testing.T) {
	src := `@g = global i32 1
define i32 @f(i32 %x) {
entry:
  %a = load i32, ptr @g, align 4
  %b = load i32, ptr @g, align 4
  %c = load i32, ptr @g, align 4
  %s1 = add i32 %a, %b
  %s2 = add i32 %s1, %c
  %r = add i32 %s2, %x
  ret i32 %r
}
`
	m, err := parseModuleRaw(src)
	if err != nil {
		t.Fatal(err)
	}
	rv, err := EmitRV32Opt(m, EmitOptions{SizeLevel: 2})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(rv, "la t5, g") != 1 {
		t.Fatalf("RV32 symbol address not cached once:\n%s", rv)
	}
	m, err = parseModuleRaw(src)
	if err != nil {
		t.Fatal(err)
	}
	arm, err := EmitARMOpt(m, "cortex-m33", EmitOptions{SizeLevel: 2})
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(arm, "=g") + strings.Count(arm, "ldrpc r0, g"); n != 1 {
		t.Fatalf("ARM symbol address materialised %d times, want 1:\n%s", n, arm)
	}
}

func TestArmFusedGEPAppliesFoldedOffset(t *testing.T) {
	m, err := parseModuleRaw(`define i32 @f(ptr %p, i32 %i) {
entry:
  %a = getelementptr i32, ptr %p, i32 %i
  %b = getelementptr i8, ptr %a, i64 4
  %v = load i32, ptr %b, align 4
  ret i32 %v
}
`)
	if err != nil {
		t.Fatal(err)
	}
	foldGEPOffsets(m, 0, 4095)
	asm, err := EmitARMOpt(m, "cortex-m33", EmitOptions{SizeLevel: 2})
	if err != nil {
		t.Fatal(err)
	}
	// The offset may be applied to the loaded index or, when entry-label slot
	// forwarding exposes the base register, fused into a three-operand add.
	if !strings.Contains(asm, "adds r3, #4") && !strings.Contains(asm, "add r3, r3, #4") &&
		!strings.Contains(asm, "adds r3, r0, #4") {
		t.Fatalf("folded offset not applied to fused indexed load:\n%s", asm)
	}
}

func TestFoldGEPOffsetsHonoursRange(t *testing.T) {
	m, err := parseModuleRaw(`define i32 @f(ptr %p) {
entry:
  %a = getelementptr i8, ptr %p, i64 3000
  %v = load i32, ptr %a, align 4
  ret i32 %v
}
`)
	if err != nil {
		t.Fatal(err)
	}
	foldGEPOffsets(m, -2048, 2047)
	n := 0
	for _, in := range m.Funcs[0].Blocks[0].Insts {
		if in.Op == "getelementptr" {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("out-of-range GEP was folded")
	}
	foldGEPOffsets(m, 0, 4095)
	n = 0
	for _, in := range m.Funcs[0].Blocks[0].Insts {
		if in.Op == "getelementptr" {
			n++
		}
	}
	if n != 0 {
		t.Fatalf("in-range ARM GEP was not folded")
	}
}

func TestFoldNoopGEPsKeepsMultiUseAndNonzero(t *testing.T) {
	m, err := parseModuleRaw(`define i32 @f() {
entry:
  %a = getelementptr i8, ptr @g, i64 0
  %v1 = load i8, ptr %a
  %v2 = load i8, ptr %a
  %b = getelementptr i8, ptr @g, i64 4
  %v3 = load i8, ptr %b
  %s1 = zext i8 %v1 to i32
  %s2 = zext i8 %v2 to i32
  %s3 = zext i8 %v3 to i32
  %r = add i32 %s1, %s2
  %r2 = add i32 %r, %s3
  ret i32 %r2
}
@g = global [8 x i8] zeroinitializer
`)
	if err != nil {
		t.Fatal(err)
	}
	foldNoopGEPs(m, true)
	n := 0
	for _, b := range m.Funcs[0].Blocks {
		for _, in := range b.Insts {
			if in.Op == "getelementptr" {
				n++
			}
		}
	}
	if n != 2 {
		t.Fatalf("remaining GEPs = %d, want both multi-use and nonzero", n)
	}
}
