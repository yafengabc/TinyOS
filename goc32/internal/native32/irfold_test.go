package native32

import (
	"strings"
	"testing"
)

func parseSingleFunc(t *testing.T, body string) *Func {
	t.Helper()
	ir := "define i32 @f(i32 %x) {\nentry:\n" + body + "\n}\n"
	m, err := ParseModule(ir)
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Funcs) != 1 {
		t.Fatalf("expected one function, got %d", len(m.Funcs))
	}
	return m.Funcs[0]
}

func retConstant(t *testing.T, body string) (Value, *Func) {
	t.Helper()
	f := parseSingleFunc(t, body)
	for _, in := range f.Blocks[0].Insts {
		if in.Op == "ret" {
			if len(in.Ops) != 1 {
				t.Fatalf("ret without value")
			}
			return in.Ops[0], f
		}
	}
	t.Fatalf("no ret in %+v", f.Blocks[0].Insts)
	return Value{}, nil
}

func TestFoldAlgebraicChain(t *testing.T) {
	v, f := retConstant(t, `
  %a = add i32 %x, 0
  %b = mul i32 %a, 1
  %c = xor i32 %b, %b
  %d = add i32 %c, 5
  ret i32 %d
`)
	if u, ok := irConstU32(v); !ok || u != 5 {
		t.Fatalf("folded value = %v, want 5", v)
	}
	for _, in := range f.Blocks[0].Insts {
		switch in.Op {
		case "add", "mul", "xor":
			t.Fatalf("algebraic op %s survived: %+v", in.Op, in)
		}
	}
}

func TestFoldConstantEdges(t *testing.T) {
	cases := []struct {
		name string
		body string
		want uint32
	}{
		{"add-wrap", `%r = add i32 2147483647, 1
  ret i32 %r`, 0x80000000},
		{"sdiv-overflow", `%r = sdiv i32 -2147483648, -1
  ret i32 %r`, 0x80000000},
		{"srem-overflow", `%r = srem i32 -2147483648, -1
  ret i32 %r`, 0},
		{"sdiv-negative", `%r = sdiv i32 -7, 3
  ret i32 %r`, 0xfffffffe},
		{"srem-negative", `%r = srem i32 -7, 3
  ret i32 %r`, 0xffffffff},
		{"udiv", `%r = udiv i32 4294967295, 3
  ret i32 %r`, 1431655765},
		{"urem", `%r = urem i32 10, 3
  ret i32 %r`, 1},
		{"sdiv-zero", `%r = sdiv i32 5, 0
  ret i32 %r`, 0xffffffff},
		{"udiv-zero", `%r = udiv i32 5, 0
  ret i32 %r`, 0xffffffff},
		{"urem-zero", `%r = urem i32 5, 0
  ret i32 %r`, 5},
		{"shl-mask", `%r = shl i32 1, 33
  ret i32 %r`, 2},
		{"ashr", `%r = ashr i32 -8, 2
  ret i32 %r`, 0xfffffffe},
		{"icmp-slt", `%c = icmp slt i32 5, -1
  %r = zext i1 %c to i32
  ret i32 %r`, 0},
		{"icmp-ult", `%c = icmp ult i32 5, -1
  %r = zext i1 %c to i32
  ret i32 %r`, 1},
		{"icmp-eq-same", `%c = icmp eq i32 %x, %x
  %r = zext i1 %c to i32
  ret i32 %r`, 1},
		{"icmp-ne-same", `%c = icmp ne i32 %x, %x
  %r = zext i1 %c to i32
  ret i32 %r`, 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			v, _ := retConstant(t, c.body)
			u, ok := irConstU32(v)
			if !ok || u != c.want {
				t.Fatalf("got %v (%#x, ok=%v), want %#x", v, u, ok, c.want)
			}
		})
	}
}

func TestFoldSkips64Bit(t *testing.T) {
	ir := `define i64 @f() {
entry:
  %r = add i64 1, 2
  ret i64 %r
}
`
	m, err := ParseModule(ir)
	if err != nil {
		t.Fatal(err)
	}
	for _, in := range m.Funcs[0].Blocks[0].Insts {
		if in.Op == "add" {
			return
		}
	}
	t.Fatalf("64-bit add was folded:\n%s", strings.TrimSpace(ir))
}
