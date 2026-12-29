package compiler

import (
	"strings"
	"testing"
)

func TestRV32SwitchLookup(t *testing.T) {
	src := `
enum { FORCE_FULLC = 1 };
volatile int vx = 0;
int map8(int x) {
    switch (x) {
    case 0: return -5;
    case 1: return 10;
    case 2: return 127;
    case 3: return -128;
    case 4: return 42;
    case 5: return 7;
    default: return 3;
    }
}
int map16(int x) {
    switch (x) {
    case 10: return 300;
    case 11: return 5000;
    case 12: return 65535;
    case 13: return 40000;
    case 14: return 1000;
    case 15: return 65000;
    default: return 999;
    }
}
int (* volatile p8)(int) = map8;
int (* volatile p16)(int) = map16;
int main(void) {
    int s = 0;
    for (int i = 0; i < 8; i++)
        s += p8(vx + i) * (i + 1);
    for (int i = 10; i < 18; i++)
        s += p16(vx + i) * (i + 1);
    return s & 255;
}
`
	var want int32
	for i := 0; i < 8; i++ {
		var v int32
		switch i {
		case 0:
			v = -5
		case 1:
			v = 10
		case 2:
			v = 127
		case 3:
			v = -128
		case 4:
			v = 42
		case 5:
			v = 7
		default:
			v = 3
		}
		want += v * int32(i+1)
	}
	for i := 10; i < 18; i++ {
		var v int32
		switch i {
		case 10:
			v = 300
		case 11:
			v = 5000
		case 12:
			v = 65535
		case 13:
			v = 40000
		case 14:
			v = 1000
		case 15:
			v = 65000
		default:
			v = 999
		}
		want += v * int32(i+1)
	}
	want &= 255

	configs := []struct {
		name  string
		march string
		opts  RV32Options
	}{
		{"full-z", "rv32imc_zba_zbb_zbs_zcb_zcmp", RV32Options{
			Compressed: true, Zba: true, Zcmp: true, Zbb: true, Zbs: true,
		}},
		{"plain-imc", "rv32imc", RV32Options{Compressed: true}},
	}
	for _, cfg := range configs {
		for _, speed := range []bool{false, true} {
			elf, asm := buildFullCELFTarget(t, src, speed, cfg.march, cfg.opts)
			res, out, err := RunRV32ELFArgs(elf, []string{"prog"})
			if err != nil || res != want {
				t.Fatalf("%s speed=%v res=%d want=%d out=%q err=%v\n%s",
					cfg.name, speed, res, want, out, err, asm)
			}
			if strings.Contains(asm, "_swtbl") {
				t.Fatalf("%s speed=%v: constant-return switch still uses a jump table\n%s", cfg.name, speed, asm)
			}
			for _, needle := range []string{"_lut", "\t.byte ", "\tlb ", "\t.short ", "\tlhu "} {
				if !strings.Contains(asm, needle) {
					t.Fatalf("%s speed=%v: missing %q in lookup assembly\n%s", cfg.name, speed, needle, asm)
				}
			}
		}
	}
}
