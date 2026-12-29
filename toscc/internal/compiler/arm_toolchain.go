package compiler

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const armTriple = "thumbv7m-none-eabi"
const armCPU = "cortex-m3"

const armStartAsm = `
	.syntax unified
	.thumb
	.section .vectors,"a",%progbits
	.balign 4
	.word 0x20400000
	.word reset

	.section .text.startup,"ax",%progbits
	.globl reset
	.type reset, %function
	.thumb_func
reset:
	ldr r0, =__data_start
	ldr r1, =__data_end
	ldr r2, =__data_load
1:	cmp r0, r1
	bhs 2f
	ldr r3, [r2]
	str r3, [r0]
	adds r2, r2, #4
	adds r0, r0, #4
	b 1b
2:	ldr r0, =__bss_start
	ldr r1, =__bss_end
	movs r3, #0
3:	cmp r0, r1
	bhs 4f
	str r3, [r0]
	adds r0, r0, #4
	b 3b
4:	bl __arm_start
5:	b 5b
	.ltorg
	.size reset, .-reset
`

const armLinkScript = `ENTRY(reset)
MEMORY
{
  FLASH (rx)  : ORIGIN = 0x00000000, LENGTH = 4M
  RAM   (rwx) : ORIGIN = 0x20000000, LENGTH = 4M
}
SECTIONS
{
  .text : {
    KEEP(*(.vectors))
    *(.text.startup)
    *(.text*)
    *(.rodata*)
    . = ALIGN(4);
  } > FLASH
  .data : {
    __data_start = .;
    *(.data*)
    . = ALIGN(4);
    __data_end = .;
  } > RAM AT > FLASH
  __data_load = LOADADDR(.data);
  .bss (NOLOAD) : {
    __bss_start = .;
    *(.bss*)
    *(COMMON)
    . = ALIGN(8);
    __bss_end = .;
  } > RAM
  /DISCARD/ : {
    *(.comment)
    *(.ARM.exidx*)
    *(.ARM.attributes)
    *(.note*)
    *(.eh_frame*)
  }
}
`

func (tc *Toolchain) armClangFlags() []string {
	if tc.ARMThumb1 {
		return []string{"--target=thumbv6m-none-eabi", "-mcpu=cortex-m0plus", "-mthumb", "-mabi=aapcs"}
	}
	return []string{"--target=" + armTriple, "-mcpu=" + armCPU, "-mthumb", "-mabi=aapcs"}
}

func (tc *Toolchain) clangName() string {
	if tc.Clang == "" {
		return "clang"
	}
	return tc.Clang
}

func (tc *Toolchain) lldName() string {
	if tc.Lld == "" {
		return "ld.lld"
	}
	return tc.Lld
}

// AssembleARMObject assembles Thumb-2 assembly text into an ARM ELF object.
func (tc *Toolchain) AssembleARMObject(asm, workDir, name string) (string, error) {
	asmPath := filepath.Join(workDir, name+".s")
	if err := os.WriteFile(asmPath, []byte(asm), 0644); err != nil {
		return "", err
	}
	obj := filepath.Join(workDir, name+".o")
	args := tc.armClangFlags()
	args = append(args, "-c", asmPath, "-o", obj)
	if out, err := runCmd(tc.clangName(), args...); err != nil {
		return "", fmt.Errorf("arm assembler failed: %v\n%s", err, out)
	}
	return obj, nil
}

// CompileARMCToObject compiles a freestanding ARM C file (e.g. the runtime).
func (tc *Toolchain) CompileARMCToObject(srcPath, workDir, name string) (string, error) {
	obj := filepath.Join(workDir, name+".o")
	args := tc.armClangFlags()
	args = append(args,
		"-Oz", "-ffreestanding", "-fno-builtin", "-fno-stack-protector",
		"-fno-asynchronous-unwind-tables", "-fno-unwind-tables", "-fno-ident",
		"-ffunction-sections", "-fdata-sections",
		"-c", srcPath, "-o", obj)
	if out, err := runCmd(tc.clangName(), args...); err != nil {
		return "", fmt.Errorf("arm C compile failed: %v\n%s", err, out)
	}
	return obj, nil
}

// LinkARMObjects links the shared ARM vector/startup object with objs.
func (tc *Toolchain) LinkARMObjects(objs []string, outElf, workDir, tag string) error {
	startS := filepath.Join(workDir, tag+".start.s")
	startO := filepath.Join(workDir, tag+".start.o")
	ld := filepath.Join(workDir, tag+".ld")
	if err := os.WriteFile(startS, []byte(armStartAsm), 0644); err != nil {
		return err
	}
	if err := os.WriteFile(ld, []byte(armLinkScript), 0644); err != nil {
		return err
	}
	args := tc.armClangFlags()
	args = append(args, "-c", startS, "-o", startO)
	if out, err := runCmd(tc.clangName(), args...); err != nil {
		return fmt.Errorf("assembling ARM startup failed: %v\n%s", err, out)
	}
	linkArgs := []string{"-m", "armelf", "-T", ld, "--gc-sections", "-s", "-o", outElf, startO}
	linkArgs = append(linkArgs, objs...)
	if out, err := runCmd(tc.lldName(), linkArgs...); err != nil {
		return fmt.Errorf("arm link failed: %v\n%s", err, out)
	}
	return nil
}

// CompileClangARM compiles a C file to an ARM object with clang -Oz for the
// mps2 Cortex-M3 target (used as the size baseline).
func (tc *Toolchain) CompileClangARM(srcPath, workDir, name, extraDef string) (string, error) {
	obj := filepath.Join(workDir, name+".clang.o")
	args := tc.armClangFlags()
	args = append(args,
		"-Oz", "-ffreestanding", "-fno-builtin", "-fno-asynchronous-unwind-tables",
		"-fno-unwind-tables", "-fno-stack-protector", "-fno-ident", "-fno-common",
		"-c", srcPath, "-o", obj)
	if extraDef != "" {
		args = append([]string{"-D" + extraDef}, args...)
	}
	if out, err := runCmd(tc.clangName(), args...); err != nil {
		return "", fmt.Errorf("clang ARM compile failed: %v\n%s", err, out)
	}
	return obj, nil
}

var armResultRe = regexp.MustCompile(`result=(-?\d+)`)

// RunARMELF runs an ARM ELF under QEMU mps2-an385 with semihosting and returns
// main's result (printed by runtime/arm_runtime.c) plus captured output.
func RunARMELF(path string) (int32, string, error) {
	qemu, err := exec.LookPath("qemu-system-arm")
	if err != nil {
		return 0, "", fmt.Errorf("qemu-system-arm not found: %w", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, qemu,
		"-machine", "mps2-an385", "-cpu", "cortex-m3",
		"-nographic", "-semihosting", "-kernel", path)
	out, err := cmd.CombinedOutput()
	if ctx.Err() != nil {
		return 0, string(out), fmt.Errorf("arm run timed out: %w", ctx.Err())
	}
	if err != nil {
		return 0, string(out), fmt.Errorf("qemu-system-arm failed: %v\n%s", err, out)
	}
	text := strings.ReplaceAll(string(out), "\r\n", "\n")
	all := armResultRe.FindAllStringSubmatch(text, -1)
	if len(all) == 0 {
		return 0, text, fmt.Errorf("no result= line in ARM output: %q", text)
	}
	v, _ := strconv.Atoi(all[len(all)-1][1])
	return int32(v), text, nil
}
