package compiler

import (
	"encoding/binary"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"testing"
)

func TestPackRIR8V2WideLayouts(t *testing.T) {
	cases := []struct {
		name       string
		op         int
		a, b, c, d int64
	}{
		{"LD8-normal", R_LD8, 5, -1, 0, 7},
		{"LD8-unsigned-wide", R_LD8U, 3, 5000, 0, 9},
		{"LD16-normal", R_LD16, 2, 1, 0, 4},
		{"LD16U-wide", R_LD16U, 2, -5000, 0, 4},
		{"LD32-wide", R_LD32, 12, 100000, 0, 15},
		{"ST8-normal", R_ST8, 4, -4, 6, 0},
		{"ST16-wide", R_ST16, 4, 30000, 6, 0},
		{"ST32-wide", R_ST32, 5, -100000, 7, 0},
		{"ENTER-normal", R_ENTER, 64, 0, 0, 0},
		{"ENTER-wide", R_ENTER, 5000, 0, 0, 0},
		{"LOCAL-normal", R_LOCAL, 16, 0, 0, 5},
		{"LOCAL-wide", R_LOCAL, 5000, 0, 0, 7},
		{"CALLR", R_CALLR, 3, 12, 2, 0},
		{"MEMCPY-normal", R_MEMCPY, 3, 4, 12, 0},
		{"MEMCPY-wide", R_MEMCPY, 3, 4, 2400, 0},
		{"MEMSET0-normal", R_MEMSET0, 3, 12, 0, 0},
		{"MEMSET0-wide", R_MEMSET0, 3, 5000, 0, 0},
		{"MEMSET-normal", R_MEMSET, 3, 5, 12, 0},
		{"MEMSET-wide", R_MEMSET, 3, 5, 5000, 0},
	}
	for _, tc := range cases {
		w0, w1, err := packRIR(tc.op, tc.a, tc.b, tc.c, tc.d)
		if err != nil {
			t.Fatalf("%s pack: %v", tc.name, err)
		}
		op, a, b, c, d := decodeRIR8(w0, w1)
		if op != tc.op || int64(a) != tc.a || int64(b) != tc.b || int64(c) != tc.c || int64(d) != tc.d {
			t.Errorf("%s roundtrip: got op=%d (%d,%d,%d,%d), want (%d,%d,%d,%d)",
				tc.name, op, a, b, c, d, tc.a, tc.b, tc.c, tc.d)
		}
	}
}

func buildRIR8FullRVM(t *testing.T) string {
	t.Helper()
	gcc, err := exec.LookPath("gcc")
	if err != nil {
		t.Skip("gcc not available")
	}
	tiny, err := filepath.Abs(filepath.Join("..", "..", "..", "tinyos-script"))
	if err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(tiny, "src", "rvm.c")
	if _, err := os.Stat(src); err != nil {
		t.Skip("tinyos-script rvm.c not available")
	}
	dir := t.TempDir()
	exe := filepath.Join(dir, "rvm")
	if runtime.GOOS == "windows" {
		exe += ".exe"
	}
	cmd := exec.Command(gcc, "-std=gnu11", "-O2", "-fwrapv",
		"-I", filepath.Join(tiny, "include"), src, "-o", exe)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build rvm: %v\n%s", err, out)
	}
	return exe
}

func runRIR8FullC(t *testing.T, rvm, src string, want int32, extraArgs ...string) ([]byte, RIR8Stats) {
	t.Helper()
	m, err := CompileForBackendRIR8(src)
	if err != nil {
		t.Fatalf("compile: %v", err)
	}
	img, stats, err := GenerateRIR8(m)
	if err != nil {
		t.Fatalf("generate RIR8: %v", err)
	}
	if len(img) < 32 || string(img[:4]) != "RIR8" || img[28] != 2 {
		t.Fatalf("full-C image is not RIR8 v2 (version byte %d)", func() int {
			if len(img) >= 29 {
				return int(img[28])
			}
			return -1
		}())
	}
	path := filepath.Join(t.TempDir(), "prog.rir")
	if err := os.WriteFile(path, img, 0644); err != nil {
		t.Fatal(err)
	}
	args := append([]string{"-s"}, extraArgs...)
	args = append(args, path)
	out, err := exec.Command(rvm, args...).CombinedOutput()
	if err != nil {
		t.Fatalf("rvm failed: %v\n%s", err, out)
	}
	re := regexp.MustCompile(`result=(-?\d+)`)
	mm := re.FindSubmatch(out)
	if mm == nil {
		t.Fatalf("no result in rvm output: %s", out)
	}
	got, _ := strconv.Atoi(string(mm[1]))
	if int32(got) != want {
		t.Fatalf("result=%d, want %d\n%s", got, want, out)
	}
	return img, stats
}

func TestRIR8FullCPointersAndAggregates(t *testing.T) {
	rvm := buildRIR8FullRVM(t)
	src := `
struct Pair { int a; int b; };
struct Big { int v[600]; };
int garr[16];
char *gp = "hello";
char gstr[8] = "abc";
struct Pair addPair(struct Pair p, int k) { p.a += k; p.b += k*2; return p; }
int fib(int n) { int tmp[2]; tmp[0]=n; if (n<2) return tmp[0]; return fib(n-1)+fib(n-2); }
int zeroarg(void) { return 5; }
int main(void) {
    int i;
    int sum = 0;
    struct Big b1;
    struct Big b2;
    struct Big b3 = {0};
    b1.v[599] = 7;
    b2 = b1;
    if (b2.v[599] != 7) return 11;
    if (b3.v[599] != 0) return 12;
    b3.v[0] = 3;
    struct Pair p = {1, 2};
    struct Pair q = addPair(p, 3);
    if (q.a != 4 || q.b != 8 || p.a != 1 || p.b != 2) return 13;
    for (i = 0; i < 16; i++) garr[i] = i * i;
    sum = 0;
    for (i = 0; i < 16; i++) sum += garr[i];
    if (sum != 1240) return 14;
    if (gp[0] != 'h' || gp[4] != 'o' || gstr[2] != 'c' || gstr[3] != 0) return 15;
    if (fib(10) != 55) return 16;
    if (zeroarg() != 5) return 17;
    int arr[4] = { [2] = 9, 3 };
    int *pp = arr;
    if (pp[2] != 9 || pp[3] != 3 || pp[0] != 0) return 18;
    return q.a + q.b + sum + b3.v[0] + garr[15] + fib(7) + zeroarg();
}
`
	img, _ := runRIR8FullC(t, rvm, src, 1498)
	// Repeated runs must reload initialized data, clear BSS, and reset the
	// stack pointer.
	path := filepath.Join(t.TempDir(), "prog.rir")
	if err := os.WriteFile(path, img, 0644); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(rvm, "-r", "2", "-s", path).CombinedOutput()
	if err != nil || !strings.Contains(string(out), "result=1498") || !strings.Contains(string(out), "reps=2") {
		t.Fatalf("repeated full-C RIR8 run: err=%v out=%s", err, out)
	}
}

func TestRIR8FullCDesignatedBoolAndLargeOffsets(t *testing.T) {
	rvm := buildRIR8FullRVM(t)
	src := `
struct P { int x; int y; };
struct Q { int a; struct P p; int tail; };
union U { int i; struct P p; };
struct S { char pad[3000]; int x; };
_Bool gb = 5;
struct S gs = { .x = 9 };
int ga[6] = { [2] = 10, 20, [5] = 30 };
struct Q gq = { .p.x = 4, .tail = 9, .a = 1 };
union U gu = { .p = { .y = 9, .x = 2 } };
int get(int *p) { return *p; }
int main(int argc, char **argv) {
    _Bool a = 2;
    _Bool c = (long long)65536 * (long long)65536;
    struct S s;
    if (argc == 1) s.x = 7; else s.x = 8;
    if (s.x != 7 && s.x != 8) return 1;
    int *sp = &s.x;
    if (get(sp) != s.x) return 2;
    if (gs.x != 9) return 3;
    if (ga[2] != 10 || ga[3] != 20 || ga[5] != 30) return 4;
    if (gq.a != 1 || gq.p.x != 4 || gq.p.y != 0 || gq.tail != 9) return 5;
    if (gu.p.x != 2 || gu.p.y != 9) return 6;
    int la[6] = { [2] = 10, 20, [5] = 30 };
    struct Q lq = { .p.x = 4, .tail = 9, .a = 1 };
    union U lu = { .p = { .y = 9, .x = 2 } };
    if (la[2] != 10 || la[3] != 20 || la[5] != 30 || la[0] != 0) return 7;
    if (lq.a != 1 || lq.p.x != 4 || lq.p.y != 0 || lq.tail != 9) return 8;
    if (lu.p.x != 2 || lu.p.y != 9) return 9;
    if (gb != 1 || a != 1 || c != 1) return 10;
    return get(sp) + gs.x + gq.a + gu.p.x + (_Bool)3 - 1 - argc;
}
`
	runRIR8FullC(t, rvm, src, 18)
}

func TestRIR8LegacyImageStaysVersion1(t *testing.T) {
	m, err := CompileForBackend("int main(void) { return 3; }\n")
	if err != nil {
		t.Fatal(err)
	}
	img, _, err := GenerateRIR8(m)
	if err != nil {
		t.Fatal(err)
	}
	if len(img) < 32 || img[28] != 1 {
		t.Fatalf("legacy image version = %d, want 1", img[28])
	}
	if nir := binary.LittleEndian.Uint32(img[4:]); nir == 0 {
		t.Fatalf("legacy image has no instructions")
	}
}
