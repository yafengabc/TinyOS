#!/usr/bin/env python3
"""Compile every user-side program with toscc for RV32 and ARM.

Unlike scripts/toscc-user.py, which stages and executes a representative
subset in QEMU, this is the complete compile gate: every top-level user/*.c
that defines main(), plus every directory program under user/.  It checks that
the compiler accepts all of them for both targets; it does not link an image.

    python scripts/toscc-compile-all.py
    python scripts/toscc-compile-all.py --arch arm --keep-log
"""
import argparse
import re
import subprocess
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
WORK = ROOT / "build" / "toscc-compile"


def run(cmd, cwd=ROOT, timeout=180):
    p = subprocess.run(cmd, cwd=cwd, capture_output=True, text=True,
                       encoding="utf-8", errors="replace", timeout=timeout)
    return p.returncode, (p.stdout or "") + (p.stderr or "")


def has_main(p):
    return re.search(r"\bmain\s*\(", p.read_text(encoding="utf-8", errors="replace")) is not None


def build_toscc():
    WORK.mkdir(parents=True, exist_ok=True)
    exe = WORK / ("toscc.exe" if sys.platform == "win32" else "toscc")
    rc, out = run(["go", "build", "-o", str(exe), "./cmd/toscc"], cwd=ROOT / "toscc")
    if rc != 0:
        print(out)
        raise SystemExit("toscc build failed")
    return exe


def compile_one(exe, target, out_dir, name, src):
    out = out_dir / (target + "_" + name + ".tos")
    if out.exists():
        out.unlink()
    rc, log = run([str(exe), "-target", target, "-tos", str(ROOT),
                   "-o", str(out), str(src)])
    if rc == 0 and out.exists():
        return True, ""
    return False, log.strip()


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--arch", choices=("all", "rv32", "arm"), default="all")
    ap.add_argument("--keep-log", action="store_true")
    args = ap.parse_args()

    exe = build_toscc()
    user = ROOT / "user"
    sources = [p for p in sorted(user.glob("*.c")) if has_main(p)]
    dirs = sorted(p for p in user.iterdir() if p.is_dir())
    targets = ("rv32", "arm") if args.arch == "all" else (args.arch,)

    failed = 0
    for target in targets:
        out_dir = WORK / target
        out_dir.mkdir(parents=True, exist_ok=True)
        errors = []
        ok_progs = 0
        ok_dirs = 0
        for src in sources:
            ok, log = compile_one(exe, target, out_dir, src.stem, src)
            if ok:
                ok_progs += 1
            else:
                errors.append("PROGRAM %s\n%s" % (src.stem, log[-1200:]))
        for src in dirs:
            ok, log = compile_one(exe, target, out_dir, src.name, src)
            if ok:
                ok_dirs += 1
            else:
                errors.append("DIR %s\n%s" % (src.name, log[-1200:]))
        summary = ("%s: PASS %d/%d top-level programs, %d/%d directories"
                   % (target, ok_progs, len(sources), ok_dirs, len(dirs)))
        if errors:
            failed += 1
            summary = summary.replace("PASS", "FAIL")
        print(summary)
        text = summary + "\n"
        if errors:
            text += "\n".join(errors) + "\n"
        if args.keep_log:
            (WORK / (target + ".log")).write_text(text, encoding="utf-8")
        if errors:
            for e in errors:
                print(e)
    return 1 if failed else 0


if __name__ == "__main__":
    sys.exit(main())
