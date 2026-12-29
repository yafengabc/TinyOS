package compiler

import (
	"bytes"
	"debug/elf"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// Toolchain wraps the external clang (assembler + baseline compiler) and
// ld.lld (linker) used by the validation harness. The compiler itself only
// needs clang for assembling our generated RV32 assembly and for the clang
// -Oz size baseline.
type Toolchain struct {
	Clang     string
	Lld       string
	March     string // target ISA for assembling our RV32 output, e.g. rv32im or rv32imc
	ARMThumb1 bool   // use ARMv6-M / Thumb-1 flags instead of ARMv7-M Thumb-2
}

func NewToolchain() *Toolchain {
	return &Toolchain{Clang: "clang", Lld: "ld.lld", March: "rv32imc"}
}

const rvStartAsm = `
	.section .text.start,"ax",@progbits
	.globl _start
	.type _start,@function
_start:
	lw a0, 0(sp)
	addi a1, sp, 4
	lui tp, %hi(__rv_globals)
	addi tp, tp, %lo(__rv_globals)
	lui gp, %hi(__rv_globals2 + 2048)
	addi gp, gp, %lo(__rv_globals2 + 2048)
	call main
	mv s0, a0
	.weak __rv_atexit_run
	la t0, __rv_atexit_run
	beqz t0, 1f
	jalr ra, 0(t0)
1:
	mv a0, s0
	li a7, 93
	ecall
	.size _start, .-_start
`

const rvLinkScript = `ENTRY(_start)
SECTIONS
{
  . = 0x10000;
  .text.start : { *(.text.start) }
  .text : { *(.text) *(.text.*) }
  .rodata : { *(.rodata) *(.rodata.*) *(.srodata) *(.srodata.*) }
  .data : {
    . = ALIGN(4);
    KEEP(*(.rvneg)) KEEP(*(.rvneg.*))
    __rv_globals = .;
    KEEP(*(.rvdata)) KEEP(*(.rvdata.*))
    *(.data) *(.data.*) *(.sdata) *(.sdata.*)
  }
  .bss : {
    . = ALIGN(4);
    __rv_globals2 = .;
    KEEP(*(.rvbss2)) KEEP(*(.rvbss2.*))
    *(.bss) *(.bss.*) *(.sbss) *(.sbss.*) *(COMMON)
  }
  /DISCARD/ : { *(.comment) *(.note*) *(.riscv.attributes) *(.eh_frame*) }
}
`

// compileCWithClang compiles a C file with clang -Oz for RV32IM and links it
// with the shared startup object. Returns the linked ELF path.
func (tc *Toolchain) CompileClang(srcPath, workDir, name, march string) (string, error) {
	obj := filepath.Join(workDir, name+".clang.o")
	args := []string{
		"--target=riscv32-unknown-elf", "-march=" + march, "-mabi=ilp32",
		"-Oz", "-ffreestanding", "-fno-builtin", "-fno-asynchronous-unwind-tables",
		"-fno-unwind-tables", "-fno-stack-protector", "-fno-ident", "-fno-common",
		"-c", srcPath, "-o", obj,
	}
	if out, err := runCmd(tc.Clang, args...); err != nil {
		return "", fmt.Errorf("clang compile failed: %v\n%s", err, out)
	}
	outElf := filepath.Join(workDir, name+".clang.elf")
	if err := tc.linkRV32(obj, outElf, workDir, name+".clang"); err != nil {
		return "", err
	}
	return outElf, nil
}

func (tc *Toolchain) march() string {
	if tc.March == "" {
		return "rv32im"
	}
	return tc.March
}

// AssembleObject assembles RV32 assembly text into an object file.
func (tc *Toolchain) AssembleObject(asm, workDir, name string) (string, error) {
	asmPath := filepath.Join(workDir, name+".s")
	if err := os.WriteFile(asmPath, []byte(asm), 0644); err != nil {
		return "", err
	}
	obj := filepath.Join(workDir, name+".o")
	args := []string{
		"--target=riscv32-unknown-elf", "-march=" + tc.march(), "-mabi=ilp32",
		"-c", asmPath, "-o", obj,
	}
	if out, err := runCmd(tc.Clang, args...); err != nil {
		return "", fmt.Errorf("assembler failed: %v\n%s", err, out)
	}
	return obj, nil
}

// CompileCToObject compiles a freestanding C file (e.g. the RV32 runtime) to
// an object with clang, using the same target ABI as generated code.
func (tc *Toolchain) CompileCToObject(srcPath, workDir, name string) (string, error) {
	obj := filepath.Join(workDir, name+".o")
	args := []string{
		"--target=riscv32-unknown-elf", "-march=" + tc.march(), "-mabi=ilp32",
		"-Oz", "-ffreestanding", "-fno-builtin", "-fno-stack-protector",
		"-fno-asynchronous-unwind-tables", "-fno-unwind-tables", "-fno-ident",
		"-ffunction-sections", "-fdata-sections",
		"-c", srcPath, "-o", obj,
	}
	if out, err := runCmd(tc.Clang, args...); err != nil {
		return "", fmt.Errorf("runtime compile failed: %v\n%s", err, out)
	}
	return obj, nil
}

// AssembleLinkRV32 assembles our RV32 assembly and links it with the startup
// object. Returns the linked ELF path.
func (tc *Toolchain) AssembleLinkRV32(asm string, workDir, name string) (string, error) {
	obj, err := tc.AssembleObject(asm, workDir, name)
	if err != nil {
		return "", err
	}
	outElf := filepath.Join(workDir, name+".elf")
	if err := tc.LinkRV32Objects([]string{obj}, outElf, workDir, name); err != nil {
		return "", err
	}
	return outElf, nil
}

func (tc *Toolchain) linkRV32(codeObj, outElf, workDir, tag string) error {
	return tc.LinkRV32Objects([]string{codeObj}, outElf, workDir, tag)
}

// LinkRV32Objects links the shared startup object plus the given objects into
// a static RV32 ELF using the project's freestanding linker script.
func (tc *Toolchain) LinkRV32Objects(objs []string, outElf, workDir, tag string) error {
	march := tc.march()
	startS := filepath.Join(workDir, tag+".start.s")
	startO := filepath.Join(workDir, tag+".start.o")
	ld := filepath.Join(workDir, tag+".ld")
	if err := os.WriteFile(startS, []byte(rvStartAsm), 0644); err != nil {
		return err
	}
	if err := os.WriteFile(ld, []byte(rvLinkScript), 0644); err != nil {
		return err
	}
	if out, err := runCmd(tc.Clang, "--target=riscv32-unknown-elf", "-march="+march, "-mabi=ilp32", "-c", startS, "-o", startO); err != nil {
		return fmt.Errorf("assembling startup failed: %v\n%s", err, out)
	}
	args := []string{"-m", "elf32lriscv", "-T", ld, "--gc-sections", "--icf=all", "-s", "-o", outElf, startO}
	args = append(args, objs...)
	if out, err := runCmd(tc.Lld, args...); err != nil {
		return fmt.Errorf("link failed: %v\n%s", err, out)
	}
	return nil
}

func runCmd(name string, args ...string) (string, error) {
	cmd := exec.Command(name, args...)
	var buf bytes.Buffer
	cmd.Stdout = &buf
	cmd.Stderr = &buf
	err := cmd.Run()
	return strings.TrimSpace(buf.String()), err
}

// RVTextSize returns the size in bytes of the output .text section (the
// compiled functions, excluding the shared .text.start startup stub).
func RVTextSize(elfPath string) (uint64, error) {
	f, err := elf.Open(elfPath)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	sec := f.Section(".text")
	if sec == nil {
		return 0, fmt.Errorf("%s: no .text section", elfPath)
	}
	return sec.Size, nil
}

// EntryOf returns the ELF entry point (virtual address).
func EntryOf(elfPath string) (uint64, error) {
	f, err := elf.Open(elfPath)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	return f.Entry, nil
}
