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
	"sort"
	"strings"

	"toscc/internal/compiler"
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
	Sources      []string
	Output       string // .tos output path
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
	// PagePads counts inline-RVC page fixups (NC expansion/c.nop insertion)
	// applied while keeping compressed instructions enabled.
	PagePads int
}

func (o *Options) defaults() {
	if len(o.Sources) > 0 && o.Source == "" {
		o.Source = o.Sources[0]
	}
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

// Preprocess runs the TinyOS include/define setup and clang -E for one source.
func Preprocess(o Options) (string, error) {
	if o.Clang == "" {
		o.Clang = "clang"
	}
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
		filepath.Join(root, "arch", "rv32"),
	)
	// The goc usys shim avoids GCC extended inline asm in syscall.c.
	if st, err := os.Stat(filepath.Join(root, "goc32", "tinyos", "goc", "usys.h")); err == nil && !st.IsDir() {
		incs = append([]string{filepath.Join(root, "goc32", "tinyos", "goc")}, incs...)
	}
	defs := []string{"__TINYOS__=1", "__riscv=1"}
	if ti.AppGrain > 0 {
		defs = append(defs, fmt.Sprintf("TOS_APP_GRAIN=%d", ti.AppGrain))
	}
	defs = append(defs, buildConfigDefines(root, ti.Name)...)
	defs = append(defs, o.Defines...)
	return compiler.PreprocessFileFor(o.Clang, o.Source, incs, defs,
		"--target=riscv32-unknown-elf", "-march=rv32im")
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
	if !hasRVC(o.MArch) || ti.UserRVC == "no" {
		o.NoRVC = true
	}
	if ti.UserRVC == "auto" && !o.NoRVC {
		o.RVCFallback = true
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
	if ti.AppGrain > 0 {
		defs = append(defs, fmt.Sprintf("TOS_APP_GRAIN=%d", ti.AppGrain))
	}
	defs = append(defs, buildConfigDefines(root, o.Target)...)
	defs = append(defs, o.Defines...)

	// attempt compiles and links the runtime and user translation unit with
	// RVC enabled or disabled. A nil Result with a straddle hit means the
	// image needs the no-RVC retry.
	attempt := func(useRVC bool) (*Result, codePageStraddle, error) {
		needDebug := useRVC && o.RVCFallback
		asmMarch := o.MArch
		if !useRVC {
			asmMarch = withoutRVC(o.MArch)
		}
		var objs []string
		maxFrame := 0
		addObj := func(stem string) { objs = append(objs, filepath.Join(work, stem+".o")) }

		compileTinyOS := func(src, stem string, needMain bool) (*compiler.Module, error) {
			text, err := compiler.PreprocessFileFor(o.Clang, src, incs, defs,
				"--target=riscv32-unknown-elf", "-march=rv32im")
			if err != nil {
				return nil, fmt.Errorf("%s: %w", src, err)
			}
			m, err := compiler.CompileForBackendTargetOptionsSpeed(text, "rv32", !needMain, o.Speed)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", src, err)
			}
			asm, st, err := compiler.EmitRV32Opts(m, compiler.RV32Options{
				Compressed: useRVC, TinyOSPIE: true, Speed: o.Speed,
				Zba:  compiler.RV32MarchHasZba(asmMarch),
				Zcmp: compiler.RV32MarchHasZcmp(asmMarch),
				Zbb:  compiler.RV32MarchHasZbb(asmMarch),
				Zbs:  compiler.RV32MarchHasZbs(asmMarch),
			})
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
			return m, clangAssemble(o.Clang, asmPath, addObjPath(work, stem), asmMarch, needDebug)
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
			addObj(stem)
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
		// Precompiled user objects link like any other user TU in command order.
		for _, obj := range userObjects {
			abs, err := filepath.Abs(obj)
			if err != nil {
				return nil, codePageStraddle{}, err
			}
			objs = append(objs, abs)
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
			obj := addObjPath(work, "default_heap")
			if err := clangAssemble(o.Clang, nsPath, obj, asmMarch, needDebug); err != nil {
				return nil, codePageStraddle{}, err
			}
			objs = append(objs, obj)
		}
		// crt0 and syscall entry assembly.
		for _, name := range []string{"crt0_rv32", "syscall_rv32"} {
			obj := addObjPath(work, name)
			if err := clangAssemble(o.Clang, filepath.Join(shim, name+".S"), obj, asmMarch, needDebug); err != nil {
				return nil, codePageStraddle{}, err
			}
			// put crt0 first for deterministic link order
			if name == "crt0_rv32" {
				objs = append([]string{obj}, objs...)
			} else {
				objs = append(objs, obj)
			}
		}
		elf := filepath.Join(work, "userprog.elf")
		linkELF := func(strip bool) error {
			linkArgs := []string{
				"-m", "elf32lriscv",
				"-T", filepath.Join(root, "user", "user.ld"),
				"-nostdlib", "-pie", "--gc-sections",
				"-z", "max-page-size=16", "-z", "now",
			}
			if strip {
				linkArgs = append(linkArgs, "-s")
			}
			linkArgs = append(linkArgs, "-o", elf)
			linkArgs = append(linkArgs, objs...)
			if out, err := runTool(o.LLD, linkArgs...); err != nil {
				return fmt.Errorf("link: %v\n%s", err, out)
			}
			return nil
		}
		if err := linkELF(!needDebug); err != nil {
			return nil, codePageStraddle{}, err
		}
		rawELF, err := os.ReadFile(elf)
		if err != nil {
			return nil, codePageStraddle{}, err
		}
		// RP2350/Hazard3 and ESP32-C6 split executable PMP runs at 4 KiB
		// page granularity; with RVC a 32-bit fetch can cross two entries and
		// fault. Prefer a local 2-byte page fixup (expand the preceding
		// compressed instruction to NC, or insert c.nop) so RVC is kept for
		// the rest of the program; only fall back to a whole-program no-RVC
		// rebuild if the fixup cannot converge.
		straddle := findCodePageStraddle(rawELF)
		pagePads := 0
		if useRVC && o.RVCFallback && needDebug {
			ok := !straddle.Hit
			if straddle.Hit {
				var pads int
				pads, ok = repairCodePageStraddles(elf, work, o.Clang, asmMarch, func() error { return linkELF(false) })
				if ok {
					pagePads = pads
				}
			}
			if ok {
				// Relink stripped so the final ELF layout matches a normal
				// build (debug sections were only needed for line findups).
				if err := linkELF(true); err != nil {
					return nil, codePageStraddle{}, err
				}
				rawELF, err = os.ReadFile(elf)
				if err != nil {
					return nil, codePageStraddle{}, err
				}
				straddle = findCodePageStraddle(rawELF)
			}
		}
		if straddle.Hit {
			if useRVC && o.RVCFallback {
				return nil, straddle, nil
			}
			if !useRVC {
				return nil, straddle, fmt.Errorf("%s: %d-byte instruction at 0x%08x crosses a 4 KiB page even without RVC", o.Source, straddle.Size, straddle.Addr)
			}
		}
		// Drop ELF section headers before packing, like TinyOS's own build does.
		if _, err := trimELFSections(elf); err != nil {
			return nil, codePageStraddle{}, fmt.Errorf("trim ELF sections: %w", err)
		}
		// Stack-fit check: the largest frame must leave the same 512-byte margin
		// for argv/return addresses that goc32 reserves.
		rawELF, err = os.ReadFile(elf)
		if err != nil {
			return nil, codePageStraddle{}, err
		}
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

// objs is populated with placeholders for runtime/user objects by addObj;
// this helper records that the actual file lives at work/<stem>.o.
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

func clangAssemble(clang, asmPath, objPath, march string, debug bool) error {
	if march == "" {
		march = "rv32imc"
	}
	args := []string{
		"--target=riscv32-unknown-elf", "-march=" + march, "-mabi=ilp32",
	}
	if debug {
		args = append(args, "-g")
	}
	args = append(args, "-c", asmPath, "-o", objPath)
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
