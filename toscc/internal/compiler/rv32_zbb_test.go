package compiler

import (
	"math/bits"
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
		{"xnor", 0x40c5c533, 0xf0f0f0f0, 0x0f0f0f0f, 0},
		{"orn", 0x40c5e533, 0xf0f0f0f0, 0x0f0f0f0f, 0xf0f0f0f0 | ^uint32(0x0f0f0f0f)},
		{"andn", 0x40c5f533, 0xf0f0f0f0, 0x0f0f0f0f, 0xf0f0f0f0 & ^uint32(0x0f0f0f0f)},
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
volatile unsigned vb4 = 0xf0f0f0f0;
volatile unsigned vb5 = 0xf0f0f0f0;
volatile unsigned vb6 = 0xf0f0f0f0;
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
    return (int)((x + b1 + b2 + us + (unsigned)sc + (unsigned)sh +
                  r1 + r2 + r3 + r4 + r5 + r6) & 255);
}
`
	vu := uint32(0x1234abcd)
	vb := uint32(0xf0f0f0f0)
	us := uint32(uint16(vu))
	sc := uint32(int32(int8(uint8(vu))))
	sh := uint32(int32(int16(uint16(vu))))
	x := vu
	x |= uint32(1) << 20
	x &^= uint32(1) << 13
	x ^= uint32(1) << 25
	b1 := (vu >> 5) & 1
	b2 := (vu >> 6) & 1
	r1 := vu | (uint32(1) << 6)
	r2 := vu ^ (uint32(1) << 6)
	r3 := vu &^ (uint32(1) << 6)
	r4 := vu &^ vb
	r5 := vu | ^vb
	r6 := vu ^ ^vb
	want := int32((x + b1 + b2 + us + sc + sh + r1 + r2 + r3 + r4 + r5 + r6) & 255)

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
			for _, mn := range []string{"zext.h", "sext.b", "sext.h", "bseti", "bclri", "binvi", "bexti", "bext", "bset", "bclr", "binv", "andn", "orn", "xnor"} {
				has := strings.Contains(asm, "\t"+mn+" ")
				if has != ext {
					t.Fatalf("speed=%v ext=%v contains %s=%v, want %v\n%s",
						speed, ext, mn, has, ext, asm)
				}
			}
		}
	}
}

func orcB(x uint32) uint32 {
	var out uint32
	for i := uint(0); i < 32; i += 8 {
		if (x>>i)&0xff != 0 {
			out |= 0xff << i
		}
	}
	return out
}

func TestRV32ZbbFullCoverage(t *testing.T) {
	src := `
volatile unsigned vx = 0x1234abcd;
volatile unsigned vsh = 7;
int main(void) {
    unsigned x = vx;
    unsigned sh = vsh;
    unsigned clz = __builtin_clz(x);
    unsigned ctz = __builtin_ctz(x);
    unsigned pc = __builtin_popcount(x);
    unsigned rv = __builtin_bswap32(x);
    unsigned ob = __builtin_orcb(x);
    unsigned rl = __builtin_rotateleft32(x, sh);
    unsigned rr = __builtin_rotateright32(x, sh);
    unsigned p1 = (x << 3) | (x >> 29);
    unsigned p2 = (x >> 9) | (x << 23);
    return (int)((clz + ctz + pc + rv + ob + rl + rr + p1 + p2) & 255);
}
`
	vx := uint32(0x1234abcd)
	sh := 7
	want := (uint32(bits.LeadingZeros32(vx)) + uint32(bits.TrailingZeros32(vx)) +
		uint32(bits.OnesCount32(vx)) + bits.ReverseBytes32(vx) + orcB(vx) +
		bits.RotateLeft32(vx, sh) + bits.RotateLeft32(vx, -sh) +
		bits.RotateLeft32(vx, 3) + bits.RotateLeft32(vx, -9)) & 255

	for _, speed := range []bool{false, true} {
		elf, asm := buildFullCELFTarget(t, src, speed, "rv32imc_zba_zcb_zcmp_zbb_zbs", RV32Options{
			Compressed: true, Zba: true, Zcmp: true, Zbb: true, Zbs: true,
		})
		res, out, err := RunRV32ELFArgs(elf, []string{"prog"})
		if err != nil || res != int32(want) {
			t.Fatalf("speed=%v res=%d want=%d out=%q err=%v\n%s", speed, res, want, out, err, asm)
		}
		for _, mn := range []string{"clz", "ctz", "cpop", "rev8", "orc.b", "rol", "ror", "rori"} {
			if !strings.Contains(asm, "\t"+mn+" ") {
				t.Fatalf("speed=%v missing %s:\n%s", speed, mn, asm)
			}
		}
	}
}

func TestRV32ZbbMinMaxCodegen(t *testing.T) {
	src := `
volatile unsigned vua = 5;
volatile unsigned vub = 9;
volatile int vsa = -3;
volatile int vsb = 7;
int main(void) {
    unsigned a = vua, b = vub;
    int c = vsa, d = vsb;
    unsigned umin = a < b ? a : b;
    unsigned umax = a > b ? a : b;
    int smin = c < d ? c : d;
    int smax = c > d ? c : d;
    return (int)((umin + umax + (unsigned)smin + (unsigned)smax) & 255);
}
`
	// a=5,b=9,c=-3,d=7: 5+9-3+7 = 18.
	for _, speed := range []bool{false, true} {
		for _, zbb := range []bool{false, true} {
			march := "rv32imc_zba_zcb_zcmp"
			if zbb {
				march += "_zbb"
			}
			elf, asm := buildFullCELFTarget(t, src, speed, march, RV32Options{
				Compressed: true, Zba: true, Zcmp: true, Zbb: zbb,
			})
			res, out, err := RunRV32ELFArgs(elf, []string{"prog"})
			if err != nil || res != 18 {
				t.Fatalf("speed=%v zbb=%v res=%d out=%q err=%v\n%s", speed, zbb, res, out, err, asm)
			}
			for _, mn := range []string{"minu", "maxu", "min", "max"} {
				has := strings.Contains(asm, "\t"+mn+" ")
				if has != zbb {
					t.Fatalf("speed=%v zbb=%v contains %s=%v, want %v\n%s",
						speed, zbb, mn, has, zbb, asm)
				}
			}
		}
	}
}

func TestRV32ZbbZbsConstHoistKeepsImmediateForms(t *testing.T) {
	src := `
volatile unsigned va = 0x12345678u;
volatile unsigned vb = 0x9abcdef0u;
volatile unsigned vc = 0x0f0f0f0fu;
int main(void) {
    unsigned a = va, b = vb, c = vc;
    unsigned x = (a & 0xffffu) + (b & 0xffffu) + (c & 0xffffu);
    unsigned y = (a | (1u << 20)) ^ (b | (1u << 20)) ^ (c | (1u << 20));
    unsigned z = (a & ~(1u << 20)) + (b & ~(1u << 20)) + (c & ~(1u << 20));
    unsigned w = (a ^ (1u << 20)) + (b ^ (1u << 20)) + (c ^ (1u << 20));
    return (int)((x + y + z + w) & 255u);
}
`
	a, b, c := uint32(0x12345678), uint32(0x9abcdef0), uint32(0x0f0f0f0f)
	x := (a & 0xffff) + (b & 0xffff) + (c & 0xffff)
	mask := uint32(1) << 20
	y := (a | mask) ^ (b | mask) ^ (c | mask)
	z := (a &^ mask) + (b &^ mask) + (c &^ mask)
	w := (a ^ mask) + (b ^ mask) + (c ^ mask)
	want := int32((x + y + z + w) & 255)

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
			counts := map[string]int{
				"zext.h": strings.Count(asm, "\tzext.h "),
				"bseti":  strings.Count(asm, "\tbseti "),
				"bclri":  strings.Count(asm, "\tbclri "),
				"binvi":  strings.Count(asm, "\tbinvi "),
			}
			if ext {
				for mn, n := range counts {
					if n < 3 {
						t.Errorf("speed=%v ext=%v %s count=%d, want >=3\n%s",
							speed, ext, mn, n, asm)
					}
				}
				if strings.Contains(asm, "65535") {
					t.Errorf("speed=%v ext=%v hoisted 65535 instead of zext.h\n%s",
						speed, ext, asm)
				}
			} else {
				for mn, n := range counts {
					if n != 0 {
						t.Errorf("speed=%v ext=%v %s count=%d, want 0\n%s",
							speed, ext, mn, n, asm)
					}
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
