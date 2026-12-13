#!/usr/bin/env python3
"""Rescue a wedged ESP32-P4 console without resetting the chip.

The IN endpoint can stop delivering while the host still ACKs it; the USJ
registers then look identical to a healthy idle port (docs/OPEN-ITEMS.md
section 40), so the device cannot detect it.  The OUT path keeps working, so
the kernel takes a request instead: 0x1C (Ctrl-\\) drops D+ for 50 ms, the
host re-enumerates the CDC interface and the endpoint state is rebuilt.  The
kernel, the shell and every task keep running.

    scripts/esp32p4/rescue.py -p COM9

The port blinks out for a second or two.  A terminal only has to be
reconnected after that (PuTTY: type Ctrl-\\ blind, then reopen the session).
On Windows the serial driver can stay wedged after the re-enumeration; if the
prompt does not come back, disable/enable the "USB 串行设备 (COM9)" device in
Device Manager (or `pnputil /restart-device` on its instance id) and reopen.
"""

import argparse
import re
import sys
import time

import ports
import serial


def try_open(port, write_timeout):
    try:
        return serial.Serial(port, 115200, timeout=0.3,
                             write_timeout=write_timeout)
    except serial.SerialException:
        return None


def read_for(s, sec):
    t = time.time()
    b = bytearray()
    while time.time() - t < sec:
        d = s.read(512)
        if d:
            b += d
            if b.endswith(b"tos> "):
                break
    return bytes(b)


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("-p", "--port", default=None,
                    help=ports.HELP % ports.IDS["usj"])
    ap.add_argument("--wait", type=float, default=90.0,
                    help="seconds to wait for the prompt to come back")
    args = ap.parse_args()
    args.port = ports.resolve(args.port, "usj")

    s = try_open(args.port, 1.0)
    if not s:
        raise SystemExit("cannot open %s: is the board plugged in?"
                         % args.port)
    try:
        # A timeout here is fine: the byte usually lands even when WriteFile
        # gives up, because the stall is on the IN side.
        try:
            s.write(b"\x1c")
            s.flush()
        except serial.SerialTimeoutException:
            pass
    finally:
        try:
            s.close()
        except serial.SerialException:
            pass

    deadline = time.time() + args.wait
    print("rescue sent, waiting for the console", end="", flush=True)
    while time.time() < deadline:
        time.sleep(2.0)
        s = try_open(args.port, 4.0)
        if not s:
            print(".", end="", flush=True)
            continue
        try:
            try:
                s.write(b"\r")
                s.flush()
            except serial.SerialTimeoutException:
                print(".", end="", flush=True)
                continue
            o = read_for(s, 2.0)
            if b"tos> " in o:
                print("\nconsole is back (the chip was never reset)", flush=True)
                return 0
            print(".", end="", flush=True)
        finally:
            s.close()
    print("\nno prompt after %.0f s" % args.wait, flush=True)
    sys.stderr.write(
        "The device re-enumerated, but the serial driver did not recover.\n"
        "On Windows, restart the USB serial device (Device Manager, or\n"
        "  pnputil /restart-device 'USB\\VID_303A&PID_1001&MI_00\\...'\n"
        "from an elevated shell) and reopen the terminal.\n")
    return 1


if __name__ == "__main__":
    raise SystemExit(main())
