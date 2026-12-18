package native32

import (
	"strings"
	"testing"
)

func TestRV32DivRemPairReordersAndShares(t *testing.T) {
	ir := `define i32 @f(i32 %x) {
entry:
  %r = urem i32 %x, 7
  %q = udiv i32 %x, 7
  %s = add i32 %r, %q
  ret i32 %s
}
`
	m, err := ParseModule(ir)
	if err != nil {
		t.Fatal(err)
	}
	asm, err := EmitRV32(m)
	if err != nil {
		t.Fatal(err)
	}
	// The pass runs in EmitRV32 and modifies the block in place: the division
	// must have been moved before the remainder.
	blk := m.Funcs[0].Blocks[0]
	var divIdx, remIdx = -1, -1
	for i, in := range blk.Insts {
		if in.Op == "udiv" {
			divIdx = i
		}
		if in.Op == "urem" {
			remIdx = i
		}
	}
	if divIdx < 0 || remIdx < 0 || divIdx > remIdx {
		t.Fatalf("div/rem not ordered after emission: div=%d rem=%d", divIdx, remIdx)
	}
	if strings.Contains(asm, "divu") || strings.Contains(asm, "remu") {
		t.Fatalf("hardware divide in constant div/rem pair:\n%s", asm)
	}
	if n := strings.Count(asm, "mulhu "); n != 1 {
		t.Fatalf("magic computed %d times, want 1:\n%s", n, asm)
	}
}

func TestRV32SignedDivRemPair(t *testing.T) {
	ir := `define i32 @f(i32 %x) {
entry:
  %q = sdiv i32 %x, -7
  %r = srem i32 %x, -7
  %s = add i32 %r, %q
  ret i32 %s
}
`
	m, err := ParseModule(ir)
	if err != nil {
		t.Fatal(err)
	}
	asm, err := EmitRV32(m)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(asm, "\tdiv ") || strings.Contains(asm, "\trem ") {
		t.Fatalf("hardware signed divide in constant pair:\n%s", asm)
	}
	if n := strings.Count(asm, "mulhsu "); n != 1 {
		t.Fatalf("signed magic computed %d times, want 1:\n%s", n, asm)
	}
}

func TestRV32DivRemPairNotAcrossBlocks(t *testing.T) {
	ir := `define i32 @f(i32 %x, i1 %c) {
entry:
  %r = urem i32 %x, 7
  br i1 %c, label %a, label %b
a:
  %q = udiv i32 %x, 7
  %s1 = add i32 %r, %q
  ret i32 %s1
b:
  ret i32 %r
}
`
	m, err := ParseModule(ir)
	if err != nil {
		t.Fatal(err)
	}
	asm, err := EmitRV32(m)
	if err != nil {
		t.Fatal(err)
	}
	// Two blocks cannot share the quotient cheaply; the pass leaves them
	// independent.
	if n := strings.Count(asm, "mulhu "); n != 2 {
		t.Fatalf("cross-block pair changed: mulhu count = %d, want 2:\n%s", n, asm)
	}
}
