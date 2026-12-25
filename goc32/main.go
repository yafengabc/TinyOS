package main

// toscc (the goc32 tree) builds one TinyOS user program in one step:
//
//   C -> goc front end -> gocl IR text -> native32 asm -> goc32/as -> goc32/ld
//     -> LZ4TOS envelope
//
// Everything after the C front end is in this repository: there is no clang,
// no ld.lld, no libLLVM and no cgo in the path. The result is the same hinted
// LZ4TOS blob `tos build` would place in littlefs.
//
// Examples:
//   toscc user/hello.c
//   toscc -target esp32c3 -o build/hello.tos user/hello.c
//   toscc -target rp2040 user/hello.c
//   toscc -S user/hello.c          # assembly only, for debugging

import (
	"embed"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"goc/common"
	"goc/frontend"
	"goc32/internal/as"
	"goc32/internal/ld"
	"goc32/internal/obj"
	"gocl"
	"native32"
	"tosfmt"
)

//go:embed tinyos/goc/usys.h tinyos/goc/syscall_rv32.S tinyos/goc/syscall_arm.S
var shimFS embed.FS

type target struct {
	Name   string
	Arch   string // rv32 | arm
	IRArch string // riscv32 | armel
	CPU    string // cortex-m0plus / cortex-m3 / cortex-m33
}

var targets = map[string]target{
	"rv32":     {Name: "rv32", Arch: "rv32", IRArch: "riscv32"},
	"esp32c3":  {Name: "esp32c3", Arch: "rv32", IRArch: "riscv32"},
	"esp32c6":  {Name: "esp32c6", Arch: "rv32", IRArch: "riscv32"},
	"rp2350rv": {Name: "rp2350rv", Arch: "rv32", IRArch: "riscv32"},
	"rv32nc":   {Name: "rv32nc", Arch: "rv32", IRArch: "riscv32"},
	"arm":      {Name: "arm", Arch: "arm", IRArch: "armel", CPU: "cortex-m3"},
	"rp2040":   {Name: "rp2040", Arch: "arm", IRArch: "armel", CPU: "cortex-m0plus"},
	"rp2350":   {Name: "rp2350", Arch: "arm", IRArch: "armel", CPU: "cortex-m33"},
}

// asmArch maps a TinyOS target to the instruction set and the encodings its
// core can execute.  The RP2040's Cortex-M0+ has only 16-bit Thumb, so a long
// branch there is an error rather than a silently widened instruction.
func asmArch(t target) as.Arch {
	if t.Arch == "rv32" {
		return as.RV32
	}
	if strings.HasPrefix(t.CPU, "cortex-m0") || strings.HasPrefix(t.CPU, "cortex-m1") {
		return as.Thumb1
	}
	return as.Thumb2
}

// resolveRVC combines the target default (RV32C on for rv32/esp32c3, off for
// rv32nc) with an explicit -rvc/-no-rvc override.
func resolveRVC(t target, o options) (bool, error) {
	if t.Arch != "rv32" {
		if o.rvcSet {
			return false, fmt.Errorf("-rvc/-no-rvc only apply to RV32 targets (got %s)", t.Name)
		}
		return false, nil
	}
	if o.rvcSet {
		return o.rvc, nil
	}
	return t.Name != "rv32nc", nil
}

type options struct {
	target       string
	tos          string
	out          string
	incs         []string
	defs         []string
	stackDefault int
	asmOnly      bool
	irOnly       bool
	preOnly      bool
	packOnly     bool
	fromIR       bool
	keep         bool
	verbose      bool
	noBuildDefs  bool
	rvcSet       bool
	rvc          bool
	rvcFallback  bool
	sizeLevel    int
	inputs       []string
}

// prog is the name the usage and error messages use.  It follows argv[0], so
// the goc32 alias the 0.5.x packages carry still reports goc32.
var prog = "toscc"

func main() {
	if len(os.Args) > 0 {
		prog = strings.TrimSuffix(filepath.Base(os.Args[0]), ".exe")
	}
	o := options{target: "rv32", stackDefault: 4096}
	args := os.Args[1:]
	for i := 0; i < len(args); i++ {
		a := args[i]
		val := func() string {
			i++
			if i >= len(args) {
				fatalf("missing value for %s", a)
			}
			return args[i]
		}
		switch a {
		case "-target":
			o.target = val()
		case "-tos":
			o.tos = val()
		case "-o":
			o.out = val()
		case "-I":
			o.incs = append(o.incs, val())
		case "-D":
			o.defs = append(o.defs, val())
		case "-stack-default":
			n, err := strconv.Atoi(val())
			if err != nil || n < 0 {
				fatalf("-stack-default takes a byte count")
			}
			o.stackDefault = n
		case "-S":
			o.asmOnly = true
		case "-ir":
			o.irOnly = true
		case "-E":
			o.preOnly = true
		case "-pack":
			o.packOnly = true
		case "-ll":
			o.fromIR = true
		case "-keep":
			o.keep = true
		case "-v":
			o.verbose = true
		case "-no-build-defines":
			o.noBuildDefs = true
		case "-rvc":
			o.rvcSet, o.rvc = true, true
		case "-no-rvc":
			o.rvcSet, o.rvc = true, false
		case "-rvc-fallback":
			o.rvcFallback = true
		case "-O2":
			o.sizeLevel = 0
		case "-Os":
			o.sizeLevel = 1
		case "-Oz":
			o.sizeLevel = 2
		case "-h", "-help", "--help":
			usage()
			return
		default:
			if strings.HasPrefix(a, "-") {
				fatalf("unknown option %s", a)
			}
			o.inputs = append(o.inputs, a)
		}
	}
	if err := run(o); err != nil {
		fatalf("%v", err)
	}
}

func usage() {
	fmt.Printf(`usage: %s [options] file.c|dir ...

  -target NAME   rv32 (default), esp32c3, esp32c6, rp2350rv, rv32nc,
                 arm, rp2040, rp2350
  -tos DIR       TinyOS checkout (default: find user/lib.c walking up)
  -o FILE        output .tos / .s / .ll / .i (default: <base>.tos)
  -I DIR         extra include directory (repeatable)
  -D NAME[=VAL]  extra preprocessor define (repeatable)
  -stack-default N  stack a program gets when it declares no TOS_STACK
                 (default 4096, the board default; the frame check uses it)
  -rvc           force RV32C compressed encodings on (RV32 targets; default on,
                 off for rv32nc)
  -no-rvc        force RV32C compressed encodings off (RV32 targets)
  -rvc-fallback  for other RV32 targets, retry without RVC when a linked
                 instruction crosses a 4 KiB page (esp32c6/rp2350rv do this
                 by default)
  -O2            default speed-oriented RV32 pipeline
  -Os            cap loop unrolling at 4x for smaller code
  -Oz            disable loop unrolling and size-increasing wrappers
  -S             emit assembly only
  -ir            emit the gocl IR only
  -E             preprocess only
  -pack          wrap an already linked ELF in LZ4TOS (no compile)
  -ll            treat the input as LLVM IR text and emit assembly
  -keep          keep the temporary build directory
  -no-build-defines
                 do not import the -D flags recorded by the last tos build
  -v             print the pipeline steps
`, prog)
}

func fatalf(f string, a ...interface{}) {
	fmt.Fprintf(os.Stderr, prog+": "+f+"\n", a...)
	os.Exit(1)
}

func run(o options) error {
	if len(o.inputs) == 0 {
		usage()
		return fmt.Errorf("no input files")
	}
	t, ok := targets[o.target]
	if !ok {
		return fmt.Errorf("unknown target %q", o.target)
	}
	rvc, err := resolveRVC(t, o)
	if err != nil {
		return err
	}
	native32.ResetFrames()
	heapUsed = false
	heapNoteSeen = false
	if o.packOnly {
		if len(o.inputs) != 1 {
			return fmt.Errorf("-pack takes exactly one ELF")
		}
		out := outputPath(o.out, o.inputs[0], ".tos")
		res, err := tosfmt.Pack(o.inputs[0], out)
		if err != nil {
			return err
		}
		fmt.Printf("%s: %d -> %d bytes (LZ4TOS, hint %d/%d/%d)\n",
			out, res.RawSize, res.CompSize, res.Hint.Span, res.Hint.StackAsk, res.Hint.HeapAsk)
		return nil
	}
	if o.fromIR {
		if len(o.inputs) != 1 {
			return fmt.Errorf("-ll takes exactly one LLVM IR file")
		}
		raw, err := os.ReadFile(o.inputs[0])
		if err != nil {
			return err
		}
		m, err := native32.ParseModuleForTarget(string(raw), t.Arch, true)
		if err != nil {
			return fmt.Errorf("%s: IR parse: %w", o.inputs[0], err)
		}
		asmText, err := emitModule(m, t, o)
		if err != nil {
			return err
		}
		return writeFile(outputPath(o.out, o.inputs[0], ".s"), []byte(asmText))
	}
	tos, err := findTOS(o.tos, o.inputs[0])
	if err != nil {
		return err
	}
	inputs, err := expandInputs(o.inputs)
	if err != nil {
		return err
	}
	incs := append([]string{}, o.incs...)
	incs = append(incs,
		filepath.Join(tos, "user"),
		filepath.Join(tos, "include"),
		filepath.Join(tos, "kernel"),
		filepath.Join(tos, "arch", t.Arch),
	)
	defs := runtimeDefines(t, append(buildConfigDefines(tos, t.Name, o), o.defs...))
	arch := asmArch(t)

	if o.asmOnly || o.irOnly || o.preOnly {
		for _, src := range inputs {
			out := o.out
			if out == "" || isDir(out) {
				ext := ".s"
				if o.irOnly {
					ext = ".ll"
				} else if o.preOnly {
					ext = ".i"
				}
				out = replaceExt(src, ext)
				if isDir(o.out) {
					out = filepath.Join(o.out, filepath.Base(out))
				}
			}
			text, err := compileOne(src, t, incs, defs, o, 0, false)
			if err != nil {
				return err
			}
			if err := writeFile(out, []byte(text)); err != nil {
				return err
			}
		}
		return nil
	}

	tmp, err := os.MkdirTemp("", "goc32-")
	if err != nil {
		return err
	}
	if o.keep {
		fmt.Printf("temp: %s\n", tmp)
	} else {
		defer os.RemoveAll(tmp)
	}

	shim, err := extractShim(tmp)
	if err != nil {
		return err
	}
	// The shim's usys.h must win over arch/<arch>/usys.h.
	incs = append([]string{shim}, incs...)

	compileImage := func(rvc bool) ([]byte, error) {
		var objs []*obj.Object
		// Reset per-attempt frame/heap notes so a retry without RVC is identical
		// to compiling the program that way from the start.
		native32.ResetFrames()
		heapUsed = false
		heapNoteSeen = false

		build := func(src string, inline int, scanHeap bool) error {
			text, err := compileOne(src, t, incs, defs, o, inline, scanHeap)
			if err != nil {
				return err
			}
			if o.keep {
				_ = writeFile(filepath.Join(tmp, replaceExt(filepath.Base(src), ".s")), []byte(text))
			}
			if o.verbose {
				fmt.Printf("  as  %s (%d bytes)\n", src, len(text))
			}
			ob, err := as.Assemble([]byte(text), as.Opt{Arch: arch, File: src, RVC: rvc})
			if err != nil {
				return err
			}
			objs = append(objs, ob)
			return nil
		}

		// Runtime C: libc, syscall wrappers, the 64-bit division helpers and the
		// numeric runtimes.  Mirror the clang user link set: every program links
		// the same runtime objects, and the linker's reachability pass drops what
		// it does not use.
		for _, src := range []string{
			filepath.Join(tos, "user", "lib.c"),
			filepath.Join(tos, "user", "syscall.c"),
			filepath.Join(tos, "user", "heap.c"),
			filepath.Join(tos, "user", "aeabi.c"),
			filepath.Join(tos, "user", "fix16.c"),
			filepath.Join(tos, "user", "floatprint.c"),
			filepath.Join(tos, "user", "faeabi.c"),
			filepath.Join(tos, "user", "softfloat32.c"),
		} {
			if err := build(src, 0, false); err != nil {
				return nil, err
			}
		}
		// The optional user-space runtime follows the same feature defines as
		// `tos build`: kernel threads add thread.c.  Protothreads are a header
		// (user/pt.h), so they need no object.  The linker's reachability pass
		// drops thread.c when the program does not call into it.
		if hasDefine(defs, "TOS_KTHREADS") {
			if err := build(filepath.Join(tos, "user", "thread.c"), 0, false); err != nil {
				return nil, err
			}
		}
		// The program's own translation units.  Only C `static` functions reach
		// the inliner (they are `internal` in the IR), so this is safe even when
		// several input files are linked together: a sibling module cannot name a
		// static function from another translation unit.
		programInline := inlineLimit(t, o.sizeLevel)
		for _, src := range inputs {
			if err := build(src, programInline, true); err != nil {
				return nil, err
			}
		}
		// crt0 and the goc syscall entry.
		if err := buildAsm(filepath.Join(tos, "user", "crt0_"+t.Arch+".S"), arch, rvc, o, defs, &objs); err != nil {
			return nil, err
		}
		if err := buildAsm(filepath.Join(shim, "syscall_"+t.Arch+".S"), arch, rvc, o, defs, &objs); err != nil {
			return nil, err
		}

		// A user program that calls a heap API but declares no TOS_HEAP note gets
		// the same default ask the clang build reserves.  The request has to be an
		// ELF note: exec() reads asked_heap from .note.tos and rejects an envelope
		// whose header carries a different value, so it cannot be patched into the
		// LZ4TOS header after linking.  A user-supplied note (including TOS_HEAP(0))
		// is detected above and wins.
		if heapUsed && !heapNoteSeen {
			notePath := filepath.Join(tmp, "tos_default_heap.S")
			if err := os.WriteFile(notePath, []byte(defaultHeapNoteAsm(defaultHeapAsk)), 0o644); err != nil {
				return nil, err
			}
			if err := buildAsm(notePath, arch, rvc, o, defs, &objs); err != nil {
				return nil, err
			}
		}

		machine := uint16(ld.EM_RISCV)
		if t.Arch == "arm" {
			machine = ld.EM_ARM
		}
		padPages := t.Arch == "rv32" && rvc && (o.rvcFallback || rvcPageFallbackTarget(t))
		image, err := ld.Link(objs, ld.Options{Machine: machine, Thumb: t.Arch == "arm", RVC: rvc, PadPages: padPages, Trim: true, Entry: "_start"})
		if err != nil {
			return nil, err
		}
		return image, nil
	}
	useRVC := rvc
	var image []byte
	for attempt := 0; ; attempt++ {
		img, err := compileImage(useRVC)
		if err != nil {
			return err
		}
		if t.Arch == "rv32" && useRVC && (o.rvcFallback || rvcPageFallbackTarget(t)) {
			if addr, size, ok := rv32CodeStraddle(img); ok {
				fmt.Fprintf(os.Stderr, "%s: %d-byte instruction at 0x%08x crosses a 4 KiB page; rebuilding without RVC\n", inputs[0], size, addr)
				useRVC = false
				continue
			}
		}
		image = img
		rvc = useRVC
		break
	}

	hint, err := tosfmt.WindowHint(image)
	if err != nil {
		return err
	}
	if err := checkStackFit(native32.MaxFrameFunc, native32.MaxFrame,
		int(hint.StackAsk), o.stackDefault); err != nil {
		return err
	}
	elf := filepath.Join(tmp, "prog.elf")
	if err := os.WriteFile(elf, image, 0o644); err != nil {
		return err
	}
	out := outputPath(o.out, inputs[0], ".tos")
	res, err := tosfmt.Pack(elf, out)
	if err != nil {
		return err
	}
	fmt.Printf("%s: %d -> %d bytes (LZ4TOS, hint %d/%d/%d)\n",
		out, res.RawSize, res.CompSize, res.Hint.Span, res.Hint.StackAsk, res.Hint.HeapAsk)
	return nil
}

// rvcPageFallbackTarget reports boards whose RX mapping splits at 4 KiB page
// granularity (Hazard3 / RP2350 RV32 and ESP32-C6 PMP), so an RVC-enabled
// instruction may not straddle a page.  Other targets (QEMU/TOR) cannot split a
// code run and keep RVC even if a page boundary lies inside it.
func rvcPageFallbackTarget(t target) bool {
	return t.Name == "esp32c6" || t.Name == "rp2350rv"
}

func buildAsm(path string, arch as.Arch, rvc bool, o options, defs []string, objs *[]*obj.Object) error {
	src, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	src = filterAsm(src, defs)
	if o.verbose {
		fmt.Printf("  as  %s\n", path)
	}
	ob, err := as.Assemble(src, as.Opt{Arch: arch, File: path, RVC: rvc})
	if err != nil {
		return err
	}
	*objs = append(*objs, ob)
	return nil
}

// hasDefine reports whether a NAME or NAME=value define is in the list.
func hasDefine(defs []string, name string) bool {
	for _, d := range defs {
		if d == name || strings.HasPrefix(d, name+"=") {
			return true
		}
	}
	return false
}

// filterAsm applies the tiny preprocessor subset the hand-written .S files
// use: #if/#ifdef/#ifndef/#elif/#else/#endif with defined(NAME), NAME, !, &&
// and ||.  The C front end's preprocessor is not involved; in particular,
// the per-architecture crt0 and syscall shims pick their target this way.
func filterAsm(src []byte, defs []string) []byte {
	known := map[string]bool{}
	for _, d := range defs {
		name := d
		if i := strings.IndexByte(name, '='); i >= 0 {
			name = name[:i]
		}
		known[name] = true
	}
	type frame struct {
		parent, active, taken bool
	}
	stack := []frame{{parent: true, active: true}}
	active := func() bool { return stack[len(stack)-1].active }

	var out strings.Builder
	for _, line := range strings.Split(string(src), "\n") {
		t := strings.TrimSpace(line)
		if !strings.HasPrefix(t, "#") {
			if active() {
				out.WriteString(line)
				out.WriteByte('\n')
			}
			continue
		}
		f := strings.Fields(t)
		if len(f) == 0 {
			continue
		}
		switch f[0] {
		case "#if", "#ifdef", "#ifndef":
			cond := false
			rest := strings.TrimSpace(strings.TrimPrefix(t, f[0]))
			switch f[0] {
			case "#ifdef":
				cond = known[rest]
			case "#ifndef":
				cond = !known[rest]
			default:
				cond = evalAsmCond(rest, known)
			}
			p := active()
			stack = append(stack, frame{parent: p, active: p && cond, taken: p && cond})
		case "#elif":
			if len(stack) == 0 {
				continue
			}
			fr := &stack[len(stack)-1]
			rest := strings.TrimSpace(strings.TrimPrefix(t, f[0]))
			if fr.parent && !fr.taken {
				cond := evalAsmCond(rest, known)
				fr.active = cond
				fr.taken = cond
			} else {
				fr.active = false
			}
		case "#else":
			if len(stack) == 0 {
				continue
			}
			fr := &stack[len(stack)-1]
			fr.active = fr.parent && !fr.taken
			if fr.active {
				fr.taken = true
			}
		case "#endif":
			if len(stack) > 1 {
				stack = stack[:len(stack)-1]
			}
		}
	}
	return []byte(out.String())
}

func evalAsmCond(expr string, known map[string]bool) bool {
	for _, orPart := range strings.Split(expr, "||") {
		ok := true
		for _, andPart := range strings.Split(orPart, "&&") {
			if !evalAsmTerm(andPart, known) {
				ok = false
				break
			}
		}
		if ok {
			return true
		}
	}
	return false
}

func evalAsmTerm(term string, known map[string]bool) bool {
	t := strings.TrimSpace(term)
	neg := false
	for strings.HasPrefix(t, "!") {
		neg = !neg
		t = strings.TrimSpace(strings.TrimPrefix(t, "!"))
	}
	val := false
	if strings.HasPrefix(t, "defined") {
		name := strings.TrimSpace(strings.TrimPrefix(t, "defined"))
		name = strings.Trim(name, "() \t")
		val = known[name]
	} else {
		val = known[t]
	}
	if neg {
		return !val
	}
	return val
}

// inlineLimit is the instruction budget for single-call-site inlining.  It is
// deliberately small: the stack-machine frame grows when a callee's values are
// merged into the caller, and on ARMv6-M the extra slots cost more than the
// removed call.  The pass is also limited to a single input file, where a
// function cannot be referenced from a sibling translation unit.
func inlineLimit(t target, sizeLevel int) int {
	// TOSCC_INLINE_LIMIT overrides the budget for experiments: raising it is the
	// only way to learn whether a single-call-site helper (CoreMark's calc_func,
	// ~69 IR instructions) is worth moving into its caller now that the values
	// it adds are register allocated rather than spilled.
	if v := os.Getenv("TOSCC_INLINE_LIMIT"); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			return n
		}
	}
	// -Oz is the minimum-size mode: call overhead is cheaper than duplicating a
	// helper, and the hot-loop inliner can otherwise copy helpers of up to 240
	// instructions at every call site inside a loop.
	if sizeLevel >= 2 {
		return 0
	}
	if t.Arch == "rv32" {
		return 40
	}
	if t.Arch == "arm" && !strings.HasPrefix(t.CPU, "cortex-m0") && !strings.HasPrefix(t.CPU, "cortex-m1") {
		return 40
	}
	return 0
}

func runtimeDefines(t target, user []string) []string {
	d := []string{
		"__builtin_va_list=va_list",
		"__builtin_va_start=va_start",
		"__builtin_va_arg=va_arg",
		"__builtin_va_end=va_end",
		"__builtin_va_copy=va_copy",
		"__TINYOS__=1",
	}
	if t.Arch == "arm" {
		d = append(d, "__arm__=1")
	} else {
		d = append(d, "__riscv=1")
	}
	return append(d, user...)
}

// buildConfigDefines imports the -D flags `tos build` used for user programs
// on the same target: TOS_KTHREADS, TOS_MAILBOX and one TOS_<FEATURE> per
// enabled menuconfig feature.  build/build-config.txt is written by the build
// and records that exact list, so goc32 does not have to duplicate the
// menuconfig-to-macro mapping.
func buildConfigDefines(tos, target string, o options) []string {
	if o.noBuildDefs {
		return nil
	}
	// A per-target copy survives a later build for another board; the shared
	// file is the fallback (and what releases carry).
	path := filepath.Join(tos, "build", "build-config-"+target+".txt")
	data, err := os.ReadFile(path)
	if err != nil {
		path = filepath.Join(tos, "build", "build-config.txt")
		data, err = os.ReadFile(path)
		if err != nil {
			return nil
		}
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
	if cfgTarget != target {
		if o.verbose {
			fmt.Printf("  note: %s was built for %s, not %s; its feature defines are not used\n",
				path, cfgTarget, target)
		}
		return nil
	}
	if o.verbose && len(defs) > 0 {
		fmt.Printf("  -D from %s: %s\n", path, strings.Join(defs, " "))
	}
	return defs
}

// compileOne runs the C front end and the native32 back end and returns the
// assembly text. File-scope __asm__ blocks (user/aeabi.c's divmod helpers) are
// lifted out of the token stream and appended verbatim: they are already
// assembly and the assembler will consume them in the same object.
func compileOne(src string, t target, incs, defs []string, o options, inlineLimit int, scanHeap bool) (string, error) {
	raw, err := os.ReadFile(src)
	if err != nil {
		return "", err
	}
	// GCC basic/extended asm is not parsed by the front end. The TinyOS
	// userland uses the empty compiler barrier and the illegal-instruction
	// macro; basic asm statements with a non-empty template are additionally
	// routed to the native32 inline-asm intrinsic (no operands yet).
	srcText := "void __goc32_trap(void);\nvoid __goc32_inline_asm(const char *);\n" + string(raw)
	text := common.InjectDefines(srcText, defs)
	toks, err := common.PreprocessTarget(text, src, false, incs...)
	if err != nil {
		return "", fmt.Errorf("%s: preprocess: %w", src, err)
	}
	toks, fileAsm, err := rewriteAsm(toks)
	if err != nil {
		return "", fmt.Errorf("%s: %w", src, err)
	}
	if o.preOnly {
		return common.SerializeTokens(toks), nil
	}
	prog, err := frontend.Parse(toks)
	if err != nil {
		return "", fmt.Errorf("%s: parse: %w", src, err)
	}
	if errs := frontend.CheckUnit(prog); len(errs) > 0 {
		var real []string
		for _, e := range errs {
			if strings.Contains(e.Error(), "program has no main()") {
				continue
			}
			real = append(real, e.Error())
		}
		if len(real) > 0 {
			return "", fmt.Errorf("%s: type errors:\n  %s", src, strings.Join(real, "\n  "))
		}
	}
	ir, err := gocl.TranslateIR(prog, t.IRArch)
	if err != nil {
		return "", fmt.Errorf("%s: %w", src, err)
	}
	if o.irOnly {
		return ir, nil
	}
	m, err := native32.ParseModuleForTargetSize(ir, t.Arch, true, o.sizeLevel > 0)
	if err != nil {
		return "", fmt.Errorf("%s: IR parse: %w", src, err)
	}
	if inlineLimit > 0 {
		native32.InlineSmall(m, inlineLimit)
		native32.ReoptimizeAfterInline(m, t.Arch, true)
	}
	if o.sizeLevel >= 2 {
		native32.InlineSmallSize(m)
		native32.ReoptimizeAfterInline(m, t.Arch, true)
	}
	if o.sizeLevel > 0 {
		native32.ThreadBoolChainLoads(m)
		native32.FoldConstantBranches(m)
	}
	if scanHeap {
		scanProgramHeap(m)
	}
	asmText, err := emitModule(m, t, o)
	if err != nil {
		return "", fmt.Errorf("%s: %w", src, err)
	}
	if len(fileAsm) > 0 {
		asmText += "\n" + strings.Join(fileAsm, "\n") + "\n"
	}
	return asmText, nil
}

// stackMargin is what the check leaves for what the compiler does not see:
// the argv block and the return addresses below the deepest frame.
const stackMargin = 512

// nextStack rounds up to the power-of-two stack the kernel accepts
// (stack_request_ok: a power of two, at least one page).
func nextStack(n int) int {
	want := 4096
	for want < n {
		want <<= 1
	}
	return want
}

// checkStackFit compares the largest frame with the stack the program
// asks for (TOS_STACK) or the board default.  A frame that does not fit
// crosses the guard hole in one `sub sp, sp, #N`: the first store lands
// in the writable image below, no page fault fires, and the overflow is
// silent.  The error names the size to declare instead of rejecting the
// array: an 8 KiB local is fine once the program asks for a 16 KiB
// stack.
func checkStackFit(fn string, frame, declared, fallback int) error {
	if frame == 0 {
		return nil
	}
	limit, how := declared, fmt.Sprintf("declares TOS_STACK(%d)", declared)
	if limit == 0 {
		limit = fallback
		how = fmt.Sprintf("gets %d bytes (no TOS_STACK)", fallback)
	}
	if frame+stackMargin <= limit {
		return nil
	}
	if fn == "" {
		fn = "?"
	}
	if declared == 0 {
		return fmt.Errorf("function %q needs a %d-byte stack frame; this program %s; "+
			"add TOS_STACK(%d), or move the array to .bss or the heap",
			fn, frame, how, nextStack(frame+stackMargin))
	}
	return fmt.Errorf("function %q needs a %d-byte stack frame; this program %s; "+
		"raise it to TOS_STACK(%d), or move the array to .bss or the heap",
		fn, frame, how, nextStack(frame+stackMargin))
}

// emitModule runs the back end for one translation unit.  The frames it
// records feed the stack-size check after the link, where the program's
// own TOS_STACK (if any) is known.
// defaultHeapAsk is what a toscc-built program gets when it calls a heap
// API but declares no TOS_HEAP; the build (internal/build) uses the same
// number for clang programs.  Without it the window leaves exactly zero
// heap and the first malloc returns NULL.
const defaultHeapAsk = 8 * 1024

var heapAPI = map[string]bool{
	"malloc": true, "calloc": true, "realloc": true, "sbrk": true,
	"thread_create": true,
}

// heapUsed and heapNoteSeen describe the program's own translation units.
// The runtime C sources are built with scanHeap=false: heap.c's malloc
// implementation calls sbrk, but that is how the allocator works, not evidence
// that the program itself needs a heap window.  run() resets both per build.
var (
	heapUsed     bool
	heapNoteSeen bool
)

func scanProgramHeap(m *native32.Module) {
	for _, g := range m.Globals {
		// TOS_HEAP() emits the tos_heap_note global into .note.tos; the native
		// back ends prefix IR globals with G_.  Its presence wins, including an
		// explicit TOS_HEAP(0).
		if strings.Contains(g.Name, "tos_heap_note") {
			heapNoteSeen = true
		}
	}
	for _, f := range m.Funcs {
		for _, b := range f.Blocks {
			for _, in := range b.Insts {
				if in.Op == "call" && !in.Indirect && heapAPI[in.Callee] {
					heapUsed = true
				}
			}
		}
	}
}

// defaultHeapNoteAsm is the .note.tos payload for TOS_HEAP(bytes), matching the
// C macro in user/lib.h: namesz=7 (the name includes its NUL), descsz=4,
// ntype=2 (heap), the "TinyOS" name padded to four bytes, then the u32 value.
func defaultHeapNoteAsm(bytes int) string {
	return fmt.Sprintf(
		"\t.section .note.tos,\"a\",%%note\n"+
			"\t.balign 4\n"+
			"\t.word 7\n"+
			"\t.word 4\n"+
			"\t.word 2\n"+
			"\t.byte 84,105,110,121,79,83,0\n"+
			"\t.balign 4\n"+
			"\t.word %d\n", bytes)
}

func emitModule(m *native32.Module, t target, o options) (string, error) {
	opt := native32.EmitOptions{SizeLevel: o.sizeLevel}
	if t.Arch == "arm" {
		return native32.EmitARMOpt(m, t.CPU, opt)
	}
	return native32.EmitRV32Opt(m, opt)
}

func extractShim(dir string) (string, error) {
	shim := filepath.Join(dir, "shim")
	if err := os.MkdirAll(shim, 0o755); err != nil {
		return "", err
	}
	for _, name := range []string{"usys.h", "syscall_rv32.S", "syscall_arm.S"} {
		data, err := shimFS.ReadFile("tinyos/goc/" + name)
		if err != nil {
			return "", err
		}
		if err := os.WriteFile(filepath.Join(shim, name), data, 0o644); err != nil {
			return "", err
		}
	}
	return shim, nil
}

func findTOS(explicit, firstInput string) (string, error) {
	candidates := []string{}
	if explicit != "" {
		candidates = append(candidates, explicit)
	}
	if env := os.Getenv("TOS_ROOT"); env != "" {
		candidates = append(candidates, env)
	}
	if firstInput != "" {
		if abs, err := filepath.Abs(firstInput); err == nil {
			candidates = append(candidates, abs)
		}
	}
	if cwd, err := os.Getwd(); err == nil {
		candidates = append(candidates, cwd)
	}
	for _, c := range candidates {
		dir := c
		if st, err := os.Stat(dir); err == nil && !st.IsDir() {
			dir = filepath.Dir(dir)
		}
		for {
			if isTOS(dir) {
				return dir, nil
			}
			parent := filepath.Dir(dir)
			if parent == dir {
				break
			}
			dir = parent
		}
	}
	return "", fmt.Errorf("cannot find the TinyOS checkout (pass -tos DIR; it needs user/lib.c)")
}

func isTOS(dir string) bool {
	need := []string{
		filepath.Join(dir, "user", "lib.c"),
		filepath.Join(dir, "user", "user.ld"),
		filepath.Join(dir, "include", "tos.h"),
		filepath.Join(dir, "kernel"),
	}
	for _, p := range need {
		if _, err := os.Stat(p); err != nil {
			return false
		}
	}
	return true
}

func expandInputs(args []string) ([]string, error) {
	var out []string
	seen := map[string]bool{}
	add := func(p string) {
		abs, _ := filepath.Abs(p)
		if !seen[abs] {
			seen[abs] = true
			out = append(out, p)
		}
	}
	for _, a := range args {
		st, err := os.Stat(a)
		if err != nil {
			return nil, err
		}
		if st.IsDir() {
			matches, err := filepath.Glob(filepath.Join(a, "*.c"))
			if err != nil {
				return nil, err
			}
			sort.Strings(matches)
			for _, m := range matches {
				add(m)
			}
			continue
		}
		add(a)
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("no C sources found")
	}
	return out, nil
}

func outputPath(explicit, firstInput, ext string) string {
	if explicit != "" {
		if isDir(explicit) {
			return filepath.Join(explicit, replaceExt(filepath.Base(firstInput), ext))
		}
		return explicit
	}
	return replaceExt(firstInput, ext)
}

func replaceExt(p, ext string) string {
	return strings.TrimSuffix(p, filepath.Ext(p)) + ext
}

func isDir(p string) bool {
	if p == "" {
		return false
	}
	st, err := os.Stat(p)
	return err == nil && st.IsDir()
}

func writeFile(p string, b []byte) error {
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(p, b, 0o644); err != nil {
		return err
	}
	if strings.HasSuffix(p, ".ll") {
		fmt.Printf("IR written to %s\n", p)
	} else if strings.HasSuffix(p, ".s") {
		fmt.Printf("assembly written to %s\n", p)
	}
	return nil
}

// rewriteAsm lowers GCC __asm__/asm constructs before the C parser, which
// has no AST node for the GNU statement form.  Empty barriers are dropped,
// illegal-instruction macros become a call to __goc32_trap, file-scope asm is
// returned separately for the assembler, and a basic statement with a
// non-empty template becomes a call to the __goc32_inline_asm intrinsic
// (translated to @llvm.goc.inlineasm by the IR front end).  Extended operand
// lists are rejected for now; the supported subset is no output/input operands
// and only "memory"/"cc" clobbers.
func rewriteAsm(toks []frontend.Token) ([]frontend.Token, []string, error) {
	var out []frontend.Token
	var fileAsm []string
	depth := 0
	for i := 0; i < len(toks); i++ {
		tk := toks[i]
		if tk.Text == "{" {
			depth++
			out = append(out, tk)
			continue
		}
		if tk.Text == "}" {
			if depth > 0 {
				depth--
			}
			out = append(out, tk)
			continue
		}
		if !isAsmToken(tk) {
			out = append(out, tk)
			continue
		}
		j := i + 1
		volatileSeen := false
		for j < len(toks) && (toks[j].Text == "volatile" || toks[j].Text == "__volatile__") {
			volatileSeen = true
			j++
		}
		if j >= len(toks) || toks[j].Text != "(" {
			out = append(out, tk)
			continue
		}
		open := j
		d := 0
		close := -1
		var sections [][]frontend.Token
		var cur []frontend.Token
		for k := open + 1; k < len(toks); k++ {
			t := toks[k]
			if t.Kind == frontend.TPunct {
				switch t.Text {
				case "(":
					d++
					cur = append(cur, t)
					continue
				case ")":
					if d == 0 {
						close = k
					} else {
						d--
						cur = append(cur, t)
						continue
					}
				case ":":
					if d == 0 {
						sections = append(sections, cur)
						cur = nil
						continue
					}
				}
			}
			if close >= 0 {
				break
			}
			cur = append(cur, t)
		}
		if close >= 0 {
			sections = append(sections, cur)
		}
		if close < 0 {
			return nil, nil, fmt.Errorf("unterminated inline asm")
		}
		var body strings.Builder
		if len(sections) > 0 {
			for _, t := range sections[0] {
				if t.Kind == frontend.TStr {
					body.Write(t.Str)
				}
			}
		}
		if depth == 0 {
			// A file-scope asm block is a piece of an assembly file written
			// inside a C file.  Hand it to the assembler instead of trying to
			// parse it as C.
			fileAsm = append(fileAsm, body.String())
			i = close
			if i+1 < len(toks) && toks[i+1].Text == ";" {
				i++
			}
			continue
		}
		// register int r0 __asm__("r0") = ... — a register-binding
		// declarator, not an asm statement. The back end treats register as a
		// no-op, so drop the binding and let normal allocation happen.
		if !volatileSeen && len(out) > 0 && out[len(out)-1].Kind == frontend.TIdent {
			after := ""
			if close+1 < len(toks) {
				after = toks[close+1].Text
			}
			switch after {
			case "=", ",", ";", "[":
				i = close
				continue
			}
		}
		asmBody := strings.TrimSpace(body.String())
		if asmBody == "" {
			// An empty asm is a compiler barrier; the stack-machine back ends
			// do not optimise, so dropping it is equivalent.
			i = close
			continue
		}
		if isTrapAsm(asmBody) {
			line := tk.Line
			out = append(out,
				frontend.Token{Kind: frontend.TIdent, Text: "__goc32_trap", Line: line},
				frontend.Token{Kind: frontend.TPunct, Text: "(", Line: line},
				frontend.Token{Kind: frontend.TPunct, Text: ")", Line: line},
			)
			i = close
			continue
		}
		// Validate optional operand/clobber groups.  Basic asm has none;
		// accept empty output/input groups and no-op clobbers.  Register
		// clobbers would require preserving those physical registers around
		// the block and are a later step, together with %0/%[name] operand
		// substitution.
		if len(sections) > 4 {
			return nil, nil, fmt.Errorf("inline asm has too many ':' sections")
		}
		if len(sections) > 1 && len(sections[1]) > 0 {
			return nil, nil, fmt.Errorf("inline asm output operands are not supported yet (%q)", asmBody)
		}
		if len(sections) > 2 && len(sections[2]) > 0 {
			return nil, nil, fmt.Errorf("inline asm input operands are not supported yet (%q)", asmBody)
		}
		if len(sections) > 3 {
			for _, t := range sections[3] {
				if t.Kind == frontend.TPunct && t.Text == "," {
					continue
				}
				if t.Kind != frontend.TStr {
					return nil, nil, fmt.Errorf("unsupported inline asm clobber token %q", t.Text)
				}
				clob := string(t.Str)
				if clob != "memory" && clob != "cc" {
					return nil, nil, fmt.Errorf("inline asm clobber %q is not supported yet", clob)
				}
			}
		}
		line := tk.Line
		out = append(out,
			frontend.Token{Kind: frontend.TIdent, Text: "__goc32_inline_asm", Line: line},
			frontend.Token{Kind: frontend.TPunct, Text: "(", Line: line},
			frontend.Token{Kind: frontend.TStr, Str: []byte(asmBody), Line: line},
			frontend.Token{Kind: frontend.TPunct, Text: ")", Line: line},
		)
		i = close
	}
	return out, fileAsm, nil
}

func isAsmToken(t frontend.Token) bool {
	if t.Kind != frontend.TIdent && t.Kind != frontend.TKeyword {
		return false
	}
	return t.Text == "__asm__" || t.Text == "__asm" || t.Text == "asm"
}

func isTrapAsm(s string) bool {
	return strings.Contains(s, "udf") ||
		strings.Contains(s, "ud2") ||
		strings.Contains(s, ".word 0") ||
		strings.Contains(s, "unimp") ||
		strings.Contains(s, "ebreak")
}
