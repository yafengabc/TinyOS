package compiler

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

func TestPackRIR8NormalAndWide(t *testing.T) {
	cases := []struct {
		op         int
		a, b, c, d int64
	}{
		{R_CONST, 7, 0, 0, 3},
		{R_CONST, 123456789, 0, 0, 12},
		{R_ADDI, 4, -2048, 0, 5},
		{R_ADDI, 4, 100000, 0, 5},
		{R_JGE_I, 1, 2, -3, 0},
		{R_LOADA, 100, 7, 512, 2},
		{R_STOREA, 100, 7, 3, 512},
		{R_STOREA_I, 100, 7, -12345, 512},
		{R_CALL, 5, 2, 3, 0},
		{R_AND, 1, 2, 0, 3},
	}
	for _, tc := range cases {
		w0, w1, err := packRIR(tc.op, tc.a, tc.b, tc.c, tc.d)
		if err != nil {
			t.Fatalf("pack op=%d: %v", tc.op, err)
		}
		op, a, b, c, d := decodeRIR8(w0, w1)
		if op != tc.op || int64(a) != tc.a || int64(b) != tc.b || int64(c) != tc.c || int64(d) != tc.d {
			t.Errorf("roundtrip op=%d: got op=%d (%d,%d,%d,%d), want (%d,%d,%d,%d)",
				tc.op, op, a, b, c, d, tc.a, tc.b, tc.c, tc.d)
		}
	}
}

func TestTypedSSAPipeline(t *testing.T) {
	src := `
int f(int a, int b) {
    int x;
    x = a + b * 3;
    if (x < 0) x = 0;
    return x;
}
int main(void) { return f(4, 5); }
`
	// Check SSA promotion directly (before inlining/constant folding could
	// simplify this tiny function away).
	prog := parseProgram(src)
	m := buildModule(prog)
	for _, fn := range m.Funcs {
		promoteVars(fn)
	}
	ir := DumpIR(m)
	for _, bad := range []string{"varget", "varset"} {
		if strings.Contains(ir, bad) {
			t.Fatalf("frontend pseudo-op %q survived SSA construction:\n%s", bad, ir)
		}
	}
	if !strings.Contains(ir, "phi ") {
		t.Fatalf("expected a phi after SSA construction:\n%s", ir)
	}
	// Full pipeline exits SSA and must remove all phis.
	m2, err := CompileForBackend(src)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(DumpIR(m2), "phi ") {
		t.Fatalf("phi survived out-of-SSA lowering:\n%s", DumpIR(m2))
	}
}

func TestInlineTailCallAndGlobalForwarding(t *testing.T) {
	src := `
int g;
int addg(int x) { g = g + x; return g; }
int main(void) {
    int a;
    g = 5;
    a = addg(7);
    g = 99;
    return a + g;
}
`
	m, err := Compile(src)
	if err != nil {
		t.Fatal(err)
	}
	ir := DumpIR(m)
	if strings.Contains(ir, "call @addg") {
		t.Fatalf("small helper addg was not inlined:\n%s", ir)
	}
	// g=99 overwrites the previous live value before any read; only the final
	// store and the forwarded constant should remain in main.
	mainIdx := strings.Index(ir, "fn @main")
	mainIR := ir[mainIdx:]
	if strings.Contains(mainIR, "loadg") {
		t.Fatalf("global load should have been forwarded:\n%s", mainIR)
	}
	if got := strings.Count(mainIR, "storeg"); got != 1 {
		t.Fatalf("dead global stores not removed: got %d stores in main:\n%s", got, mainIR)
	}
	if !strings.Contains(mainIR, "ret 111") {
		t.Fatalf("expected main to fold to 111 via global forwarding:\n%s", mainIR)
	}

	// A recursive callee must stay a real call, and the final call/return in
	// main should become a tail call.
	tailSrc := `
int fact(int n) { if (n < 2) return 1; return n * fact(n - 1); }
int main(void) { return fact(6); }
`
	m2, err := Compile(tailSrc)
	if err != nil {
		t.Fatal(err)
	}
	ir2 := DumpIR(m2)
	main2 := ir2[strings.Index(ir2, "fn @main"):]
	if !strings.Contains(main2, "tailcall @fact") {
		t.Fatalf("expected main's final call to be a tail call:\n%s", main2)
	}
}

func TestPureLoopConstantEvaluation(t *testing.T) {
	src := `
int main(void) {
    int i;
    int s;
    s = 0;
    i = 0;
    while (i < 5) {
        if (i == 2) { i = i + 1; continue; }
        s = s + i * i;
        i = i + 1;
    }
    return s;
}
`
	m, err := Compile(src)
	if err != nil {
		t.Fatal(err)
	}
	mainIR := DumpIR(m)
	mainIR = mainIR[strings.Index(mainIR, "fn @main"):]
	// 0^2 + 1^2 + 3^2 + 4^2 = 26; all control flow and arithmetic inside the
	// pure loop (including continue) should have been evaluated away.
	if !strings.Contains(mainIR, "ret 26") {
		t.Fatalf("pure constant loop not folded:\n%s", mainIR)
	}
	if strings.Contains(mainIR, "cmp") || strings.Contains(mainIR, "phi") || strings.Contains(mainIR, "br ") {
		t.Fatalf("loop CFG survived pure constant evaluation:\n%s", mainIR)
	}
}

func TestRIR8ReferenceInterpreter(t *testing.T) {
	rvm := os.Getenv("TINYOS_SCRIPT_RVM")
	if rvm == "" {
		rvm = filepath.Join("..", "..", "..", "tinyos-script", "build", "rvm.exe")
	}
	if _, err := os.Stat(rvm); err != nil {
		t.Skip("TinyOS Script rvm not available; set TINYOS_SCRIPT_RVM")
	}
	src, err := os.ReadFile(filepath.Join("..", "..", "tests", "cases", "fib.c"))
	if err != nil {
		t.Fatal(err)
	}
	m, err := CompileForBackend(string(src))
	if err != nil {
		t.Fatal(err)
	}
	img, stats, err := GenerateRIR8(m)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	imgPath := filepath.Join(dir, "fib.rir")
	if err := os.WriteFile(imgPath, img, 0644); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(rvm, "-s", imgPath).CombinedOutput()
	if err != nil {
		t.Fatalf("rvm failed: %v\n%s", err, out)
	}
	re := regexp.MustCompile(`result=(-?\d+)`)
	mm := re.FindSubmatch(out)
	if mm == nil {
		t.Fatalf("no result in rvm output: %s", out)
	}
	got, _ := strconv.Atoi(string(mm[1]))
	if got != 46368 {
		t.Fatalf("fib(24) via RIR8 = %d, want 46368 (stats=%+v)", got, stats)
	}
}

func TestRV32EndToEnd(t *testing.T) {
	if _, err := exec.LookPath("clang"); err != nil {
		t.Skip("clang not available")
	}
	if _, err := exec.LookPath("ld.lld"); err != nil {
		t.Skip("ld.lld not available")
	}
	src := `
int a[32];
int main(void) {
    int i;
    int s;
    i = 0;
    while (i < 32) { a[i] = i * 3 - 7; i++; }
    s = 0;
    i = 0;
    while (i < 32) { s += a[i] * (i + 1); i++; }
    return s;
}
`
	m, err := CompileForBackend(src)
	if err != nil {
		t.Fatal(err)
	}
	asm, _, err := EmitRV32(m)
	if err != nil {
		t.Fatal(err)
	}
	tc := NewToolchain()
	dir := t.TempDir()
	elfPath, err := tc.AssembleLinkRV32(asm, dir, "t")
	if err != nil {
		t.Fatal(err)
	}
	got, err := RunRV32ELF(elfPath)
	if err != nil {
		t.Fatal(err)
	}
	// Independent reference: sum (i*3-7)*(i+1), i=0..31.
	want := int32(0)
	for i := int32(0); i < 32; i++ {
		want += (i*3 - 7) * (i + 1)
	}
	if got != want {
		t.Fatalf("RV32 result = %d, want %d\n%s", got, want, asm)
	}
}
