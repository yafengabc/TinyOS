package gocl

import (
	"strings"
	"testing"
)

func TestDuplicateTentativeDefinitionsEmitOnce(t *testing.T) {
	ir := translateTestIR(t, `
static int dup;
static int dup = 7;
static int dup;
int main(void) { return dup; }
`)
	if n := strings.Count(ir, "@G_dup = global i32 7"); n != 1 {
		t.Fatalf("wanted one initialised G_dup definition, got %d:\n%s", n, ir)
	}
	if strings.Contains(ir, "@G_dup = global i32 0") ||
		strings.Contains(ir, "@G_dup = external") {
		t.Fatalf("duplicate tentative definition leaked:\n%s", ir)
	}
}

func TestBitFieldLoweringReadsAndWritesStorage(t *testing.T) {
	ir := translateTestIR(t, `
struct Bits { unsigned short a : 3; unsigned short b : 5; short s : 4; };
struct Bits g;
int main(void) {
  struct Bits x;
  x.a = 5;
  x.b = 17;
  x.s = -3;
  g.a = x.a + x.b;
  return x.s + g.a;
}
`)
	for _, want := range []string{
		"lshr i32", "and i32", "shl i32", "store i16",
	} {
		if !strings.Contains(ir, want) {
			t.Fatalf("bit-field lowering missing %q:\n%s", want, ir)
		}
	}
}

func TestConstSizeofExpressionAndUnsignedComplement(t *testing.T) {
	ir := translateTestIR(t, `
int check(int *v) {
  _Static_assert(sizeof(*v) == 4, "pointer element size");
  _Static_assert((~1u >> 1) > 0, "unsigned shift");
  return *v;
}
int main(void) { int x = 1; return check(&x); }
`)
	if !strings.Contains(ir, "define i32 @check") {
		t.Fatalf("check function missing:\n%s", ir)
	}
}

func TestNonDecimalLiteralFitsUnsignedInt(t *testing.T) {
	ir := translateTestIR(t, `
unsigned int mask(unsigned int x) {
  _Static_assert(_Generic(0xffffffff, unsigned int: 1, default: 0) == 1,
                 "0xffffffff has type unsigned int");
  _Static_assert(_Generic(0x80000000, unsigned int: 1, default: 0) == 1,
                 "0x80000000 has type unsigned int");
  return x & ~(0xffffffff << 4);
}
int main(void) { return (int)mask(1); }
`)
	if strings.Contains(ir, "i64") {
		t.Fatalf("0xffffffff promoted to 64-bit:\n%s", ir)
	}
	if !strings.Contains(ir, "and i32") {
		t.Fatalf("mask did not stay 32-bit:\n%s", ir)
	}
}

func TestGlobalFloatConstantExpressionInitialiser(t *testing.T) {
	ir := translateTestIR(t, `
static const float t[3] = { 1.5f, -2.25f, 1.0f / 4.0f };
int main(void) { return 0; }
`)
	if strings.Contains(ir, "@G_t = external") {
		t.Fatalf("float table left external:\n%s", ir)
	}
	if !strings.Contains(ir, "@G_t = global [3 x float]") {
		t.Fatalf("float table definition missing:\n%s", ir)
	}
	if !strings.Contains(ir, "0x3ff8000000000000") ||
		!strings.Contains(ir, "0x3fd0000000000000") {
		t.Fatalf("float constants not folded into double-hex form:\n%s", ir)
	}
}
