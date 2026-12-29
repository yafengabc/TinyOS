// armbench validates the Thumb-2 ARM backend against clang -Oz on the scalar
// benchmark corpus: both programs are linked with the same ARM runtime and run
// under QEMU mps2-an385; object .text sizes are compared separately.
package main

import (
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"

	"toscc/internal/compiler"
)

func main() {
	casesDir := flag.String("cases", "tests/cases", "directory of .c benchmark files")
	clang := flag.String("clang", "clang", "clang executable")
	lld := flag.String("lld", "ld.lld", "ld.lld executable")
	runtimeSrc := flag.String("runtime", "runtime/arm_runtime.c", "ARM runtime source")
	work := flag.String("work", "", "working directory (default: temp dir)")
	thumb1 := flag.Bool("thumb1", false, "use ARMv6-M / Thumb-1 instead of Thumb-2")
	flag.Parse()

	if _, err := exec.LookPath("qemu-system-arm"); err != nil {
		fmt.Fprintln(os.Stderr, "armbench: qemu-system-arm not found")
		os.Exit(1)
	}
	files, err := filepath.Glob(filepath.Join(*casesDir, "*.c"))
	if err != nil || len(files) == 0 {
		fmt.Fprintf(os.Stderr, "armbench: no .c files in %s\n", *casesDir)
		os.Exit(1)
	}
	sort.Strings(files)
	dir := *work
	if dir == "" {
		dir, err = os.MkdirTemp("", "rv32c-armbench-*")
		if err != nil {
			fmt.Fprintln(os.Stderr, "armbench:", err)
			os.Exit(1)
		}
		defer os.RemoveAll(dir)
	} else if err := os.MkdirAll(dir, 0755); err != nil {
		fmt.Fprintln(os.Stderr, "armbench:", err)
		os.Exit(1)
	}
	tc := &compiler.Toolchain{Clang: *clang, Lld: *lld, ARMThumb1: *thumb1}
	rtObj, err := tc.CompileARMCToObject(*runtimeSrc, dir, "runtime")
	if err != nil {
		fmt.Fprintln(os.Stderr, "armbench runtime:", err)
		os.Exit(1)
	}

	type row struct {
		name      string
		result    int32
		armText   uint64
		clangText uint64
		err       string
	}
	var rows []row
	var totARM, totClang uint64
	fail := false
	for _, srcPath := range files {
		name := strings.TrimSuffix(filepath.Base(srcPath), ".c")
		r := row{name: name}
		func() {
			defer func() {
				if p := recover(); p != nil {
					r.err = fmt.Sprintf("panic: %v", p)
				}
			}()
			src, err := os.ReadFile(srcPath)
			if err != nil {
				r.err = err.Error()
				return
			}
			tgt := "arm"
			if *thumb1 {
				tgt = "thumb1"
			}
			m, err := compiler.CompileForBackendTarget(string(src), tgt)
			if err != nil {
				r.err = "compile: " + err.Error()
				return
			}
			armOpts := compiler.ARMOptions{CPU: "cortex-m3"}
			if *thumb1 {
				armOpts = compiler.ARMOptions{CPU: "cortex-m0plus", Thumb1: true}
			}
			asm, _, err := compiler.EmitARM(m, armOpts)
			if err != nil {
				r.err = "emit: " + err.Error()
				return
			}
			armObj, err := tc.AssembleARMObject(asm, dir, name+"_arm")
			if err != nil {
				r.err = "assemble: " + err.Error()
				return
			}
			r.armText, err = compiler.RVTextSize(armObj)
			if err != nil {
				r.err = err.Error()
				return
			}
			armElf := filepath.Join(dir, name+"_arm.elf")
			if err := tc.LinkARMObjects([]string{armObj, rtObj}, armElf, dir, name+"_arm"); err != nil {
				r.err = "link: " + err.Error()
				return
			}
			armRes, armOut, err := compiler.RunARMELF(armElf)
			if err != nil {
				r.err = "run: " + err.Error()
				return
			}
			clangObj, err := tc.CompileClangARM(srcPath, dir, name, "")
			if err != nil {
				r.err = "clang: " + err.Error()
				return
			}
			r.clangText, err = compiler.RVTextSize(clangObj)
			if err != nil {
				r.err = err.Error()
				return
			}
			clangElf := filepath.Join(dir, name+"_clang.elf")
			if err := tc.LinkARMObjects([]string{clangObj, rtObj}, clangElf, dir, name+"_clang"); err != nil {
				r.err = "clang link: " + err.Error()
				return
			}
			clangRes, clangOut, err := compiler.RunARMELF(clangElf)
			if err != nil {
				r.err = "clang run: " + err.Error()
				return
			}
			if clangRes != armRes {
				r.err = fmt.Sprintf("result mismatch: arm=%d clang=%d (%q / %q)", armRes, clangRes, armOut, clangOut)
				return
			}
			r.result = armRes
		}()
		if r.err != "" {
			fail = true
		}
		totARM += r.armText
		totClang += r.clangText
		rows = append(rows, r)
	}

	fmt.Printf("| %-10s | %10s | %8s | %9s | %8s |\n", "case", "result", "ARM .text", "clang -Oz", "ratio")
	fmt.Println("|---|---:|---:|---:|---:|")
	for _, r := range rows {
		if r.err != "" {
			fmt.Printf("| %-10s | ERROR: %s |\n", r.name, r.err)
			continue
		}
		ratio := 0.0
		if r.clangText > 0 {
			ratio = float64(r.armText) / float64(r.clangText)
		}
		fmt.Printf("| %-10s | %10d | %8d | %9d | %7.2fx |\n",
			r.name, r.result, r.armText, r.clangText, ratio)
	}
	clangLabel := "armv7m"
	if *thumb1 {
		clangLabel = "armv6m"
	}
	fmt.Printf("\nTotals: ARM .text %d B, clang -Oz %s .text %d B (ratio %.2fx)\n",
		totARM, clangLabel, totClang, float64(totARM)/float64(maxU64(totClang, 1)))
	if fail {
		os.Exit(1)
	}
}

func maxU64(a, b uint64) uint64 {
	if a > b {
		return a
	}
	return b
}
