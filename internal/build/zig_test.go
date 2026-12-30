package build

import "testing"

// The zig driver takes neither clang's ARM profile triples nor clang's dashed
// CPU names, so both are rewritten on the way to "zig cc".  These are the
// spellings a real zig 0.17.1 accepts (it answers the clang forms with
// "unknown architecture" / an unknown -mcpu list), so a table that drifts here
// breaks every ARM build that lands on a machine with zig on PATH.
func TestZigTarget(t *testing.T) {
	cases := []struct {
		triple, machine string
		wantTriple      string
		wantMachine     string
		wantOK          bool
	}{
		{"thumbv8m.main-none-eabi", "cortex-m33", "thumb-freestanding-eabi", "cortex_m33", true},
		{"thumbv8m.main-none-eabi", "", "thumb-freestanding-eabi", "cortex_m33", true},
		{"thumbv8m.base-none-eabi", "", "thumb-freestanding-eabi", "cortex_m23", true},
		{"thumbv7m-none-eabi", "cortex-m3", "thumb-freestanding-eabi", "cortex_m3", true},
		{"thumbv7em-none-eabi", "", "thumb-freestanding-eabi", "cortex_m4", true},
		{"armv6m-none-eabi", "cortex-m0plus", "thumb-freestanding-eabi", "cortex_m0plus", true},
		// zig parses these itself: keep the spelling and clang's -mcpu form.
		{"riscv32-unknown-elf", "", "", "", false},
		{"x86-freestanding", "", "", "", false},
	}
	for _, c := range cases {
		zt, zm, ok := zigTarget(c.triple, c.machine)
		if ok != c.wantOK || zt != c.wantTriple || zm != c.wantMachine {
			t.Errorf("zigTarget(%q, %q) = %q, %q, %v; want %q, %q, %v",
				c.triple, c.machine, zt, zm, ok, c.wantTriple, c.wantMachine, c.wantOK)
		}
	}
}

// zig cc maps -Oz onto its -Os mode, which cost rcc 19 KiB when the pinned -Oz
// went through unchanged.  Only zig gets the two-flag spelling.
func TestOptArgsOz(t *testing.T) {
	zig := &Builder{TC: Toolchain{UsesZig: true}}
	clang := &Builder{TC: Toolchain{}}

	if got := zig.optArgs("-Oz"); len(got) != 3 || got[0] != "-Os" || got[1] != "-Xclang" || got[2] != "-Oz" {
		t.Errorf("zig -Oz = %q; want [-Os -Xclang -Oz]", got)
	}
	if got := clang.optArgs("-Oz"); len(got) != 1 || got[0] != "-Oz" {
		t.Errorf("clang -Oz = %q; want [-Oz]", got)
	}
	for _, lvl := range []string{"-O0", "-O1", "-O2", "-Os", "-Og"} {
		if got := zig.optArgs(lvl); len(got) != 1 || got[0] != lvl {
			t.Errorf("zig %s = %q; want [%s]", lvl, got, lvl)
		}
	}
}
