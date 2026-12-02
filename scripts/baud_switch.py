#!/usr/bin/env python3
"""Switch the UART console baud via the `baud` builtin, without reopening.

The board prints "BAUD <rate>" at the *old* rate before changing; this script
waits for that line, changes the host's rate on the same open handle (a
close/reopen pulses DTR/RTS on the C3 devkit and resets the board back to its
build-time default), then asks for a prompt.  --back returns to --from in the
same session.  A reset always returns to the build-time default (uart_baud).
"""
import argparse
import sys
import time

import serial

PROMPT = b"tos> "


def read_until(ser, needle, timeout):
    buf = bytearray()
    end = time.time() + timeout
    while time.time() < end:
        buf += ser.read(256)
        if needle in buf:
            return bytes(buf)
    return bytes(buf)


def switch(ser, cur, new, timeout):
    ser.write(("baud %d\r\n" % new).encode())
    got = read_until(ser, ("BAUD %d" % new).encode(), timeout)
    if ("BAUD %d" % new).encode() not in got:
        print("no ack for %d at %d (board may still be at %d; reset it)"
              % (new, cur, cur), file=sys.stderr)
        return False
    ser.baudrate = new
    time.sleep(0.1)
    ser.reset_input_buffer()
    ser.write(b"\r\n")
    got = read_until(ser, PROMPT, timeout)
    if PROMPT not in got:
        print("no prompt at %d after the switch (reset the board)" % new,
              file=sys.stderr)
        return False
    return True


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("port")
    ap.add_argument("--from", dest="old", type=int, default=115200)
    ap.add_argument("--to", dest="new", type=int, required=True)
    ap.add_argument("--back", action="store_true",
                    help="switch back to --from in the same session")
    ap.add_argument("--timeout", type=float, default=6.0)
    args = ap.parse_args()

    try:
        s = serial.Serial(args.port, args.old, timeout=0.1)
    except Exception as e:
        print("open at %d: %s" % (args.old, e), file=sys.stderr)
        return 2
    s.dtr = False
    s.rts = False
    s.reset_input_buffer()
    s.write(b"\r\n")
    time.sleep(0.2)
    s.reset_input_buffer()

    if not switch(s, args.old, args.new, args.timeout):
        s.close()
        return 1
    print("BAUD SWITCH OK %d -> %d" % (args.old, args.new))

    if args.back:
        if not switch(s, args.new, args.old, args.timeout):
            s.close()
            return 1
        print("BAUD SWITCH OK %d -> %d" % (args.new, args.old))
    s.close()
    return 0


if __name__ == "__main__":
    sys.exit(main())
