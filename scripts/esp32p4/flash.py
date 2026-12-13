#!/usr/bin/env python3
"""Flash an esp32p4-generic / esp32p4-smp image over USB and boot it again.

Why this is not plain ``esptool write-flash``
---------------------------------------------
The P4's USB-Serial/JTAG resets the whole SoC when the host drops DTR while
RTS is high (``rst:0x17 CHIP_USB_UART_RESET``).  The kernel leaves that path
enabled (``USB_UART_CHIP_RST_DIS`` cleared, see
``board/esp32p4-generic/platform.c``), so the official reset behaves the
official way and this script does not need the kernel's cooperation at all:

  1. ``--before default-reset`` resets the chip into the ROM download mode.
     esptool does that by setting FORCE_DOWNLOAD_BOOT (LP_SYS + 0x08, bit 2)
     and then resetting; the chip comes up reporting ``boot:0x7``.
  2. esptool writes the image with ``--after no-reset`` (``--fs`` adds the
     filesystem image at 0x80000).
  3. one ``write-mem`` clears FORCE_DOWNLOAD_BOOT and lets esptool's
     ``--after hard-reset`` reset the chip with BOOT released, so the ROM
     boots the fresh image (``boot:0xb SPI_FAST_FLASH_BOOT``).

Do not end the session with only a clear and no reset: the bit lives in the
always-on domain, and a chip that resets while it is set comes back in
download mode and never runs the application.

No OpenOCD is needed.  ``--openocd PATH`` selects the JTAG-based path instead,
for a board whose application cannot even talk over USB (hung kernel, wrong
image); that path also uses FORCE_DOWNLOAD_BOOT, but writes it over the debug
port and clears it atomically afterwards.

    scripts/esp32p4/flash.py -p COM9 --target esp32p4-smp
    scripts/esp32p4/flash.py -p COM9 --image build/tinyos-esp32p4-smp.bin
    scripts/esp32p4/flash.py -p COM9 --target esp32p4-generic --fs
"""

import argparse
import glob
import os
import re
import shutil
import subprocess
import sys
import time
from pathlib import Path

import ports
import serial

ROOT = Path(__file__).resolve().parents[2]

# LP_SYS (LP_AON + 0x0) sys_ctrl.  bit1 SYS_SW_RST (WT), bit2 FORCE_DOWNLOAD_BOOT.
LP_SYS_SYS_CTRL = 0x50110008
SYS_SW_RST = 1 << 1
FORCE_DOWNLOAD_BOOT = 1 << 2

# USB-Serial/JTAG: chip-reset control and the APB->48 MHz commit register.
USJ_CHIP_RST = 0x500D204C
USJ_CHIP_RST_DIS = 1 << 2
USJ_CFG_UPDATE = 0x500D2060

BOARD_CFG = "board/esp32p4-builtin.cfg"


def find_openocd(explicit):
    if explicit:
        return explicit
    env = os.environ.get("OPENOCD")
    if env:
        return env
    found = shutil.which("openocd")
    if found:
        return found
    pattern = os.path.expanduser(
        "~/.espressif/tools/openocd-esp32/*/openocd-esp32/bin/openocd*")
    hits = sorted(glob.glob(pattern))
    if hits:
        return hits[-1]
    raise SystemExit("openocd not found: pass --openocd or set OPENOCD")


def openocd(ocd, cmds, check=True):
    exe = Path(ocd)
    scripts = exe.resolve().parent.parent / "share" / "openocd" / "scripts"
    # _ONLYCPU 0x1 must come before -f: the stock cfg also probes hp.cpu1,
    # whose examination fails on this part and aborts the whole session.
    cmd = [str(exe), "-s", str(scripts), "-c", "set _ONLYCPU 0x1",
           "-f", BOARD_CFG] + sum([["-c", c] for c in cmds], [])
    print("+ openocd " + " ".join(cmds), flush=True)
    p = subprocess.run(cmd, capture_output=True, text=True, timeout=180)
    out = (p.stdout or "") + (p.stderr or "")
    if check and p.returncode != 0:
        sys.stderr.write(out)
        raise SystemExit("openocd failed")
    return out


def read_regs(ocd, addrs):
    cmds = ["init", "halt"] + ["mdw 0x%x 1" % a for a in addrs] + \
           ["resume", "shutdown"]
    out = openocd(ocd, cmds)
    vals = []
    for line in out.splitlines():
        m = re.match(r"^0x[0-9a-f]+: ([0-9a-f]{8})\s*$", line.strip())
        if m:
            vals.append(int(m.group(1), 16))
    if len(vals) != len(addrs):
        raise SystemExit("openocd: expected %d values, got %d" %
                         (len(addrs), len(vals)))
    return vals


def read_word(ocd, addr):
    return read_regs(ocd, [addr])[0]


def enter_download_jtag(ocd):
    # Preserve the other sys_ctrl fields (dig_fib/lp_fib_sel are clock
    # dividers) by reading them first; only the two control bits are ours.
    v = read_word(ocd, LP_SYS_SYS_CTRL) & ~(SYS_SW_RST | FORCE_DOWNLOAD_BOOT)
    openocd(ocd, ["init", "halt",
                  "mww 0x%x 0x%x" % (LP_SYS_SYS_CTRL,
                                     v | FORCE_DOWNLOAD_BOOT),
                  "resume", "shutdown"])
    # SYS_SW_RST resets the SoC while OpenOCD still owns it, so the run ends
    # with a target error ("hart unexpectedly reset"/fence).  That is the
    # reset working; there is nothing left to talk to.
    openocd(ocd, ["init", "halt",
                  "mww 0x%x 0x%x" % (LP_SYS_SYS_CTRL,
                                     v | FORCE_DOWNLOAD_BOOT | SYS_SW_RST),
                  "shutdown"], check=False)


def leave_download_jtag(ocd):
    v = read_word(ocd, LP_SYS_SYS_CTRL)
    clear = v & ~(FORCE_DOWNLOAD_BOOT | SYS_SW_RST)
    openocd(ocd, ["init", "halt",
                  "mww 0x%x 0x%x" % (LP_SYS_SYS_CTRL, clear),
                  "mww 0x%x 0x%x" % (USJ_CHIP_RST, 0),
                  "mww 0x%x 0x%x" % (USJ_CFG_UPDATE, 1),
                  "resume", "shutdown"])
    sys_ctrl, chip_rst = read_regs(ocd, [LP_SYS_SYS_CTRL, USJ_CHIP_RST])
    if sys_ctrl & FORCE_DOWNLOAD_BOOT:
        raise SystemExit("FORCE_DOWNLOAD_BOOT did not clear (0x%08x)" % sys_ctrl)
    if chip_rst & USJ_CHIP_RST_DIS:
        raise SystemExit("USB_UART_CHIP_RST_DIS did not clear (0x%08x)" %
                         chip_rst)


def esptool(port, *args):
    # --no-stub: the stub flasher this esptool build ships stalls at
    # "Running stub flasher..." on the P4's USB-Serial/JTAG, while the ROM
    # loader writes the same image fine (slower, ~670 kbit/s).
    cmd = [sys.executable, "-m", "esptool", "-p", port, "--no-stub", *args]
    print("+ " + " ".join(cmd[3:]), flush=True)
    return subprocess.run(cmd).returncode


def wait_prompt(port, timeout):
    deadline = time.time() + timeout
    seen = bytearray()
    while time.time() < deadline:
        try:
            s = serial.Serial(port, 115200, timeout=0.2)
        except serial.SerialException:
            time.sleep(0.3)
            continue
        try:
            s.write(b"\r")
            s.flush()
            t = time.time()
            while time.time() - t < 1.0:
                d = s.read(256)
                if d:
                    seen += d
                    if seen.endswith(b"tos> "):
                        return True
        finally:
            s.close()
    sys.stderr.write(seen.decode("utf-8", "replace"))
    return False


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("-p", "--port", default=None,
                    help=ports.HELP % ports.IDS["usj"])
    ap.add_argument("--console-port", default=None,
                    help="console for the prompt wait; UART0 when its bridge "
                         "is attached, else the USB-Serial/JTAG port")
    ap.add_argument("--target", default="esp32p4-generic",
                    help="esp32p4-generic or esp32p4-smp (picks the image)")
    ap.add_argument("--image", help="override the image path")
    ap.add_argument("--offset", default="0x2000",
                    help="flash offset (ROM second-stage image)")
    ap.add_argument("--fs", action="store_true",
                    help="also write the filesystem image at 0x80000"
                         " (replaces everything the board has stored)")
    ap.add_argument("--openocd", metavar="PATH",
                    help="use the JTAG path (for a hung application)")
    ap.add_argument("--wait", type=float, default=25.0,
                    help="seconds to wait for the shell prompt")
    args = ap.parse_args()
    args.port = ports.resolve(args.port, "usj")
    console = ports.console(args.console_port)

    image = Path(args.image) if args.image else \
        ROOT / "build" / ("tinyos-%s.bin" % args.target)
    if not image.exists():
        raise SystemExit("missing image: %s (run tos build first)" % image)

    writes = [args.offset, str(image)]
    if args.fs:
        fs = ROOT / "build" / ("tinyos-ramdisk-%s.bin" % args.target)
        if not fs.exists():
            raise SystemExit("missing filesystem image: %s" % fs)
        writes += ["0x80000", str(fs)]

    ocd = find_openocd(args.openocd) if args.openocd else None

    if ocd:
        enter_download_jtag(ocd)
        before = "no-reset"
    else:
        # esptool's own reset into the ROM: it sets FORCE_DOWNLOAD_BOOT and
        # pulses the chip, no kernel cooperation required.
        before = "default-reset"
    time.sleep(0.5)

    rc = esptool(args.port, "--before", before, "--after", "no-reset",
                 "write-flash", *writes)
    if rc != 0:
        raise SystemExit("esptool write-flash failed (if the application is "
                         "hung, retry with --openocd PATH)")

    if ocd:
        leave_download_jtag(ocd)

    # Both paths end the same way: clear FORCE_DOWNLOAD_BOOT and let the hard
    # reset that finishes this call boot the new image with BOOT released.
    # Without the reset the chip would sit in download mode forever; a reset
    # that does not release BOOT (SYS_SW_RST alone) comes back as boot:0x7.
    rc = esptool(args.port, "--before", "no-reset", "--after", "hard-reset",
                 "write-mem", "0x%x" % LP_SYS_SYS_CTRL, "0x0",
                 "0x%x" % FORCE_DOWNLOAD_BOOT)
    if rc != 0:
        raise SystemExit("could not clear FORCE_DOWNLOAD_BOOT")

    if wait_prompt(console, args.wait):
        print("flash ok, shell is up on %s" % console, flush=True)
        return 0
    raise SystemExit("image written, but the shell did not come back")


if __name__ == "__main__":
    raise SystemExit(main())
