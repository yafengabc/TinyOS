package main

import (
	"bufio"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"toscc/internal/compiler"
)

type row struct {
	name       string
	result     int32
	rir8Bytes  int
	rir8IR     int
	rv32Text   uint64
	clangText  uint64
	clangCText uint64
	err        string
}

func main() {
	casesDir := flag.String("cases", "tests/cases", "directory of .c test cases")
	rvmPath := flag.String("rvm", defaultRVM(), "path to TinyOS Script rvm (RIR8 interpreter)")
	clangPath := flag.String("clang", "clang", "clang executable")
	lldPath := flag.String("lld", "ld.lld", "ld.lld executable")
	workRoot := flag.String("work", "", "working directory (default: a temp dir)")
	march := flag.String("march", "rv32imc", "RV32 ISA used for our assembly and the clang -Oz baseline")
	withC := flag.Bool("with-c", true, "when -march=rv32im, also compile clang -march=rv32imc for reference size")
	flag.Parse()

	files, err := filepath.Glob(filepath.Join(*casesDir, "*.c"))
	if err != nil || len(files) == 0 {
		fmt.Fprintf(os.Stderr, "bench: no .c files in %s\n", *casesDir)
		os.Exit(1)
	}
	sort.Strings(files)
	if _, err := os.Stat(*rvmPath); err != nil {
		fmt.Fprintf(os.Stderr, "bench: rvm reference not found at %s (use -rvm)\n", *rvmPath)
		os.Exit(1)
	}
	dir := *workRoot
	if dir == "" {
		dir, err = os.MkdirTemp("", "rv32c-bench-*")
		if err != nil {
			fmt.Fprintln(os.Stderr, "bench:", err)
			os.Exit(1)
		}
		defer os.RemoveAll(dir)
	} else {
		if err := os.MkdirAll(dir, 0755); err != nil {
			fmt.Fprintln(os.Stderr, "bench:", err)
			os.Exit(1)
		}
	}
	tc := &compiler.Toolchain{Clang: *clangPath, Lld: *lldPath, March: *march}

	var rows []row
	var totRIR8, totIR, totRV, totClang, totClangC int
	fail := false
	for _, srcPath := range files {
		name := strings.TrimSuffix(filepath.Base(srcPath), ".c")
		r := row{name: name}
		src, err := os.ReadFile(srcPath)
		if err != nil {
			r.err = err.Error()
		} else {
			func() {
				defer func() {
					if p := recover(); p != nil {
						r.err = fmt.Sprintf("panic: %v", p)
					}
				}()
				runCase(tc, *rvmPath, string(src), srcPath, name, dir, *march, *withC, &r)
			}()
		}
		if r.err != "" {
			fail = true
		}
		rows = append(rows, r)
		totRIR8 += r.rir8Bytes
		totIR += r.rir8IR
		totRV += int(r.rv32Text)
		totClang += int(r.clangText)
		totClangC += int(r.clangCText)
	}

	fmt.Printf("| %-10s | %10s | %8s | %5s | %8s | %9s | %8s | %7s |\n",
		"case", "result", "RIR8 B", "IR", "RV32 B", "clang Oz", "RV/clang", "RIR8/RV")
	fmt.Println("|---|---:|---:|---:|---:|---:|---:|---:|")
	for _, r := range rows {
		if r.err != "" {
			fmt.Printf("| %-10s | ERROR: %s |\n", r.name, r.err)
			continue
		}
		ratio := 0.0
		if r.clangText > 0 {
			ratio = float64(r.rv32Text) / float64(r.clangText)
		}
		rr := 0.0
		if r.rv32Text > 0 {
			rr = float64(r.rir8Bytes) / float64(r.rv32Text)
		}
		fmt.Printf("| %-10s | %10d | %8d | %5d | %8d | %9d | %7.2fx | %7.2f |\n",
			r.name, r.result, r.rir8Bytes, r.rir8IR, r.rv32Text, r.clangText, ratio, rr)
	}
	fmt.Printf("\nTotals: RIR8 %d B / %d IR, RV32 .text %d B, clang -Oz %s .text %d B (ratio %.2fx)",
		totRIR8, totIR, totRV, *march, totClang, float64(totRV)/float64(max(totClang, 1)))
	if *withC && *march == "rv32im" {
		fmt.Printf(", clang -Oz rv32imc .text %d B", totClangC)
	}
	fmt.Println()
	if fail {
		os.Exit(1)
	}
}

func max(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func defaultRVM() string {
	if p := os.Getenv("TINYOS_SCRIPT_RVM"); p != "" {
		return p
	}
	return filepath.Join("..", "tinyos-script", "build", "rvm.exe")
}

func runCase(tc *compiler.Toolchain, rvm, src, srcPath, name, dir, march string, withC bool, r *row) {
	// 1. Compile with our front end once; RIR8 and RV32 backends consume the
	// same out-of-SSA form.
	m, err := compiler.CompileForBackend(src)
	if err != nil {
		r.err = "compile: " + err.Error()
		return
	}
	img, stats, err := compiler.GenerateRIR8(m)
	if err != nil {
		r.err = "rir8: " + err.Error()
		return
	}
	rirPath := filepath.Join(dir, name+".rir")
	if err := os.WriteFile(rirPath, img, 0644); err != nil {
		r.err = err.Error()
		return
	}
	rirResult, err := runRIR8(rvm, rirPath)
	if err != nil {
		r.err = "rvm: " + err.Error()
		return
	}
	r.rir8Bytes = stats.ImageBytes
	r.rir8IR = stats.IRCount

	asm, _, err := compiler.EmitRV32Opts(m, compiler.RV32Options{
		Compressed: strings.Contains(march, "c"),
		Zba:        compiler.RV32MarchHasZba(march),
		Zcmp:       compiler.RV32MarchHasZcmp(march),
		Zbb:        compiler.RV32MarchHasZbb(march),
		Zbs:        compiler.RV32MarchHasZbs(march),
	})
	if err != nil {
		r.err = "rv32: " + err.Error()
		return
	}
	ourElf, err := tc.AssembleLinkRV32(asm, dir, name)
	if err != nil {
		r.err = "rv32 assemble/link: " + err.Error()
		return
	}
	rvText, err := compiler.RVTextSize(ourElf)
	if err != nil {
		r.err = err.Error()
		return
	}
	rvResult, err := compiler.RunRV32ELF(ourElf)
	if err != nil {
		r.err = "rv32 run: " + err.Error()
		return
	}
	if rvResult != rirResult {
		r.err = fmt.Sprintf("result mismatch: rvm=%d rv32=%d", rirResult, rvResult)
		return
	}

	// 2. clang -Oz baseline linked with the same startup/linker script.
	clangElf, err := tc.CompileClang(srcPath, dir, name, march)
	if err != nil {
		r.err = "clang: " + err.Error()
		return
	}
	clangText, err := compiler.RVTextSize(clangElf)
	if err != nil {
		r.err = err.Error()
		return
	}
	clangResult, err := compiler.RunRV32ELF(clangElf)
	if err != nil {
		r.err = "clang run: " + err.Error()
		return
	}
	if clangResult != rvResult {
		r.err = fmt.Sprintf("clang mismatch: clang=%d ours=%d", clangResult, rvResult)
		return
	}
	r.result = rvResult
	r.rv32Text = rvText
	r.clangText = clangText
	if withC && march == "rv32im" {
		cElf, err := tc.CompileClang(srcPath, dir, name+"-c", "rv32imc")
		if err == nil {
			if sz, err := compiler.RVTextSize(cElf); err == nil {
				r.clangCText = sz
			}
		}
	}
}

var resultRe = regexp.MustCompile(`result=(-?\d+)`)

func runRIR8(rvm, image string) (int32, error) {
	cmd := exec.Command(rvm, "-s", image)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return 0, fmt.Errorf("%v: %s", err, strings.TrimSpace(string(out)))
	}
	// rvm prints program output first, then the summary line. Look for the
	// last result= marker.
	sc := bufio.NewScanner(strings.NewReader(string(out)))
	var last string
	for sc.Scan() {
		line := sc.Text()
		if loc := resultRe.FindStringSubmatch(line); loc != nil {
			last = loc[1]
		}
	}
	if last == "" {
		return 0, fmt.Errorf("no result= in rvm output: %s", strings.TrimSpace(string(out)))
	}
	v, err := strconv.ParseInt(last, 10, 32)
	if err != nil {
		return 0, err
	}
	return int32(v), nil
}
