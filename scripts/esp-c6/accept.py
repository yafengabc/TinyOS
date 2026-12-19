#!/usr/bin/env python3
"""Real-board acceptance test for the esp32c6-generic bring-up port.

Covers the parts this port implements: UART0 console, SYSTIMER+PLIC tick,
GPIO output/input/pull readback and /dev/gpioN, ADC1 pin readback, SPI2
internal loopback, I2C bus scan, LEDC PWM configuration, and /dev/adc0, PMP
task isolation, the ROM flash block device / littlefs read-write, exec from
the filesystem, shell scripts, ^C and software reboot.

The USB-Serial/JTAG secondary console is wired through the shared USJ driver
and appears as usb0 in /proc/dev.  When the native USB pair (GPIO12/13) is
cabled, pass its CDC port with --usb-port (normally the 303A:1001 port) to
also verify a host command over USJ and the dual UART0/USB consoles.

    scripts/esp-c6/accept.py -p COM11
    scripts/esp-c6/accept.py -p COM11 --usb-port COM12
    scripts/esp-c6/accept.py -p COM11 --no-reset
"""

import argparse
import re
import sys
import time

import serial

MARK = b"tos> "
BAD = ("KERNEL PANIC", "System halted")


class Board:
    def __init__(self, port, baud=115200, dtr=False):
        self.s = serial.Serial(port, baud, timeout=0.05)
        self.s.dtr = bool(dtr)
        self.s.rts = False

    def reset(self, settle=0.2):
        self.s.rts = True
        time.sleep(0.15)
        self.s.reset_input_buffer()
        self.s.rts = False
        time.sleep(settle)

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

    def boot(self, timeout=25.0):
        self.reset()
        return self.read_until_prompt(timeout)

    def cmd(self, line, timeout=15.0):
        self.s.write(line.encode() + b"\r\n")
        return self.read_until_prompt(timeout)

    def ctrl(self, ch, timeout=4.0):
        self.s.write(bytes([ch]))
        return self.read_until_prompt(timeout)


def check(results, name, out, want=(), avoid=()):
    text = out if isinstance(out, str) else out.decode("utf-8", "replace")
    bad = [m for m in BAD if m in text]
    missing = [w for w in want if w not in text]
    ok = not bad and not missing
    results.append((name, ok, text, missing, bad))
    return ok


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("-p", "--port", default="COM11")
    ap.add_argument("--no-reset", action="store_true")
    ap.add_argument("--baud", type=int, default=115200)
    ap.add_argument("--usb-port", default=None,
                    help="native USB-Serial/JTAG CDC port (303A:1001) for "
                         "the USJ host/dual-console checks")
    args = ap.parse_args()

    b = Board(args.port, baud=args.baud)
    results = []

    boot = b.read_until_prompt(3.0) if args.no_reset else b.boot()
    check(results, "boot: banner + filesystem + prompt", boot,
          want=("ESP-ROM:esp32c6", "TinyOS - a tiny multi-platform operating system",
                "arena", "tick self-check", "TinyOS shell"))

    for name, line, want in [
        ("ls lists the programs", "ls", ("bin/", "readme.txt")),
        ("hello runs", "hello", ("hello from ring 3!",)),
        ("hello_printf runs", "hello_printf", ("hello from ring 3!",)),
        ("mem reports", "mem", ("checksum=",)),
        ("uptime reports", "uptime", ("uptime:", "tick=1000 Hz", "cpu=")),
        ("cpuinfo reports 160 MHz", "cat /proc/cpuinfo",
         ("ESP32-C6", "cpu MHz", "160.000")),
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
        ("shell survives everything above", "", ("tos>",)),
    ]:
        check(results, name, b.cmd(line), want=want)

    check(results, "gpio lists all 31 pins", b.cmd("gpio"),
          want=("gpio: 31 pins, 0..30",))
    check(results, "gpio output readback follows the pin",
          b.cmd("gpio mode 4 out") + b.cmd("gpio 4 0") + b.cmd("gpio 4 1") +
          b.cmd("gpio 4"),
          want=("gpio 4: out", "wrote 0, reads 0", "wrote 1, reads 1",
                "gpio 4: 1"))
    check(results, "gpio pull-up and pull-down read back",
          b.cmd("gpio mode 4 up") + b.cmd("gpio 4") +
          b.cmd("gpio mode 4 down") + b.cmd("gpio 4"),
          want=("gpio 4: up", "gpio 4: 1", "gpio 4: down", "gpio 4: 0"))
    check(results, "/dev/gpio4 drives and reads back",
          b.cmd("echo 1 > /dev/gpio4") + b.cmd("cat /dev/gpio4") +
          b.cmd("echo 0 > /dev/gpio4") + b.cmd("cat /dev/gpio4"),
          want=("1\r\n", "0\r\n"))
    check(results, "gpio rejects a pin past 30", b.cmd("gpio 31"),
          want=("pin 31 is not on this board (0..30)",))
    b.cmd("gpio mode 4 in")

    check(results, "/proc/dev lists the C6 peripherals",
          b.cmd("cat /proc/dev"),
          want=("rgb0", "adc0", "spi0", "i2c0", "pwm0", "usb0",
                "sck4 mosi5 miso2", "sda6 scl7"))

    check(results, "rgb command lights the RGB LED",
          b.cmd("rgb red") + b.cmd("cat /dev/rgb0"),
          want=("rgb red", "1\r\n"))
    check(results, "echo hex colour writes /dev/rgb0",
          b.cmd("echo ff8000 > /dev/rgb0") + b.cmd("cat /dev/rgb0"),
          want=("1\r\n",))
    check(results, "rgb off clears /dev/rgb0",
          b.cmd("rgb off") + b.cmd("cat /dev/rgb0"),
          want=("0\r\n",))

    if args.usb_port:
        # The chip reset at start makes the native USB CDC re-enumerate, which
        # can take a few seconds on Windows; wait for the port to come back.
        u = None
        deadline = time.time() + 15.0
        while time.time() < deadline:
            try:
                u = Board(args.usb_port, baud=args.baud, dtr=True)
                break
            except serial.SerialException:
                time.sleep(0.2)
        if u is None:
            results.append(("USJ console echoes a host command", False,
                            f"could not open {args.usb_port}", [], []))
        else:
            # After re-enumeration the first command can race the boot log
            # already sitting in the USJ endpoint: it stops at the boot prompt
            # before the command reply.  Retry until the marker comes back.
            out = ""
            for _ in range(5):
                out += u.cmd("echo USB_USJ_OK", timeout=5.0)
                if "USB_USJ_OK" in out and "tos> " in out:
                    break
                time.sleep(0.2)
            check(results, "USJ console echoes a host command",
                  out, want=("USB_USJ_OK", "tos>"))
            # A UART0 command also switches the console sink back to primary;
            # verify both consoles remain usable with USB attached.
            check(results, "UART0 works alongside USJ",
                  b.cmd("echo UART0_STILL_OK"), want=("UART0_STILL_OK", "tos>"))
            u.close()

    check(results, "adc describes 7 channels",
          b.cmd("adc"),
          want=("adc: 7 channels, 12 bits, 3300 mV reference",))
    adc_low = (b.cmd("gpio mode 4 out") + b.cmd("gpio 4 0") + b.cmd("adc 4"))
    adc_high = (b.cmd("gpio 4 1") + b.cmd("adc 4"))
    b.cmd("gpio mode 4 in")
    m_low = re.search(r"adc 4:\s+(\d+)", adc_low)
    m_high = re.search(r"adc 4:\s+(\d+)", adc_high)
    ok = (m_low is not None and m_high is not None and
          int(m_low.group(1)) < 200 and int(m_high.group(1)) > 2000)
    results.append(("adc 4 follows the driven pin", ok, adc_low + adc_high,
                    [] if ok else ["low<200 and high>2000"], []))
    dev_adc = b.cmd("cat /dev/adc0")
    adc_lines = [ln.strip() for ln in dev_adc.splitlines() if ln.strip().isdigit()]
    results.append(("/dev/adc0 reports a raw code", bool(adc_lines), dev_adc,
                    [] if adc_lines else ["numeric raw code"], []))

    check(results, "spi describes one bus", b.cmd("spi"),
          want=("spi: 1 bus(es)",))
    check(results, "spi internal loopback",
          b.cmd("spi loopback 0 1000000"),
          want=("spi: sent 55 aa 00 ff", "spi: recv 55 aa 00 ff",
                "spi: internal loopback ok"))
    check(results, "spi send drives a 5-byte transfer",
          b.cmd("spi send 0 -1 1000000 hello"),
          want=("spi: sent 5 byte(s)",))

    check(results, "i2c describes one bus", b.cmd("i2c"),
          want=("i2c: 1 bus(es)",))
    check(results, "i2c scan completes",
          b.cmd("i2c scan 0"),
          want=("i2c: scanning bus 0 at 100000 Hz", "device(s)"))

    check(results, "pwm describes six channels", b.cmd("pwm"),
          want=("pwm: 6 channels",))
    check(results, "pwm configures and turns off GP10",
          b.cmd("pwm 10 1000 50") + b.cmd("pwm 10 off"),
          want=("pwm: GP10 = 1000 Hz, 50%", "pwm: GP10 off"))
    check(results, "pwm rejects the USB PHY pins",
          b.cmd("pwm 12 1000 50"),
          want=("pwm: cannot set GP12 to 1000 Hz / 50%",))

    check(results, "wfile writes to SPI flash", b.cmd("wfile accept.txt abracadabra"),
          want=("accept.txt",))
    check(results, "cat reads it back", b.cmd("cat accept.txt"),
          want=("abracadabra",))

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

    b.s.write(b"cat\r\n")
    time.sleep(0.6)
    out = b.ctrl(0x03)
    check(results, "^C kills the task blocked on the console", out, want=("tos>",))

    after_reset = b.boot()
    check(results, "the write survived a reset", after_reset, want=("TinyOS shell",))
    check(results, "the file is still there after a reset", b.cmd("cat accept.txt"),
          want=("abracadabra",))

    out = b.cmd("reboot", timeout=25.0)
    check(results, "reboot resets the chip", out,
          want=("reboot: resetting the machine", "reboot requested by pid",
                "LP_SW_HPSYS", "TinyOS - a tiny multi-platform operating system",
                "TinyOS shell"))
    check(results, "the filesystem survives a reboot", b.cmd("cat accept.txt"),
          want=("abracadabra",))

    b.close()

    width = max(len(r[0]) for r in results)
    failed = 0
    for name, ok, text, missing, bad in results:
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
