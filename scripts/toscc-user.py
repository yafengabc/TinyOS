#!/usr/bin/env python3
"""Compile real user-side programs with toscc and run them in QEMU.

`toscc-regress.py` exercises the runtime through one synthetic fixture and
`toscc-diff.py` compares compiler samples.  This script closes the next gap:
the programs in user/ themselves, compiled by toscc, staged beside the tree's
normal clang-built copies, and executed in the QEMU image.  Deterministic
programs must produce the same transcript as their clang-built counterparts;
hello/hello_printf are compared after normalising pid, uptime and argv[0];
fsbench must report the same checksum; the tools multi-call binary is staged
as /bin/tools and must answer applet commands.

    python scripts/toscc-user.py
    python scripts/toscc-user.py --arch rv32 --keep-log
"""
import argparse
import os
import re
import subprocess
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
WORK = ROOT / "build" / "toscc-user"
BIN_DIR = ROOT / "files.local" / "bin"

SINGLE = [
    "hello", "hello_printf", "ls", "help", "reloc", "rselftest",
    "wheap", "prot", "sleep", "fsbench",
]
DIRS = {"tools": "tools"}

# Pairs compared after stripping the dynamic pid/uptime fields and argv[0].
HELLO_PAIRS = [("hello", "hello alpha beta", "tu_hello alpha beta"),
               ("hello_printf", "hello_printf alpha beta",
                "tu_hello_printf alpha beta")]

EXACT_PAIRS = [
    ("ls /", "tu_ls /"),
    ("ls -l /", "tu_ls -l /"),
    ("help", "tu_help"),
    ("reloc", "tu_reloc"),
    ("rselftest", "tu_rselftest"),
    ("wheap", "tu_wheap"),
    ("prot", "tu_prot"),
    ("sleep abc", "tu_sleep abc"),
]

TOOLS_COMMANDS = [
    "tools",
    "tools echo hello from toscc tools",
    "tools head readme.txt",
    "tools wc readme.txt",
]


def run(cmd, cwd=ROOT, timeout=300):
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


def compile_all(exe, arch):
    out_dir = WORK / "out" / arch
    out_dir.mkdir(parents=True, exist_ok=True)
    built = {}
    for name in SINGLE:
        out = out_dir / (name + ".tos")
        rc, log = run([str(exe), "-target", arch, "-tos", str(ROOT),
                       "-o", str(out), str(ROOT / "user" / (name + ".c"))])
        if rc != 0 or not out.exists():
            print("FAIL compile %s/%s rc=%d\n%s" % (arch, name, rc, log[-3000:]))
            return None
        built["tu_" + name] = out
    for stage_name, dirname in DIRS.items():
        out = out_dir / (dirname + ".tos")
        rc, log = run([str(exe), "-target", arch, "-tos", str(ROOT),
                       "-o", str(out), str(ROOT / "user" / dirname)])
        if rc != 0 or not out.exists():
            print("FAIL compile %s/%s rc=%d\n%s" % (arch, dirname, rc, log[-3000:]))
            return None
        built[stage_name] = out
    return built


def extract_outputs(log, commands):
    text = log.replace("\r", "")
    out = {}
    cur = None
    buf = []
    for line in text.split("\n"):
        if line.startswith("tos> "):
            if cur is not None:
                out[cur] = "\n".join(buf).strip("\n")
            cmd = line[len("tos> "):].strip()
            if cmd in commands:
                cur = cmd
                buf = []
            else:
                cur = None
                buf = []
            continue
        if cur is not None:
            buf.append(line)
    if cur is not None:
        out[cur] = "\n".join(buf).strip("\n")
    return out


def norm_hello(text, base):
    text = re.sub(r"pid=\d+", "pid=N", text)
    text = re.sub(r"uptime=\d+", "uptime=N", text)
    return text.replace('"tu_' + base + '"', '"' + base + '"')


def check_outputs(arch, outputs, keep_log, log_text):
    failed = []
    for base, cmd_a, cmd_b in HELLO_PAIRS:
        a = outputs.get(cmd_a, "")
        b = outputs.get(cmd_b, "")
        if not a or not b:
            failed.append("missing output for %s pair (%r / %r)" % (base, a, b))
            continue
        if norm_hello(a, base) != norm_hello(b, base):
            failed.append("%s output differs:\n  clang: %s\n  toscc: %s" %
                          (base, norm_hello(a, base), norm_hello(b, base)))
    for cmd_a, cmd_b in EXACT_PAIRS:
        a = outputs.get(cmd_a, "")
        b = outputs.get(cmd_b, "")
        if not a or a != b:
            failed.append("command %r differs:\n  clang: %s\n  toscc: %s" %
                          (cmd_a, a, b))
    a = outputs.get("fsbench readme.txt", "")
    b = outputs.get("tu_fsbench readme.txt", "")
    sa = re.search(r"fsbench: readme\.txt 4 KiB in \d+ ms.*\(sum \d+\)", a)
    sb = re.search(r"fsbench: readme\.txt 4 KiB in \d+ ms.*\(sum (\d+)\)", b)
    ma = re.search(r"\(sum (\d+)\)", a)
    if not sa or not sb or not ma or ma.group(1) != sb.group(1):
        failed.append("fsbench output/checksum differs:\n  clang: %s\n  toscc: %s" %
                      (a, b))
    # tools is overlaid as /bin/tools, so these must be answered by the
    # toscc-compiled multi-call binary.
    if "wfile" not in outputs.get("tools", "") or "applets:" not in outputs.get("tools", ""):
        failed.append("toscc tools did not list applets: %r" % outputs.get("tools", ""))
    if outputs.get("tools echo hello from toscc tools", "").strip() != "hello from toscc tools":
        failed.append("toscc tools echo failed: %r" %
                      outputs.get("tools echo hello from toscc tools", ""))
    if "TinyOS" not in outputs.get("tools head readme.txt", ""):
        failed.append("toscc tools head failed")
    if not re.search(r"^\d+ \d+ \d+ readme\.txt$",
                     outputs.get("tools wc readme.txt", ""), re.M):
        failed.append("toscc tools wc failed: %r" %
                      outputs.get("tools wc readme.txt", ""))
    if keep_log:
        (WORK / ("%s.log" % arch)).write_text(log_text, encoding="utf-8")
    return failed


def run_arch(exe, arch, keep_log):
    built = compile_all(exe, arch)
    if built is None:
        return 1
    config = ROOT / "configs" / (arch + "-rir.conf")
    if not config.exists():
        print("missing config:", config)
        return 1
    saved = {}
    staged = []
    try:
        for name, path in built.items():
            dst = BIN_DIR / name
            if dst.exists():
                saved[dst] = dst.read_bytes()
            dst.parent.mkdir(parents=True, exist_ok=True)
            dst.write_bytes(path.read_bytes())
            staged.append(dst)
        rc, log = run(["go", "run", "./cmd/tos", "build", "-config", str(config)],
                      timeout=600)
        if rc != 0:
            print("FAIL image build %s\n%s" % (arch, log[-3000:]))
            return 1
        cmds = ([c for _, a, b in HELLO_PAIRS for c in (a, b)] +
                [c for pair in EXACT_PAIRS for c in pair] +
                ["fsbench readme.txt", "tu_fsbench readme.txt"] +
                TOOLS_COMMANDS)
        rc, log = run(["go", "run", "./cmd/tostest", "smoke", "-target", arch,
                       "-commands", ",".join(cmds),
                       "-commandwait-ms", "30000"], timeout=600)
        outputs = extract_outputs(log, set(cmds))
        failed = check_outputs(arch, outputs, keep_log, log)
        bad = [m for m in ("KERNEL PANIC", "System halted", "access fault",
                           "illegal instruction", "panic") if m in log]
        if rc != 0 or "SMOKE TEST OK" not in log or bad or failed:
            print("FAIL %s user programs (rc=%d, bad=%s)" % (arch, rc, bad))
            for f in failed:
                print("  " + f)
            print(log[-5000:])
            return 1
        print("PASS: %s toscc user programs, %d files, %d checked command pair(s)" %
              (arch, len(SINGLE) + len(DIRS), len(HELLO_PAIRS) + len(EXACT_PAIRS) + 1))
        for name in SINGLE + list(DIRS):
            print("  " + name)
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
    ap.add_argument("--arch", choices=("all", "rv32", "arm"), default="all")
    ap.add_argument("--keep-log", action="store_true")
    args = ap.parse_args()
    exe = build_toscc()
    rc = 0
    if args.arch in ("all", "rv32"):
        rc |= run_arch(exe, "rv32", args.keep_log)
    if args.arch in ("all", "arm"):
        rc |= run_arch(exe, "arm", args.keep_log)
    if rc == 0:
        print("ALL TESTS PASS: toscc user programs")
    return 1 if rc else 0


if __name__ == "__main__":
    sys.exit(main())
