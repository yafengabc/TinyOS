package tinyos

import (
	"encoding/binary"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestInstructionStraddle(t *testing.T) {
	// 0xffc: c.nop (2), 0xffe: 32-bit instruction (crosses), 0x1002: c.nop
	code := []byte{
		0x01, 0x00, // c.nop at 0xffc
		0x13, 0x00, 0x00, 0x00, // 32-bit at 0xffe..0x1001
		0x01, 0x00,
	}
	addr, size, ok := instructionStraddle(code, 0xffc)
	if !ok || addr != 0xffe || size != 4 {
		t.Fatalf("straddle = %#x %d %v, want 0xffe 4 true", addr, size, ok)
	}
	// Same byte count but all compressed: no instruction crosses.
	code2 := []byte{
		0x01, 0x00, // 0xffc
		0x01, 0x00, // 0xffe
		0x01, 0x00, // 0x1000
		0x01, 0x00, // 0x1002
	}
	if _, _, ok := instructionStraddle(code2, 0xffc); ok {
		t.Fatal("compressed instructions falsely straddling")
	}
}

func testELFWithCode(code []byte, flags uint32) []byte {
	const phoff = 52
	const codeOff = 0x100
	b := make([]byte, codeOff+len(code))
	copy(b[:4], "\x7fELF")
	b[4] = 1                                   // ELFCLASS32
	b[5] = 1                                   // ELFDATA2LSB
	b[6] = 1                                   // EV_CURRENT
	binary.LittleEndian.PutUint16(b[16:], 2)   // ET_EXEC
	binary.LittleEndian.PutUint16(b[18:], 243) // EM_RISCV
	binary.LittleEndian.PutUint32(b[20:], 1)   // EV_CURRENT
	binary.LittleEndian.PutUint32(b[28:], phoff)
	binary.LittleEndian.PutUint16(b[40:], 52) // e_ehsize
	binary.LittleEndian.PutUint16(b[42:], 32) // e_phentsize
	binary.LittleEndian.PutUint16(b[44:], 1)  // e_phnum
	ph := b[phoff:]
	binary.LittleEndian.PutUint32(ph[0:], 1) // PT_LOAD
	binary.LittleEndian.PutUint32(ph[4:], codeOff)
	binary.LittleEndian.PutUint32(ph[8:], 0)
	binary.LittleEndian.PutUint32(ph[12:], 0)
	binary.LittleEndian.PutUint32(ph[16:], uint32(len(code)))
	binary.LittleEndian.PutUint32(ph[20:], uint32(len(code)))
	binary.LittleEndian.PutUint32(ph[24:], flags)
	binary.LittleEndian.PutUint32(ph[28:], 4096)
	copy(b[codeOff:], code)
	return b
}

func TestFindCodePageStraddleELF(t *testing.T) {
	code := make([]byte, 0, 0xffe+4)
	for i := 0; i < 2047; i++ {
		code = append(code, 0x01, 0x00) // c.nop
	}
	code = append(code, 0x13, 0x00, 0x00, 0x00) // addi x0,x0,0 at 0xffe
	img := testELFWithCode(code, 5)             // PF_R|PF_X
	st := findCodePageStraddle(img)
	if !st.Hit || st.Addr != 0xffe || st.Size != 4 {
		t.Fatalf("findCodePageStraddle = %+v, want hit 0xffe/4", st)
	}
	if st := findCodePageStraddle(testELFWithCode(code, 4)); st.Hit { // PF_R only
		t.Fatalf("non-executable segment reported straddle: %+v", st)
	}
}

func requireTinyOSBuildTools(t *testing.T) string {
	t.Helper()
	if testing.Short() {
		t.Skip("skipping TinyOS integration build in -short mode")
	}
	if _, err := exec.LookPath("clang"); err != nil {
		t.Skip("clang not available")
	}
	if _, err := exec.LookPath("ld.lld"); err != nil {
		t.Skip("ld.lld not available")
	}
	root, err := filepath.Abs(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "user", "csc", "csc.c")); err != nil {
		t.Skip("TinyOS source tree not available")
	}
	return root
}

func TestTinyOSRVCPageFixupKeepsRVC(t *testing.T) {
	root := requireTinyOSBuildTools(t)
	res, err := Build(Options{
		TOSRoot:      root,
		Source:       filepath.Join(root, "user", "rcc", "rcc.c"),
		Output:       filepath.Join(t.TempDir(), "rcc.tos"),
		WorkDir:      t.TempDir(),
		StackDefault: 4096,
		RVCFallback:  true,
	})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if res.NoRVC || res.RVCFallback {
		t.Fatalf("expected RVC kept via local page fixup, got NoRVC=%v RVCFallback=%v", res.NoRVC, res.RVCFallback)
	}
	if res.PagePads == 0 {
		t.Fatal("expected at least one page fixup for rcc")
	}
	if res.Span > 126976 || res.RawSize > 34500 {
		t.Fatalf("rcc size budget exceeded: raw=%d payload=%d span=%d",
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

// TestTinyOSRVCPageFixupKeepsRVCWithRelaxation covers an -O2 layout where
// expanding one crossing instruction changes linker branch relaxation and
// exposes a different instruction at the same page boundary address. The
// repair loop must keep making progress (and keep RVC) instead of treating
// same-address/same-size as a no-op and falling back to no-RVC.
//
// rcc's -O2 layout now needs only one page fixup after the compiler's size
// reductions, so use csc on the RP2350 RV32 target (which still needs two
// fixups) as the multi-fixup relaxation fixture, mirroring the existing Zcmp
// page-fixup test that switched from rcc to csc for the same reason.
func TestTinyOSRVCPageFixupKeepsRVCWithRelaxation(t *testing.T) {
	root := requireTinyOSBuildTools(t)
	res, err := Build(Options{
		TOSRoot:      root,
		Source:       filepath.Join(root, "user", "csc", "csc.c"),
		Output:       filepath.Join(t.TempDir(), "csc.tos"),
		WorkDir:      t.TempDir(),
		Target:       "rp2350rv-generic",
		StackDefault: 4096,
		Speed:        true,
		RVCFallback:  true,
	})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if res.NoRVC || res.RVCFallback {
		t.Fatalf("expected RVC kept via local page fixups, got NoRVC=%v RVCFallback=%v", res.NoRVC, res.RVCFallback)
	}
	if res.PagePads < 2 {
		t.Fatalf("expected multiple page fixups for O2 csc, got %d", res.PagePads)
	}
	// Constant-return lookup tables can be slightly less compressible than
	// repeated jump-table code, so the transport envelope may grow a little
	// even when the in-memory image shrinks. The size budget tracks the image
	// (RawSize) and task-window span, not the LZ4 packet size.
	if res.Span > 110592 || res.RawSize > 40500 {
		t.Fatalf("O2 csc size budget exceeded: raw=%d payload=%d span=%d",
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

func TestTinyOSNoRVCOption(t *testing.T) {
	root := requireTinyOSBuildTools(t)
	res, err := Build(Options{
		TOSRoot:      root,
		Source:       filepath.Join(root, "user", "hello.c"),
		Output:       filepath.Join(t.TempDir(), "hello.tos"),
		WorkDir:      t.TempDir(),
		StackDefault: 4096,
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
		t.Fatal("NoRVC ELF still has EF_RISCV_RVC")
	}
	if st := findCodePageStraddle(data); st.Hit {
		t.Fatalf("NoRVC ELF straddles: %+v", st)
	}
}
