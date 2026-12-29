package tinyos

import (
	"encoding/binary"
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

// TestTinyOSRP2350UsesZcb compares the RP2350 target's march (which enables
// Zcb) with the same target overriding MArch to Zba-only. Clang's assembler
// auto-compresses lbu/lh/lhu/sb/sh/mul/not/zext.b into 16-bit Zcb forms, so
// the Zcb payload must be smaller.
func TestTinyOSRP2350UsesZcb(t *testing.T) {
	root := requireTinyOSBuildTools(t)
	build := func(march string) *Result {
		t.Helper()
		res, err := Build(Options{
			TOSRoot:      root,
			Source:       filepath.Join(root, "user", "ls.c"),
			Output:       filepath.Join(t.TempDir(), "ls.tos"),
			WorkDir:      t.TempDir(),
			StackDefault: 4096,
			Target:       "rp2350rv-generic",
			MArch:        march,
		})
		if err != nil {
			t.Fatalf("Build march=%q: %v", march, err)
		}
		if res.NoRVC || res.RVCFallback {
			t.Fatalf("march=%q unexpected no-RVC fallback: NoRVC=%v RVCFallback=%v", march, res.NoRVC, res.RVCFallback)
		}
		return res
	}
	withZcb := build("")
	withoutZcb := build("rv32imac_zba_zbb_zbs_zcmp")
	if withZcb.CompSize >= withoutZcb.CompSize {
		t.Fatalf("Zcb did not shrink payload: with=%d without=%d (raw %d/%d, span %d/%d)",
			withZcb.CompSize, withoutZcb.CompSize, withZcb.RawSize, withoutZcb.RawSize,
			withZcb.Span, withoutZcb.Span)
	}
}

// TestTinyOSRP2350ZcbPageFixup builds csc with the RP2350 Zba+Zcb target
// (pinning MArch to isolate Zcb from later Zcmp layout changes). Zcb changes
// which instructions straddle a 4 KiB page and can force the c.nop fallback
// onto an instruction adjacent to %pcrel_lo; the repair loop must move the
// insertion point instead of falling back to no-RVC or breaking the
// auipc/addi pair.
func TestTinyOSRP2350ZcbPageFixup(t *testing.T) {
	root := requireTinyOSBuildTools(t)
	res, err := Build(Options{
		TOSRoot:      root,
		Source:       filepath.Join(root, "user", "csc", "csc.c"),
		Output:       filepath.Join(t.TempDir(), "csc.tos"),
		WorkDir:      t.TempDir(),
		StackDefault: 4096,
		Target:       "rp2350rv-generic",
		MArch:        "rv32imac_zba_zcb",
		RVCFallback:  true,
	})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if res.NoRVC || res.RVCFallback {
		t.Fatalf("expected RVC kept via local page fixup, got NoRVC=%v RVCFallback=%v (pads=%d straddle=%#x/%d)",
			res.NoRVC, res.RVCFallback, res.PagePads, res.StraddleAddr, res.StraddleSize)
	}
	if res.PagePads == 0 {
		t.Fatal("expected at least one page fixup for Zcb csc")
	}
	if res.Span > 102400 || res.CompSize > 30620 {
		t.Fatalf("Zcb csc size budget exceeded: raw=%d payload=%d span=%d",
			res.RawSize, res.CompSize, res.Span)
	}
	data, err := os.ReadFile(res.ELFPath)
	if err != nil {
		t.Fatal(err)
	}
	if len(data) < 40 || binary.LittleEndian.Uint32(data[36:])&1 == 0 {
		t.Fatal("final ELF lost EF_RISCV_RVC")
	}
	if st := findCodePageStraddle(data); st.Hit {
		t.Fatalf("straddle remains after fixup: %+v", st)
	}
}

// TestTinyOSRP2350NoRVCStripsZcb checks that NoRVC on a Zc* target also drops
// the underscore Zcb/Zcmp extensions, not just the single-letter C in the
// base ISA string.
func TestTinyOSRP2350NoRVCStripsZcb(t *testing.T) {
	root := requireTinyOSBuildTools(t)
	res, err := Build(Options{
		TOSRoot:      root,
		Source:       filepath.Join(root, "user", "ls.c"),
		Output:       filepath.Join(t.TempDir(), "ls-norvc.tos"),
		WorkDir:      t.TempDir(),
		StackDefault: 4096,
		Target:       "rp2350rv-generic",
		NoRVC:        true,
	})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if !res.NoRVC {
		t.Fatal("NoRVC build did not mark Result.NoRVC")
	}
	data, err := os.ReadFile(res.ELFPath)
	if err != nil {
		t.Fatal(err)
	}
	if len(data) < 40 || binary.LittleEndian.Uint32(data[36:])&1 != 0 {
		t.Fatal("NoRVC ELF still has EF_RISCV_RVC (Zcb/Zcmp not stripped from march?)")
	}
	if st := findCodePageStraddle(data); st.Hit {
		t.Fatalf("NoRVC ELF still has compressed instructions/straddle: %+v", st)
	}
}

// TestTinyOSRP2350UsesZcmp compares the RP2350 target (which now enables
// Zcmp) with the same target overriding MArch to Zba+Zcb-only. toscc emits
// cm.push/cm.popret for eligible non-leaf functions, so the Zcmp payload must
// shrink and the assembly must actually contain cm.push.
func TestTinyOSRP2350UsesZcmp(t *testing.T) {
	root := requireTinyOSBuildTools(t)
	build := func(march string) (*Result, string) {
		t.Helper()
		work := t.TempDir()
		res, err := Build(Options{
			TOSRoot:      root,
			Source:       filepath.Join(root, "user", "ls.c"),
			Output:       filepath.Join(t.TempDir(), "ls.tos"),
			WorkDir:      work,
			StackDefault: 4096,
			Target:       "rp2350rv-generic",
			MArch:        march,
		})
		if err != nil {
			t.Fatalf("Build march=%q: %v", march, err)
		}
		if res.NoRVC || res.RVCFallback {
			t.Fatalf("march=%q unexpected no-RVC fallback: NoRVC=%v RVCFallback=%v", march, res.NoRVC, res.RVCFallback)
		}
		asm, err := os.ReadFile(filepath.Join(work, "userprog.s"))
		if err != nil {
			t.Fatal(err)
		}
		return res, string(asm)
	}
	withZcmp, asm := build("")
	withoutZcmp, _ := build("rv32imac_zba_zbb_zbs_zcb")
	if !strings.Contains(asm, "\tcm.push ") || !strings.Contains(asm, "\tcm.popret ") {
		t.Fatalf("RP2350 Zcmp build did not emit cm.push/cm.popret:\n%s", asm)
	}
	if !strings.Contains(asm, "\tcm.mvsa01 ") || !strings.Contains(asm, "\tcm.mva01s ") {
		t.Fatalf("RP2350 Zcmp build did not emit cm.mvsa01/cm.mva01s:\n%s", asm)
	}
	if withZcmp.CompSize >= withoutZcmp.CompSize {
		t.Fatalf("Zcmp did not shrink payload: with=%d without=%d (raw %d/%d, span %d/%d)",
			withZcmp.CompSize, withoutZcmp.CompSize, withZcmp.RawSize, withoutZcmp.RawSize,
			withZcmp.Span, withoutZcmp.Span)
	}
}

// TestTinyOSRP2350UsesZbbZbs checks that the RP2350 target's Zbb/Zbs march
// tokens reach the RV32 backend and produce the expected bit-manipulation
// instructions; the non-Zbb/Zbs control build must not emit them.
func TestTinyOSRP2350UsesZbbZbs(t *testing.T) {
	root := requireTinyOSBuildTools(t)
	srcPath := filepath.Join(t.TempDir(), "zbb.c")
	src := `
volatile unsigned u = 0x1234abcd;
volatile unsigned vb4 = 0xf0f0f0f0;
volatile unsigned vb5 = 0xf0f0f0f0;
volatile unsigned vb6 = 0xf0f0f0f0;
volatile unsigned vmin_a = 5;
volatile unsigned vmin_b = 9;
volatile int smin_a = -3;
volatile int smax_b = 7;
volatile int bit = 6;
volatile int bit2 = 6;
volatile int bit3 = 6;
volatile int sink;
int main(void) {
    unsigned short us = (unsigned short)u;
    signed char sc = (signed char)u;
    short sh = (short)u;
    sink = us;
    sink = sc;
    sink = sh;
    unsigned x = u;
    x |= (1u << 20);
    x &= ~(1u << 13);
    x ^= (1u << 25);
    unsigned b1 = (u >> 5) & 1;
    unsigned b2 = (u >> bit) & 1;
    unsigned r1 = u | (1u << bit);
    unsigned r2 = u ^ (1u << bit2);
    unsigned r3 = u & ~(1u << bit3);
    unsigned r4 = u & ~vb4;
    unsigned r5 = u | ~vb5;
    unsigned r6 = u ^ ~vb6;
    unsigned umin = vmin_a < vmin_b ? vmin_a : vmin_b;
    unsigned umax = vmin_a > vmin_b ? vmin_a : vmin_b;
    int smin = smin_a < smax_b ? smin_a : smax_b;
    int smax = smin_a > smax_b ? smin_a : smax_b;
    return (int)((x + b1 + b2 + us + (unsigned)sc + (unsigned)sh +
                  r1 + r2 + r3 + r4 + r5 + r6 + umin + umax +
                  (unsigned)smin + (unsigned)smax) & 255);
}
`
	if err := os.WriteFile(srcPath, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	build := func(march string) (*Result, string) {
		t.Helper()
		work := t.TempDir()
		res, err := Build(Options{
			TOSRoot:      root,
			Source:       srcPath,
			Output:       filepath.Join(t.TempDir(), "zbb.tos"),
			WorkDir:      work,
			StackDefault: 4096,
			Target:       "rp2350rv-generic",
			MArch:        march,
		})
		if err != nil {
			t.Fatalf("Build march=%q: %v", march, err)
		}
		if res.NoRVC || res.RVCFallback {
			t.Fatalf("march=%q unexpected no-RVC fallback: NoRVC=%v RVCFallback=%v", march, res.NoRVC, res.RVCFallback)
		}
		asm, err := os.ReadFile(filepath.Join(work, "userprog.s"))
		if err != nil {
			t.Fatal(err)
		}
		return res, string(asm)
	}
	withExt, asm := build("")
	withoutExt, noAsm := build("rv32imac_zba_zcb_zcmp")
	mnemonics := []string{"zext.h", "sext.b", "sext.h", "bseti", "bclri", "binvi", "bexti", "bext",
		"bset", "bclr", "binv", "andn", "orn", "xnor", "min", "minu", "max", "maxu"}
	for _, mn := range mnemonics {
		if !strings.Contains(asm, "\t"+mn+" ") {
			t.Fatalf("RP2350 Zbb/Zbs build missing %s:\n%s", mn, asm)
		}
		if strings.Contains(noAsm, "\t"+mn+" ") {
			t.Fatalf("control build without Zbb/Zbs unexpectedly emitted %s:\n%s", mn, noAsm)
		}
	}
	if withExt.CompSize > withoutExt.CompSize {
		t.Fatalf("Zbb/Zbs increased payload: with=%d without=%d (raw %d/%d)",
			withExt.CompSize, withoutExt.CompSize, withExt.RawSize, withoutExt.RawSize)
	}
}

// TestTinyOSRP2350ZcmpPageFixup verifies that rcc built with Zba+Zcb+Zcmp
// keeps RVC through the page straddle fixup while using cm.push/cm.popret.
func TestTinyOSRP2350ZcmpPageFixup(t *testing.T) {
	root := requireTinyOSBuildTools(t)
	res, err := Build(Options{
		TOSRoot:      root,
		Source:       filepath.Join(root, "user", "rcc", "rcc.c"),
		Output:       filepath.Join(t.TempDir(), "rcc.tos"),
		WorkDir:      t.TempDir(),
		StackDefault: 4096,
		Target:       "rp2350rv-generic",
		RVCFallback:  true,
	})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if res.NoRVC || res.RVCFallback {
		t.Fatalf("expected RVC kept via local page fixup, got NoRVC=%v RVCFallback=%v (pads=%d straddle=%#x/%d)",
			res.NoRVC, res.RVCFallback, res.PagePads, res.StraddleAddr, res.StraddleSize)
	}
	if res.PagePads == 0 {
		t.Fatal("expected at least one page fixup for Zcmp rcc")
	}
	if res.Span > 126976 || res.CompSize > 25100 || res.RawSize > 32000 {
		t.Fatalf("Zcmp rcc size budget exceeded: raw=%d payload=%d span=%d",
			res.RawSize, res.CompSize, res.Span)
	}
	data, err := os.ReadFile(res.ELFPath)
	if err != nil {
		t.Fatal(err)
	}
	if len(data) < 40 || binary.LittleEndian.Uint32(data[36:])&1 == 0 {
		t.Fatal("final ELF lost EF_RISCV_RVC")
	}
	if st := findCodePageStraddle(data); st.Hit {
		t.Fatalf("straddle remains after fixup: %+v", st)
	}
}
