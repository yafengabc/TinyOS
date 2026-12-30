package build

import "strings"

/* Chip-layer facts: which architectures a chip can run and what the compiler
 * needs to target each.  Boards do not repeat these; board.conf names a chip
 * and the target's arch selects one of the entries below.  Adding a board on
 * an existing chip therefore needs no Go edit; adding a new chip is the only
 * change that belongs here.
 *
 * -march stays on the target: it is an image choice inside the chip's ISA
 * (rv32 and rv32nc run on the same hart).  Triple and -mcpu are silicon
 * facts and live here.
 *
 * The RP2350 is deliberately two ISAs: the same silicon boots Cortex-M33 or
 * Hazard3 RISC-V, and board.conf uses `chip = rp2350` for both. */

// ChipISA is the compiler-facing description of one architecture on a chip.
type ChipISA struct {
	Triple  string // clang target triple
	Machine string // -mcpu value, "" = compiler default
}

// Chip lists the ISAs a chip can run.
type Chip struct {
	Name string
	ISAs map[string]ChipISA // key: arch subdirectory ("arm", "rv32", ...)
}

var Chips = map[string]Chip{
	"pc":        {Name: "pc", ISAs: map[string]ChipISA{"x86": {Triple: "x86-freestanding"}}},
	"qemu-virt": {Name: "qemu-virt", ISAs: map[string]ChipISA{"rv32": {Triple: "riscv32-unknown-elf"}}},
	"qemu-mps2": {Name: "qemu-mps2", ISAs: map[string]ChipISA{"arm": {Triple: "thumbv7m-none-eabi", Machine: "cortex-m3"}}},
	"esp32c3":   {Name: "esp32c3", ISAs: map[string]ChipISA{"rv32": {Triple: "riscv32-unknown-elf"}}},
	"esp32c6":   {Name: "esp32c6", ISAs: map[string]ChipISA{"rv32": {Triple: "riscv32-unknown-elf"}}},
	"esp32p4":   {Name: "esp32p4", ISAs: map[string]ChipISA{"rv32": {Triple: "riscv32-unknown-elf"}}},
	"rp2040":    {Name: "rp2040", ISAs: map[string]ChipISA{"arm": {Triple: "armv6m-none-eabi", Machine: "cortex-m0plus"}}},
	"rp2350": {Name: "rp2350", ISAs: map[string]ChipISA{
		"arm":  {Triple: "thumbv8m.main-none-eabi", Machine: "cortex-m33"},
		"rv32": {Triple: "riscv32-unknown-elf"},
	}},
}

// isaFor returns the chip/ISA pair a target should compile for.
func isaFor(chip, arch string) (ChipISA, bool) {
	c, ok := Chips[chip]
	if !ok {
		return ChipISA{}, false
	}
	isa, ok := c.ISAs[arch]
	return isa, ok
}

// lldMachine is the ld.lld "-m" emulation name for a target arch.  Only the
// link step needs it: a bare lld (and "zig ld.lld") names the ELF machine by
// hand, where a clang driver would take it from the triple.
func lldMachine(arch string) string {
	switch arch {
	case "arm":
		return "armelf"
	case "rv32":
		return "elf32lriscv"
	case "x86":
		return "elf_i386"
	}
	return ""
}

// zigMachine spells an -mcpu value the way zig's target query wants it.  LLVM
// canonically names ARM cores with underscores (cortex_m33); clang's driver
// accepts only the dashed spelling (cortex-m33) and zig only the underscored
// one, so the same silicon fact has two renderings.  Anything else passes
// through unchanged.
func zigMachine(machine string) string {
	return strings.ReplaceAll(machine, "-", "_")
}

// zigTarget rewrites a clang triple into the spelling "zig cc" accepts, and
// returns the -mcpu value that goes with it.  Zig's -target parser knows bare
// architectures (thumb, arm, aarch64, ...) but not the ARM profile names the
// clang driver takes (armv6m, thumbv7m, thumbv8m.main): zig 0.17.1 answers
// those with "unknown architecture: 'thumbv8m.main'" and its architecture
// list.  A profile name is not information zig can be given at all, so the
// core moves out of the triple and into -mcpu, where zig has the full CPU
// table.  Every Cortex-M profile is Thumb-only, which is what the thumb
// architecture says.
//
// ok is false for triples zig already parses (riscv32-*, x86-*): callers keep
// the original spelling and clang's -mcpu form there.  The defaults below are
// the cores the standalone triples imply; they only apply when the chip entry
// names no CPU.
func zigTarget(triple, machine string) (zt, zm string, ok bool) {
	var def string
	switch {
	case strings.HasPrefix(triple, "armv6m"), strings.HasPrefix(triple, "thumbv6m"):
		def = "cortex_m0plus"
	case strings.HasPrefix(triple, "thumbv7m"):
		def = "cortex_m3"
	case strings.HasPrefix(triple, "thumbv7em"):
		def = "cortex_m4"
	case strings.HasPrefix(triple, "thumbv8m.main"):
		def = "cortex_m33"
	case strings.HasPrefix(triple, "thumbv8m.base"):
		def = "cortex_m23"
	default:
		return "", "", false
	}
	zm = zigMachine(machine)
	if zm == "" {
		zm = def
	}
	return "thumb-freestanding-eabi", zm, true
}
