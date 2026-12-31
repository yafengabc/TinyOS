package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"toscc/internal/compiler"
	"toscc/internal/tinyos"
	"tosfmt"
)

func main() {
	target := flag.String("target", "rv32", "output target: ir | rir8 | rv32 | arm | thumb1 | pp | parse")
	out := flag.String("o", "", "output file (default stdout for ir/rv32)")
	pp := flag.Bool("pp", false, "preprocess source with the built-in C preprocessor before compiling")
	allowNoMain := flag.Bool("allow-no-main", false, "compile a library/runtime translation unit without main()")
	tinyosPIE := flag.Bool("tinyos-pie", false, "emit TinyOS PIE-style per-translation-unit RV32 data bases")
	tosRoot := flag.String("tos", "", "TinyOS checkout root; build a TinyOS user .tos program (M1 prototype)")
	clangPath := flag.String("clang", "clang", "deprecated: ignored (built-in preprocessor/assembler are used)")
	lldPath := flag.String("lld", "ld.lld", "deprecated: ignored (built-in linker is used)")
	keep := flag.Bool("keep", false, "keep temporary build directory")
	workDir := flag.String("work", "", "explicit work directory for TinyOS build")
	stackDefault := flag.Int("stack-default", 4096, "stack bytes assumed when a TinyOS program declares no TOS_STACK")
	optO2 := flag.Bool("O2", false, "speed-oriented code generation (default is size-oriented Os/Oz)")
	flag.Bool("Os", false, "size-oriented code generation (default; accepted for compatibility)")
	flag.Bool("Oz", false, "size-oriented code generation (default; accepted for compatibility)")
	noRVC := flag.Bool("no-rvc", false, "assemble TinyOS user code without RVC compressed instructions")
	rvcFallback := flag.Bool("rvc-fallback", false, "retry a TinyOS build without RVC when an instruction straddles a 4 KiB PMP page (RP2350RV/ESP32-C6)")
	zba := flag.Bool("zba", false, "emit Zba address-generation instructions for -target rv32 (requires a Zba assembler target, e.g. rv32imac_zba)")
	zcmp := flag.Bool("zcmp", false, "emit Zcmp push/pop prologue/epilogue instructions for -target rv32 (requires a Zcmp assembler target)")
	zbb := flag.Bool("zbb", false, "emit Zbb bit-manipulation instructions for -target rv32 (requires a Zbb assembler target)")
	zbs := flag.Bool("zbs", false, "emit Zbs single-bit instructions for -target rv32 (requires a Zbs assembler target)")
	packOnly := flag.Bool("pack", false, "wrap an already linked ELF in LZ4TOS")
	preOnly := flag.Bool("E", false, "preprocess only")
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
	if flag.NArg() < 1 {
		fmt.Fprintln(os.Stderr, "usage: toscc -target ir|rir8|rv32|arm|thumb1|pp [-pp] [-I dir] [-D name] [-o out] file.c|dir|file.o ...")
		os.Exit(2)
	}
	args := flag.Args()
	srcPath := args[0]
	if *packOnly {
		if len(args) != 1 {
			fmt.Fprintln(os.Stderr, "toscc: -pack expects one ELF input")
			os.Exit(2)
		}
		out := *out
		if out == "" {
			out = strings.TrimSuffix(srcPath, filepath.Ext(srcPath)) + ".tos"
		}
		res, err := tosfmt.Pack(srcPath, out)
		if err != nil {
			fmt.Fprintf(os.Stderr, "toscc: pack: %v\n", err)
			os.Exit(1)
		}
		fmt.Fprintf(os.Stderr, "toscc: %s: %d -> %d bytes (LZ4TOS, hint %d/%d/%d)\n",
			out, res.RawSize, res.CompSize, res.Hint.Span, res.Hint.StackAsk, res.Hint.HeapAsk)
		return
	}
	// SDK / CLI compatibility: `toscc -target esp32c3 -o hello.tos user.c`
	// without -tos uses the TinyOS build driver when a TinyOS checkout can be
	// found from the working directory. Compiler-only uses that emit `.s`,
	// IR or stdout keep the raw compiler path.
	if *tosRoot == "" && !*packOnly && !*preOnly &&
		strings.EqualFold(filepath.Ext(*out), ".tos") {
		*tosRoot = "."
	}
	if *preOnly && *tosRoot != "" {
		if len(args) != 1 {
			fmt.Fprintln(os.Stderr, "toscc: -E expects one source file")
			os.Exit(2)
		}
		text, err := tinyos.Preprocess(tinyos.Options{
			TOSRoot: *tosRoot, Source: srcPath, Clang: *clangPath,
			Target: *target, Speed: *optO2, IncludeDirs: incDirs, Defines: defines,
		})
		if err != nil {
			fmt.Fprintf(os.Stderr, "toscc: %v\n", err)
			os.Exit(1)
		}
		if *out == "" {
			os.Stdout.WriteString(text)
			return
		}
		if err := os.WriteFile(*out, []byte(text), 0o644); err != nil {
			fmt.Fprintf(os.Stderr, "toscc: %v\n", err)
			os.Exit(1)
		}
		return
	}
	if *tosRoot != "" {
		res, err := tinyos.Build(tinyos.Options{
			TOSRoot: *tosRoot, Source: srcPath, Sources: args, Output: *out,
			Clang: *clangPath, LLD: *lldPath, WorkDir: *workDir, Keep: *keep,
			StackDefault: *stackDefault, NoRVC: *noRVC, RVCFallback: *rvcFallback,
			Target: *target, Speed: *optO2, IncludeDirs: incDirs, Defines: defines,
		})
		if err != nil {
			fmt.Fprintf(os.Stderr, "toscc: %v\n", err)
			os.Exit(1)
		}
		if res.PagePads > 0 {
			fmt.Fprintf(os.Stderr, "toscc: %s: applied %d 4 KiB page fixup(s), keeping RVC\n",
				srcPath, res.PagePads)
		}
		if res.RVCFallback {
			fmt.Fprintf(os.Stderr, "toscc: %s: %d-byte instruction at 0x%08x crossed a 4 KiB page; rebuilt without RVC\n",
				srcPath, res.StraddleSize, res.StraddleAddr)
		}
		fmt.Fprintf(os.Stderr, "toscc: built %s (LZ4TOS %d -> %d bytes, hint %d/%d/%d%s)\n",
			res.TOSPath, res.RawSize, res.CompSize, res.Span, res.StackAsk, res.HeapAsk,
			map[bool]string{true: ", no-rvc"}[res.NoRVC])
		return
	}
	if len(args) != 1 {
		fmt.Fprintln(os.Stderr, "usage: toscc -target ir|rir8|rv32|arm|thumb1|pp [-pp] [-I dir] [-D name] [-o out] file.c")
		os.Exit(2)
	}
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
		m, err := compiler.CompileSpeed(string(data), *optO2)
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
		m, err := compiler.CompileForBackendTargetOptionsSpeed(string(data), "rv32", *allowNoMain, *optO2)
		if err != nil {
			fail(srcPath, err)
		}
		asm, stats, err := compiler.EmitRV32Opts(m, compiler.RV32Options{Compressed: true, TinyOSPIE: *tinyosPIE, Speed: *optO2, Zba: *zba, Zcmp: *zcmp, Zbb: *zbb, Zbs: *zbs})
		if err != nil {
			fail(srcPath, err)
		}
		result = []byte(asm)
		fmt.Fprintf(os.Stderr, "toscc: RV32 assembly %d bytes\n", stats.AsmBytes)
	case "arm", "thumb1":
		m, err := compiler.CompileForBackendTargetOptions(string(data), *target, *allowNoMain)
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
