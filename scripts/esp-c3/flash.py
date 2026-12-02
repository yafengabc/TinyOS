#!/usr/bin/env python3
"""Flash the esp32c3-generic target and wait for its prompt.

Two images go to flash: the kernel at offset 0 and the littlefs image at
0x80000 (PLAT_LFS_LBA * 512; the first 512 KiB of flash is reserved for the
kernel).  Writing the second one replaces whatever the filesystem held, so
pass --keep-fs to update only the kernel.

The FS image is only 300 KiB while the partition is 3.5 MiB: on first mount
the kernel takes the size from the image superblock and lfs_fs_grow()s into
the real partition.  littlefs 2.9 finds free blocks by tree reachability and
erases on first use, so whatever an older 3.5 MiB image left in the tail is
reclaimed block by block - no erase_region pass is needed.

    scripts/esp-c3/flash.py                  # build is assumed done
    scripts/esp-c3/flash.py --build          # tos build -target esp32c3-generic first
    scripts/esp-c3/flash.py --keep-fs -p COM4
    scripts/esp-c3/flash.py --full -p COM4    # one combined image, like MicroPython

The board's CH343 has DTR/RTS wired to the auto-download circuit, so esptool
enters download mode by itself.  After writing we deliberately do NOT let
esptool reset the chip (--after no-reset) while nothing is listening: instead
we open the port, pulse EN ourselves, and read what the board prints.  That is
the same trick run.py uses for the probes - a hard reset fires before the port
is reopened and the banner is lost.
"""

import argparse
import subprocess
import sys
import time
from pathlib import Path

import serial

ROOT = Path(__file__).resolve().parents[2]
KERNEL = ROOT / "build" / "tinyos-esp32c3-generic.bin"
FS = ROOT / "build" / "tinyos-ramdisk-esp32c3-generic.bin"
FULL = ROOT / "build" / "tinyos-esp32c3-generic-full.bin"     # kernel padded to FS_OFFSET + fs
FS_OFFSET = 0x80000


def esptool(port, *args):
    cmd = [sys.executable, "-m", "esptool", "--chip", "esp32c3", "-p", port,
           "-b", "460800", *args]
    print("+ " + " ".join(cmd[-6:]), flush=True)
    subprocess.run(cmd, check=True)


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("-p", "--port", default="COM4")
    ap.add_argument("--build", action="store_true", help="run 'tos build -target esp32c3-generic' first")
    ap.add_argument("--keep-fs", action="store_true", help="do not rewrite the littlefs image")
    ap.add_argument("--full", action="store_true",
                    help="flash build/tinyos-esp32c3-generic-full.bin at 0x0 (kernel + fs in one"
                         " write, the way MicroPython ships); the split pair stays"
                         " the default")
    ap.add_argument("--wait", type=float, default=20.0, help="seconds to wait for the prompt")
    ap.add_argument("--baud", type=int, default=115200,
                    help="console baud rate for the post-flash wait (default 115200)")
    args = ap.parse_args()

    if args.build:
        # `go run`, not ./tos.exe: the .exe is a gitignored leftover that is
        # only as fresh as the last time somebody rebuilt it, and a stale one
        # fails in confusing ways (it once built a kernel that overflowed
        # PLAT_KERNEL_MAX while `go run` built the same tree fine).
        subprocess.run(["go", "run", "./cmd/tos", "build", "-target", "esp32c3-generic"],
                       cwd=ROOT, check=True)

    if args.full and args.keep_fs:
        sys.exit("--full rewrites the filesystem by definition; drop --keep-fs")

    wanted = (FULL,) if args.full else (KERNEL,) + (() if args.keep_fs else (FS,))
    for p in wanted:
        if not p.exists():
            sys.exit(f"missing {p}: build the esp32c3-generic target first")

    if args.keep_fs:
        # The kernel and the user programs are flashed separately, so this
        # leaves whatever bin/* the board already had - including an xfer from
        # an older build, which fails a transfer in a way that looks exactly
        # like lost UART bytes (see docs/FILE-TRANSFER.md).  The READY
        # handshake catches it; say it here so it is not reached.
        print("[keep-fs] user programs on the board are NOT updated "
              "(only safe if the ramdisk did not change)")

    if args.full:
        # One write, one checksum: 0x20000..0x80000 is 0xFF padding here, so
        # this is byte-identical to the split pair at every address the pair
        # writes.  It does rewrite the filesystem - which is why --keep-fs is
        # refused above.
        esptool(args.port, "--after", "no-reset", "write-flash", "0x0", str(FULL))
    else:
        esptool(args.port, "--after", "no-reset", "write-flash", "0x0", str(KERNEL))
        if not args.keep_fs:
            esptool(args.port, "--after", "no-reset", "write-flash", hex(FS_OFFSET), str(FS))

    port = serial.Serial(args.port, args.baud, timeout=0.05)
    port.dtr = False          # IO9 high: boot from flash, not download mode
    port.rts = True           # EN low: hold in reset
    time.sleep(0.15)
    port.reset_input_buffer()
    port.rts = False          # release

    seen = bytearray()
    deadline = time.time() + args.wait
    while time.time() < deadline:
        chunk = port.read(256)
        if chunk:
            seen += chunk
            sys.stdout.write(chunk.decode("utf-8", "backslashreplace"))
            sys.stdout.flush()
            if b"tos> " in seen:
                break

    port.write(b"uptime\r\n")
    time.sleep(0.6)
    tail = port.read(4096)
    sys.stdout.write(tail.decode("utf-8", "backslashreplace"))
    port.close()

    if b"tos> " in seen:
        print(f"\n[ok] prompt after {len(seen)} bytes", flush=True)
        return 0
    print(f"\n[fail] no prompt in {args.wait:.0f}s, got {len(seen)} byte(s)", flush=True)
    return 1


if __name__ == "__main__":
    sys.exit(main())
