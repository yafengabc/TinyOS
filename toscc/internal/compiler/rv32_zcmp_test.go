package compiler

import (
	"strings"
	"testing"
)

func TestRV32EmulatorZcmp(t *testing.T) {
	m := newRV32Machine()
	exec16 := func(inst uint32) uint32 {
		t.Helper()
		m.pc = 0x1000
		next, err := m.stepCompressed(inst)
		if err != nil {
			t.Fatalf("stepCompressed(%#04x): %v", inst, err)
		}
		return next
	}

	// cm.push {ra,s0-s2}, -32 (rlist=7, spimm=1)
	m.regs[2] = 0x3000
	m.regs[1], m.regs[8], m.regs[9], m.regs[18] = 0x1110, 0x2222, 0x3333, 0x4444
	exec16(0xb876)
	if m.regs[2] != 0x2fe0 {
		t.Fatalf("cm.push sp=%#x, want 0x2fe0", m.regs[2])
	}
	// ra is at the lowest address of the save area, then s0..s2 upward.
	if got := []uint32{m.read32(0x2ff0), m.read32(0x2ff4), m.read32(0x2ff8), m.read32(0x2ffc)}; got[0] != 0x1110 || got[1] != 0x2222 || got[2] != 0x3333 || got[3] != 0x4444 {
		t.Fatalf("cm.push saved memory = %#x, want [0x1110 0x2222 0x3333 0x4444]", got)
	}

	// Clobber the saved registers, then cm.popret {ra,s0-s2}, 32.
	m.regs[1], m.regs[8], m.regs[9], m.regs[18] = 0, 0, 0, 0
	next := exec16(0xbe76)
	if m.regs[1] != 0x1110 || m.regs[8] != 0x2222 || m.regs[9] != 0x3333 || m.regs[18] != 0x4444 {
		t.Fatalf("cm.popret restored ra/s0-s2 = %#x/%#x/%#x/%#x",
			m.regs[1], m.regs[8], m.regs[9], m.regs[18])
	}
	if m.regs[2] != 0x3000 {
		t.Fatalf("cm.popret sp=%#x, want 0x3000", m.regs[2])
	}
	if next != 0x1110 {
		t.Fatalf("cm.popret nextPC=%#x, want 0x1110", next)
	}

	// cm.push {ra}, -16 then cm.popretz {ra}, 16.
	m.regs[2] = 0x3000
	m.regs[1] = 0x2222
	exec16(0xb842)
	if m.regs[2] != 0x2ff0 || m.read32(0x2ffc) != 0x2222 {
		t.Fatalf("cm.push {ra} sp=%#x mem=%#x", m.regs[2], m.read32(0x2ffc))
	}
	m.regs[10] = 77
	next = exec16(0xbc42)
	if m.regs[2] != 0x3000 || m.regs[10] != 0 || next != 0x2222 {
		t.Fatalf("cm.popretz sp=%#x a0=%d next=%#x", m.regs[2], m.regs[10], next)
	}

	// cm.mvsa01 s0,s1: s0=a0, s1=a1; cm.mva01s s0,s1: a0=s0, a1=s1.
	m.regs[10], m.regs[11] = 0x11, 0x22
	exec16(0xac26)
	if m.regs[8] != 0x11 || m.regs[9] != 0x22 {
		t.Fatalf("cm.mvsa01 s0,s1 = %#x/%#x", m.regs[8], m.regs[9])
	}
	m.regs[8], m.regs[9] = 0x33, 0x44
	exec16(0xac66)
	if m.regs[10] != 0x33 || m.regs[11] != 0x44 {
		t.Fatalf("cm.mva01s s0,s1 = %#x/%#x", m.regs[10], m.regs[11])
	}
	// s2=x18, s7=x23 mapping and reversed order.
	m.regs[10], m.regs[11] = 0x55, 0x66
	exec16(0xad3e) // cm.mvsa01 s2,s7
	if m.regs[18] != 0x55 || m.regs[23] != 0x66 {
		t.Fatalf("cm.mvsa01 s2,s7 = %#x/%#x", m.regs[18], m.regs[23])
	}
	m.regs[18], m.regs[23] = 0x77, 0x88
	exec16(0xad7e) // cm.mva01s s2,s7
	if m.regs[10] != 0x77 || m.regs[11] != 0x88 {
		t.Fatalf("cm.mva01s s2,s7 = %#x/%#x", m.regs[10], m.regs[11])
	}

	// rlist=15 includes s0..s11 (nreg=13); verify the s10/s11 slots and
	// cm.pop without return.
	for i := 0; i < 13; i++ {
		m.regs[[13]uint32{1, 8, 9, 18, 19, 20, 21, 22, 23, 24, 25, 26, 27}[i]] = uint32(0x100 + i)
	}
	m.regs[2] = 0x4000
	exec16(0xb8fe) // cm.push {ra,s0-s11}, -112
	if m.regs[2] != 0x3f90 {
		t.Fatalf("cm.push rlist15 sp=%#x, want 0x3f90", m.regs[2])
	}
	if got := m.read32(0x3fcc); got != 0x100 {
		t.Fatalf("rlist15 ra slot = %#x, want 0x100", got)
	}
	if got := m.read32(0x3ffc); got != 0x10c {
		t.Fatalf("rlist15 s11 slot = %#x, want 0x10c", got)
	}
	for i := 0; i < 13; i++ {
		m.regs[[13]uint32{1, 8, 9, 18, 19, 20, 21, 22, 23, 24, 25, 26, 27}[i]] = 0
	}
	if next = exec16(0xbafe); next != 0x1002 { // cm.pop {ra,s0-s11}, 112 (rlist=15, spimm=3)
		t.Fatalf("cm.pop rlist15 nextPC=%#x, want 0x1002", next)
	}
	if m.regs[2] != 0x4000 || m.regs[1] != 0x100 || m.regs[27] != 0x10c {
		t.Fatalf("rlist15 pop sp/ra/s11 = %#x/%#x/%#x", m.regs[2], m.regs[1], m.regs[27])
	}
}

func TestRV32ZcmpWithLocalObjects(t *testing.T) {
	src := `
volatile int sink;
int g(int x) { sink = x; return x * 3 + 1; }
int (* volatile fp)(int) = g;
int f(int a, int b) {
    int arr[6];
    for (int i = 0; i < 6; i++) arr[i] = a + i * b;
    int x = arr[2] + arr[5];
    int y = fp(a);
    return x + y + arr[1] + b;
}
int main(int argc, char **argv) { return f(argc + 4, argc + 9) & 255; }
`
	for _, speed := range []bool{false, true} {
		elf, asm := buildFullCELFTarget(t, src, speed, "rv32imc_zba_zcb_zcmp", RV32Options{
			Compressed: true,
			Zba:        true,
			Zcmp:       true,
		})
		res, out, err := RunRV32ELFArgs(elf, []string{"prog"})
		if err != nil || res != 121 {
			t.Fatalf("speed=%v res=%d out=%q err=%v\n%s", speed, res, out, err, asm)
		}
		if !strings.Contains(asm, "\tcm.push ") || !strings.Contains(asm, "\tcm.popret ") {
			t.Fatalf("speed=%v: Zcmp not emitted for local-object function\n%s", speed, asm)
		}
	}
}

func TestRV32ZcmpLargeFrameAndLeaf(t *testing.T) {
	largeSrc := `
volatile int sink;
int g(int x) { sink = x; return x * 3 + 1; }
int (* volatile fp)(int) = g;
int f(int a, int b) {
    int arr[40];
    for (int i = 0; i < 40; i++) arr[i] = a + i * b;
    int x = arr[7] + arr[33];
    int y = fp(a);
    return x + y + arr[1] + b;
}
int main(int argc, char **argv) { return f(argc + 4, argc + 9) & 255; }
`
	leafSrc := `
volatile int sink;
int leaff(int a) {
    int arr[8];
    for (int i = 0; i < 8; i++) arr[i] = a + i * 3;
    sink = arr[3];
    return arr[3] + arr[6] + a;
}
int (* volatile fp)(int) = leaff;
int main(int argc, char **argv) { return fp(argc + 1) & 255; }
`
	for _, speed := range []bool{false, true} {
		elf, asm := buildFullCELFTarget(t, largeSrc, speed, "rv32imc_zba_zcb_zcmp", RV32Options{
			Compressed: true, Zba: true, Zcmp: true,
		})
		res, out, err := RunRV32ELFArgs(elf, []string{"prog"})
		if err != nil || res != 195 {
			t.Fatalf("large speed=%v res=%d out=%q err=%v\n%s", speed, res, out, err, asm)
		}
		if !strings.Contains(asm, "\tcm.push ") || !strings.Contains(asm, "\tcm.popret ") ||
			!strings.Contains(asm, "\taddi sp, sp, -") {
			t.Fatalf("large speed=%v: expected cm.push + extra sp adjust + cm.popret\n%s", speed, asm)
		}

		elf, asm = buildFullCELFTarget(t, leafSrc, speed, "rv32imc_zba_zcb_zcmp", RV32Options{
			Compressed: true, Zba: true, Zcmp: true,
		})
		res, out, err = RunRV32ELFArgs(elf, []string{"prog"})
		if err != nil || res != 33 {
			t.Fatalf("leaf speed=%v res=%d out=%q err=%v\n%s", speed, res, out, err, asm)
		}
		if !strings.Contains(asm, "\tcm.push ") || !strings.Contains(asm, "\tcm.popret ") {
			t.Fatalf("leaf speed=%v: expected cm.push/cm.popret for leaf frame\n%s", speed, asm)
		}
	}
}

func TestRV32ZcmpMovePairCodegen(t *testing.T) {
	src := `
volatile int sink;
int g(int a, int b) { sink = a; return a * 3 + b; }
int (* volatile fp)(int, int) = g;
int f(int a, int b) {
    int x = a * 7 + b;
    int y = fp(b, a);
    return x + y + a + b;
}
int (* volatile ffp)(int, int) = f;
int main(int argc, char **argv) { return ffp(argc + 4, argc + 9) & 255; }
`
	for _, speed := range []bool{false, true} {
		for _, zcmp := range []bool{false, true} {
			march := "rv32imc_zba_zcb"
			if zcmp {
				march += "_zcmp"
			}
			elf, asm := buildFullCELFTarget(t, src, speed, march, RV32Options{
				Compressed: true, Zba: true, Zcmp: zcmp,
			})
			res, out, err := RunRV32ELFArgs(elf, []string{"prog"})
			if err != nil || res != 95 {
				t.Fatalf("speed=%v zcmp=%v res=%d out=%q err=%v\n%s", speed, zcmp, res, out, err, asm)
			}
			hasMv := strings.Contains(asm, "\tcm.mvsa01 ")
			hasVa := strings.Contains(asm, "\tcm.mva01s ")
			if hasMv != zcmp || hasVa != zcmp {
				t.Fatalf("speed=%v zcmp=%v cm.mvsa01=%v cm.mva01s=%v\n%s",
					speed, zcmp, hasMv, hasVa, asm)
			}
		}
	}
}

func TestRV32ZcmpPrologueAndExecution(t *testing.T) {
	src := `
volatile int sink;
int g(int x) { sink = x; return x * 3 + 1; }
int (* volatile fp)(int) = g;
int f(int a, int b) {
    int x = a * 7 + b;
    int y = fp(a);
    return x + y + b;
}
int main(int argc, char **argv) { return f(argc + 4, argc + 9) & 255; }
`
	for _, speed := range []bool{false, true} {
		for _, zcmp := range []bool{false, true} {
			march := "rv32imc_zba_zcb"
			if zcmp {
				march += "_zcmp"
			}
			elf, asm := buildFullCELFTarget(t, src, speed, march, RV32Options{
				Compressed: true,
				Zba:        true,
				Zcmp:       zcmp,
			})
			res, out, err := RunRV32ELFArgs(elf, []string{"prog"})
			if err != nil || res != 71 {
				t.Fatalf("speed=%v zcmp=%v res=%d out=%q err=%v\n%s", speed, zcmp, res, out, err, asm)
			}
			hasPush := strings.Contains(asm, "\tcm.push ")
			hasPopret := strings.Contains(asm, "\tcm.popret ")
			if hasPush != zcmp || hasPopret != zcmp {
				t.Fatalf("speed=%v zcmp=%v cm.push=%v cm.popret=%v\n%s",
					speed, zcmp, hasPush, hasPopret, asm)
			}
		}
	}
}

func TestRV32ZcmpLeafMixedPalette(t *testing.T) {
	src := `
enum { FORCE_FULLC = 1 };
volatile int vx = 1;
int leaf(int a, int b, int c, int d, int e, int f, int g, int h) {
    int p = a * b + 1;
    int q = c * d + 2;
    int r = e * f + 3;
    int s = g * h + 4;
    int u = p ^ q;
    int v = r ^ s;
    return (a + b + c + d + e + f + g + h + p + q + r + s + u + v) & 255;
}
int tiny(int x) { return x + 1; }
int (* volatile fp)(int, int, int, int, int, int, int, int) = leaf;
int (* volatile tfp)(int) = tiny;
int main(int argc, char **argv) {
    return (fp(vx, vx + 1, vx + 2, vx + 3, vx + 4, vx + 5, vx + 6, vx + 7) +
            tfp(vx)) & 255;
}
`
	body := func(asm, fn string) string {
		start := strings.Index(asm, "\n"+fn+":\n")
		if start < 0 {
			return ""
		}
		start += len(fn) + 3
		end := strings.Index(asm[start:], "\n\t.size "+fn+",")
		if end < 0 {
			return asm[start:]
		}
		return asm[start : start+end]
	}
	for _, speed := range []bool{false, true} {
		for _, zcmp := range []bool{false, true} {
			march := "rv32imc_zba_zcb"
			if zcmp {
				march += "_zcmp"
			}
			elf, asm := buildFullCELFTarget(t, src, speed, march, RV32Options{
				Compressed: true,
				Zba:        true,
				Zcmp:       zcmp,
			})
			res, out, err := RunRV32ELFArgs(elf, []string{"prog"})
			if err != nil || res != 190 {
				t.Fatalf("speed=%v zcmp=%v res=%d out=%q err=%v\n%s",
					speed, zcmp, res, out, err, asm)
			}
			leafBody := body(asm, "leaf")
			tinyBody := body(asm, "tiny")
			if leafBody == "" || tinyBody == "" {
				t.Fatalf("speed=%v zcmp=%v: missing leaf/tiny body\n%s", speed, zcmp, asm)
			}
			if zcmp {
				if !strings.Contains(leafBody, "\tcm.push {ra, s") ||
					!strings.Contains(leafBody, "\tcm.popret ") {
					t.Fatalf("speed=%v: high-pressure leaf did not use Zcmp s-register frame\n%s",
						speed, leafBody)
				}
				if strings.Contains(leafBody, "\tlw ") || strings.Contains(leafBody, "\tsw ") {
					t.Fatalf("speed=%v: mixed leaf still spills to the stack\n%s",
						speed, leafBody)
				}
			} else if strings.Contains(leafBody, "\tcm.") {
				t.Fatalf("speed=%v zcmp=false: unexpected Zcmp in leaf\n%s", speed, leafBody)
			}
			if strings.Contains(tinyBody, "\tcm.") || strings.Contains(tinyBody, "\ts0") {
				t.Fatalf("speed=%v zcmp=%v: frameless tiny leaf gained a frame/register\n%s",
					speed, zcmp, tinyBody)
			}
		}
	}
}

func TestRV32MarchHasZcmp(t *testing.T) {
	cases := []struct {
		march string
		want  bool
	}{
		{"rv32imc", false},
		{"rv32imac_zba_zcb", false},
		{"rv32imac_zba_zcb_zcmp", true},
		{"rv32imac_zcb_zcmp", true},
		{"rv32imac_zce", true},
		{"rv32imac_zcmt", false},
		{"", false},
	}
	for _, tc := range cases {
		if got := RV32MarchHasZcmp(tc.march); got != tc.want {
			t.Errorf("RV32MarchHasZcmp(%q)=%v, want %v", tc.march, got, tc.want)
		}
	}
}
