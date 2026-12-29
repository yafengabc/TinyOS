package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"toscc/internal/compiler"
)

func main() {
	target := flag.String("target", "rv32", "output target: ir | rir8 | rv32 | arm | thumb1 | pp | parse")
	out := flag.String("o", "", "output file (default stdout for ir/rv32)")
	pp := flag.Bool("pp", false, "preprocess source with clang -E before compiling")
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
		fmt.Fprintln(os.Stderr, "usage: toscc -target ir|rir8|rv32|arm|thumb1|pp [-pp] [-I dir] [-D name] [-o out] file.c")
		os.Exit(2)
	}
	srcPath := flag.Arg(0)
	var data []byte
	if *pp || *target == "pp" {
		text, err := compiler.PreprocessFile("clang", srcPath, incDirs, defines)
		if err != nil {
			fmt.Fprintf(os.Stderr, "toscc: %v\n", err)
			os.Exit(1)
		}
		data = []byte(text)
	} else {
		raw, err := os.ReadFile(srcPath)
		if err != nil {
			fmt.Fprintf(os.Stderr, "toscc: %v\n", err)
			os.Exit(1)
		}
		data = raw
	}
	var result []byte
	switch *target {
	case "pp":
		result = data
	case "parse":
		prog, err := compiler.ParseOnly(string(data))
		if err != nil {
			fail(srcPath, err)
		}
		msg := fmt.Sprintf("parsed %d functions, %d globals\n", len(prog.Funcs), len(prog.Globals))
		result = []byte(msg)
	case "ir":
		m, err := compiler.Compile(string(data))
		if err != nil {
			fail(srcPath, err)
		}
		result = []byte(compiler.DumpIR(m))
	case "rir8":
		m, err := compiler.CompileForBackendTarget(string(data), "rir8")
		if err != nil {
			fail(srcPath, err)
		}
		img, stats, err := compiler.GenerateRIR8(m)
		if err != nil {
			fail(srcPath, err)
		}
		result = img
		fmt.Fprintf(os.Stderr, "toscc: RIR8 %d bytes, %d IR, %d funcs, %d spills\n",
			stats.ImageBytes, stats.IRCount, stats.FuncCount, stats.Spills)
	case "rv32":
		m, err := compiler.CompileForBackend(string(data))
		if err != nil {
			fail(srcPath, err)
		}
		asm, stats, err := compiler.EmitRV32(m)
		if err != nil {
			fail(srcPath, err)
		}
		result = []byte(asm)
		fmt.Fprintf(os.Stderr, "toscc: RV32 assembly %d bytes\n", stats.AsmBytes)
	case "arm", "thumb1":
		m, err := compiler.CompileForBackendTarget(string(data), *target)
		if err != nil {
			fail(srcPath, err)
		}
		opts := compiler.ARMOptions{CPU: "cortex-m3"}
		label := "ARM Thumb-2"
		if *target == "thumb1" {
			opts = compiler.ARMOptions{CPU: "cortex-m0plus", Thumb1: true}
			label = "ARM Thumb-1"
		}
		asm, stats, err := compiler.EmitARM(m, opts)
		if err != nil {
			fail(srcPath, err)
		}
		result = []byte(asm)
		fmt.Fprintf(os.Stderr, "toscc: %s assembly %d bytes\n", label, stats.AsmBytes)
	default:
		fmt.Fprintf(os.Stderr, "toscc: unknown target %q\n", *target)
		os.Exit(2)
	}
	if *out == "" {
		os.Stdout.Write(result)
		return
	}
	if dir := filepath.Dir(*out); dir != "." {
		if err := os.MkdirAll(dir, 0755); err != nil {
			fmt.Fprintf(os.Stderr, "toscc: %v\n", err)
			os.Exit(1)
		}
	}
	if err := os.WriteFile(*out, result, 0644); err != nil {
		fmt.Fprintf(os.Stderr, "toscc: %v\n", err)
		os.Exit(1)
	}
}

func fail(srcPath string, err error) {
	if ce, ok := err.(*compiler.CompileError); ok {
		fmt.Fprintf(os.Stderr, "%s:%d: error: %s\n", srcPath, ce.Line, ce.Msg)
	} else {
		fmt.Fprintf(os.Stderr, "%s: error: %v\n", srcPath, err)
	}
	os.Exit(1)
}
