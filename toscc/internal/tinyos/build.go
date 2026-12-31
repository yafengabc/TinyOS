// Package tinyos implements the first TinyOS user-program driver for toscc
// (M1 prototype).  It compiles TinyOS runtime C and the user translation unit
// with toscc, assembles and links in-process with goc32's repository
// assembler/linker, and wraps the linked ELF in an LZ4TOS envelope with the
// shared tosfmt package.
package tinyos

import (
	"embed"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"toscc/internal/compiler"
	"toscc/internal/ld"
	"toscc/toolchain"
	"tosfmt"
)

//go:embed runtime/*
var runtimeFiles embed.FS

type Options struct {
	TOSRoot string
	Source  string
	// Sources optionally names multiple user translation units, directories
	// (expanded to *.c), or precompiled .o objects linked directly. When
	// empty, Source is used as the sole input.
	Sources []string
	Output  string // .tos output path
	// Clang and LLD are retained for source compatibility with older callers.
	// They are ignored: preprocessing, assembly and linking all run in-process.
	Clang        string
	LLD          string
	WorkDir      string // optional persistent work directory
	Keep         bool
	StackDefault int
	NoRVC        bool
	RVCFallback  bool
	// Target is a TinyOS target name from targets/*.conf (default rv32).
	// Aliases esp32c3, esp32c6 and rp2350rv are accepted.
	Target      string
	MArch       string
	Speed       bool
	IncludeDirs []string
	Defines     []string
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
	NoRVC    bool
	// RVCFallback reports that the first RVC-enabled link contained an
	// instruction crossing a 4 KiB page and the image was rebuilt without RVC.
	RVCFallback  bool
	StraddleAddr uint32
	StraddleSize int
	// PagePads counts inline-RVC page fixups inserted by the built-in linker.
	PagePads int
}

func (o *Options) defaults() {
	if len(o.Sources) > 0 && o.Source == "" {
		o.Source = o.Sources[0]
	}
	if o.Output == "" {
		base := strings.TrimSuffix(filepath.Base(o.Source), filepath.Ext(o.Source))
		o.Output = base + ".tos"
	}
	if o.StackDefault <= 0 {
		o.StackDefault = 4096
	}
}

// userSources returns the explicit Options.Sources if present, otherwise the
// single Options.Source translation unit.
func (o *Options) userSources() []string {
	if len(o.Sources) > 0 {
		return append([]string(nil), o.Sources...)
	}
	if o.Source != "" {
		return []string{o.Source}
	}
	return nil
}

// expandUserInputs expands directories to their sorted *.c files, preserves
// explicit file order, and removes duplicate paths by absolute location. Files
// with a .o extension are passed straight to the linker; other files are
// treated as C translation units.
func expandUserInputs(inputs []string) (sources, objects []string, err error) {
	if len(inputs) == 0 {
		return nil, nil, fmt.Errorf("no C sources to build")
	}
	seen := map[string]bool{}
	add := func(p string, isObj bool) {
		abs, err := filepath.Abs(p)
		if err != nil {
			abs = p
		}
		if seen[abs] {
			return
		}
		seen[abs] = true
		if isObj {
			objects = append(objects, p)
		} else {
			sources = append(sources, p)
		}
	}
	for _, in := range inputs {
		st, err := os.Stat(in)
		if err != nil {
			return nil, nil, err
		}
		if !st.IsDir() {
			add(in, strings.EqualFold(filepath.Ext(in), ".o"))
			continue
		}
		matches, err := filepath.Glob(filepath.Join(in, "*.c"))
		if err != nil {
			return nil, nil, err
		}
		if len(matches) == 0 {
			return nil, nil, fmt.Errorf("%s: no C sources found", in)
		}
		sort.Strings(matches)
		for _, m := range matches {
			add(m, false)
		}
	}
	if len(sources) == 0 && len(objects) == 0 {
		return nil, nil, fmt.Errorf("no C sources to build")
	}
	return sources, objects, nil
}

// Preprocess runs the TinyOS include/define setup and the built-in
// preprocessor for one source.
func Preprocess(o Options) (string, error) {
	if len(o.Sources) > 1 {
		return "", fmt.Errorf("preprocess expects one source file")
	}
	if o.Source == "" && len(o.Sources) == 1 {
		o.Source = o.Sources[0]
	}
	if st, err := os.Stat(o.Source); err == nil && st.IsDir() {
		return "", fmt.Errorf("preprocess expects one source file, got directory %s", o.Source)
	}
	root, err := findTOS(o.TOSRoot)
	if err != nil {
		return "", err
	}
	ti, err := resolveTinyOSTarget(root, o.Target)
	if err != nil {
		return "", err
	}
	incs := append([]string{}, o.IncludeDirs...)
	incs = append(incs,
		filepath.Join(root, "user"),
		filepath.Join(root, "include"),
		filepath.Join(root, "kernel"),
		filepath.Join(root, "arch", ti.Arch),
	)
	// The goc usys shim avoids GCC extended inline asm in syscall.c.
	if st, err := os.Stat(filepath.Join(root, "toscc", "tinyos", "goc", "usys.h")); err == nil && !st.IsDir() {
		incs = append([]string{filepath.Join(root, "toscc", "tinyos", "goc")}, incs...)
	}
	defs := archDefines(ti.Arch)
	if ti.AppGrain > 0 {
		defs = append(defs, fmt.Sprintf("TOS_APP_GRAIN=%d", ti.AppGrain))
	}
	defs = append(defs, buildConfigDefines(root, ti.Name)...)
	defs = append(defs, o.Defines...)
	return toolchain.PreprocessFile(o.Source, incs, defs)
}

func Build(o Options) (*Result, error) {
	o.defaults()
	userSources, userObjects, err := expandUserInputs(o.userSources())
	if err != nil {
		return nil, err
	}
	root, err := findTOS(o.TOSRoot)
	if err != nil {
		return nil, err
	}
	o.TOSRoot = root
	ti, err := resolveTinyOSTarget(root, o.Target)
	if err != nil {
		return nil, err
	}
	o.Target = ti.Name
	if o.MArch == "" {
		o.MArch = ti.March
	}
	if ti.Arch == "rv32" {
		if !hasRVC(o.MArch) || ti.UserRVC == "no" {
			o.NoRVC = true
		}
		if ti.UserRVC == "auto" && !o.NoRVC {
			o.RVCFallback = true
		}
	} else {
		o.NoRVC = true
		o.RVCFallback = false
	}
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
	for _, name := range []string{"usys.h", "syscall_rv32.S", "crt0_rv32.S", "syscall_arm.S", "crt0_arm.S"} {
		data, err := runtimeFiles.ReadFile("runtime/" + name)
		if err != nil {
			return nil, err
		}
		if err := os.WriteFile(filepath.Join(shim, name), data, 0o644); err != nil {
			return nil, err
		}
	}
	arch := ti.Arch
	incs := []string{shim}
	incs = append(incs, o.IncludeDirs...)
	incs = append(incs,
		filepath.Join(root, "user"),
		filepath.Join(root, "include"),
		filepath.Join(root, "kernel"),
		filepath.Join(root, "arch", arch),
	)
	defs := archDefines(arch)
	if ti.AppGrain > 0 {
		defs = append(defs, fmt.Sprintf("TOS_APP_GRAIN=%d", ti.AppGrain))
	}
	defs = append(defs, buildConfigDefines(root, o.Target)...)
	defs = append(defs, o.Defines...)

	asmSource := func(src, stem, asmText, march string) (*toolchain.Object, error) {
		asmPath := filepath.Join(work, stem+".s")
		if err := os.WriteFile(asmPath, []byte(asmText), 0o644); err != nil {
			return nil, err
		}
		var obj *toolchain.Object
		var err error
		if arch == "arm" {
			obj, err = toolchain.AssembleARM([]byte(asmText), asmPath, ti.Thumb1)
		} else {
			obj, err = toolchain.AssembleRV32([]byte(asmText), asmPath, march)
		}
		if err != nil {
			return nil, fmt.Errorf("assemble %s: %w", asmPath, err)
		}
		if err := toolchain.SaveObject(addObjPath(work, stem), obj); err != nil {
			return nil, fmt.Errorf("save %s: %w", addObjPath(work, stem), err)
		}
		return obj, nil
	}

	// attempt compiles and links the runtime and user translation units with
	// RVC enabled or disabled. A nil Result with a straddle hit means the
	// image needs the no-RVC retry.
	attempt := func(useRVC bool) (*Result, codePageStraddle, error) {
		asmMarch := o.MArch
		if !useRVC {
			asmMarch = withoutRVC(o.MArch)
		}
		var objs []*toolchain.Object
		maxFrame := 0

		compileTinyOS := func(src, stem string, needMain bool) (*compiler.Module, error) {
			text, err := toolchain.PreprocessFile(src, incs, defs)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", src, err)
			}
			backendTarget := "rv32"
			if arch == "arm" {
				if ti.Thumb1 {
					backendTarget = "thumb1"
				} else {
					backendTarget = "arm"
				}
			}
			m, err := compiler.CompileForBackendTargetOptionsSpeed(text, backendTarget, !needMain, o.Speed)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", src, err)
			}
			var asm string
			if arch == "arm" {
				cpu := "cortex-m3"
				if ti.Thumb1 {
					cpu = "cortex-m0plus"
				}
				asm, _, err = compiler.EmitARM(m, compiler.ARMOptions{CPU: cpu, Thumb1: ti.Thumb1})
			} else {
				var st compiler.RV32Stats
				asm, st, err = compiler.EmitRV32Opts(m, compiler.RV32Options{
					Compressed: useRVC, TinyOSPIE: true, Speed: o.Speed,
					Zba:  compiler.RV32MarchHasZba(asmMarch),
					Zcmp: compiler.RV32MarchHasZcmp(asmMarch),
					Zbb:  compiler.RV32MarchHasZbb(asmMarch),
					Zbs:  compiler.RV32MarchHasZbs(asmMarch),
				})
				if st.MaxFrame > maxFrame {
					maxFrame = st.MaxFrame
				}
			}
			if err != nil {
				return nil, fmt.Errorf("%s: %w", src, err)
			}
			obj, err := asmSource(src, stem, asm, asmMarch)
			if err != nil {
				return nil, err
			}
			objs = append(objs, obj)
			return m, nil
		}
		// TinyOS runtime order mirrors userRuntimeSources().
		runtime := []string{"lib.c", "syscall.c", "heap.c", "aeabi.c", "fix16.c", "floatprint.c", "faeabi.c", "softfloat32.c"}
		if containsDefine(defs, "TOS_KTHREADS") {
			runtime = append(runtime, "thread.c")
		}
		for _, name := range runtime {
			src := filepath.Join(root, "user", name)
			stem := strings.TrimSuffix(name, ".c")
			if _, err := compileTinyOS(src, stem, false); err != nil {
				return nil, codePageStraddle{}, err
			}
		}
		// User translation units. A single input keeps the historical
		// "userprog" stem (tests and -work scripts rely on userprog.s); a
		// directory or explicit multi-file list compiles each file as its
		// own object and lets the linker resolve cross-TU symbols.
		multiUser := len(userSources) > 1
		var userMods []*compiler.Module
		var mainFiles []string
		for i, src := range userSources {
			stem := "userprog"
			if multiUser {
				stem = fmt.Sprintf("userprog_%d_%s", i, sourceStem(src))
			}
			needMain := !multiUser && len(userObjects) == 0
			m, err := compileTinyOS(src, stem, needMain)
			if err != nil {
				return nil, codePageStraddle{}, err
			}
			userMods = append(userMods, m)
			if m != nil {
				if idx, ok := m.FuncIndex["main"]; ok && idx >= 0 {
					mainFiles = append(mainFiles, src)
				}
			}
		}
		if len(userSources) > 0 && len(userObjects) == 0 {
			if len(mainFiles) == 0 {
				return nil, codePageStraddle{}, fmt.Errorf("missing definition of main")
			}
			if len(mainFiles) > 1 {
				return nil, codePageStraddle{}, fmt.Errorf("multiple definitions of main in %s", strings.Join(mainFiles, ", "))
			}
		}
		// Precompiled toscc objects link like any other user TU in command order.
		for _, objPath := range userObjects {
			abs, err := filepath.Abs(objPath)
			if err != nil {
				return nil, codePageStraddle{}, err
			}
			obj, err := toolchain.LoadObject(abs)
			if err != nil {
				return nil, codePageStraddle{}, err
			}
			objs = append(objs, obj)
		}
		// goc32 injects a default 8 KiB TOS_HEAP note when the program uses heap
		// APIs without declaring TOS_HEAP() itself.
		heapUsed, heapNote := false, false
		for _, userMod := range userMods {
			used, note := scanHeapUsage(userMod)
			heapUsed = heapUsed || used
			heapNote = heapNote || note
		}
		if heapUsed && !heapNote {
			nsPath := filepath.Join(work, "default_heap.S")
			src := "\t.section .note.tos,\"a\",@note\n\t.balign 4\n\t.word 7\n\t.word 4\n\t.word 2\n\t.byte 84,105,110,121,79,83,0\n\t.balign 4\n\t.word 8192\n"
			if err := os.WriteFile(nsPath, []byte(src), 0o644); err != nil {
				return nil, codePageStraddle{}, err
			}
			obj, err := asmSource(nsPath, "default_heap", src, asmMarch)
			if err != nil {
				return nil, codePageStraddle{}, err
			}
			objs = append(objs, obj)
		}
		// crt0 and syscall entry assembly.
		crt0Name := "crt0_" + arch
		for _, name := range []string{crt0Name, "syscall_" + arch} {
			asmPath := filepath.Join(shim, name+".S")
			data, err := os.ReadFile(asmPath)
			if err != nil {
				return nil, codePageStraddle{}, err
			}
			obj, err := asmSource(asmPath, name, string(data), asmMarch)
			if err != nil {
				return nil, codePageStraddle{}, err
			}
			// put crt0 first for deterministic link order
			if name == crt0Name {
				objs = append([]*toolchain.Object{obj}, objs...)
			} else {
				objs = append(objs, obj)
			}
		}
		elf := filepath.Join(work, "userprog.elf")
		padPages := arch == "rv32" && useRVC && o.RVCFallback
		pagePads := 0
		machine := uint16(ld.EM_RISCV)
		if arch == "arm" {
			machine = ld.EM_ARM
		}
		image, err := toolchain.Link(objs, toolchain.LinkOptions{
			Machine:        machine,
			Thumb:          arch == "arm",
			RVC:            arch == "rv32" && useRVC,
			PadPages:       padPages,
			Entry:          "_start",
			PadCount:       &pagePads,
			RelaxUnaligned: arch == "rv32",
			RelaxJalToCJ:   boolPtr(false),
		})
		if err != nil {
			return nil, codePageStraddle{}, fmt.Errorf("link: %w", err)
		}
		if err := os.WriteFile(elf, image, 0o644); err != nil {
			return nil, codePageStraddle{}, err
		}
		rawELF := image
		// RP2350/Hazard3 and ESP32-C6 split executable PMP runs at 4 KiB
		// page granularity; with RVC a 32-bit fetch can cross two entries and
		// fault. The built-in linker pads straddling instructions with c.nop
		// when requested; if a straddle remains, fall back to a whole-program
		// no-RVC rebuild.
		var straddle codePageStraddle
		if arch == "rv32" {
			straddle = findCodePageStraddle(rawELF)
			if straddle.Hit {
				if useRVC && o.RVCFallback {
					return nil, straddle, nil
				}
				if !useRVC {
					return nil, straddle, fmt.Errorf("%s: %d-byte instruction at 0x%08x crosses a 4 KiB page even without RVC", o.Source, straddle.Size, straddle.Addr)
				}
			}
		}
		// Stack-fit check: the largest frame must leave the same 512-byte margin
		// for argv/return addresses that goc32 reserves.
		hint, err := tosfmt.WindowHint(rawELF)
		if err != nil {
			return nil, codePageStraddle{}, fmt.Errorf("read ELF hints: %w", err)
		}
		stackLimit := int(hint.StackAsk)
		if stackLimit == 0 {
			stackLimit = o.StackDefault
		}
		if maxFrame+512 > stackLimit {
			return nil, codePageStraddle{}, fmt.Errorf("largest function needs a %d-byte stack frame; this program gets %d bytes (no/inadequate TOS_STACK); raise TOS_STACK(%d) or move large arrays to .bss/heap",
				maxFrame, stackLimit, nextPow2(maxFrame+512))
		}
		outAbs, err := filepath.Abs(o.Output)
		if err != nil {
			return nil, codePageStraddle{}, err
		}
		if err := os.MkdirAll(filepath.Dir(outAbs), 0o755); err != nil {
			return nil, codePageStraddle{}, err
		}
		packed, err := tosfmt.Pack(elf, outAbs)
		if err != nil {
			return nil, codePageStraddle{}, fmt.Errorf("pack: %w", err)
		}
		return &Result{
			ELFPath: elf, TOSPath: outAbs,
			RawSize: packed.RawSize, CompSize: packed.CompSize,
			Span: int(packed.Hint.Span), StackAsk: int(packed.Hint.StackAsk), HeapAsk: int(packed.Hint.HeapAsk),
			WorkDir: work, NoRVC: !useRVC, PagePads: pagePads,
		}, straddle, nil
	}

	res, straddle, err := attempt(!o.NoRVC)
	if err != nil {
		return nil, err
	}
	if res != nil {
		return res, nil
	}
	// The RVC image straddled a 4 KiB page; rebuild the whole program without
	// RVC (all objects use rv32im/rv32ima-style non-compressed instructions).
	res, second, err := attempt(false)
	if err != nil {
		return nil, err
	}
	if second.Hit {
		return nil, fmt.Errorf("%s: still crosses a 4 KiB page after rebuilding without RVC (%d-byte instruction at 0x%08x)", o.Source, second.Size, second.Addr)
	}
	res.NoRVC = true
	res.RVCFallback = true
	res.StraddleAddr = straddle.Addr
	res.StraddleSize = straddle.Size
	return res, nil
}

// addObjPath is the disk path used for per-TU serialized objects and
// assembly listings in the work directory.
func archDefines(arch string) []string {
	if arch == "arm" {
		return []string{"__TINYOS__=1", "__arm__=1", "__thumb__=1"}
	}
	return []string{"__TINYOS__=1", "__riscv=1"}
}

func addObjPath(work, stem string) string { return filepath.Join(work, stem+".o") }

// sourceStem returns a filename-safe stem for per-file object/assembly names.
func sourceStem(path string) string {
	base := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	var b strings.Builder
	for _, r := range base {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	if b.Len() == 0 {
		return "unit"
	}
	return b.String()
}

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

func boolPtr(v bool) *bool { return &v }
