// aot compiles a full-C source file (including rvm.c with the compat headers)
// all the way to a linked freestanding ELF for RV32, ARM Thumb-2 or Thumb-1.
package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"toscc/internal/compiler"
)

func main() {
	out := flag.String("o", "a.out.elf", "output ELF path")
	target := flag.String("target", "rv32", "target: rv32 | arm | thumb1")
	runtimeSrc := flag.String("runtime", "", "freestanding runtime C source (default depends on -target)")
	cc := flag.String("cc", "clang", "clang executable")
	lld := flag.String("lld", "ld.lld", "ld.lld executable")
	march := flag.String("march", "rv32imc", "RV32 ISA for our assembly")
	work := flag.String("work", "", "directory for intermediate files (default: alongside output)")
	var incDirs, defines []string
	flag.Func("I", "preprocessor include directory (repeatable)", func(s string) error {
		incDirs = append(incDirs, s)
		return nil
	})
	flag.Func("D", "preprocessor definition (repeatable)", func(s string) error {
		defines = append(defines, s)
		return nil
	})
	flag.Parse()
	if flag.NArg() != 1 {
		fmt.Fprintln(os.Stderr, "usage: aot [-target rv32|arm|thumb1] [-o out.elf] [-runtime runtime.c] [-I dir] [-D name] source.c")
		os.Exit(2)
	}
	isARM := *target == "arm" || *target == "thumb1"
	if *target != "rv32" && !isARM {
		fmt.Fprintf(os.Stderr, "aot: unknown target %q\n", *target)
		os.Exit(2)
	}
	thumb1 := *target == "thumb1"
	if *runtimeSrc == "" {
		if isARM {
			*runtimeSrc = "runtime/arm_runtime.c"
		} else {
			*runtimeSrc = "runtime/rv32_runtime.c"
		}
	}
	srcPath := flag.Arg(0)
	workDir := *work
	if workDir == "" {
		workDir = filepath.Dir(*out)
		if workDir == "" {
			workDir = "."
		}
	}
	if err := os.MkdirAll(workDir, 0755); err != nil {
		fmt.Fprintln(os.Stderr, "aot:", err)
		os.Exit(1)
	}
	if err := os.MkdirAll(filepath.Dir(*out), 0755); err != nil && filepath.Dir(*out) != "." {
		fmt.Fprintln(os.Stderr, "aot:", err)
		os.Exit(1)
	}

	if isARM {
		triple, cpu := "thumbv7m-none-eabi", "cortex-m3"
		opts := compiler.ARMOptions{CPU: "cortex-m3"}
		if thumb1 {
			triple, cpu = "thumbv6m-none-eabi", "cortex-m0plus"
			opts = compiler.ARMOptions{CPU: "cortex-m0plus", Thumb1: true}
		}
		text, err := compiler.PreprocessFileFor(*cc, srcPath, incDirs, defines,
			"--target="+triple, "-mcpu="+cpu, "-mthumb")
		if err != nil {
			fmt.Fprintln(os.Stderr, "aot:", err)
			os.Exit(1)
		}
		m, err := compiler.CompileForBackendTarget(text, *target)
		if err != nil {
			fail(srcPath, err)
		}
		asm, _, err := compiler.EmitARM(m, opts)
		if err != nil {
			fmt.Fprintln(os.Stderr, "aot:", err)
			os.Exit(1)
		}
		tc := &compiler.Toolchain{Clang: *cc, Lld: *lld, ARMThumb1: thumb1}
		codeObj, err := tc.AssembleARMObject(asm, workDir, "code")
		if err != nil {
			fmt.Fprintln(os.Stderr, "aot:", err)
			os.Exit(1)
		}
		rtObj, err := tc.CompileARMCToObject(*runtimeSrc, workDir, "runtime")
		if err != nil {
			fmt.Fprintln(os.Stderr, "aot:", err)
			os.Exit(1)
		}
		if err := tc.LinkARMObjects([]string{codeObj, rtObj}, *out, workDir, "aot"); err != nil {
			fmt.Fprintln(os.Stderr, "aot:", err)
			os.Exit(1)
		}
		fmt.Fprintf(os.Stderr, "aot: %s -> %s (%s: %d functions, %d globals, %d bytes asm)\n",
			srcPath, *out, *target, len(m.Funcs), len(m.Globals), len(asm))
		return
	}

	text, err := compiler.PreprocessFile(*cc, srcPath, incDirs, defines)
	if err != nil {
		fmt.Fprintln(os.Stderr, "aot:", err)
		os.Exit(1)
	}
	m, err := compiler.CompileForBackend(text)
	if err != nil {
		fail(srcPath, err)
	}
	asm, _, err := compiler.EmitRV32Opts(m, compiler.RV32Options{
		Compressed: strings.Contains(*march, "c"),
		Zba:        compiler.RV32MarchHasZba(*march),
		Zcmp:       compiler.RV32MarchHasZcmp(*march),
		Zbb:        compiler.RV32MarchHasZbb(*march),
		Zbs:        compiler.RV32MarchHasZbs(*march),
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, "aot:", err)
		os.Exit(1)
	}
	tc := &compiler.Toolchain{Clang: *cc, Lld: *lld, March: *march}
	codeObj, err := tc.AssembleObject(asm, workDir, "code")
	if err != nil {
		fmt.Fprintln(os.Stderr, "aot:", err)
		os.Exit(1)
	}
	rtObj, err := tc.CompileCToObject(*runtimeSrc, workDir, "runtime")
	if err != nil {
		fmt.Fprintln(os.Stderr, "aot:", err)
		os.Exit(1)
	}
	if err := tc.LinkRV32Objects([]string{codeObj, rtObj}, *out, workDir, "aot"); err != nil {
		fmt.Fprintln(os.Stderr, "aot:", err)
		os.Exit(1)
	}
	fmt.Fprintf(os.Stderr, "aot: %s -> %s (%d functions, %d globals, %d bytes asm)\n",
		srcPath, *out, len(m.Funcs), len(m.Globals), len(asm))
}

func fail(srcPath string, err error) {
	if ce, ok := err.(*compiler.CompileError); ok {
		fmt.Fprintf(os.Stderr, "%s:%d: error: %s\n", srcPath, ce.Line, ce.Msg)
	} else {
		fmt.Fprintf(os.Stderr, "%s: error: %v\n", srcPath, err)
	}
	os.Exit(1)
}
