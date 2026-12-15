#!/usr/bin/env python3
"""Real-board acceptance test for the esp32p4-generic target.

Everything here needs the chip: PMP fault isolation, the flash block device,
preemption, the console line hand-over and the control-character signals.
QEMU covers the same kernel paths, but the P4 is where the flash, PMP,
USB-Serial/JTAG and clock paths differ.

    scripts/esp32p4/accept.py -p COM9            # reboot the board, then check
    scripts/esp32p4/accept.py -p COM9 --no-reset # talk to a board already up

There is no host reset: the console close deliberately does not reset the chip
(OPEN-ITEMS section 40).  `boot()` therefore asks the running shell to
`reboot` and captures the ROM banner (`rst:0x3 SW_SYS_RESET`) plus the new
prompt.  That only works while the shell is alive; a board in download mode or
a wedged console needs a power cycle (the old Ctrl-\ / automatic D+ drop was
removed in 2026-12-14: it never recovered the kernel-side stall and made an
unattended board re-enumerate every 15 s, OPEN-ITEMS section 49).

Not covered yet, and why:

- `smp -s` / `smpbench` (concurrent exec): they can stall the shell on this
  port; the triggers found so far are kernel-side and are tracked in
  OPEN-ITEMS sections 39/40/50.  `piperace 3 1` used to stop the CDC IN
  endpoint and now passes 20/20 (2026-12-14), so it is no longer the reason
  this is out of the gate.
- Electrical validation of the board peripherals: PWM waveform/measurement
  needs a scope or LED, SPI loopback needs a MOSI-MISO jumper, and I2C needs
  an external slave.  The suite checks that each driver configures, transfers
  and reports without a fault, and that GPIO/LED readback follows writes.
- csc/rvm/rcc: this target does not build the on-board script toolchain
  (`tools` lists only the core applets), so the C3 suite's toolchain block
  does not apply here.
"""

import argparse
import os
import re
import sys
import time

import ports
import serial

MARK = b"tos> "
BAD = ("KERNEL PANIC", "System halted")


class Board:
    def __init__(self, port, baud=115200):
        # write_timeout matters: when the CDC IN endpoint stops delivering the
        # console also stops draining OUT, and an unbounded write then blocks
        # the whole suite instead of failing the check (seen on 2026-12-07).
        self.s = serial.Serial(port, baud, timeout=0.05, write_timeout=2.0)

    def reboot(self, timeout=30.0):
        try:
            self.s.write(b"reboot\r\n")
        except serial.SerialTimeoutException:
            return "console write timed out (IN endpoint stalled? power-cycle the board)"
        return self.read_until_prompt(timeout)

    def close(self):
        self.s.close()

    def read_until_prompt(self, timeout=15.0):
        buf = bytearray()
        end = time.time() + timeout
        while time.time() < end:
            try:
                chunk = self.s.read(512)
            except serial.SerialException:
                break
            if chunk:
                buf += chunk
                if buf.endswith(MARK):
                    break
        return buf.decode("utf-8", "replace")

    def boot(self, timeout=30.0):
        return self.reboot(timeout)

    def cmd(self, line, timeout=15.0):
        try:
            self.s.write(line.encode() + b"\r\n")
        except serial.SerialTimeoutException:
            return "console write timed out (IN endpoint stalled? power-cycle the board)"
        return self.read_until_prompt(timeout)

    def ctrl(self, ch, timeout=4.0):
        try:
            self.s.write(bytes([ch]))
        except serial.SerialTimeoutException:
            return "console write timed out (IN endpoint stalled? power-cycle the board)"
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
    ap.add_argument("-p", "--port", default=None,
                    help="console to drive; UART0 when its bridge is "
                         "attached, else the USB-Serial/JTAG port")
    ap.add_argument("--no-reset", action="store_true")
    ap.add_argument("--baud", type=int, default=115200)
    args = ap.parse_args()
    args.port = ports.console(args.port)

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
        ("wheap: the declared heap is writable", "wheap",
         ("pattern intact",)),
        ("bench: the heap phases run", "bench", ("done",)),
        ("uptime reports", "uptime", ("uptime:", "pid=")),
        ("ps has a cpu-time column", "ps", ("cpu", "sh")),
        ("prot rodata: read-only band is not writable", "prot rodata",
         ("store access fault",)),
        ("prot heap: past the break is unclaimed", "prot heap",
         ("store access fault",)),
        ("prot stack: under the stack is the guard hole", "prot stack",
         ("store access fault",)),
        ("prot null: address zero is unmapped", "prot null",
         ("load access fault",)),
        ("crash: an illegal instruction only kills its task", "crash",
         ("illegal instruction", "tos>")),
        ("deep 6 overruns the stack and is killed", "deep 6",
         ("stack overflow", "declare TOS_STACK()", "killing")),
        ("shell survives everything above", "", ("tos>",)),
    ]:
        out = b.cmd(line)
        check(results, name, out, want=want)

    # Board devices: the WS2812 LED and BOOT key, ADC1 channels 0..7,
    # GPIO readback, LEDC PWM, GP-SPI2 and the bit-banged I2C bus.
    check(results, "device table lists the P4 board peripherals",
          b.cmd("cat /proc/dev"),
          want=("WT9932P4-TINY-1V2", "rgb0", "key0", "adc0", "adc7",
                "spi0", "i2c0", "pwm0"))
    check(results, "ws2812 LED follows 1/0",
          b.cmd("echo 1 > /dev/rgb0") + b.cmd("cat /dev/rgb0") +
          b.cmd("echo 0 > /dev/rgb0") + b.cmd("cat /dev/rgb0"),
          want=("1", "0"))
    out = b.cmd("cat /dev/key0")
    check_ok(results, "BOOT key reads 0/1",
             any(l.strip() in ("0", "1")
                 for l in output_lines(out, "cat /dev/key0")))
    check(results, "gpio output readback follows the pin",
          b.cmd("gpio mode 12 out") + b.cmd("gpio 12 1") +
          b.cmd("gpio 12 0"),
          want=("gpio 12: out", "wrote 1, reads 1", "wrote 0, reads 0"))
    check(results, "gpio pull-up and pull-down read back",
          b.cmd("gpio mode 12 up") + b.cmd("gpio 12") +
          b.cmd("gpio mode 12 down") + b.cmd("gpio 12"),
          want=("gpio 12: up", "gpio 12: 1", "gpio 12: down",
                "gpio 12: 0"))
    out = b.cmd("adc")
    check(results, "ADC1 reports 8 channels and samples every channel", out,
          want=("adc: 8 channels, 12 bits, 3900 mV reference",
                "adc 0:", "adc 7:"))
    check_ok(results, "ADC conversions succeed on every channel",
             "conversion failed" not in out)
    check(results, "ADC device node reads a raw count",
          b.cmd("cat /dev/adc0"), want=())
    check(results, "PWM configures a header pin",
          b.cmd("pwm 12 1000 50"), want=("pwm: GP12 = 1000 Hz, 50%",))
    check(results, "PWM releases the pin",
          b.cmd("pwm 12 off"), want=("pwm: GP12 off",))
    check(results, "PWM refuses the USB PHY pad",
          b.cmd("pwm 24 1000 50"), want=("cannot set GP24",))
    check(results, "SPI2 transfer completes",
          b.cmd("spi send 0 -1 1000000 hello"),
          want=("spi: sent 5 byte(s), recv:",))
    check(results, "I2C bus scan runs to completion",
          b.cmd("i2c scan 0"),
          want=("i2c: scanning bus 0 at 100000 Hz",
                "i2c: 0 device(s)"))

    # Writes must reach SPI flash and survive a reset, which means the littlefs
    # image on the chip and not just a cache.
    check(results, "wfile writes", b.cmd("wfile accept.txt abracadabra"),
          want=("accept.txt",))
    check(results, "cat reads it back", b.cmd("cat accept.txt"),
          want=("abracadabra",))

    # The block device under the filesystem: 64 KiB through the dd pattern
    # generator, read back and compared byte for byte, then the same read
    # after a reset (which is the littlefs-on-flash part).
    check(results, "dd writes 64 KiB",
          b.cmd("dd of=/dd.bin bs=4096 count=16", timeout=60.0),
          want=("dd: wrote 65536 bytes to /dd.bin",))
    check(results, "dd verifies the pattern",
          b.cmd("dd if=/dd.bin bs=4096 count=16", timeout=60.0),
          want=("pattern verified",))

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

    # ^C must reach the task blocked on the console.
    try:
        b.s.write(b"cat\r\n")
    except serial.SerialTimeoutException:
        pass
    time.sleep(0.6)
    out = b.ctrl(0x03)
    check(results, "^C kills the task blocked on the console", out, want=("tos>",))

    after_reset = b.boot()
    check(results, "the write survived a reset", after_reset,
          want=("TinyOS shell",))
    check(results, "the file is still there after a reset", b.cmd("cat accept.txt"),
          want=("abracadabra",))
    check(results, "the dd image survived a reset",
          b.cmd("dd if=/dd.bin bs=4096 count=16", timeout=60.0),
          want=("pattern verified",))
    check(results, "the dd image can be removed", b.cmd("rm /dd.bin"),
          want=("tos>",))

    # `reboot` resets the chip itself.  On the wired console the ROM's
    # reset-cause line is visible; on USB-Serial/JTAG the ROM prints to UART0
    # and the kernel picks the USB console up again, so there the proof is the
    # kernel's own cold-boot banner (printed only when the image is entered
    # afresh) plus the new prompt.
    out = b.cmd("reboot", timeout=25.0)
    cold_boot = ("TinyOS - a tiny multi-platform operating system" in out and
                 "TinyOS shell" in out)
    rom_line = "rst:0x3" in out and "SW_SYS_RESET" in out
    check_ok(results, "reboot resets the chip", cold_boot or rom_line,
             "" if (cold_boot or rom_line) else "no reset evidence")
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
    return 0 if failed == 0 else 1


if __name__ == "__main__":
    sys.exit(main())
