package build

// Standalone user-program build entry point used by `tos deploy`.
//
// buildUser() scans and links every program in user/ for a full image; this
// file builds exactly one external C source through the same runtime, flags,
// linker script, heap-note injection and stack/window checks, so a deployed
// program cannot quietly differ from one shipped in the filesystem image.

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"tosfmt"
)

// userSizeOpt names the numeric runtimes compiled at -Oz regardless of the
// user optimization level.  Shared by the full tree build and the single
// program build.
var userSizeOpt = map[string]bool{
	"softfloat32.c": true,
	"floatprint.c":  true,
	"fix16.c":       true,
}

// userRuntimeSources are the common objects every user program links.  crt0
// is per architecture; the rest are target-independent C.  kthreads adds the
// small thread shim only when the kernel supports it.
func (b *Builder) userRuntimeSources() []string {
	common := []string{
		"crt0_" + b.Target.Arch + ".S",
		"lib.c", "syscall.c", "heap.c", "aeabi.c",
		"fix16.c", "floatprint.c", "faeabi.c", "softfloat32.c",
	}
	if b.feature("kthreads") {
		common = append(common, "thread.c")
	}
	return common
}

// userCompileFlags assembles the user C flag set: PIC/app grain, feature
// defines, the board RVC policy, stack-usage emission, the VLA hard error and
// the optimization level.  extraOpt is appended last (and therefore wins over
// the config/TOS_USER_OPT level); pass "" for the normal tree behaviour.
//
// The returned isaNoC flags and autoRVC flag drive the no-RVC rebuild for
// images whose code straddles a protection page.
func (b *Builder) userCompileFlags(extraOpt string) (cflags, isaNoC []string, autoRVC bool, err error) {
	grain, _, _ := b.Target.WindowGeometry()
	flags := []string{"-fPIC", fmt.Sprintf("-DTOS_APP_GRAIN=%d", grain)}
	flags = append(flags, b.userDefines()...)

	rvcMode := b.userRVCMode()
	isaNoC = b.userISANoC()
	if rvcMode != "" && isaNoC == nil {
		return nil, nil, false, fmt.Errorf(
			"[user] rvc is set but %s has no C extension to remove", b.Target.March)
	}
	autoRVC = rvcMode == "auto"
	if rvcMode == "no" {
		flags = append(flags, isaNoC...)
	}

	// clang's -fstack-usage leaves a .su next to every object for
	// checkUserStack(); zig cc does not promise those files and the check
	// skips objects without one.
	if !strings.Contains(strings.ToLower(filepath.Base(b.TC.CC[0])), "zig") {
		flags = append(flags, "-fstack-usage")
	}
	// A VLA frame is only sized at runtime, so the static stack check cannot
	// bound it; reject it in the frontend (toscc does the same).
	flags = append(flags, "-Wvla", "-Werror=vla")

	if uo := b.userOptFlag(); uo != "" {
		flags = append(flags, b.optArgs(uo)...)
	}
	if extraOpt = strings.TrimSpace(extraOpt); extraOpt != "" {
		// The per-program user/<name>/opt file has the last word on -O, so it
		// is spelled for the driver one token at a time like every other
		// level; -Oz needs translating for zig (see optArgs).
		for _, f := range strings.Fields(extraOpt) {
			flags = append(flags, b.optArgs(f)...)
		}
	}
	return flags, isaNoC, autoRVC, nil
}

// PrepareUserBuild runs the configuration/toolchain half of Build() without
// compiling the kernel or building a filesystem image.  It is idempotent: the
// full build calls the same underlying steps in the same order.
func (b *Builder) PrepareUserBuild() error {
	if b.Target.Name == "" {
		b.Target = Targets["x86"]
	}
	if err := b.ensureBoardConfig(); err != nil {
		return err
	}
	if err := b.validateConfig(b.Config); err != nil {
		return err
	}
	if err := b.writeBoardHeader(); err != nil {
		return err
	}
	b.ensureDriverDirs()
	if len(b.TC.CC) == 0 {
		tc, err := DetectToolchain(b.Target)
		if err != nil {
			return err
		}
		b.TC = tc
	}
	for _, d := range []string{
		filepath.Join(b.BuildDir, "user"),
		filepath.Join(b.BuildDir, "user", "bin"),
	} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return err
		}
	}
	return nil
}

// UserProgramRequest names one external C source to build as a user PIE.
type UserProgramRequest struct {
	// Name is the bare program/output name (no directory).  Defaults to the
	// source file stem.
	Name string
	// SourcePath is a single .c file.  When it already is user/<Name>.c it is
	// compiled in place and never deleted; otherwise it is staged there for
	// the duration of the build and removed unless KeepStaged is set.
	SourcePath string
	// Opt overrides the user optimization flags at highest precedence
	// (e.g. "-O2", "-Oz").  "" inherits TOS_USER_OPT/config/target.
	Opt string
	// KeepStaged keeps a source copied into user/ after linking.
	KeepStaged bool
}

// BuiltUserProgram describes a successfully linked user ELF.
type BuiltUserProgram struct {
	Name string
	ELF  string
	Hint tosfmt.Hint
	// Staged is the user/<name>.c path when KeepStaged retained a copy.
	Staged string
}

// reservedUserNames are the runtime translation units compileUserTree links
// as common objects; an external program cannot stage over them.
var reservedUserNames = map[string]bool{
	"lib": true, "syscall": true, "heap": true, "aeabi": true,
	"fix16": true, "floatprint": true, "faeabi": true, "softfloat32": true,
	"thread": true, "crt0": true,
}

func validUserName(name string) bool {
	if name == "" || name == "." || name == ".." {
		return false
	}
	if strings.ContainsAny(name, `/\`) || strings.Contains(name, "..") {
		return false
	}
	if reservedUserNames[name] {
		return false
	}
	return true
}

func sameFilePath(a, b string) bool {
	aa, err1 := filepath.Abs(a)
	bb, err2 := filepath.Abs(b)
	if err1 != nil || err2 != nil {
		return a == b
	}
	if runtime.GOOS == "windows" {
		return strings.EqualFold(aa, bb)
	}
	return aa == bb
}

func copyUserFile(src, dst string) error {
	in, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	return os.WriteFile(dst, in, 0o644)
}

// BuildUserProgram compiles and links exactly one user program, applying the
// same heap-note injection, stack check, RVC straddle rebuild and window/code
// page guards as the full image build.
func (b *Builder) BuildUserProgram(req UserProgramRequest) (*BuiltUserProgram, error) {
	if err := b.PrepareUserBuild(); err != nil {
		return nil, err
	}

	src, err := filepath.Abs(req.SourcePath)
	if err != nil {
		return nil, err
	}
	if strings.ToLower(filepath.Ext(src)) != ".c" {
		return nil, fmt.Errorf("BuildUserProgram needs a .c source, got %q", req.SourcePath)
	}
	if _, err := os.Stat(src); err != nil {
		return nil, err
	}

	name := req.Name
	if name == "" {
		name = strings.TrimSuffix(filepath.Base(src), filepath.Ext(src))
	}
	if !validUserName(name) {
		return nil, fmt.Errorf("invalid program name %q", name)
	}

	udir := filepath.Join(b.Root, "user")
	if err := os.MkdirAll(udir, 0o755); err != nil {
		return nil, err
	}
	staged := filepath.Join(udir, name+".c")

	// Stage an out-of-tree source.  Never overwrite a different file the
	// tree already owns; an identical copy is reused but not deleted (it may
	// be the user's own source).
	ownedStaging := false
	if !sameFilePath(src, staged) {
		switch existing, err := os.ReadFile(staged); {
		case err == nil:
			in, rerr := os.ReadFile(src)
			if rerr != nil {
				return nil, rerr
			}
			if !bytes.Equal(existing, in) {
				return nil, fmt.Errorf(
					"refusing to overwrite existing %s; re-run with a different -name or merge the sources first",
					staged)
			}
		case os.IsNotExist(err):
			if err := copyUserFile(src, staged); err != nil {
				return nil, err
			}
			ownedStaging = true
		default:
			return nil, err
		}
	}
	if ownedStaging && !req.KeepStaged {
		defer os.Remove(staged)
	}

	cflags, isaNoC, autoRVC, err := b.userCompileFlags(req.Opt)
	if err != nil {
		return nil, err
	}
	common := b.userRuntimeSources()
	incs := []string{
		udir,
		filepath.Join(b.Root, "include"),
		filepath.Join(b.Root, "kernel"),
		filepath.Join(b.Root, "arch", b.Target.Arch),
	}

	b.logf("user program %s\n", name)
	commonA, progA, err := b.compileUserTree(udir, incs, cflags, "user",
		common, []string{name}, nil, userSizeOpt, nil)
	if err != nil {
		return nil, err
	}
	if len(progA[name]) == 0 {
		return nil, fmt.Errorf("no objects were produced for %s", name)
	}

	out := filepath.Join(b.BuildDir, "user", "bin", name)
	linkOne := func(commonObjs, progObjs []string, flags []string) (string, error) {
		objs := append(append([]string{}, commonObjs...), progObjs...)
		note, nerr := b.defaultHeapNote(name, progObjs, flags)
		if nerr != nil {
			return "", nerr
		}
		if note != "" {
			objs = append(objs, note)
		}
		if lerr := b.linkPIE(objs, filepath.Join(udir, "user.ld"), out); lerr != nil {
			return "", lerr
		}
		if serr := b.checkUserStack(name, out, objs); serr != nil {
			return "", serr
		}
		return out, nil
	}

	if _, err := linkOne(commonA, progA[name], cflags); err != nil {
		return nil, err
	}

	// RISC-V "auto" RVC policy: a compressed instruction straddling a PMP
	// page boundary needs a no-C rebuild, exactly as in buildUser().
	if autoRVC && imageStraddles(out) {
		noFlags := append(append([]string{}, cflags...), isaNoC...)
		commonB, progB, err := b.compileUserTree(udir, incs, noFlags,
			filepath.Join("user", "noc"), common, []string{name}, nil,
			userSizeOpt, nil)
		if err != nil {
			return nil, err
		}
		if _, err := linkOne(commonB, progB[name], noFlags); err != nil {
			return nil, err
		}
		if imageStraddles(out) {
			return nil, fmt.Errorf(
				"bin/%s: still crosses a protection-block boundary after rebuilding without RVC",
				name)
		}
		b.logf("      RVC bin/%s: rebuilt without compressed instructions\n", name)
	}

	data, err := os.ReadFile(out)
	if err != nil {
		return nil, err
	}
	// Same pre-pack guards buildFSImage() applies to every staged program.
	if err := b.checkWindow("bin/"+name, data); err != nil {
		return nil, err
	}
	if err := b.checkCodePages("bin/"+name, data); err != nil {
		return nil, err
	}

	hint, err := tosfmt.WindowHint(data)
	if err != nil {
		return nil, fmt.Errorf("window hint: %w", err)
	}
	b.logf("      LD  bin/%s (span=%d stack=%d heap=%d)\n",
		name, hint.Span, hint.StackAsk, hint.HeapAsk)

	res := &BuiltUserProgram{Name: name, ELF: out, Hint: hint}
	if req.KeepStaged {
		res.Staged = staged
	}
	return res, nil
}
