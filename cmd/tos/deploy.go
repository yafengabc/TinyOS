package main

// `tos deploy` turns one source/ELF/envelope into a board-ready LZ4TOS file
// and optionally uploads it over the console xfer protocol in-process.  It is
// the library-backed replacement for staging a file by hand, running a full
// image build, packing with toscc and pushing with tosput.

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"tosfmt"
	"tosxfer"

	"tinyos/internal/build"
)

// reorderInterspersed moves flags ahead of positional arguments so the natural
// `tos deploy prog.c -port COMx` form works: the stdlib flag package stops
// parsing at the first positional token.  Flag values are consumed using each
// registered flag's arity; "-name=value" and "--name" forms are handled.
func reorderInterspersed(args []string, fs *flag.FlagSet) []string {
	var flagTokens, positional []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			positional = append(positional, args[i:]...)
			break
		}
		if len(a) >= 2 && a[0] == '-' {
			flagTokens = append(flagTokens, a)
			name := strings.TrimLeft(a, "-")
			if !strings.Contains(name, "=") {
				if f := fs.Lookup(name); f != nil {
					if _, isBool := f.Value.(interface{ IsBoolFlag() bool }); !isBool && i+1 < len(args) {
						i++
						flagTokens = append(flagTokens, args[i])
					}
				}
			}
			continue
		}
		positional = append(positional, a)
	}
	return append(flagTokens, positional...)
}

func runDeploy(root string, args []string) error {
	fs := flag.NewFlagSet("deploy", flag.ExitOnError)
	configPath := fs.String("config", "", "build config file (default tos.conf)")
	target := fs.String("target", "", "build target override")
	name := fs.String("name", "", "program / remote stem (default: source file stem)")
	opt := fs.String("opt", "", "user optimization override, e.g. -O2 or -Oz")
	port := fs.String("port", "", "serial port; when set, push the envelope after packing")
	remote := fs.String("remote", "", "board path (default /tests/<name>; /bin/<name> for a command)")
	baud := fs.Int("baud", 115200, "serial baud rate")
	outDir := fs.String("out", "", "directory for the .tos envelope (default build/deploy)")
	noPush := fs.Bool("no-push", false, "build and pack only; do not open the serial port")
	keepStaged := fs.Bool("keep-staged", false, "keep a source staged under user/")
	fs.Parse(reorderInterspersed(args, fs))

	if fs.NArg() != 1 {
		return fmt.Errorf("usage: tos deploy <file.c|file.elf|file.tos> [flags]")
	}
	source := fs.Arg(0)
	ext := strings.ToLower(filepath.Ext(source))

	b := build.New(root)
	if err := configure(b, root, *configPath, *target); err != nil {
		return err
	}

	stem := *name
	if stem == "" {
		stem = strings.TrimSuffix(filepath.Base(source), filepath.Ext(source))
	}

	var envelope string
	switch ext {
	case ".tos":
		envelope = source
		fmt.Printf("using existing envelope %s\n", source)

	case ".c", ".elf":
		elfPath := source
		if ext == ".c" {
			res, err := b.BuildUserProgram(build.UserProgramRequest{
				Name:       stem,
				SourcePath: source,
				Opt:        *opt,
				KeepStaged: *keepStaged,
			})
			if err != nil {
				return err
			}
			elfPath = res.ELF
			if res.Staged != "" {
				fmt.Printf("staged source kept at %s\n", res.Staged)
			}
		}

		dir := *outDir
		if dir == "" {
			dir = filepath.Join(root, "build", "deploy")
		}
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
		envelope = filepath.Join(dir, stem+".tos")
		r, err := tosfmt.Pack(elfPath, envelope)
		if err != nil {
			return fmt.Errorf("pack: %w", err)
		}
		fmt.Printf("packed %s: %d -> %d bytes, span=%d stack=%d heap=%d\n",
			envelope, r.RawSize, tosfmt.HeaderSize+r.CompSize,
			r.Hint.Span, r.Hint.StackAsk, r.Hint.HeapAsk)

	default:
		return fmt.Errorf("unsupported input %q (expected .c, .elf or .tos)", source)
	}

	if *port == "" || *noPush {
		fmt.Printf("envelope ready: %s\n", envelope)
		if *port == "" && !*noPush {
			fmt.Println("pass -port <COMx> to push it, or upload it with tosput")
		}
		return nil
	}

	dest := *remote
	if dest == "" {
		dest = "/tests/" + stem
	}

	logf := func(format string, a ...interface{}) { fmt.Printf(format+"\n", a...) }
	lastPct := -1
	progress := func(done, total int64) {
		if total == 0 {
			return
		}
		pct := int(done * 100 / total)
		if pct/10 != lastPct {
			lastPct = pct / 10
			fmt.Printf("  %3d%% (%d/%d)\n", pct, done, total)
		}
	}

	s, err := tosxfer.OpenSender(*port, *baud, tosxfer.DefaultChunk, logf, progress, nil)
	if err != nil {
		return fmt.Errorf("open %s: %w", *port, err)
	}
	defer s.Close()

	if err := s.SendFile(envelope, dest); err != nil {
		s.Abort()
		return fmt.Errorf("push to %s: %w", dest, err)
	}
	fmt.Printf("deployed %s -> %s:%s\n", envelope, *port, dest)
	return nil
}
