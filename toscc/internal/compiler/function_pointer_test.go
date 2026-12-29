package compiler

import "testing"

const functionPointerProgram = `
int add(int a, int b) { return a + b; }
int mul(int a, int b) { return a * b; }
typedef int (*binop)(int, int);
struct Ops { binop f; };
int (*gfp)(int, int) = add;
int (*gtab[2])(int, int) = { mul, add };
struct Ops gops = { .f = mul };
int apply(binop f, int x, int y) { return f(x, y); }
binop pick(int c) { return c ? add : mul; }
int main(void) {
    int (*fp)(int, int) = add;
    int (*arr[2])(int, int) = { add, mul };
    struct Ops ops = { .f = mul };
    if (sizeof(binop) != 4) return 11;
    if (fp(2, 3) != 5) return 1;
    fp = &mul;
    if ((*fp)(4, 5) != 20) return 2;
    if (apply(add, 6, 7) != 13) return 3;
    if (arr[0](2, 4) != 6 || arr[1](3, 4) != 12) return 4;
    if (ops.f(5, 6) != 30) return 5;
    if (fp == add) return 6;
    if (fp != mul) return 7;
    int (*nul)(int, int) = 0;
    if (nul) return 8;
    if (gfp(3, 4) != 7 || gtab[0](3, 4) != 12 || gops.f(3, 4) != 12) return 9;
    if (pick(1)(2, 3) != 5 || pick(0)(2, 3) != 6) return 10;
    return fp(2, 3) + arr[0](1, 2) + apply(mul, 3, 4) + ops.f(2, 2);
}
`

func TestFunctionPointersRV32(t *testing.T) {
	if got := runRV32Source(t, functionPointerProgram); got != 25 {
		t.Fatalf("function pointer RV32 program = %d, want 25", got)
	}
}

func TestRIR8FullCFunctionPointers(t *testing.T) {
	rvm := buildRIR8FullRVM(t)
	runRIR8FullC(t, rvm, functionPointerProgram, 25)
}
