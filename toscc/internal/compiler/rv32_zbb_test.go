package compiler

import (
	"strings"
	"testing"
)

func runOneRV32Instruction(t *testing.T, word uint32, setup func(*rv32Machine)) uint32 {
	t.Helper()
	m := newRV32Machine()
	const pc = uint32(0x1000)
	m.pc = pc
	m.write32(pc, word)
	m.write32(pc+4, 0x05d00893) // addi a7, zero, 93 (exit)
	m.write32(pc+8, 0x00000073) // ecall
	setup(m)
	if err := m.run(); err != nil {
		t.Fatalf("run %#08x: %v", word, err)
	}
	return m.regs[10]
}

func TestRV32EmulatorZbbZbs(t *testing.T) {
	cases := []struct {
		name string
		word uint32
		a1   uint32
		a2   uint32
		want uint32
	}{
		{"zext.h", 0x0805c533, 0x12348001, 0, 0x8001},
		{"sext.b", 0x60459513, 0x80, 0, 0xffffff80},
		{"sext.h", 0x60559513, 0x8001, 0, 0xffff8001},
		{"bseti", 0x28b59513, 0, 0, 1 << 11},
		{"bclri", 0x48c59513, 0xffffffff, 0, ^uint32(1 << 12)},
		{"binvi", 0x69f59513, 0, 0, 1 << 31},
		{"bexti_1", 0x4855d513, 0x20, 0, 1},
		{"bexti_0", 0x4855d513, 0xffffffdf, 0, 0},
		{"bset", 0x28c59533, 1, 13, 1 | (1 << 13)},
		{"bclr", 0x48c59533, 0xffffffff, 12, ^uint32(1 << 12)},
		{"binv", 0x68c59533, 0, 12, 1 << 12},
		{"bext", 0x48c5d533, 1 << 12, 12, 1},
	}
	for _, tc := range cases {
		got := runOneRV32Instruction(t, tc.word, func(m *rv32Machine) {
			m.regs[11] = tc.a1
			m.regs[12] = tc.a2
		})
		if got != tc.want {
			t.Errorf("%s: got %#x, want %#x", tc.name, got, tc.want)
		}
	}
}

func TestRV32ZbbZbsCodegen(t *testing.T) {
	src := `
volatile unsigned u = 0x1234abcd;
volatile int bit = 6;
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
    return (int)((x + b1 + b2 + us + (unsigned)sc + (unsigned)sh) & 255);
}
`
	vu := uint32(0x1234abcd)
	us := uint32(uint16(vu))
	sc := uint32(int32(int8(uint8(vu))))
	sh := uint32(int32(int16(uint16(vu))))
	x := vu
	x |= uint32(1) << 20
	x &^= uint32(1) << 13
	x ^= uint32(1) << 25
	want := int32((x + ((vu >> 5) & 1) + ((vu >> 6) & 1) + us + sc + sh) & 255)

	for _, speed := range []bool{false, true} {
		for _, ext := range []bool{false, true} {
			march := "rv32imc_zba_zcb_zcmp"
			if ext {
				march += "_zbb_zbs"
			}
			elf, asm := buildFullCELFTarget(t, src, speed, march, RV32Options{
				Compressed: true,
				Zba:        true,
				Zcmp:       true,
				Zbb:        ext,
				Zbs:        ext,
			})
			res, out, err := RunRV32ELFArgs(elf, []string{"prog"})
			if err != nil || res != want {
				t.Fatalf("speed=%v ext=%v res=%d want=%d out=%q err=%v\n%s",
					speed, ext, res, want, out, err, asm)
			}
			for _, mn := range []string{"zext.h", "sext.b", "sext.h", "bseti", "bclri", "binvi", "bexti", "bext"} {
				has := strings.Contains(asm, "\t"+mn+" ")
				if has != ext {
					t.Fatalf("speed=%v ext=%v contains %s=%v, want %v\n%s",
						speed, ext, mn, has, ext, asm)
				}
			}
		}
	}
}

func TestRV32MarchHasZbbZbs(t *testing.T) {
	cases := []struct {
		march   string
		wantZbb bool
		wantZbs bool
	}{
		{"rv32imc", false, false},
		{"rv32imac_zba_zcb_zcmp", false, false},
		{"rv32imac_zba_zbb_zbs_zcb_zcmp", true, true},
		{"rv32imac_zbb", true, false},
		{"rv32imac_zbs", false, true},
		{"rv32imac_zbb_zbs", true, true},
		{"rv32b", true, true},
		{"", false, false},
	}
	for _, tc := range cases {
		if got := RV32MarchHasZbb(tc.march); got != tc.wantZbb {
			t.Errorf("RV32MarchHasZbb(%q)=%v, want %v", tc.march, got, tc.wantZbb)
		}
		if got := RV32MarchHasZbs(tc.march); got != tc.wantZbs {
			t.Errorf("RV32MarchHasZbs(%q)=%v, want %v", tc.march, got, tc.wantZbs)
		}
	}
}
