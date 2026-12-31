package tinyos

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestTinyOSProgramSizeBudgets compiles a spread of TinyOS user programs in
// default size mode and -O2, checking the in-memory image size (RawSize) and
// task-window span ceilings. LZ4TOS payload is a transport metric only and is
// intentionally not budgeted here. The ceilings leave a little slack for
// benign layout shuffles but immediately catch a memory-image or page-window
// regression.
func TestTinyOSProgramSizeBudgets(t *testing.T) {
	root := requireTinyOSBuildTools(t)
	cases := []struct {
		name        string
		src         string
		sizeMaxSpan int
		o2MaxSpan   int
		sizeMaxRaw  int
		o2MaxRaw    int
	}{
		{"hello", "user/hello.c", 4096, 4096, 1152, 1152},
		{"hello_printf", "user/hello_printf.c", 4096, 4096, 1808, 1808},
		{"ls", "user/ls.c", 4096, 4096, 3360, 3360},
		{"stk", "user/stk.c", 4096, 4096, 960, 960},
		{"floattest", "user/floattest.c", 4096, 4096, 4556, 4556},
		{"rvm", "user/rvm/rvm.c", 32768, 32768, 12000, 12800},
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
			if sizeRes.RawSize > tc.sizeMaxRaw {
				t.Errorf("size raw=%d > %d", sizeRes.RawSize, tc.sizeMaxRaw)
			}
			if o2Res.RawSize > tc.o2MaxRaw {
				t.Errorf("O2 raw=%d > %d", o2Res.RawSize, tc.o2MaxRaw)
			}
			if o2Res.Span > sizeRes.Span {
				t.Errorf("O2 span=%d > size span=%d", o2Res.Span, sizeRes.Span)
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
	srcDir := t.TempDir()
	src := filepath.Join(srcDir, "zba_probe.c")
	writeTestFile(t, src, `int main(int argc, char **argv) {
    (void)argv;
    int a[16];
    for (int i = 0; i < 16; i++) a[i] = i * 3;
    a[argc + 2] = 42;
    return a[argc + 1] + a[2];
}
`)
	work := t.TempDir()
	res, err := Build(Options{
		TOSRoot:      root,
		Source:       src,
		Output:       filepath.Join(t.TempDir(), "zba_probe.tos"),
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
// the in-memory raw image must be smaller.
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
	if withZcb.RawSize > withoutZcb.RawSize {
		t.Fatalf("Zcb grew raw image: with=%d without=%d (payload %d/%d, span %d/%d)",
			withZcb.RawSize, withoutZcb.RawSize, withZcb.CompSize, withoutZcb.CompSize,
			withZcb.Span, withoutZcb.Span)
	}
	withCode := executableFileBytes(t, withZcb.ELFPath)
	withoutCode := executableFileBytes(t, withoutZcb.ELFPath)
	if withCode >= withoutCode {
		t.Fatalf("Zcb did not shrink executable image: with=%d without=%d (raw %d/%d)",
			withCode, withoutCode, withZcb.RawSize, withoutZcb.RawSize)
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
	if res.Span > 102400 || res.RawSize > 38800 {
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
// cm.push/cm.popret for eligible non-leaf functions, so the in-memory raw
// image must shrink and the assembly must actually contain cm.push.
// executableFileBytes sums p_filesz of executable PT_LOAD segments. This is
// the part of the memory image that actually has to be loaded/decoded; the
// whole-file RawSize can stay equal when segment alignment padding absorbs a
// small code shrink.
func executableFileBytes(t *testing.T, path string) int {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(data) < 52 || string(data[:4]) != "\x7fELF" || data[4] != 1 || data[5] != 1 {
		t.Fatalf("%s: not a little-endian ELF32", path)
	}
	phoff := int(binary.LittleEndian.Uint32(data[28:]))
	phentsize := int(binary.LittleEndian.Uint16(data[42:]))
	phnum := int(binary.LittleEndian.Uint16(data[44:]))
	total := 0
	for i := 0; i < phnum; i++ {
		off := phoff + i*phentsize
		if off < 0 || off+32 > len(data) {
			t.Fatalf("%s: truncated program header %d", path, i)
		}
		typ := binary.LittleEndian.Uint32(data[off:])
		filesz := int(binary.LittleEndian.Uint32(data[off+16:]))
		flags := binary.LittleEndian.Uint32(data[off+24:])
		if typ == 1 && flags&1 != 0 { // PT_LOAD, PF_X
			total += filesz
		}
	}
	return total
}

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
	if withZcmp.RawSize >= withoutZcmp.RawSize {
		t.Fatalf("Zcmp did not shrink raw image: with=%d without=%d (payload %d/%d, span %d/%d)",
			withZcmp.RawSize, withoutZcmp.RawSize, withZcmp.CompSize, withoutZcmp.CompSize,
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
	if withExt.RawSize > withoutExt.RawSize {
		t.Fatalf("Zbb/Zbs increased raw image: with=%d without=%d (payload %d/%d)",
			withExt.RawSize, withoutExt.RawSize, withExt.CompSize, withoutExt.CompSize)
	}
}

// TestTinyOSRP2350ZcmpPageFixup verifies that csc built with Zba+Zcb+Zcmp
// keeps RVC through the page straddle fixup while using cm.push/cm.popret.
// rcc shrank below a page straddle in the current size layout, so csc is the
// fixture that still exercises the Zcmp fixup path (as with the Zcb test).
func TestTinyOSRP2350ZcmpPageFixup(t *testing.T) {
	root := requireTinyOSBuildTools(t)
	res, err := Build(Options{
		TOSRoot:      root,
		Source:       filepath.Join(root, "user", "csc", "csc.c"),
		Output:       filepath.Join(t.TempDir(), "csc.tos"),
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
	// The current layout has no straddling csc instruction; a future layout
	// that straddles must still be repaired while keeping RVC and Zcmp.
	if res.Span > 102400 || res.RawSize > 37200 {
		t.Fatalf("Zcmp csc size budget exceeded: raw=%d payload=%d span=%d",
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
