package main

import (
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"

	"tinyos/internal/build"
	"tinyos/internal/menu"
)

// printFeatureList is the tail of `tos build -check-config`: the sorted
// feature set is what decides which programs and drivers exist, so a config
// review reads it first.
func printFeatureList(b *build.Builder) {
	var on []string
	for name, v := range b.Features {
		if v {
			on = append(on, name)
		}
	}
	sort.Strings(on)
	fmt.Printf("features: %s\n", strings.Join(on, ","))
}

func usage() {
	fmt.Print(`TinyOS build tool

usage:
  tos build [-v] [-target <target>] [-config <file>]
                            build the kernel and filesystem for a target.
                            Targets are the files in targets/*.conf; -target
                            takes the file name without the extension.  The
                            RP2 boards also emit build/tinyos-<target>.uf2.
                            -config selects features/drivers from a file; the
                            default is tos.conf when it exists (see configs/).
                            -check-config parses all three layers and exits;
                            unknown sections, keys and feature names fail.
  tos build all [-v]        build every target in targets/*.conf, one after
                            the other, and stop with a per-target summary if
                            any of them failed.  Config files are not applied:
                            an image's config belongs to that image.
  tos run   [-headless] [-debug] [-no-build] [-target <target>] [-config <file>]
                            build (unless -no-build) and boot in QEMU
  tos menuconfig [-config <file>] [-print]
                            edit the build config with a small ncurses-style
                            menu; -print just writes the canonical file text to
                            stdout
  tos deploy <file.c|file.elf|file.tos> [-name N] [-config <file>] [-opt -O2]
                            build one user program with the same flags, runtime
                            and linker script as 'tos build', LZ4TOS-pack it, and
                            optionally push it over serial:
                            -port COMx [-remote /tests/N | /bin/N] [-no-push]
  tos espimg <elf> <out.bin>
                            package a linked ELF as an ESP32-C3 boot image,
                            ready to be written at flash offset 0 (-sha=false
                            drops the digest, which only makes the ROM
                            complain)
  tos doctor                show detected toolchains and QEMU
  tos clean                 remove the build directory

environment:
  TOS_BIN   extra bin directories (separated by ;)
  TOS_CC    custom C compiler command line
  TOS_LD    custom linker command line
  TOS_QEMU  path to the QEMU binary for the selected target
  TOS_OPT   optimisation level, default -Oz (try -O2 or -Og when debugging)
  TOS_CONFIG default build config (tos.conf; -config wins)
`)
}

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}

	root, err := build.FindRoot()
	if err != nil {
		fmt.Fprintln(os.Stderr, "tos:", err)
		os.Exit(1)
	}
	b := build.New(root)

	switch os.Args[1] {
	case "menuconfig":
		flags := flag.NewFlagSet("menuconfig", flag.ExitOnError)
		config := flags.String("config", "", "config file to edit (default tos.conf)")
		printOnly := flags.Bool("print", false, "print the canonical config and exit")
		flags.Parse(os.Args[2:])

		path := *config
		if path == "" {
			path = os.Getenv("TOS_CONFIG")
		}
		if path == "" {
			path = "tos.conf"
		}
		abs := path
		if !filepath.IsAbs(abs) {
			abs = filepath.Join(root, abs)
		}
		cfg, err := loadConfig(root, path)
		if err != nil && !os.IsNotExist(err) {
			fmt.Fprintln(os.Stderr, "tos:", err)
			os.Exit(1)
		}
		st := menu.Load(cfg, abs)
		if *printOnly {
			fmt.Print(st.Render())
			return
		}
		if err := menu.Run(st, root); err != nil {
			fmt.Fprintln(os.Stderr, "tos:", err)
			os.Exit(1)
		}

	case "build":
		fs := flag.NewFlagSet("build", flag.ExitOnError)
		verbose := fs.Bool("v", false, "print full compiler command lines")
		target := fs.String("target", "", "build target (default: config or x86)")
		config := fs.String("config", "", "build config file (default: tos.conf)")
		checkConfig := fs.Bool("check-config", false, "validate the config layers and exit without compiling")
		fs.Parse(os.Args[2:])
		b.Verbose = *verbose
		if *target == "all" || (len(fs.Args()) == 1 && fs.Args()[0] == "all") {
			if *checkConfig {
				fmt.Fprintln(os.Stderr, "tos: -check-config does not apply to 'build all'")
				os.Exit(2)
			}
			if *config != "" {
				fmt.Fprintln(os.Stderr, "tos: build all does not take -config; run the target you want with its config")
				os.Exit(2)
			}
			if err := buildAll(root, *verbose); err != nil {
				fmt.Fprintln(os.Stderr, "\ntos:", err)
				os.Exit(1)
			}
			return
		}
		if fs.NArg() > 0 {
			fmt.Fprintf(os.Stderr, "tos: unexpected argument %q (see 'tos help')\n", fs.Arg(0))
			os.Exit(2)
		}
		if err := configure(b, root, *config, *target); err != nil {
			fmt.Fprintln(os.Stderr, "tos:", err)
			os.Exit(2)
		}
		if *checkConfig {
			fmt.Printf("config ok: target %s, board %s, arch %s, %d features\n",
				b.Target.Name, b.Target.Board, b.Target.Arch, len(b.Features))
			printFeatureList(b)
			return
		}
		if err := b.Build(); err != nil {
			fmt.Fprintln(os.Stderr, "\ntos:", err)
			os.Exit(1)
		}
		if b.Target.Name == "x86" {
			fmt.Println("\nbuild ok -> build/tinyos.img")
		} else {
			fmt.Printf("\nbuild ok -> build/kernel-%s.elf\n", b.Target.Name)
		}

	case "run":
		fs := flag.NewFlagSet("run", flag.ExitOnError)
		headless := fs.Bool("headless", false, "no VGA window, console on the serial port")
		debug := fs.Bool("debug", false, "log interrupts / CPU resets to build/qemu.log")
		noBuild := fs.Bool("no-build", false, "do not rebuild before running")
		verbose := fs.Bool("v", false, "verbose build")
		target := fs.String("target", "", "build target (default: config or x86)")
		config := fs.String("config", "", "build config file (default: tos.conf)")
		fs.Parse(os.Args[2:])
		b.Verbose = *verbose
		if err := configure(b, root, *config, *target); err != nil {
			fmt.Fprintln(os.Stderr, "tos:", err)
			os.Exit(2)
		}
		if !*noBuild {
			if err := b.Build(); err != nil {
				fmt.Fprintln(os.Stderr, "\ntos:", err)
				os.Exit(1)
			}
			fmt.Println()
		}
		b.QEMU = os.Getenv("TOS_QEMU")
		if err := b.Run(*headless, *debug); err != nil {
			fmt.Fprintln(os.Stderr, "\ntos:", err)
			os.Exit(1)
		}

	case "deploy":
		if err := runDeploy(root, os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, "\ntos deploy:", err)
			os.Exit(1)
		}

	case "espimg":
		fs := flag.NewFlagSet("espimg", flag.ExitOnError)
		sha := fs.Bool("sha", true, "append the SHA-256 digest the ROM checks")
		xip := fs.Uint("xip", 0, "flash offset for segments linked at 0x42000000 (0 refuses them)")
		xipv := fs.Uint("xipvaddr", 0x42000000, "virtual address of the first XIP blob byte")
		fs.Parse(os.Args[2:])
		if fs.NArg() != 2 {
			fmt.Fprintln(os.Stderr, "usage: tos espimg [-sha] [-xip off] [-xipvaddr vaddr] <elf> <out.bin>")
			os.Exit(2)
		}
		img, segs, err := build.ESPImageFromELF(fs.Arg(0), *sha, uint32(*xip), uint32(*xipv))
		if err != nil {
			fmt.Fprintln(os.Stderr, "tos:", err)
			os.Exit(1)
		}
		if err := os.WriteFile(fs.Arg(1), img, 0o644); err != nil {
			fmt.Fprintln(os.Stderr, "tos:", err)
			os.Exit(1)
		}
		fmt.Printf("%d bytes, %d segment(s), entry 0x%x\n", len(img), len(segs), entryOf(img))
		fmt.Printf("write at flash offset 0: esptool.py --chip esp32c3 write_flash 0x0 %s\n", fs.Arg(1))

	case "doctor":
		fmt.Printf("source tree : %s\n", root)
		for _, name := range []string{"x86", "rv32", "arm", "rpi-pico", "atk-dnr2350am", "atk-dnr2350am-rv32", "atk-dnr2350am-rv32-smp", "esp32c3-generic"} {
			t, _ := build.TargetByName(name)
			tc, err := build.DetectToolchain(t)
			if err != nil {
				fmt.Printf("%-4s  : NOT FOUND\n", name)
				continue
			}
			fmt.Printf("%-4s  : %s\n", name, tc)
			version(tc.CC[0], "--version")
		}
		for _, name := range []string{"x86", "rv32", "arm"} {
			b := build.New(root)
			b.Target, _ = build.TargetByName(name)
			qemu := b.FindQEMU()
			if qemu == "" {
				fmt.Printf("qemu %-4s: NOT FOUND (pacman -S mingw-w64-ucrt-x86_64-qemu)\n", name)
			} else {
				fmt.Printf("qemu %-4s: %s\n", name, qemu)
			}
		}

	case "clean":
		if err := os.RemoveAll(filepath.Join(root, "build")); err != nil {
			fmt.Fprintln(os.Stderr, "tos:", err)
			os.Exit(1)
		}
		fmt.Println("clean ok")

	case "-h", "--help", "help":
		usage()

	default:
		fmt.Fprintf(os.Stderr, "tos: unknown command %q\n\n", os.Args[1])
		usage()
		os.Exit(2)
	}
}

/* The entry point is the fourth field of the image header; reading it back
 * from the bytes we just built says more than echoing the ELF, because it is
 * what the ROM will actually jump to. */
func entryOf(img []byte) uint32 {
	if len(img) < 8 {
		return 0
	}
	return uint32(img[4]) | uint32(img[5])<<8 | uint32(img[6])<<16 | uint32(img[7])<<24
}

func version(tool, arg string) {
	out, err := exec.Command(tool, arg).Output()
	if err != nil {
		return
	}
	line := ""
	for _, c := range string(out) {
		if c == '\n' || c == '\r' {
			break
		}
		line += string(c)
	}
	fmt.Printf("              %s\n", line)
}

/* loadConfig resolves the config path: -config wins, then TOS_CONFIG, then
 * tos.conf at the tree root.  A missing default file simply means "no
 * config", so old command lines keep working. */
func loadConfig(root, path string) (*build.Config, error) {
	if path == "" {
		path = os.Getenv("TOS_CONFIG")
	}
	if path == "" {
		p := filepath.Join(root, "tos.conf")
		if _, err := os.Stat(p); err != nil {
			return nil, nil
		}
		path = p
	}
	if !filepath.IsAbs(path) {
		path = filepath.Join(root, path)
	}
	return build.LoadConfig(path)
}

func configure(b *build.Builder, root, configPath, target string) error {
	cfg, err := loadConfig(root, configPath)
	if err != nil {
		return err
	}
	if cfg != nil {
		cfg.Explicit = configPath != "" || os.Getenv("TOS_CONFIG") != ""
	}
	if target != "" {
		t, ok := build.Targets[target]
		if !ok {
			return fmt.Errorf("unknown target %q (see 'tos help')", target)
		}
		b.Target = t
	}
	return b.ApplyConfig(cfg)
}

// buildAll builds every canonical target in targets/*.conf, one after the
// other.  A config file is deliberately not applied: configs are per-image
// policy, and tos.conf names the target it was written for.  Failures are
// collected so one broken board does not hide the ones behind it.
func buildAll(root string, verbose bool) error {
	names := make([]string, 0, len(build.Targets))
	for name, t := range build.Targets {
		if name == t.Name { // skip aliases, if any are ever configured
			names = append(names, name)
		}
	}
	sort.Strings(names)

	var failed []string
	for i, name := range names {
		fmt.Printf("\n=== [%d/%d] %s\n", i+1, len(names), name)
		one := build.New(root)
		one.Verbose = verbose
		one.Target = build.Targets[name]
		if err := one.ApplyConfig(nil); err != nil {
			failed = append(failed, name+": "+err.Error())
			fmt.Fprintf(os.Stderr, "tos: %s: %v\n", name, err)
			continue
		}
		if err := one.Build(); err != nil {
			failed = append(failed, name+": "+err.Error())
			fmt.Fprintf(os.Stderr, "tos: %s: %v\n", name, err)
			continue
		}
		fmt.Printf("build ok -> %s\n", artifactFor(one))
	}
	if len(failed) > 0 {
		return fmt.Errorf("%d of %d targets failed:\n  %s",
			len(failed), len(names), strings.Join(failed, "\n  "))
	}
	fmt.Printf("\nall %d targets built\n", len(names))
	return nil
}

// artifactFor names the file a human would flash; QEMU-only images have no
// artifact, so they report the kernel ELF instead.
func artifactFor(b *build.Builder) string {
	for _, name := range []string{
		"tinyos-" + b.Target.Name + ".uf2",
		"tinyos-" + b.Target.Name + ".bin",
	} {
		if _, err := os.Stat(filepath.Join(b.Root, "build", name)); err == nil {
			return "build/" + name
		}
	}
	if b.Target.Name == "x86" {
		return "build/tinyos.img"
	}
	return "build/kernel-" + b.Target.Name + ".elf"
}
