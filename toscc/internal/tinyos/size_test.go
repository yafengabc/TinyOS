package tinyos

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestTinyOSProgramSizeBudgets compiles a spread of TinyOS user programs in
// default size mode and -O2, checking both compressed payload and task-window
// span ceilings. The ceilings leave a little slack for benign layout shuffles
// but immediately catch a noticeable code-size or page-window regression.
func TestTinyOSProgramSizeBudgets(t *testing.T) {
	root := requireTinyOSBuildTools(t)
	cases := []struct {
		name        string
		src         string
		sizeMaxSpan int
		o2MaxSpan   int
		sizeMaxComp int
		o2MaxComp   int
		sizeMaxRaw  int
		o2MaxRaw    int
	}{
		{"hello", "user/hello.c", 4096, 4096, 720, 710, 1152, 1152},
		{"hello_printf", "user/hello_printf.c", 4096, 4096, 1260, 1250, 1808, 1808},
		{"ls", "user/ls.c", 4096, 4096, 2570, 2540, 3360, 3360},
		{"stk", "user/stk.c", 4096, 4096, 532, 536, 960, 960},
		{"floattest", "user/floattest.c", 4096, 4096, 3790, 3775, 4556, 4556},
		{"rvm", "user/rvm/rvm.c", 28672, 28672, 8730, 8770, 10912, 11168},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			src := filepath.Join(root, tc.src)
			build := func(speed bool) *Result {
				work := t.TempDir()
				res, err := Build(Options{
					TOSRoot:      root,
					Source:       src,
					Output:       filepath.Join(t.TempDir(), tc.name+".tos"),
					WorkDir:      work,
					StackDefault: 4096,
					Speed:        speed,
				})
				if err != nil {
					t.Fatalf("Build speed=%v: %v", speed, err)
				}
				return res
			}
			sizeRes := build(false)
			o2Res := build(true)
			if sizeRes.Span > tc.sizeMaxSpan {
				t.Errorf("size span=%d > %d", sizeRes.Span, tc.sizeMaxSpan)
			}
			if o2Res.Span > tc.o2MaxSpan {
				t.Errorf("O2 span=%d > %d", o2Res.Span, tc.o2MaxSpan)
			}
			if sizeRes.CompSize > tc.sizeMaxComp {
				t.Errorf("size payload=%d > %d", sizeRes.CompSize, tc.sizeMaxComp)
			}
			if o2Res.CompSize > tc.o2MaxComp {
				t.Errorf("O2 payload=%d > %d", o2Res.CompSize, tc.o2MaxComp)
			}
			if sizeRes.RawSize > tc.sizeMaxRaw {
				t.Errorf("size raw=%d > %d", sizeRes.RawSize, tc.sizeMaxRaw)
			}
			if o2Res.RawSize > tc.o2MaxRaw {
				t.Errorf("O2 raw=%d > %d", o2Res.RawSize, tc.o2MaxRaw)
			}
			if o2Res.Span > sizeRes.Span {
				t.Errorf("O2 span=%d > size span=%d", o2Res.Span, sizeRes.Span)
			}
			if o2Res.CompSize > sizeRes.CompSize+64 {
				t.Errorf("O2 payload=%d > size payload=%d + 64", o2Res.CompSize, sizeRes.CompSize)
			}
			if o2Res.NoRVC || o2Res.RVCFallback || sizeRes.NoRVC || sizeRes.RVCFallback {
				t.Errorf("unexpected no-RVC fallback: size NoRVC=%v RVCFallback=%v O2 NoRVC=%v RVCFallback=%v",
					sizeRes.NoRVC, sizeRes.RVCFallback, o2Res.NoRVC, o2Res.RVCFallback)
			}
		})
	}
}

// TestTinyOSRP2350UsesZba checks that the RP2350 Hazard3 target's march string
// enables Zba in the Toscc backend, and that the emitted assembly actually
// uses sh2add for scaled indexing.
func TestTinyOSRP2350UsesZba(t *testing.T) {
	root := requireTinyOSBuildTools(t)
	work := t.TempDir()
	res, err := Build(Options{
		TOSRoot:      root,
		Source:       filepath.Join(root, "user", "ls.c"),
		Output:       filepath.Join(t.TempDir(), "ls.tos"),
		WorkDir:      work,
		StackDefault: 4096,
		Target:       "rp2350rv-generic",
	})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if res.NoRVC || res.RVCFallback {
		t.Fatalf("unexpected no-RVC fallback: NoRVC=%v RVCFallback=%v", res.NoRVC, res.RVCFallback)
	}
	asm, err := os.ReadFile(filepath.Join(work, "userprog.s"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(asm), "\tsh2add ") {
		t.Fatalf("RP2350 rv32imac_zba build did not emit sh2add; target march not wired?\n%s",
			string(asm))
	}
}
