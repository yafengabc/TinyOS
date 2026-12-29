package compiler

import (
	"debug/elf"
	"encoding/binary"
	"io"
	"testing"
)

// TestRV32EmulatorZcb checks the 16-bit Zcb instructions that clang emits for
// RP2350 builds: compressed byte/halfword loads and stores plus c.mul,
// c.not and the zext/sext unary forms.
func TestRV32EmulatorZcb(t *testing.T) {
	m := newRV32Machine()
	base := uint32(0x2000)
	exec16 := func(inst uint32) {
		t.Helper()
		m.pc = 0x1000
		next, err := m.stepCompressed(inst)
		if err != nil {
			t.Fatalf("stepCompressed(%#04x): %v", inst, err)
		}
		if next != 0x1002 {
			t.Fatalf("stepCompressed(%#04x) next=%#x, want 0x1002", inst, next)
		}
	}

	// c.lbu a0, 1(a1) / c.lbu a0, 2(a1)
	m.regs[11] = base
	m.write8(base+1, 0x80)
	exec16(0x81c8)
	if m.regs[10] != 0x80 {
		t.Fatalf("c.lbu off1 = %#x, want 0x80", m.regs[10])
	}
	m.write8(base+2, 0xfe)
	exec16(0x81a8)
	if m.regs[10] != 0xfe {
		t.Fatalf("c.lbu off2 = %#x, want 0xfe", m.regs[10])
	}

	// c.lhu a0, 0(a1) / c.lh a0, 2(a1)
	m.write16(base, 0x8001)
	exec16(0x8588)
	if m.regs[10] != 0x8001 {
		t.Fatalf("c.lhu = %#x, want 0x8001", m.regs[10])
	}
	m.write16(base+2, 0x8001)
	exec16(0x85e8)
	if m.regs[10] != 0xffff8001 {
		t.Fatalf("c.lh = %#x, want 0xffff8001", m.regs[10])
	}

	// c.sb a0, 1(a1) / c.sh a0, 2(a1)
	m.regs[11] = base
	m.regs[10] = 0x123456ab
	exec16(0x89c8)
	if got := m.read8(base + 1); got != 0xab {
		t.Fatalf("c.sb wrote %#x, want 0xab", got)
	}
	m.regs[10] = 0xcdef
	exec16(0x8da8)
	if got := m.read16(base + 2); got != 0xcdef {
		t.Fatalf("c.sh wrote %#x, want 0xcdef", got)
	}

	// c.mul a0, a0, a1
	m.regs[10], m.regs[11] = 7, 9
	exec16(0x9d4d)
	if m.regs[10] != 63 {
		t.Fatalf("c.mul = %d, want 63", m.regs[10])
	}

	// c.not a0,a0 / c.zext.b / c.sext.b / c.zext.h / c.sext.h
	m.regs[10] = 0x12345678
	exec16(0x9d75)
	if m.regs[10] != ^uint32(0x12345678) {
		t.Fatalf("c.not = %#x", m.regs[10])
	}
	m.regs[10] = 0x12345678
	exec16(0x9d61)
	if m.regs[10] != 0x78 {
		t.Fatalf("c.zext.b = %#x, want 0x78", m.regs[10])
	}
	m.regs[10] = 0x80
	exec16(0x9d65)
	if m.regs[10] != 0xffffff80 {
		t.Fatalf("c.sext.b = %#x, want 0xffffff80", m.regs[10])
	}
	m.regs[10] = 0x12348001
	exec16(0x9d69)
	if m.regs[10] != 0x8001 {
		t.Fatalf("c.zext.h = %#x, want 0x8001", m.regs[10])
	}
	m.regs[10] = 0x8001
	exec16(0x9d6d)
	if m.regs[10] != 0xffff8001 {
		t.Fatalf("c.sext.h = %#x, want 0xffff8001", m.regs[10])
	}
}

func countZcbInstructions(t *testing.T, elfPath string) int {
	t.Helper()
	f, err := elf.Open(elfPath)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	count := 0
	for _, p := range f.Progs {
		if p.Type != elf.PT_LOAD || p.Flags&elf.PF_X == 0 || p.Filesz == 0 {
			continue
		}
		data, err := io.ReadAll(p.Open())
		if err != nil {
			t.Fatal(err)
		}
		for off := 0; off+2 <= len(data); {
			hw := binary.LittleEndian.Uint16(data[off:])
			if hw&3 == 3 {
				off += 4
				continue
			}
			f3 := hw >> 13
			op := hw & 3
			if (op == 0 && f3 == 4) || (op == 1 && f3 == 4 && (hw>>10)&7 == 7) {
				count++
			}
			off += 2
		}
	}
	return count
}

// TestRV32ZcbCompressedExecution compiles a full-C program with Zcb enabled,
// verifies clang emits Zcb 16-bit instructions, and runs it on the emulator.
func TestRV32ZcbCompressedExecution(t *testing.T) {
	src := `
unsigned char gb[8];
short gh[8];
int main(void) {
    volatile unsigned char v = 250;
    volatile short h = -300;
    unsigned char *bp = gb;
    short *hp = gh;
    bp[0] = v;
    bp[1] = v + 1;
    bp[2] = v + 2;
    bp[3] = v + 3;
    hp[0] = h;
    hp[1] = v;
    int a = (signed char)bp[0] + (unsigned char)bp[1] +
            (unsigned char)bp[2] + (unsigned char)bp[3];
    int b = hp[0] + hp[1] + (unsigned short)hp[1];
    int c = (int)v * (int)h;
    int d = ~c;
    int e = d & 255;
    return (a + b + c + e) & 255;
}
`
	for _, speed := range []bool{false, true} {
		elf, asm := buildFullCELFTarget(t, src, speed, "rv32imc_zba_zcb", RV32Options{
			Compressed: true,
			Zba:        true,
		})
		res, out, err := RunRV32ELFArgs(elf, []string{"prog"})
		if err != nil || res != 181 {
			t.Fatalf("speed=%v res=%d out=%q err=%v\n%s", speed, res, out, err, asm)
		}
		if n := countZcbInstructions(t, elf); n == 0 {
			t.Fatalf("speed=%v: clang emitted no Zcb instructions; compression not exercised\n%s", speed, asm)
		}
	}
}
