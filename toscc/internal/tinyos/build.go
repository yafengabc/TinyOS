// Package tinyos implements the first TinyOS user-program driver for toscc
// (M1 prototype).  It compiles TinyOS runtime C and the user translation unit
// with toscc, assembles/links with the TinyOS clang/lld path, and wraps the
// linked ELF in an LZ4TOS envelope with the shared tosfmt package.
package tinyos

import (
	"embed"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"toscc/internal/compiler"
	"tosfmt"
)

//go:embed runtime/*
var runtimeFiles embed.FS

type Options struct {
	TOSRoot      string
	Source       string
	Output       string // .tos output path
	Clang        string
	LLD          string
	WorkDir      string // optional persistent work directory
	Keep         bool
	StackDefault int
	IncludeDirs  []string
	Defines      []string
}

type Result struct {
	ELFPath  string
	TOSPath  string
	RawSize  int
	CompSize int
	Span     int
	StackAsk int
	HeapAsk  int
	WorkDir  string
}

func (o *Options) defaults() {
	if o.Clang == "" {
		o.Clang = "clang"
	}
	if o.LLD == "" {
		o.LLD = "ld.lld"
	}
	if o.Output == "" {
		base := strings.TrimSuffix(filepath.Base(o.Source), filepath.Ext(o.Source))
		o.Output = base + ".tos"
	}
	if o.StackDefault <= 0 {
		o.StackDefault = 4096
	}
}

// Preprocess runs the TinyOS include/define setup and clang -E for one source.
func Preprocess(o Options) (string, error) {
	if o.Clang == "" {
		o.Clang = "clang"
	}
	root, err := findTOS(o.TOSRoot)
	if err != nil {
		return "", err
	}
	incs := append([]string{}, o.IncludeDirs...)
	incs = append(incs,
		filepath.Join(root, "user"),
		filepath.Join(root, "include"),
		filepath.Join(root, "kernel"),
		filepath.Join(root, "arch", "rv32"),
	)
	// The goc usys shim avoids GCC extended inline asm in syscall.c.
	if st, err := os.Stat(filepath.Join(root, "goc32", "tinyos", "goc", "usys.h")); err == nil && !st.IsDir() {
		incs = append([]string{filepath.Join(root, "goc32", "tinyos", "goc")}, incs...)
	}
	defs := []string{"__TINYOS__=1", "__riscv=1"}
	defs = append(defs, buildConfigDefines(root, "rv32")...)
	defs = append(defs, o.Defines...)
	return compiler.PreprocessFileFor(o.Clang, o.Source, incs, defs,
		"--target=riscv32-unknown-elf", "-march=rv32im")
}

func Build(o Options) (*Result, error) {
	o.defaults()
	root, err := findTOS(o.TOSRoot)
	if err != nil {
		return nil, err
	}
	o.TOSRoot = root
	work := o.WorkDir
	if work == "" {
		work, err = os.MkdirTemp("", "toscc-tinyos-*")
		if err != nil {
			return nil, err
		}
		if !o.Keep {
			defer os.RemoveAll(work)
		}
	} else if err := os.MkdirAll(work, 0o755); err != nil {
		return nil, err
	}
	shim := filepath.Join(work, "shim")
	if err := os.MkdirAll(shim, 0o755); err != nil {
		return nil, err
	}
	for _, name := range []string{"usys.h", "syscall_rv32.S", "crt0_rv32.S"} {
		data, err := runtimeFiles.ReadFile("runtime/" + name)
		if err != nil {
			return nil, err
		}
		if err := os.WriteFile(filepath.Join(shim, name), data, 0o644); err != nil {
			return nil, err
		}
	}
	arch := "rv32"
	incs := []string{shim}
	incs = append(incs, o.IncludeDirs...)
	incs = append(incs,
		filepath.Join(root, "user"),
		filepath.Join(root, "include"),
		filepath.Join(root, "kernel"),
		filepath.Join(root, "arch", arch),
	)
	defs := []string{"__TINYOS__=1", "__riscv=1"}
	defs = append(defs, buildConfigDefines(root, "rv32")...)
	defs = append(defs, o.Defines...)

	var objs []string
	maxFrame := 0
	addObj := func(stem string) { objs = append(objs, filepath.Join(work, stem+".o")) }

	compileTinyOS := func(src, stem string, needMain bool) (*compiler.Module, error) {
		text, err := compiler.PreprocessFileFor(o.Clang, src, incs, defs,
			"--target=riscv32-unknown-elf", "-march=rv32im")
		if err != nil {
			return nil, fmt.Errorf("%s: %w", src, err)
		}
		m, err := compiler.CompileForBackendTargetOptions(text, "rv32", !needMain)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", src, err)
		}
		asm, st, err := compiler.EmitRV32Opts(m, compiler.RV32Options{Compressed: true, TinyOSPIE: true})
		if err != nil {
			return nil, fmt.Errorf("%s: %w", src, err)
		}
		if st.MaxFrame > maxFrame {
			maxFrame = st.MaxFrame
		}
		asmPath := filepath.Join(work, stem+".s")
		if err := os.WriteFile(asmPath, []byte(asm), 0o644); err != nil {
			return nil, err
		}
		return m, clangAssemble(o.Clang, asmPath, addObjPath(work, stem))
	}
	// TinyOS runtime order mirrors userRuntimeSources().
	runtime := []string{"lib.c", "syscall.c", "heap.c", "aeabi.c", "fix16.c", "floatprint.c", "faeabi.c", "softfloat32.c"}
	if containsDefine(defs, "TOS_KTHREADS") {
		runtime = append(runtime, "thread.c")
	}
	for _, name := range runtime {
		src := filepath.Join(root, "user", name)
		stem := strings.TrimSuffix(name, ".c")
		addObj(stem)
		if _, err := compileTinyOS(src, stem, false); err != nil {
			return nil, err
		}
	}
	// User translation unit.
	userStem := "userprog"
	addObj(userStem)
	userMod, err := compileTinyOS(o.Source, userStem, true)
	if err != nil {
		return nil, err
	}
	// goc32 injects a default 8 KiB TOS_HEAP note when the program uses heap
	// APIs without declaring TOS_HEAP() itself.
	heapUsed, heapNote := scanHeapUsage(userMod)
	if heapUsed && !heapNote {
		nsPath := filepath.Join(work, "default_heap.S")
		src := "\t.section .note.tos,\"a\",@note\n\t.balign 4\n\t.word 7\n\t.word 4\n\t.word 2\n\t.byte 84,105,110,121,79,83,0\n\t.balign 4\n\t.word 8192\n"
		if err := os.WriteFile(nsPath, []byte(src), 0o644); err != nil {
			return nil, err
		}
		obj := addObjPath(work, "default_heap")
		if err := clangAssemble(o.Clang, nsPath, obj); err != nil {
			return nil, err
		}
		objs = append(objs, obj)
	}
	// crt0 and syscall entry assembly.
	for _, name := range []string{"crt0_rv32", "syscall_rv32"} {
		obj := addObjPath(work, name)
		if err := clangAssemble(o.Clang, filepath.Join(shim, name+".S"), obj); err != nil {
			return nil, err
		}
		// put crt0 first for deterministic link order
		if name == "crt0_rv32" {
			objs = append([]string{obj}, objs...)
		} else {
			objs = append(objs, obj)
		}
	}
	// Fix duplicate entries because addObj names were projected above for
	// runtime/user objects (we only appended paths, not files).
	elf := filepath.Join(work, "userprog.elf")
	linkArgs := []string{
		"-m", "elf32lriscv",
		"-T", filepath.Join(root, "user", "user.ld"),
		"-nostdlib", "-pie", "--gc-sections",
		"-z", "max-page-size=16", "-z", "now", "-s",
		"-o", elf,
	}
	linkArgs = append(linkArgs, objs...)
	if out, err := runTool(o.LLD, linkArgs...); err != nil {
		return nil, fmt.Errorf("link: %v\n%s", err, out)
	}
	// Drop ELF section headers before packing, like TinyOS's own build does.
	if _, err := trimELFSections(elf); err != nil {
		return nil, fmt.Errorf("trim ELF sections: %w", err)
	}
	// Stack-fit check: the largest frame must leave the same 512-byte margin
	// for argv/return addresses that goc32 reserves.
	rawELF, err := os.ReadFile(elf)
	if err != nil {
		return nil, err
	}
	hint, err := tosfmt.WindowHint(rawELF)
	if err != nil {
		return nil, fmt.Errorf("read ELF hints: %w", err)
	}
	stackLimit := int(hint.StackAsk)
	if stackLimit == 0 {
		stackLimit = o.StackDefault
	}
	if maxFrame+512 > stackLimit {
		return nil, fmt.Errorf("largest function needs a %d-byte stack frame; this program gets %d bytes (no/inadequate TOS_STACK); raise TOS_STACK(%d) or move large arrays to .bss/heap",
			maxFrame, stackLimit, nextPow2(maxFrame+512))
	}
	outAbs, err := filepath.Abs(o.Output)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(outAbs), 0o755); err != nil {
		return nil, err
	}
	packed, err := tosfmt.Pack(elf, outAbs)
	if err != nil {
		return nil, fmt.Errorf("pack: %w", err)
	}
	return &Result{
		ELFPath: elf, TOSPath: outAbs,
		RawSize: packed.RawSize, CompSize: packed.CompSize,
		Span: int(packed.Hint.Span), StackAsk: int(packed.Hint.StackAsk), HeapAsk: int(packed.Hint.HeapAsk),
		WorkDir: work,
	}, nil
}

// objs is populated with placeholders for runtime/user objects by addObj;
// this helper records that the actual file lives at work/<stem>.o.
func addObjPath(work, stem string) string { return filepath.Join(work, stem+".o") }

var heapAPIs = map[string]bool{
	"malloc": true, "calloc": true, "realloc": true, "sbrk": true,
	"thread_create": true,
}

func scanHeapUsage(m *compiler.Module) (used, hasNote bool) {
	if m == nil {
		return false, false
	}
	for _, g := range m.Globals {
		if g.Name == "tos_heap_note" || g.Name == "tos_window_note" {
			hasNote = true
		}
	}
	for _, fn := range m.Funcs {
		for _, blk := range fn.Blocks {
			for i := range blk.Instrs {
				in := &blk.Instrs[i]
				if (in.Op == compiler.OpCall || in.Op == compiler.OpTailCall) && heapAPIs[in.FuncName] {
					used = true
				}
			}
		}
	}
	return used, hasNote
}

func nextPow2(n int) int {
	want := 4096
	for want < n {
		want <<= 1
	}
	return want
}

func clangAssemble(clang, asmPath, objPath string) error {
	args := []string{
		"--target=riscv32-unknown-elf", "-march=rv32imc", "-mabi=ilp32",
		"-c", asmPath, "-o", objPath,
	}
	if out, err := exec.Command(clang, args...).CombinedOutput(); err != nil {
		return fmt.Errorf("assemble %s: %v\n%s", asmPath, err, out)
	}
	return nil
}

func runTool(name string, args ...string) (string, error) {
	path, err := exec.LookPath(name)
	if err != nil {
		// On Windows, prefer an explicit .exe if PATHEXT lookup was skipped.
		if p2, err2 := exec.LookPath(name + ".exe"); err2 == nil {
			path = p2
		} else {
			return "", err
		}
	}
	out, err := exec.Command(path, args...).CombinedOutput()
	return string(out), err
}

func buildConfigDefines(root, target string) []string {
	paths := []string{
		filepath.Join(root, "build", "build-config-"+target+".txt"),
		filepath.Join(root, "build", "build-config.txt"),
	}
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		cfgTarget := ""
		var defs []string
		for _, line := range strings.Split(string(data), "\n") {
			f := strings.Fields(line)
			if len(f) < 2 {
				continue
			}
			switch f[0] {
			case "target":
				cfgTarget = f[1]
			case "user-defines":
				for _, d := range f[1:] {
					d = strings.TrimPrefix(d, "-D")
					if d != "" {
						defs = append(defs, d)
					}
				}
			}
		}
		if cfgTarget == "" || cfgTarget == target {
			return defs
		}
	}
	return nil
}

func containsDefine(defs []string, name string) bool {
	for _, d := range defs {
		if d == name || strings.HasPrefix(d, name+"=") {
			return true
		}
	}
	return false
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
	return "", fmt.Errorf("cannot find TinyOS checkout (pass -tos DIR; it needs user/lib.c)")
}
