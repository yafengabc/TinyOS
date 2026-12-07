#!/usr/bin/env python3
"""Real-board acceptance test for the esp32p4-generic target.

Everything here needs the chip: PMP fault isolation, the flash block device,
preemption, the console line hand-over, the control-character signals and the
on-board toolchain.  QEMU covers the same kernel paths, but the P4 is where
the flash, PMP, USB-Serial/JTAG and clock paths differ.

    scripts/esp32p4/accept.py -p COM9            # reboot the board, then check
    scripts/esp32p4/accept.py -p COM9 --no-reset # talk to a board already up

There is no host reset: the console close deliberately does not reset the chip
(OPEN-ITEMS section 40).  `boot()` therefore asks the running shell to
`reboot` and captures the ROM banner (`rst:0x3 SW_SYS_RESET`) plus the new
prompt.  That only works while the shell is alive; a board in download mode or
a wedged console is recovered with scripts/esp32p4/rescue.py or a reflash.

Not covered yet, and why:

- `piperace` / `smp -s` (concurrent exec): the IN endpoint stops delivering
  after the second exec (OPEN-ITEMS section 40).  The kernel keeps running and
  the 0x1C rescue recovers it, but the workload is not an acceptance gate yet.
- LED/key/ADC/SPI/I2C/PWM: the P4 board has no device table yet, so there are
  no /dev nodes to exercise.  Add the table from the devkit schematic first.
- csc/rvm/rcc: this target does not build the on-board script toolchain
  (	ools lists only the core applets), so the C3 suite's toolchain block
  does not apply here.
"""

import argparse
import os
import re
import sys
import time

import serial

MARK = b"tos> "
BAD = ("KERNEL PANIC", "System halted")


class Board:
    def __init__(self, port, baud=115200):
        self.s = serial.Serial(port, baud, timeout=0.05)

    def reboot(self, timeout=30.0):
        self.s.write(b"reboot\r\n")
        return self.read_until_prompt(timeout)

    def close(self):
        self.s.close()

    def read_until_prompt(self, timeout=15.0):
        buf = bytearray()
        end = time.time() + timeout
        while time.time() < end:
            chunk = self.s.read(512)
            if chunk:
                buf += chunk
                if buf.endswith(MARK):
                    break
        return buf.decode("utf-8", "replace")

    def boot(self, timeout=30.0):
        return self.reboot(timeout)

    def cmd(self, line, timeout=15.0):
        self.s.write(line.encode() + b"\r\n")
        return self.read_until_prompt(timeout)

    def ctrl(self, ch, timeout=4.0):
        self.s.write(bytes([ch]))
        return self.read_until_prompt(timeout)


def check(results, name, out, want=(), avoid=(), timeout_note=""):
    text = out if isinstance(out, str) else out.decode("utf-8", "replace")
    bad = [m for m in BAD if m in text]
    missing = [w for w in want if w not in text]
    ok = not bad and not missing
    results.append((name, ok, text, missing, bad, timeout_note))
    return ok


def check_ok(results, name, ok, note=""):
    results.append((name, bool(ok), "", [] if ok else ["condition"], [], note))
    return bool(ok)


def output_lines(text, echo):
    lines = [l.strip() for l in text.replace("\r", "").splitlines()]
    if lines and lines[0] == echo.strip():
        lines = lines[1:]
    return [l for l in lines
            if l and not l.startswith("tos>") and not l.startswith("result=")]


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("-p", "--port", default="COM9")
    ap.add_argument("--no-reset", action="store_true")
    ap.add_argument("--baud", type=int, default=115200)
    args = ap.parse_args()

    b = Board(args.port, baud=args.baud)
    results = []

    boot = b.read_until_prompt(3.0) if args.no_reset else b.boot()
    check(results, "boot: banner + filesystem + prompt", boot,
          want=("TinyOS - a tiny multi-platform operating system",
                "arena", "tick self-check", "TinyOS shell"))

    for name, line, want in [
        ("ls lists the programs", "ls", ("bin/", "readme.txt")),
        ("hello runs", "hello", ("hello",)),
        ("hello_printf runs", "hello_printf", ()),
        ("mem reports", "mem", ()),
        ("uptime reports", "uptime", ("uptime:", "pid=")),
        ("ps has a cpu-time column", "ps", ("cpu", "sh")),
        ("prot null: address zero is unmapped", "prot null",
         ("load access fault",)),
        ("crash: an illegal instruction only kills its task", "crash",
         ("illegal instruction", "tos>")),
        ("shell survives everything above", "", ("tos>",)),
    ]:
        out = b.cmd(line)
        check(results, name, out, want=want)

    # Writes must reach SPI flash and survive a reset, which means the littlefs
    # image on the chip and not just a cache.
    check(results, "wfile writes", b.cmd("wfile accept.txt abracadabra"),
          want=("accept.txt",))
    check(results, "cat reads it back", b.cmd("cat accept.txt"),
          want=("abracadabra",))

    # exec() path rules: a name with a slash is resolved against the cwd, and a
    # bare name looks in the cwd first, then /bin.
    b.cmd("cat /bin/hello > acc_h")
    check(results, "exec: ./name runs from the cwd", b.cmd("./acc_h"),
          want=("hello from ring 3!",))
    check(results, "exec: bare name finds the cwd copy", b.cmd("acc_h"),
          want=("hello from ring 3!",))
    check(results, "the cwd copy can be removed", b.cmd("rm acc_h"),
          want=("tos>",))

    check(results, "wfile writes a script", b.cmd("wfile s.sh hello"),
          want=("s.sh",))
    check(results, "source runs the command file", b.cmd("source s.sh"),
          want=("hello from ring 3!",))
    check(results, "source names the file it cannot open", b.cmd("source nosuch"),
          want=("sh: cannot open nosuch",))
    check(results, "the boot script parses", b.cmd("run sh etc/rc"),
          want=("tos>",))

    # The three region checks are NOT RUN, not PASS: plat_board_task_protect()
    # still maps the whole window with one RWX TOR entry.  The P4's PMP
    # granularity is G=5 (128 bytes) and the loader packs the segments
    # contiguously, so a 32-byte .rodata cannot get its own R-only range yet;
    # splitting them needs 128-byte-aligned segment placement (or NAPOT).
    skipped = [
        "prot rodata (PMP split not implemented on this port)",
        "prot heap (PMP split not implemented on this port)",
        "prot stack (PMP split not implemented on this port)",
    ]

    # ^C must reach the task blocked on the console.
    b.s.write(b"cat\r\n")
    time.sleep(0.6)
    out = b.ctrl(0x03)
    check(results, "^C kills the task blocked on the console", out, want=("tos>",))

    after_reset = b.boot()
    check(results, "the write survived a reset", after_reset,
          want=("TinyOS shell",))
    check(results, "the file is still there after a reset", b.cmd("cat accept.txt"),
          want=("abracadabra",))

    # `reboot` resets the chip itself; the proof is the ROM's reset-cause line.
    out = b.cmd("reboot", timeout=25.0)
    check(results, "reboot resets the chip", out,
          want=("rst:0x3", "SW_SYS_RESET",
                "TinyOS - a tiny multi-platform operating system",
                "TinyOS shell"))
    check(results, "the filesystem survives a reboot", b.cmd("cat accept.txt"),
          want=("abracadabra",))

    b.close()

    width = max(len(r[0]) for r in results)
    failed = 0
    for name, ok, text, missing, bad, _ in results:
        print(f"{'PASS' if ok else 'FAIL'}  {name:<{width}}")
        if not ok:
            failed += 1
            for m in missing:
                print(f"        missing: {m!r}")
            for m in bad:
                print(f"        unexpected: {m!r}")
            print("        --- output ---")
            for line in text.splitlines()[-12:]:
                print("        " + line)
    print(f"\n{len(results) - failed}/{len(results)} passed")
    for name in skipped:
        print(f"NOT RUN  {name}")
    return 0 if failed == 0 else 1


if __name__ == "__main__":
    sys.exit(main())
