"""Run one command on the ATK CDC console N times and print the phase timings.

bench_atk.py wraps scripts/esp-c3/bench.py, whose WORKLOADS are hardcoded and
whose parser takes max("N ms") over the whole output.  With a scaled mbench
(memcpy + memset + memmove, each with an extra hardware-clock line) that
returns the slowest phase instead of each phase, so this prints the lines
themselves and leaves the arithmetic to the caller.

Usage: python build/longbench.py -p COM26 -n 5 -t 180 "mbench mem 256"
"""
import argparse
import re
import time

import serial

MARK = b"tos> "
PHASE = re.compile(r"^(\w+): (\d+) KiB in (\d+) ms", re.M)
HW = re.compile(r"^(\w+): hardware clock (\d+) ms", re.M)


def wait_prompt(ser, buf, timeout):
    end = time.time() + timeout
    while time.time() < end:
        chunk = ser.read(4096)
        if chunk:
            buf += chunk
            idx = buf.rfind(MARK)
            if idx >= 0:
                text = bytes(buf[:idx])
                del buf[: idx + len(MARK)]
                return text
    return None


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("-p", "--port", default="COM26")
    ap.add_argument("-n", "--runs", type=int, default=5)
    ap.add_argument("-t", "--timeout", type=float, default=180.0)
    ap.add_argument("cmd")
    args = ap.parse_args()

    ser = serial.Serial(args.port, 115200, timeout=0.02)
    ser.dtr = True                  # ATK native CDC only talks with DTR set
    ser.rts = False
    time.sleep(0.15)
    ser.reset_input_buffer()

    buf = bytearray()
    if wait_prompt(ser, buf, 2.0) is None:
        ser.write(b"\r\n")
        if wait_prompt(ser, buf, 3.0) is None:
            raise SystemExit("%s: no shell prompt" % args.port)

    for run in range(1, args.runs + 1):
        t0 = time.perf_counter()
        ser.write(args.cmd.encode() + b"\r\n")
        text = wait_prompt(ser, buf, args.timeout)
        host = (time.perf_counter() - t0) * 1000.0
        if text is None:
            print("run %d: TIMEOUT after %.0f ms" % (run, host), flush=True)
            break
        s = text.decode("utf-8", "replace")
        phases = PHASE.findall(s)
        hw = {k: int(v) for k, v in HW.findall(s)}
        if not phases:
            print("run %d: no phases, host %.0f ms, tail:\n%s"
                  % (run, host, s[-400:]), flush=True)
            continue
        for name, kib, ms in phases:
            ms, kib = int(ms), int(kib)
            rate = kib * 1000 // ms if ms else 0
            print("run %d  %-8s %6d ms  %8d KiB  %8d KiB/s  hw=%s"
                  % (run, name, ms, kib, rate, hw.get(name, "-")), flush=True)


if __name__ == "__main__":
    main()
