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
