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
