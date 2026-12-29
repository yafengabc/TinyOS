// tosccprobe is the M0 TinyOS compatibility probe for toscc (the renamed
// rv32c compiler core). It preprocesses TinyOS user/*.c with clang, runs the
// toscc front end/code generator in-process, assembles the resulting ASM with
// clang, and reports compile coverage plus .text size against clang -Oz.
//
// It is intentionally a probe, not the final TinyOS driver: clang is used for
// preprocessing/assembling and the compatibility defines mimic goc32's
// preprocessor tolerance for headers until that support is ported.
package main

import (
	"debug/elf"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"

	"toscc/internal/compiler"
)

type result struct {
	File      string `json:"file"`
	Status    string `json:"status"` // ok, no-main, pp-error, compile-error, asm-error
	Error     string `json:"error,omitempty"`
	AsmBytes  int    `json:"asm_bytes,omitempty"`
	TosccText int    `json:"toscc_text,omitempty"`
	ClangText int    `json:"clang_text,omitempty"`
	TosccOK   bool   `json:"toscc_assemble_ok,omitempty"`
	ClangOK   bool   `json:"clang_assemble_ok,omitempty"`
}

var runtimeFiles = map[string]bool{
	"lib.c": true, "syscall.c": true, "heap.c": true, "aeabi.c": true,
	"fix16.c": true, "floatprint.c": true, "faeabi.c": true,
	"softfloat32.c": true, "thread.c": true,
}

func main() {
	tos := flag.String("tos", "", "TinyOS checkout root (default: search parent from cwd)")
	target := flag.String("target", "rv32", "target: rv32 | arm")
	out := flag.String("out", "", "write JSON probe report")
	clang := flag.String("clang", "clang", "clang executable for preprocessing/assembling/baseline")
	compat := flag.Bool("compat", true, "inject temporary goc32-style preprocessing compatibility defines")
	verbose := flag.Bool("v", false, "print per-file failures")
	flag.Parse()
	root, err := findTOS(*tos)
	if err != nil {
		fmt.Fprintln(os.Stderr, "tosccprobe:", err)
		os.Exit(1)
	}
	if *target != "rv32" && *target != "arm" {
		fmt.Fprintf(os.Stderr, "tosccprobe: unsupported target %q\n", *target)
		os.Exit(1)
	}
	arch := *target
	if arch == "arm" {
		arch = "arm"
	} else {
		arch = "rv32"
	}
	incs := []string{}
	shim := filepath.Join(root, "goc32", "tinyos", "goc")
	if st, err := os.Stat(shim); err == nil && st.IsDir() {
		incs = append(incs, shim)
	}
	incs = append(incs,
		filepath.Join(root, "user"),
		filepath.Join(root, "include"),
		filepath.Join(root, "kernel"),
		filepath.Join(root, "arch", arch),
	)
	defs := []string{"__TINYOS__=1"}
	if arch == "arm" {
		defs = append(defs, "__arm__=1")
	} else {
		defs = append(defs, "__riscv=1")
	}
	if *compat {
		defs = append(defs,
			"__attribute__(x)=",
			"__declspec(x)=",
			"__builtin_va_list=char*",
		)
	}
	targetArgs := []string{"--target=riscv32-unknown-elf", "-march=rv32im"}
	asmArgs := []string{"--target=riscv32-unknown-elf", "-march=rv32imc", "-mabi=ilp32"}
	if arch == "arm" {
		targetArgs = []string{"--target=thumbv7m-none-eabi", "-mcpu=cortex-m3", "-mthumb"}
		asmArgs = []string{"--target=thumbv7m-none-eabi", "-mcpu=cortex-m3", "-mthumb"}
	}
	entries, err := os.ReadDir(filepath.Join(root, "user"))
	if err != nil {
		fmt.Fprintln(os.Stderr, "tosccprobe:", err)
		os.Exit(1)
	}
	var files []string
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".c") {
			files = append(files, e.Name())
		}
	}
	sort.Strings(files)
	tmp, err := os.MkdirTemp("", "tosccprobe-")
	if err != nil {
		fmt.Fprintln(os.Stderr, "tosccprobe:", err)
		os.Exit(1)
	}
	defer os.RemoveAll(tmp)
	results := make([]result, 0, len(files))
	for _, name := range files {
		path := filepath.Join(root, "user", name)
		r := result{File: name}
		text, perr := compiler.PreprocessFileFor(*clang, path, incs, defs, targetArgs...)
		if perr != nil {
			r.Status = "pp-error"
			r.Error = firstLine(perr.Error())
			results = append(results, r)
			if *verbose {
				fmt.Printf("%-14s %s: %s\n", name, r.Status, r.Error)
			}
			continue
		}
		prePath := filepath.Join(tmp, strings.TrimSuffix(name, ".c")+".i")
		if err := os.WriteFile(prePath, []byte(text), 0644); err != nil {
			panic(err)
		}
		var m *compiler.Module
		if arch == "arm" {
			m, err = compiler.CompileForBackendTarget(text, "arm")
		} else {
			m, err = compiler.CompileForBackend(text)
		}
		if err != nil {
			msg := err.Error()
			if strings.Contains(msg, "missing definition of main") {
				r.Status = "no-main"
				if runtimeFiles[name] {
					r.Status = "runtime(no-main)"
				}
			} else {
				r.Status = "compile-error"
				r.Error = firstLine(msg)
			}
			results = append(results, r)
			if *verbose {
				fmt.Printf("%-14s %s: %s\n", name, r.Status, r.Error)
			}
			continue
		}
		r.Status = "ok"
		var asmText string
		if arch == "arm" {
			asmText, _, err = compiler.EmitARM(m, compiler.ARMOptions{CPU: "cortex-m3"})
		} else {
			asmText, _, err = compiler.EmitRV32(m)
		}
		if err != nil {
			r.Status = "compile-error"
			r.Error = firstLine(err.Error())
			results = append(results, r)
			continue
		}
		r.AsmBytes = len(asmText)
		asmPath := filepath.Join(tmp, strings.TrimSuffix(name, ".c")+".s")
		if err := os.WriteFile(asmPath, []byte(asmText), 0644); err != nil {
			panic(err)
		}
		r.TosccText, r.TosccOK = assembleText(*clang, asmPath, append(asmArgs, "-c"), tmp)
		if !r.TosccOK {
			r.Status = "asm-error"
			r.Error = "toscc assembly rejected by clang"
		}
		// clang -Oz baseline from the same preprocessed source.
		clangObj := filepath.Join(tmp, strings.TrimSuffix(name, ".c")+".clang.o")
		clangArgs := append(append([]string{}, asmArgs...),
			"-Oz", "-ffreestanding", "-fno-builtin", "-fno-ident", "-fno-common",
			"-fno-asynchronous-unwind-tables", "-fno-unwind-tables",
			"-fno-stack-protector", "-c", prePath, "-o", clangObj)
		if outb, cerr := exec.Command(*clang, clangArgs...).CombinedOutput(); cerr == nil {
			if sz, ok := elfTextSize(clangObj); ok {
				r.ClangText, r.ClangOK = sz, true
			}
		} else if *verbose {
			fmt.Printf("%-14s clang baseline failed: %s\n", name, firstLine(string(outb)))
		}
		results = append(results, r)
		if *verbose {
			fmt.Printf("%-14s ok asm=%d text=%d clang=%d\n", name, r.AsmBytes, r.TosccText, r.ClangText)
		}
	}
	summary(results, arch, *compat)
	if *out != "" {
		b, _ := json.MarshalIndent(map[string]any{
			"target": arch, "compat_defines": *compat, "results": results,
		}, "", "  ")
		if err := os.WriteFile(*out, append(b, '\n'), 0644); err != nil {
			fmt.Fprintln(os.Stderr, "tosccprobe:", err)
			os.Exit(1)
		}
	}
}

func assembleText(clang, asmPath string, args []string, tmp string) (int, bool) {
	obj := strings.TrimSuffix(asmPath, ".s") + ".toscc.o"
	full := append(append([]string{}, args...), asmPath, "-o", obj)
	if out, err := exec.Command(clang, full...).CombinedOutput(); err != nil {
		_ = out
		return 0, false
	}
	sz, ok := elfTextSize(obj)
	return sz, ok
}

func elfTextSize(path string) (int, bool) {
	f, err := elf.Open(path)
	if err != nil {
		return 0, false
	}
	defer f.Close()
	sec := f.Section(".text")
	if sec == nil {
		return 0, true
	}
	return int(sec.Size), true
}

func firstLine(s string) string {
	s = strings.TrimSpace(strings.ReplaceAll(s, "\r\n", "\n"))
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	return s
}

func summary(results []result, target string, compat bool) {
	counts := map[string]int{}
	var okFiles, failFiles []string
	tosccTotal, clangTotal, bothTotal := 0, 0, 0
	both := 0
	for _, r := range results {
		counts[r.Status]++
		if r.Status == "ok" {
			okFiles = append(okFiles, r.File)
			tosccTotal += r.TosccText
			if r.ClangText > 0 {
				clangTotal += r.ClangText
				bothTotal += r.TosccText
				both++
			}
		} else if r.Status == "compile-error" || r.Status == "asm-error" || r.Status == "pp-error" {
			failFiles = append(failFiles, r.File+" ("+r.Status+": "+r.Error+")")
		}
	}
	fmt.Printf("target=%s compat=%v files=%d ok=%d no-main=%d runtime(no-main)=%d errors=%d\n",
		target, compat, len(results), counts["ok"], counts["no-main"], counts["runtime(no-main)"],
		counts["compile-error"]+counts["asm-error"]+counts["pp-error"])
	if both > 0 {
		fmt.Printf("ok subset .text: toscc=%d clang=%d ratio=%.3fx (%d files)\n",
			bothTotal, clangTotal, float64(bothTotal)/float64(clangTotal), both)
	}
	fmt.Printf("ok files: %s\n", strings.Join(okFiles, ", "))
	if len(failFiles) > 0 {
		fmt.Println("failures:")
		for _, f := range failFiles {
			fmt.Println("  -", f)
		}
	}
}

func findTOS(explicit string) (string, error) {
	cands := []string{}
	if explicit != "" {
		cands = append(cands, explicit)
	}
	if env := os.Getenv("TOS_ROOT"); env != "" {
		cands = append(cands, env)
	}
	if cwd, err := os.Getwd(); err == nil {
		cands = append(cands, cwd)
	}
	for _, c := range cands {
		dir, _ := filepath.Abs(c)
		for {
			if st, err := os.Stat(filepath.Join(dir, "user", "lib.c")); err == nil && !st.IsDir() {
				return dir, nil
			}
			parent := filepath.Dir(dir)
			if parent == dir {
				break
			}
			dir = parent
		}
	}
	return "", fmt.Errorf("cannot find TinyOS checkout (use -tos DIR; it needs user/lib.c)")
}
