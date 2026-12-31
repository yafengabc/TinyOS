#!/usr/bin/env python3
"""Run toscc-produced .tos artifacts on TinyOS in QEMU.

Unit tests check IR/encodings and size; this is the end-to-end guard that the
artifact actually boots, accepts arguments and executes.  It compiles
tests/toscc_runtime.c with toscc for RV32 targets/optimization modes (RVC on
and off, -O2/-Os/-Oz, esp32c3/esp32c6/rv32nc) and for the Cortex-M3 ARM target
(-O2/-Os/-Oz), stages them under files.local/bin/, builds the real QEMU
images, and requires the expected runtime line from every copy.

    python scripts/toscc-regress.py
    python scripts/toscc-regress.py --target rv32
    python scripts/toscc-regress.py --keep-log
"""
import argparse
import os
import subprocess
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
RUNTIME = ROOT / "tests" / "toscc_runtime.c"
WORK = ROOT / "build" / "toscc-regress"

RV32_CASES = [
    ("rv32_o2", "rv32", [], "rv32"),
    ("rv32_os", "rv32", ["-Os"], "rv32"),
    ("rv32_oz", "rv32", ["-Oz"], "rv32"),
    ("rv32_norvc", "rv32", ["-no-rvc"], "rv32"),
    ("rv32_oz_norvc", "rv32", ["-Oz", "-no-rvc"], "rv32"),
    ("rv32nc", "rv32nc", [], "rv32"),
    ("esp32c3_o2", "esp32c3", [], "esp32c3"),
    ("esp32c6_oz", "esp32c6", ["-Oz"], "esp32c6"),
]
ARM_CASES = [
    ("arm_o2", "arm", [], "arm"),
    ("arm_os", "arm", ["-Os"], "arm"),
    ("arm_oz", "arm", ["-Oz"], "arm"),
]
EXPECTED = "55 14850 110 148 279 10"


def run(cmd, cwd=ROOT, timeout=240):
    p = subprocess.run(cmd, cwd=cwd, capture_output=True, text=True,
                       encoding="utf-8", errors="replace", timeout=timeout)
    return p.returncode, (p.stdout or "") + (p.stderr or "")


def build_toscc():
    WORK.mkdir(parents=True, exist_ok=True)
    exe = WORK / ("toscc.exe" if os.name == "nt" else "toscc")
    rc, out = run(["go", "build", "-o", str(exe), "./cmd/toscc"], cwd=ROOT / "toscc")
    if rc != 0:
        print(out)
        raise SystemExit("toscc build failed")
    return exe


def run_arch(exe, arch, cases, keep_log):
    config = ROOT / "configs" / (arch + "-rir.conf")
    if not config.exists():
        raise SystemExit("missing config: %s" % config)
    staged = []
    out_dir = WORK / arch
    out_dir.mkdir(parents=True, exist_ok=True)
    bin_dir = ROOT / "files.local" / "bin"
    bin_dir.mkdir(parents=True, exist_ok=True)
    saved = {}
    try:
        commands = []
        for name, target, flags, tag in cases:
            out = out_dir / (name + ".tos")
            cmd = [str(exe), "-target", target, "-tos", str(ROOT), *flags,
                   "-o", str(out), str(RUNTIME)]
            rc, log = run(cmd)
            if rc != 0 or not out.exists() or out.stat().st_size == 0:
                print("FAIL compile %s target=%s flags=%s rc=%d\n%s" %
                      (name, target, " ".join(flags), rc, log[-3000:]))
                return 1
            dst = bin_dir / ("tz_" + name)
            if dst.exists():
                saved[dst] = dst.read_bytes()
            dst.write_bytes(out.read_bytes())
            staged.append(dst)
            commands.append("tz_%s %s" % (name, tag))

        rc, log = run(["go", "run", "./cmd/tos", "build", "-config", str(config)],
                      timeout=300)
        if rc != 0:
            print("FAIL image build (%s)\n%s" % (arch, log[-3000:]))
            return 1
        rc, log = run(["go", "run", "./cmd/tostest", "smoke", "-target", arch,
                       "-commands", ",".join(commands),
                       "-commandwait-ms", "30000"], timeout=300)
        if keep_log:
            path = ROOT / "build" / ("toscc-regress-%s.log" % arch)
            path.write_text(log, encoding="utf-8")
        bad = [m for m in ("TOSCC-BAD", "KERNEL PANIC", "System halted",
                           "access fault", "illegal instruction", "panic")
               if m in log]
        failed = []
        for name, target, flags, tag in cases:
            expect = "TOSCC-OK %s %s" % (tag, EXPECTED)
            if expect not in log:
                failed.append("%s (%s %s): missing %r" %
                              (name, target, " ".join(flags), expect))
        if rc != 0 or "SMOKE TEST OK" not in log or bad or failed:
            print("FAIL %s runtime (rc=%d, bad=%s)" % (arch, rc, bad))
            for line in failed:
                print("  " + line)
            print(log[-5000:])
            return 1
        print("PASS: %s toscc runtime, %d artifact(s)" % (arch, len(cases)))
        for name, target, flags, tag in cases:
            print("  %-14s target=%-7s flags=%s" %
                  (name, target, " ".join(flags) or "(default)"))
        return 0
    finally:
        for dst in staged:
            if dst in saved:
                dst.write_bytes(saved[dst])
            else:
                try:
                    dst.unlink()
                except FileNotFoundError:
                    pass


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--target", choices=("all", "rv32", "arm"), default="all")
    ap.add_argument("--keep-log", action="store_true")
    args = ap.parse_args()
    if not RUNTIME.exists():
        raise SystemExit("missing " + str(RUNTIME))
    exe = build_toscc()
    rc = 0
    if args.target in ("all", "rv32"):
        rc |= run_arch(exe, "rv32", RV32_CASES, args.keep_log)
    if args.target in ("all", "arm"):
        rc |= run_arch(exe, "arm", ARM_CASES, args.keep_log)
    if rc == 0:
        print("ALL TESTS PASS: toscc runtime regression")
    return 1 if rc else 0


if __name__ == "__main__":
    sys.exit(main())
