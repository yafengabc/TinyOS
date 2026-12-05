package main

import (
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// smokeOpts drives one QEMU session over a TCP serial port.  It is the Go
// port of scripts/smoke.ps1 and is shared by the `smoke` and `compat`
// subcommands.
type smokeOpts struct {
	target      string
	image       string
	qemu        string
	commands    []string
	port        int
	bootWait    time.Duration
	cmdWait     time.Duration
	allowReboot bool
	expect      []string
	expectWait  time.Duration
}

func textHasAll(text string, want []string) bool {
	for _, w := range want {
		if !strings.Contains(text, w) {
			return false
		}
	}
	return true
}

// A command can take longer than its per-command window: `piperace` moves
// 64 KiB through a 2 KiB pipe, which measured 7.3 s on an idle rv32 QEMU and
// tens of seconds on a loaded hosted runner, so the loop can move on before
// the marker the caller asked for arrives.  Keep reading until the markers
// are all in the transcript or the deadline.  The assertion is unchanged -
// if a marker never appears this still fails, only later.
func waitForExpect(sc *socketConn, want []string, timeout time.Duration) bool {
	end := time.Now().Add(timeout)
	for {
		if textHasAll(sc.text(), want) {
			return true
		}
		if !time.Now().Before(end) {
			return false
		}
		sc.drain(200 * time.Millisecond)
	}
}

func qemuArgs(target string, port int, image string, allowReboot bool) []string {
	var args []string
	switch target {
	case "rv32", "rv32smp":
		// No firmware: the kernel ELF is loaded at 0x80000000 and starts in
		// machine mode, so it brings its own trap vector and device setup.
		args = []string{
			"-machine", "virt",
			"-m", "256M",
			"-bios", "none",
			"-kernel", image,
			"-display", "none",
			"-chardev", fmt.Sprintf("socket,id=tosserial,host=127.0.0.1,port=%d,server=on,wait=on", port),
			"-serial", "chardev:tosserial",
			"-monitor", "none",
		}
		// rv32smp is the two-hart build (internal/build: CPUs: 2); every
		// other target is a uniprocessor and must not be given -smp.
		if target == "rv32smp" {
			args = append(args, "-smp", "2")
		}
	case "arm":
		// mps2-an385 (Cortex-M3): the kernel ELF is mapped into SSRAM at 0,
		// its vector table is the reset entry and UART0 is the only serial.
		args = []string{
			"-machine", "mps2-an385",
			"-kernel", image,
			"-display", "none",
			"-chardev", fmt.Sprintf("socket,id=tosserial,host=127.0.0.1,port=%d,server=on,wait=on", port),
			"-serial", "chardev:tosserial",
			"-monitor", "none",
		}
	default:
		args = []string{
			"-m", "128M",
			"-drive", fmt.Sprintf("file=%s,format=raw,if=ide", image),
			"-boot", "c",
			"-display", "none",
			"-chardev", fmt.Sprintf("socket,id=tosserial,host=127.0.0.1,port=%d,server=on,wait=on", port),
			"-serial", "chardev:tosserial",
			"-monitor", "none",
		}
	}
	// A guest reset normally ends the run; -allow-reboot keeps QEMU alive.
	if !allowReboot && target != "x86" {
		args = append(args, "-no-reboot")
	}
	return args
}

// runSmoke boots target in QEMU, feeds the commands over the TCP serial port
// and returns the transcript (guest output plus, when stderr was captured, a
// "--- qemu stderr ---" footer).  The caller prints/filters it.
func runSmoke(opts smokeOpts) (string, error) {
	name := qemuName(opts.target)
	qemu := opts.qemu
	if qemu == "" {
		qemu = findQEMU(name)
	}
	if qemu == "" {
		return "", fmt.Errorf("%s not found (set TOS_QEMU or TOS_BIN)", name)
	}

	image := opts.image
	if image == "" {
		switch opts.target {
		case "rv32", "rv32smp":
			image = filepath.Join(repoRoot(), "build", "kernel-"+opts.target+".elf")
		case "arm":
			image = filepath.Join(repoRoot(), "build", "kernel-arm.elf")
		default:
			image = filepath.Join(repoRoot(), "build", "tinyos.img")
		}
	}
	if _, err := os.Stat(image); err != nil {
		return "", fmt.Errorf("build artifact not found: %s (run 'tos build -target %s')", image, opts.target)
	}

	args := qemuArgs(opts.target, opts.port, image, opts.allowReboot)
	cmd := exec.Command(qemu, args...)
	s, err := startSession(cmd, false)
	if err != nil {
		return "", fmt.Errorf("starting %s: %w", qemu, err)
	}

	client, err := dialSerial(opts.port, 10*time.Second)
	if err != nil {
		s.close()
		return "", fmt.Errorf("could not connect to the QEMU serial port on %s", fmtSockAddr(opts.port))
	}

	client.drain(500 * time.Millisecond)
	// 60 s: the rv32 kernel takes seconds to walk the filesystem under TCG.
	ok, _ := client.waitFor([]byte("tos>"), 60*time.Second)
	if !ok {
		client.close()
		s.close()
		return "", fmt.Errorf("shell prompt never appeared:\n%s", client.text())
	}

	var timedOut []string
	for _, c := range opts.commands {
		_ = client.sendSlow(c, 3*time.Millisecond)
		// Wait for the shell to come back instead of draining a fixed
		// window: the shell has no input queue, so a burst of commands
		// used to interleave the echo of command N+1 into the output of
		// command N (most visibly on the arm/mPS2 QEMU target, where the
		// chardev delivers output in ragged chunks).  A command that never
		// returns to the prompt simply times out here and keeps whatever
		// output arrived; `exit` ends init on purpose and gets none.
		if c != "exit" {
			// Consume this command's echo before looking for the prompt.
			// The previous prompt can still be in flight when the line is
			// written (markSent runs before the write, the pump may read the
			// last prompt after it), and matching that stale prompt sent the
			// next command into the middle of this one's output - the lost
			// cycle `scripts/soak.py` reported as a flake.
			if echoed, _ := client.waitForMark([]byte(c), 5*time.Second); !echoed {
				fmt.Fprintf(os.Stderr, "smoke: no echo of %q\n", c)
			}
			if ok, took := client.waitFor([]byte("tos> "), opts.cmdWait+2*time.Second); !ok {
				// Name the command: "the transcript lost some output" is not
				// actionable, "no prompt after piperace for 4.1 s" is.  Only
				// printed when it happens, so a normal run stays quiet.
				fmt.Fprintf(os.Stderr, "smoke: no prompt after %q (%.1fs)\n",
					c, took.Seconds())
				timedOut = append(timedOut, c)
			}
		}
		client.drain(300 * time.Millisecond)
		// A dead shell must not read as a pass: the prompt had appeared once,
		// no panic was printed, and later commands went to a machine that was
		// no longer listening.  `exit` is the one command whose job is to end
		// init, so it is exempt.
		if c != "exit" && strings.Contains(client.text(), "init process exited") {
			client.close()
			s.close()
			return client.text(), fmt.Errorf("SMOKE TEST FAILED: the shell died during %q", c)
		}
	}

	if len(opts.expect) > 0 {
		waitForExpect(client, opts.expect, opts.expectWait)
	}

	client.drain(300 * time.Millisecond)
	client.close()
	s.close()

	out := client.text()
	if len(timedOut) > 0 {
		out += fmt.Sprintf("\n--- smoke: %d command(s) never echoed a prompt: %s\n",
			len(timedOut), strings.Join(timedOut, "; "))
	}
	if stderr := s.stderr.String(); stderr != "" {
		out += "\n--- qemu stderr ---\n" + stderr
	}
	if strings.Contains(out, "KERNEL PANIC") || strings.Contains(out, "KERNEL EXCEPTION") {
		return out, fmt.Errorf("SMOKE TEST FAILED: kernel panic in transcript")
	}
	if !strings.Contains(out, "tos>") {
		return out, fmt.Errorf("SMOKE TEST FAILED: shell prompt never appeared")
	}
	return out, nil
}

func cmdSmoke(args []string) int {
	fs := flag.NewFlagSet("smoke", flag.ExitOnError)
	target := fs.String("target", "x86", "x86|rv32|arm")
	image := fs.String("image", "", "explicit boot image")
	qemu := fs.String("qemu", "", "explicit QEMU binary")
	port := fs.Int("port", 5566, "TCP serial port")
	bootWait := fs.Int("bootwait-ms", 3000, "unused, kept for compatibility")
	cmdWait := fs.Int("commandwait-ms", 700, "per-command output window")
	allowReboot := fs.Bool("allow-reboot", false, "keep QEMU alive across a guest reset")
	commands := fs.String("commands", "", "comma-separated commands (defaults to the standard list)")
	expect := fs.String("expect", "", "comma-separated substrings the transcript must contain")
	expectWait := fs.Int("expect-wait-ms", 60000, "how long to keep reading for the -expect markers")
	_ = bootWait
	_ = fs.Parse(args)

	cmdList := strings.Split(*commands, ",")
	for i := range cmdList {
		cmdList[i] = strings.TrimSpace(cmdList[i])
	}
	if *commands == "" {
		cmdList = []string{
			"ls", "cat readme.txt", "hello alpha beta", "hello_printf alpha beta",
			"reloc", "run spin &", "ps", "wfile demo.txt hello from the filesystem",
			"cat demo.txt", "mem", "run prot heap", "crash", "uptime", "exit",
		}
	}

	want := make([]string, 0, 4)
	for _, w := range strings.Split(*expect, ",") {
		if w = strings.TrimSpace(w); w != "" {
			want = append(want, w)
		}
	}

	transcript, err := runSmoke(smokeOpts{
		target:      *target,
		image:       *image,
		qemu:        *qemu,
		commands:    cmdList,
		port:        *port,
		bootWait:    time.Duration(*bootWait) * time.Millisecond,
		cmdWait:     time.Duration(*cmdWait) * time.Millisecond,
		allowReboot: *allowReboot,
		expect:      want,
		expectWait:  time.Duration(*expectWait) * time.Millisecond,
	})
	fmt.Println(transcript)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	/* The prompt is the only thing the per-command loop asserts, so a report
	 * that is silently dropped still "passes": the shell carries on after a
	 * killed task either way.  A caller that cares about a line the kernel
	 * prints - a fault dump, a boot marker - names it here. */
	for _, w := range want {
		if !strings.Contains(transcript, w) {
			fmt.Fprintf(os.Stderr, "SMOKE TEST FAILED: transcript is missing %q\n", w)
			return 1
		}
	}
	fmt.Println("SMOKE TEST OK")
	return 0
}
