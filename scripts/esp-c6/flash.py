#!/usr/bin/env python3
"""Flash the esp32c6-generic target and wait for its prompt.

The C6 image is one ESP image at flash offset 0 (the kernel is copied into
SRAM by the ROM), followed by the littlefs image at 0x80000.  Pass --full to
write the combined build/tinyos-esp32c6-generic-full.bin, or --keep-fs to
replace only the kernel.

    scripts/esp-c6/flash.py -p COM11
    scripts/esp-c6/flash.py --build -p COM11
    scripts/esp-c6/flash.py --full -p COM11
    scripts/esp-c6/flash.py --keep-fs -p COM11

Like the C3 script, esptool is told not to reset the chip (--after no-reset)
while no host is listening; we then open the port, pulse RTS (EN) ourselves
and capture the ROM banner and the TinyOS prompt.
"""

import argparse
import subprocess
import sys
import time
from pathlib import Path

import serial

ROOT = Path(__file__).resolve().parents[2]
KERNEL = ROOT / "build" / "tinyos-esp32c6-generic.bin"
FS = ROOT / "build" / "tinyos-ramdisk-esp32c6-generic.bin"
FULL = ROOT / "build" / "tinyos-esp32c6-generic-full.bin"
FS_OFFSET = 0x80000


def esptool(port, *args):
    cmd = [sys.executable, "-m", "esptool", "--chip", "esp32c6", "-p", port,
           "-b", "460800", *args]
    print("+ " + " ".join(cmd[-6:]), flush=True)
    subprocess.run(cmd, check=True)


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("-p", "--port", default="COM11")
    ap.add_argument("--build", action="store_true",
                    help="run 'tos build -target esp32c6-generic' first")
    ap.add_argument("--keep-fs", action="store_true",
                    help="do not rewrite the littlefs image")
    ap.add_argument("--full", action="store_true",
                    help="flash the combined -full.bin (kernel + fs) at 0x0")
    ap.add_argument("--wait", type=float, default=20.0,
                    help="seconds to wait for the prompt")
    ap.add_argument("--baud", type=int, default=115200,
                    help="console baud rate for the post-flash wait")
    args = ap.parse_args()

    if args.build:
        subprocess.run(["go", "run", "./cmd/tos", "build", "-target", "esp32c6-generic"],
                       cwd=ROOT, check=True)

    if args.full and args.keep_fs:
        sys.exit("--full rewrites the filesystem by definition; drop --keep-fs")

    wanted = (FULL,) if args.full else (KERNEL,) + (() if args.keep_fs else (FS,))
    for p in wanted:
        if not p.exists():
            sys.exit(f"missing {p}: build the esp32c6-generic target first")

    if args.full:
        esptool(args.port, "--after", "no-reset", "write-flash", "0x0", str(FULL))
    else:
        esptool(args.port, "--after", "no-reset", "write-flash", "0x0", str(KERNEL))
        if not args.keep_fs:
            esptool(args.port, "--after", "no-reset", "write-flash",
                    hex(FS_OFFSET), str(FS))

    port = serial.Serial(args.port, args.baud, timeout=0.05)
    port.dtr = False
    port.rts = True
    time.sleep(0.15)
    port.reset_input_buffer()
    port.rts = False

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
