package compiler

import (
	"strings"
	"testing"
)

// TestLoopRuntimeStrideStrengthReduction exercises the LICM/LSR pipeline on a
// nested loop whose row stride is a runtime parameter and whose inner index is
// carried as an offset induction variable. Both size and speed modes must
// produce the right sum and move the indexing multiply out of the hot loop.
func TestLoopRuntimeStrideStrengthReduction(t *testing.T) {
	src := `
volatile int vn;
int sum2d(int n, short *a, int *c) {
    int sum = 0;
    for (int i = 0; i < n; i++) {
        for (int j = 0; j < n; j++) {
            c[i * n + j] = a[i * n + j] + i + j;
            sum += c[i * n + j];
        }
    }
    return sum;
}
int main(void) {
    short a[16];
    int c[16];
    for (int i = 0; i < 16; i++) a[i] = (short)(i * 3 - 5);
    vn = 4;
    int got = sum2d(vn, a, c);
    int want = 0;
    for (int i = 0; i < 4; i++) {
        for (int j = 0; j < 4; j++) want += (i * 4 + j) * 3 - 5 + i + j;
    }
    if (got != want) return 100 + (got - want);
    for (int i = 0; i < 4; i++) {
        for (int j = 0; j < 4; j++) {
            int v = (i * 4 + j) * 3 - 5 + i + j;
            if (c[i * 4 + j] != v) return 200 + i * 4 + j;
        }
    }
    vn = 2;
    if (sum2d(vn, a, c) != 2) return 3;
    return 0;
}
`
	for _, speed := range []bool{false, true} {
		elf, asm := buildFullCELFSpeed(t, src, speed)
		res, out, err := RunRV32ELFArgs(elf, []string{"prog"})
		if err != nil || res != 0 {
			t.Fatalf("speed=%v res=%d out=%q err=%v\n%s", speed, res, out, err, asm)
		}
		body := asmFunctionText(asm, "sum2d")
		if body == "" {
			t.Fatalf("missing sum2d in asm:\n%s", asm)
		}
		if strings.Contains(body, "\tmul ") {
			t.Fatalf("speed=%v sum2d still multiplies index in loop:\n%s", speed, body)
		}
	}
}

// TestDigitRangeSelectAndAddressOffsets covers boolean range-check folding
// and multi-use address-offset folding. The digit helper must compile to the
// unsigned range test rather than a branchy materialization, and the struct
// field increments must preserve the two distinct field offsets.
// TestLoopAccumulatorPromotion checks the loop-carried load/store promotion
// for float-free integer matrix-style accumulators with proved-distinct
// scalar pointee types, including a zero-trip inner loop and an intentional
// same-type aliasing call that must keep the per-iteration load/store.
func TestLoopAccumulatorPromotion(t *testing.T) {
	src := `
volatile int vouter;
volatile int vinner;
volatile int vcount;
int accum_rows(int outer, int inner, int *c, short *a, short *b) {
    for (int i = 0; i < outer; i++) {
        c[i] = 0;
        for (int j = 0; j < inner; j++) {
            c[i] += (int)a[i * inner + j] * (int)b[i * inner + j];
        }
    }
    return outer > 0 ? c[0] + c[outer - 1] : 0;
}
int same_type_alias(int *c, int *a, int n) {
    c[0] = 1;
    for (int i = 0; i < n; i++) c[0] += *a;
    return c[0];
}
struct acc_buf { int *c; short *a; short *b; };
static int accum_loaded(int *c, short *a, short *b, int outer, int inner) {
    for (int i = 0; i < outer; i++) {
        c[i] = 0;
        for (int j = 0; j < inner; j++)
            c[i] += (int)a[i * inner + j] * (int)b[i * inner + j];
    }
    return outer > 0 ? c[0] + c[outer - 1] : 0;
}
int accum_via_struct(struct acc_buf *buf, int outer, int inner) {
    return accum_loaded(buf->c, buf->a, buf->b, outer, inner);
}
int main(void) {
    int c[8];
    short a[16];
    short b[16];
    for (int i = 0; i < 8; i++) c[i] = -7;
    for (int i = 0; i < 16; i++) { a[i] = (short)(i + 1); b[i] = (short)(i + 2); }
    vouter = 2;
    vinner = 4;
    if (accum_rows(vouter, vinner, c, a, b) != 240) return 1;
    if (c[0] != 40 || c[1] != 200) return 2;
    vouter = 3;
    vinner = 0;
    if (accum_rows(vouter, vinner, c, a, b) != 0) return 3;
    if (c[0] != 0 || c[1] != 0 || c[2] != 0) return 4;
    vouter = 2;
    vinner = 4;
    struct acc_buf buf;
    buf.c = c;
    buf.a = a;
    buf.b = b;
    // Two calls keep the helper out of line so the struct-field pointer loads
    // remain visible in the loop-bearing function.
    if (accum_via_struct(&buf, vouter, vinner) != 240) return 7;
    if (accum_via_struct(&buf, vouter, vinner) != 240) return 8;
    int x = 0;
    vcount = 3;
    if (same_type_alias(&x, &x, vcount) != 8) return 5;
    if (same_type_alias(&x, &x, vcount) != 8) return 6;
    return 0;
}
`
	fnIR := func(dump, name string) string {
		start := strings.Index(dump, "fn @"+name+"(")
		if start < 0 {
			return ""
		}
		rest := dump[start:]
		if end := strings.Index(rest[1:], "\nfn @"); end >= 0 {
			return rest[:end+1]
		}
		return rest
	}
	for _, speed := range []bool{false, true} {
		elf, asm := buildFullCELFSpeed(t, src, speed)
		res, out, err := RunRV32ELFArgs(elf, []string{"prog"})
		if err != nil || res != 0 {
			t.Fatalf("speed=%v res=%d out=%q err=%v\n%s", speed, res, out, err, asm)
		}
		m, err := CompileSpeed(src, speed)
		if err != nil {
			t.Fatalf("speed=%v CompileSpeed: %v", speed, err)
		}
		dump := DumpIR(m)
		acc := fnIR(dump, "accum_rows")
		if acc == "" {
			t.Fatalf("speed=%v missing accum_rows in IR:\n%s", speed, dump)
		}
		// Only the two final result reads of c[] remain; the per-iteration
		// C accumulator load/store has become a phi and one exit store.
		if strings.Count(acc, "load4s") != 2 {
			t.Fatalf("speed=%v accum_rows still reloads accumulator in loop:\n%s", speed, acc)
		}
		alias := fnIR(dump, "same_type_alias")
		if alias == "" {
			t.Fatalf("speed=%v missing same_type_alias in IR:\n%s", speed, dump)
		}
		if !strings.Contains(alias, "load4s") {
			t.Fatalf("speed=%v same-type alias loop was incorrectly promoted:\n%s", speed, alias)
		}
		// After the single-site helper is inlined, its pointer arguments come
		// from struct fields. Those declared pointer types are still clean and
		// must allow the accumulator to stay in a phi.
		loaded := fnIR(dump, "accum_via_struct")
		if loaded == "" {
			t.Fatalf("speed=%v missing accum_via_struct in IR:\n%s", speed, dump)
		}
		// Only the two final result reads of the accumulator remain; the three
		// struct pointer field loads use load4z and the per-iteration
		// accumulator load/store has become a phi plus one exit store.
		if strings.Count(loaded, "load4s") != 2 || strings.Count(loaded, "store4") != 1 ||
			strings.Count(loaded, "load4z") != 3 {
			t.Fatalf("speed=%v struct-loaded pointer loop was not promoted:\n%s", speed, loaded)
		}
	}
}

func TestDigitRangeSelectAndAddressOffsets(t *testing.T) {
	src := `
struct Pair { int a; int b; };
volatile int vtimes;
int digit(unsigned char c) {
    return ((c >= '0') & (c <= '9')) ? 1 : 0;
}
int (*volatile digit_fn)(unsigned char) = digit;
int bump(struct Pair *p, int times) {
    for (int i = 0; i < times; i++) {
        p->a += 3;
        p->b += 5;
    }
    return p->a * 10 + p->b;
}
int main(void) {
    if (digit_fn('0') != 1) return 1;
    if (digit_fn('9') != 1) return 2;
    if (digit_fn('5') != 1) return 3;
    if (digit_fn('/') != 0) return 4;
    if (digit_fn(':') != 0) return 5;
    if (digit_fn(255) != 0) return 6;
    struct Pair p;
    p.a = 1;
    p.b = 2;
    vtimes = 4;
    int v = bump(&p, vtimes);
    if (v != 13 * 10 + 22) return 7;
    vtimes = 2;
    if (bump(&p, vtimes) != 19 * 10 + 32) return 8;
    if (p.a != 19 || p.b != 32) return 9;
    return 0;
}
`
	for _, speed := range []bool{false, true} {
		elf, asm := buildFullCELFSpeed(t, src, speed)
		res, out, err := RunRV32ELFArgs(elf, []string{"prog"})
		if err != nil || res != 0 {
			t.Fatalf("speed=%v res=%d out=%q err=%v\n%s", speed, res, out, err, asm)
		}
		body := asmFunctionText(asm, "digit")
		if body == "" {
			t.Fatalf("missing digit in asm:\n%s", asm)
		}
		if !strings.Contains(body, "\tsltiu ") {
			t.Fatalf("speed=%v digit did not fold to unsigned range check:\n%s", speed, body)
		}
		if asmFunctionText(asm, "bump") == "" {
			t.Fatalf("missing bump in asm:\n%s", asm)
		}
	}
}
