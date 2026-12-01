#!/usr/bin/env python3
"""Board-side numbers for the paths being changed.

Runs a fixed set of workloads over the shell, repeats each one, and prints
median and min so run-to-run noise is visible instead of hidden in a single
sample.  Two clocks are reported:

    board   the millisecond counter the program prints itself (uptime()),
            which is the number to trust for a single workload
    host    wall time from writing the command to seeing the prompt again,
            which adds the UART round trip but also covers commands that do
            not time themselves (exec/teardown)

The file the fs workload reads is created once with dd (512 KiB).  A full
flash rewrites the filesystem, so pass --no-setup only when the file is
already there.

    scripts/esp-c3/bench.py -p COM4
    scripts/esp-c3/bench.py -p COM4 --runs 7 --only pipe,mem
    scripts/esp-c3/bench.py -p COM4 --no-setup --keep-file
"""

import argparse
import re
import statistics
import sys
import time

import serial

MARK = b"tos> "
TS = re.compile(r"(\d+) ms")

WORKLOADS = {
    # name: (command, seconds to wait, how the board reports its own ms)
    "pipe": ("piperace 1 256", 120, "first"),
    "ring": ("mbench pipe", 120, "first"),
    "mem": ("mbench", 120, "all"),
    "fs": ("fsbench /b4k.bin", 90, "first"),
    "exec": ("hello", 30, None),
}

SETUP = [
    ("dd of=/b4k.bin bs=4096 count=128", 120),
]


class Board:
    def __init__(self, port, boot_wait=8.0):
        self.p = serial.Serial(port, 115200, timeout=0.02)
        self.p.dtr = False          # IO9 high: boot from flash
        self.p.rts = True           # EN low
        time.sleep(0.15)
        self.p.reset_input_buffer()
        self.p.rts = False
        self.boot_wait = boot_wait
        self.buf = bytearray()
        self.wait_prompt(boot_wait)

    def wait_prompt(self, timeout):
        """Read until the prompt; return the text before it (None on timeout).

        The bytes up to and including the prompt are cut from the buffer, so
        a prompt left over from the previous command can never be mistaken
        for this one - and the output is returned rather than discarded."""
        end = time.time() + timeout
        while time.time() < end:
            chunk = self.p.read(4096)
            if chunk:
                self.buf += chunk
                idx = self.buf.rfind(MARK)
                if idx >= 0:
                    text = bytes(self.buf[:idx])
                    del self.buf[: idx + len(MARK)]
                    return text
        return None

    def run(self, cmd, timeout):
        """Send cmd, return (clean output text, host milliseconds)."""
        t0 = time.perf_counter()
        self.p.write(cmd.encode() + b"\r\n")
        raw = self.wait_prompt(timeout)
        host_ms = (time.perf_counter() - t0) * 1000.0
        if raw is None:
            return "[timeout]", host_ms
        text = raw.decode("utf-8", "backslashreplace")
        # Drop the echo of the command itself.
        lines = [ln.rstrip("\r") for ln in text.split("\n")]
        lines = [ln for ln in lines if ln.strip() and ln.strip() != cmd]
        return "\n".join(lines), host_ms

    def close(self):
        self.p.close()


def board_ms(text, mode):
    if mode is None:
        return None
    hits = [int(m) for m in TS.findall(text)]
    if not hits:
        return None
    return max(hits) if mode == "all" else hits[0]


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("-p", "--port", default="COM4")
    ap.add_argument("--runs", type=int, default=5)
    ap.add_argument("--only", default="", help="comma list: pipe,mem,fs,exec")
    ap.add_argument("--no-setup", action="store_true")
    ap.add_argument("--keep-file", action="store_true")
    ap.add_argument("--label", default="", help="tag printed with the table")
    args = ap.parse_args()

    names = [n for n in args.only.split(",") if n] or list(WORKLOADS)
    for n in names:
        if n not in WORKLOADS:
            sys.exit(f"unknown workload {n!r}; pick from {', '.join(WORKLOADS)}")

    b = Board(args.port)
    print(f"[boot] prompt up ({args.port})", flush=True)

    if not args.no_setup and any(n == "fs" for n in names):
        for cmd, to in SETUP:
            out, ms = b.run(cmd, to)
            print(f"[setup] {cmd} -> {ms:.0f} ms host; {out.splitlines()[-1] if out else ''}",
                  flush=True)
        out, _ = b.run("fsbench /b4k.bin 1", 60)
        print(f"[check] {out}", flush=True)

    rows = []
    for name in names:
        cmd, timeout, mode = WORKLOADS[name]
        host, board = [], []
        sample = ""
        for i in range(args.runs):
            out, hms = b.run(cmd, timeout)
            sample = out
            host.append(hms)
            v = board_ms(out, mode)
            if v is not None:
                board.append(v)
            time.sleep(0.15)
        rows.append((name, cmd, host, board, sample))

    label = f" [{args.label}]" if args.label else ""
    print(f"\n=== bench{label}  runs={args.runs}  port={args.port} ===")
    print(f"{'workload':8} {'board med':>10} {'board min':>10} {'host med':>10} {'host min':>10}")
    for name, cmd, host, board, _ in rows:
        bmed = f"{statistics.median(board):.0f}" if board else "-"
        bmin = f"{min(board)}" if board else "-"
        print(f"{name:8} {bmed:>10} {bmin:>10} "
              f"{statistics.median(host):>10.0f} {min(host):>10.0f}")

    print("\n--- last sample per workload ---")
    for name, cmd, _, _, sample in rows:
        print(f"$ {cmd}")
        print(sample)

    if not args.keep_file and not args.no_setup:
        b.run("rm /b4k.bin", 30)
        print("\n[cleanup] /b4k.bin removed", flush=True)
    b.close()


if __name__ == "__main__":
    main()
