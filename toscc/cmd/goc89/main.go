// goc89 compiles the goc C89 test cases with rv32c for RV32 or ARM Thumb-2,
// runs them in the built-in RV32 emulator or QEMU mps2-an385, checks stdout
// against host gcc -std=c89, and compares object .text with clang -Oz.
package main

import (
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"

	"toscc/internal/compiler"
)

type row struct {
	name      string
	status    string
	rvText    uint64
	clangText uint64
	note      string
}

func defaultCases() string {
	return filepath.Join("..", "goc", "tests", "cstd", "cases")
}

func main() {
	casesDir := flag.String("cases", defaultCases(), "goc tests/cstd/cases directory")
	compatDir := flag.String("compat", "compat/goc", "rv32c compat include directory")
	target := flag.String("target", "rv32", "target: rv32, arm or thumb1")
	runtimeSrc := flag.String("runtime", "", "runtime source (default depends on -target)")
	clang := flag.String("clang", "clang", "clang executable")
	lld := flag.String("lld", "ld.lld", "ld.lld executable")
	gcc := flag.String("gcc", "gcc", "host gcc used for -std=c89 reference output")
	work := flag.String("work", "", "working directory (default: temp dir)")
	noABI := flag.Bool("no-abi-adjust", false, "do not apply known ILP32 pointer-size/binary32-double adjustments")
	verbose := flag.Bool("v", false, "print every case")
	flag.Parse()
	if *runtimeSrc == "" {
		if *target == "arm" || *target == "thumb1" {
			*runtimeSrc = "runtime/arm_runtime.c"
		} else {
			*runtimeSrc = "runtime/rv32_runtime.c"
		}
	}
	if *target != "rv32" && *target != "arm" && *target != "thumb1" {
		fatalf("unknown target %q", *target)
	}

	var err error
	*casesDir, err = filepath.Abs(*casesDir)
	if err != nil {
		fatal(err)
	}
	*compatDir, err = filepath.Abs(*compatDir)
	if err != nil {
		fatal(err)
	}
	*runtimeSrc, err = filepath.Abs(*runtimeSrc)
	if err != nil {
		fatal(err)
	}
	if _, err := os.Stat(*casesDir); err != nil {
		fatalf("goc cases not found at %s (use -cases): %v", *casesDir, err)
	}
	if _, err := exec.LookPath(*gcc); err != nil {
		fatalf("gcc reference not found (%s): %v", *gcc, err)
	}
	if _, err := exec.LookPath(*clang); err != nil {
		fatalf("clang not found: %v", err)
	}

	dir := *work
	if dir == "" {
		dir, err = os.MkdirTemp("", "rv32c-goc89-*")
		if err != nil {
			fatal(err)
		}
		defer os.RemoveAll(dir)
	} else {
		dir, err = filepath.Abs(dir)
		if err != nil {
			fatal(err)
		}
		if err := os.MkdirAll(dir, 0755); err != nil {
			fatal(err)
		}
	}
	if err := os.Chdir(dir); err != nil {
		fatal(err)
	}

	tc := &compiler.Toolchain{Clang: *clang, Lld: *lld, March: "rv32imc"}
	if *target == "thumb1" {
		tc.ARMThumb1 = true
	}
	var rtObj string
	if *target == "arm" || *target == "thumb1" {
		rtObj, err = tc.CompileARMCToObject(*runtimeSrc, dir, "runtime")
	} else {
		rtObj, err = tc.CompileCToObject(*runtimeSrc, dir, "runtime")
	}
	if err != nil {
		fatalf("compile runtime: %v", err)
	}

	files, err := filepath.Glob(filepath.Join(*casesDir, "c89_*.c"))
	if err != nil || len(files) == 0 {
		fatalf("no c89_*.c in %s", *casesDir)
	}
	sort.Strings(files)

	var rows []row
	var totRV, totClang uint64
	matched, abiMatch, diffs, fails := 0, 0, 0, 0

	for _, srcPath := range files {
		name := strings.TrimSuffix(filepath.Base(srcPath), ".c")
		r := row{name: name}
		func() {
			defer func() {
				if p := recover(); p != nil {
					r.status = "PANIC"
					r.note = fmt.Sprint(p)
				}
			}()
			fillCase(tc, *casesDir, *compatDir, *runtimeSrc, *gcc, *clang, *target, dir, rtObj, srcPath, name, *noABI, &r)
		}()
		switch {
		case r.status == "PASS":
			matched++
		case r.status == "PASS(abi)":
			abiMatch++
		case r.status == "FAIL":
			diffs++
		default:
			fails++
		}
		totRV += r.rvText
		totClang += r.clangText
		rows = append(rows, r)
		if *verbose || r.status != "PASS" {
			note := ""
			if r.note != "" {
				note = " " + r.note
			}
			fmt.Printf("%-22s %-10s rv=%4d clang=%4d%s\n", r.name, r.status, r.rvText, r.clangText, note)
		}
	}

	fmt.Printf("\n%-22s %6s %8s %7s  %s\n", "case", "rv32c", "clang -Oz", "ratio", "status")
	fmt.Println("--------------------------------------------------------------")
	for _, r := range rows {
		ratio := 0.0
		if r.clangText != 0 {
			ratio = float64(r.rvText) / float64(r.clangText)
		}
		fmt.Printf("%-22s %6d %8d %6.2fx  %s\n", r.name, r.rvText, r.clangText, ratio, r.status)
	}
	ratio := 0.0
	if totClang != 0 {
		ratio = float64(totRV) / float64(totClang)
	}
	fmt.Printf("\nPASS=%d PASS(abi)=%d DIFF=%d ERROR=%d total=%d\n",
		matched, abiMatch, diffs, fails, len(rows))
	fmt.Printf("Object .text totals (rv32c -target %s): %d B, clang -Oz: %d B, ratio=%.3fx\n",
		*target, totRV, totClang, ratio)
	if diffs > 0 || fails > 0 {
		os.Exit(1)
	}
}

func fillCase(tc *compiler.Toolchain, casesDir, compatDir, runtimeSrc, gcc, clang, target, dir, rtObj, srcPath, name string, noABI bool, r *row) {
	// rv32c path.
	var text string
	var err error
	if target == "arm" || target == "thumb1" {
		triple, cpu := "thumbv7m-none-eabi", "cortex-m3"
		if target == "thumb1" {
			triple, cpu = "thumbv6m-none-eabi", "cortex-m0plus"
		}
		text, err = compiler.PreprocessFileFor(clang, srcPath, []string{compatDir, casesDir}, nil,
			"--target="+triple, "-mcpu="+cpu, "-mthumb")
	} else {
		text, err = compiler.PreprocessFile(clang, srcPath, []string{compatDir, casesDir}, nil)
	}
	if err != nil {
		r.status, r.note = "ERROR", "preprocess: "+firstLine(err.Error())
		return
	}
	m, err := compiler.CompileForBackendTarget(text, target)
	if err != nil {
		r.status, r.note = "ERROR", "compile: "+firstLine(err.Error())
		return
	}
	var rvRes int32
	var rvOut string
	if target == "arm" || target == "thumb1" {
		armOpts := compiler.ARMOptions{CPU: "cortex-m3"}
		if target == "thumb1" {
			armOpts = compiler.ARMOptions{CPU: "cortex-m0plus", Thumb1: true}
		}
		asm, _, err := compiler.EmitARM(m, armOpts)
		if err != nil {
			r.status, r.note = "ERROR", "emit: "+firstLine(err.Error())
			return
		}
		rvObj, err := tc.AssembleARMObject(asm, dir, name+"_arm")
		if err != nil {
			r.status, r.note = "ERROR", "assemble: "+firstLine(err.Error())
			return
		}
		r.rvText, err = compiler.RVTextSize(rvObj)
		if err != nil {
			r.status, r.note = "ERROR", "size: "+err.Error()
			return
		}
		elf := filepath.Join(dir, name+"_arm.elf")
		if err := tc.LinkARMObjects([]string{rvObj, rtObj}, elf, dir, name+"_arm"); err != nil {
			r.status, r.note = "ERROR", "link: "+firstLine(err.Error())
			return
		}
		res, out, err := compiler.RunARMELF(elf)
		if err != nil {
			r.status, r.note = "ERROR", "run: "+firstLine(err.Error())
			return
		}
		rvRes = res
		rvOut = strings.ReplaceAll(out, "\r\n", "\n")
		if idx := strings.LastIndex(rvOut, "result="); idx >= 0 {
			rvOut = rvOut[:idx]
			if strings.HasSuffix(rvOut, "\n") {
				rvOut = rvOut[:len(rvOut)-1]
			}
		}
	} else {
		asm, _, err := compiler.EmitRV32Opts(m, compiler.RV32Options{Compressed: true})
		if err != nil {
			r.status, r.note = "ERROR", "emit: "+firstLine(err.Error())
			return
		}
		rvObj, err := tc.AssembleObject(asm, dir, name+"_rv")
		if err != nil {
			r.status, r.note = "ERROR", "assemble: "+firstLine(err.Error())
			return
		}
		r.rvText, err = compiler.RVTextSize(rvObj)
		if err != nil {
			r.status, r.note = "ERROR", "size: "+err.Error()
			return
		}
		elf := filepath.Join(dir, name+".elf")
		if err := tc.LinkRV32Objects([]string{rvObj, rtObj}, elf, dir, name); err != nil {
			r.status, r.note = "ERROR", "link: "+firstLine(err.Error())
			return
		}
		rvRes, rvOut, err = compiler.RunRV32ELFArgs(elf, []string{name})
		if err != nil {
			r.status, r.note = "ERROR", "run: "+firstLine(err.Error())
			return
		}
		rvOut = strings.ReplaceAll(rvOut, "\r\n", "\n")
	}

	// clang -Oz size baseline (same headers, same runtime calls left undefined).
	cObj := filepath.Join(dir, name+".clang.o")
	var args []string
	if target == "arm" || target == "thumb1" {
		triple, cpu := "thumbv7m-none-eabi", "cortex-m3"
		if target == "thumb1" {
			triple, cpu = "thumbv6m-none-eabi", "cortex-m0plus"
		}
		args = []string{
			"--target=" + triple, "-mcpu=" + cpu, "-mthumb", "-Oz",
			"-std=gnu89", "-trigraphs", "-DRV32C_CLANG_REF",
			"-ffreestanding", "-fno-builtin", "-fno-asynchronous-unwind-tables",
			"-fno-unwind-tables", "-fno-stack-protector", "-fno-ident", "-fno-common",
			"-I", compatDir, "-I", casesDir, "-c", srcPath, "-o", cObj,
		}
	} else {
		args = []string{
			"--target=riscv32-unknown-elf", "-march=rv32imc", "-mabi=ilp32", "-Oz",
			"-std=gnu89", "-trigraphs", "-DRV32C_CLANG_REF",
			"-ffreestanding", "-fno-builtin", "-fno-asynchronous-unwind-tables",
			"-fno-unwind-tables", "-fno-stack-protector", "-fno-ident", "-fno-common",
			"-I", compatDir, "-I", casesDir, "-c", srcPath, "-o", cObj,
		}
	}
	if out, err := exec.Command(clang, args...).CombinedOutput(); err != nil {
		r.status, r.note = "ERROR", "clang: "+firstLine(string(out))
		return
	}
	r.clangText, err = compiler.RVTextSize(cObj)
	if err != nil {
		r.status, r.note = "ERROR", "clang size: "+err.Error()
		return
	}

	// Host gcc -std=c89 reference output.
	refExe := filepath.Join(dir, name+".ref")
	if runtime.GOOS == "windows" {
		refExe += ".exe"
	}
	refDir := filepath.Join(dir, "ref_"+name)
	if err := os.MkdirAll(refDir, 0755); err != nil {
		r.status, r.note = "ERROR", err.Error()
		return
	}
	build := exec.Command(gcc, "-std=c89", "-O0", "-w", "-trigraphs", "-o", refExe, srcPath)
	build.Dir = refDir
	if out, err := build.CombinedOutput(); err != nil {
		r.status, r.note = "ERROR", "gcc: "+firstLine(string(out))
		return
	}
	run := exec.Command(refExe)
	run.Dir = refDir
	refOutBytes, err := run.Output()
	if err != nil {
		r.status, r.note = "ERROR", "ref run: "+err.Error()
		return
	}
	refOut := strings.ReplaceAll(string(refOutBytes), "\r\n", "\n")
	refRes := 0
	if ps := run.ProcessState; ps != nil {
		refRes = ps.ExitCode()
	}
	if refRes != int(rvRes) {
		r.status = "FAIL"
		r.note = fmt.Sprintf("exit rv=%d ref=%d", rvRes, refRes)
		return
	}
	if rvOut == refOut {
		r.status = "PASS"
		return
	}
	if !noABI && rvOut == adjustReference(name, refOut) {
		r.status = "PASS(abi)"
		return
	}
	r.status = "FAIL"
	r.note = firstDiff(rvOut, refOut)
}

// adjustReference maps a host x86-64 gcc output to the expected rv32c result
// where the C ABI differs: ILP32 pointers are 4 bytes (not 8), and rv32c's
// documented double/long double representation is binary32.
func adjustReference(name, out string) string {
	switch name {
	case "c89_types":
		out = strings.ReplaceAll(out, "case1: 1 2 4 4 8 8", "case1: 1 2 4 4 8 4")
	case "c89_lit_str":
		out = strings.ReplaceAll(out, "sizeof-array=4 sizeof-pointer=8", "sizeof-array=4 sizeof-pointer=4")
	case "c89_struct":
		out = strings.ReplaceAll(out, "case6: 8 16 12", "case6: 8 8 12")
	case "c89_lib_varargs":
		out = strings.ReplaceAll(out, "size-of-null=8", "size-of-null=4")
	case "c89_lib_limits":
		out = strings.ReplaceAll(out, "ptr=8", "ptr=4")
		out = strings.ReplaceAll(out,
			"case3b: DBL_MAX=1.797693e+308 DBL_MIN=2.225074e-308 DBL_EPS=2.220446e-16 DBL_DIG=15 DBL_MANT=53",
			"case3b: DBL_MAX=3.402823e+38 DBL_MIN=1.175494e-38 DBL_EPS=1.192093e-07 DBL_DIG=6 DBL_MANT=24")
	}
	return out
}

func firstDiff(a, b string) string {
	al := strings.Split(a, "\n")
	bl := strings.Split(b, "\n")
	n := len(al)
	if len(bl) < n {
		n = len(bl)
	}
	for i := 0; i < n; i++ {
		if al[i] != bl[i] {
			return fmt.Sprintf("line %d: rv=%q ref=%q", i+1, al[i], bl[i])
		}
	}
	return fmt.Sprintf("line count rv=%d ref=%d", len(al), len(bl))
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	return strings.TrimSpace(s)
}

func fatal(err error) {
	fmt.Fprintln(os.Stderr, "goc89:", err)
	os.Exit(1)
}

func fatalf(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "goc89: "+format+"\n", args...)
	os.Exit(1)
}
