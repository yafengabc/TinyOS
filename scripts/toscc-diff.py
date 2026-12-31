#!/usr/bin/env python3
"""Differential test: compile each tests/toscc_diff/*.c sample with toscc and
with the tree's clang user-program path, then run both in QEMU and compare
their complete output byte-for-byte.

The unit tests pin encodings and IR shapes; this suite is the semantic guard.
Every sample prints deterministic lines (checksums over integer arithmetic,
control flow, aggregates, pointers, calls and libc).  For each architecture
and optimization level the toscc artifact and the clang artifact must produce
the same transcript.

    python scripts/toscc-diff.py
    python scripts/toscc-diff.py --arch rv32 --keep-log
    python scripts/toscc-diff.py --sample pointers --verbose
"""
import argparse
import difflib
import os
import subprocess
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
SAMPLES = ROOT / "tests" / "toscc_diff"
WORK = ROOT / "build" / "toscc-diff"
STAGE_DIR = ROOT / "files.local" / "bin"

# (suffix, backend, flags)
RV32_CASES = [
    ("t2", "toscc", []),
    ("tz", "toscc", ["-Oz"]),
    ("tn", "toscc", ["-no-rvc"]),
    ("c2", "clang", ["-O2"]),
    ("cz", "clang", ["-Oz"]),
]
ARM_CASES = [
    ("t2", "toscc", []),
    ("tz", "toscc", ["-Oz"]),
    ("c2", "clang", ["-O2"]),
    ("cz", "clang", ["-Oz"]),
]
# suffix pairs whose output must be identical
RV32_PAIRS = [("t2", "c2"), ("tz", "cz"), ("tn", "c2")]
ARM_PAIRS = [("t2", "c2"), ("tz", "cz")]
COMMAND_PREFIX = "tzd_"


def run(cmd, cwd=ROOT, timeout=300):
    p = subprocess.run(cmd, cwd=cwd, capture_output=True, text=True,
                       encoding="utf-8", errors="replace", timeout=timeout)
    return p.returncode, (p.stdout or "") + (p.stderr or "")


def build_tools():
    WORK.mkdir(parents=True, exist_ok=True)
    exe_suffix = ".exe" if os.name == "nt" else ""
    toscc = WORK / ("toscc-diff" + exe_suffix)
    tos = WORK / ("tos-diff" + exe_suffix)
    rc, out = run(["go", "build", "-o", str(toscc), "./cmd/toscc"], cwd=ROOT / "toscc")
    if rc != 0:
        print(out)
        raise SystemExit("building toscc failed")
    rc, out = run(["go", "build", "-o", str(tos), "./cmd/tos"])
    if rc != 0:
        print(out)
        raise SystemExit("building tos failed")
    return toscc, tos


def compile_sample(toscc, tos, src, arch, suffix, backend, flags):
    out_dir = WORK / arch
    out_dir.mkdir(parents=True, exist_ok=True)
    stem = src.stem
    name = COMMAND_PREFIX + stem + "_" + suffix
    out = out_dir / (name + ".tos")
    if backend == "toscc":
        cmd = [str(toscc), "-target", arch, "-tos", str(ROOT), *flags,
               "-o", str(out), str(src)]
        rc, log = run(cmd)
        if rc != 0:
            return None, "toscc %s %s: rc=%d\n%s" % (stem, " ".join(flags), rc, log[-2000:])
        return out, None
    # clang path: the tree's normal user-program compiler (`tos deploy`)
    cmd = [str(tos), "deploy", str(src), "-target", arch,
           "-opt", flags[0] if flags else "-O2", "-name", name,
           "-out", str(out_dir), "-no-push"]
    rc, log = run(cmd)
    if rc != 0 or not out.exists():
        return None, "clang %s %s: rc=%d\n%s" % (stem, " ".join(flags), rc, log[-2000:])
    return out, None


def extract_outputs(log, commands):
    """Return {command: output_text} from a `tostest smoke` transcript."""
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


# Staging 50+ sample artifacts in files.local/bin can exceed the small-filesystem
# image partition, so artifacts are staged and run in bounded batches.
MAX_ARTIFACTS_PER_RUN = 20


def run_arch(arch, cases, pairs, samples, toscc, tos, keep_log, verbose):
    compiled = []
    for src in samples:
        stem = src.stem
        group = []
        for suffix, backend, flags in cases:
            out, err = compile_sample(toscc, tos, src, arch, suffix, backend, flags)
            if err:
                print("COMPILE FAIL " + err)
                return 1
            name = COMMAND_PREFIX + stem + "_" + suffix
            group.append((suffix, name, out))
        compiled.append((stem, group))

    batches = []
    cur = []
    cur_n = 0
    for item in compiled:
        n = len(item[1])
        if cur and cur_n + n > MAX_ARTIFACTS_PER_RUN:
            batches.append(cur)
            cur, cur_n = [], 0
        cur.append(item)
        cur_n += n
    if cur:
        batches.append(cur)

    outputs = {}
    all_commands = []
    combined_log = []
    for batch in batches:
        staged = []
        saved = {}
        commands = []
        try:
            for _, group in batch:
                for _, name, out in group:
                    dst = STAGE_DIR / name
                    if dst.exists():
                        saved[dst] = dst.read_bytes()
                    STAGE_DIR.mkdir(parents=True, exist_ok=True)
                    dst.write_bytes(out.read_bytes())
                    staged.append(dst)
                    commands.append(name)
            all_commands.extend(commands)

            rc, build_log = run(["go", "run", "./cmd/tos", "build",
                                 "-config", "configs/%s-rir.conf" % arch], timeout=300)
            if rc != 0:
                print("BUILD FAIL %s\n%s" % (arch, build_log[-3000:]))
                return 1

            rc, sm_log = run(["go", "run", "./cmd/tostest", "smoke",
                              "-target", arch, "-commands", ",".join(commands),
                              "-commandwait-ms", "30000"], timeout=600)
            combined_log.append(sm_log)
            if "SMOKE TEST OK" not in sm_log:
                print("SMOKE FAIL %s (rc=%d)\n%s" % (arch, rc, sm_log[-4000:]))
                return 1
            for marker in ("KERNEL PANIC", "System halted", "access fault",
                           "illegal instruction"):
                if marker in sm_log:
                    print("SMOKE BAD %s: contains %r\n%s" % (arch, marker, sm_log[-4000:]))
                    return 1
            outputs.update(extract_outputs(sm_log, set(commands)))
        finally:
            for dst in staged:
                if dst in saved:
                    dst.write_bytes(saved[dst])
                else:
                    try:
                        dst.unlink()
                    except FileNotFoundError:
                        pass

    if keep_log:
        (WORK / ("%s.log" % arch)).write_text("\n".join(combined_log), encoding="utf-8")

    failed = 0
    for stem in [s.stem for s in samples]:
        for a, b in pairs:
            na = COMMAND_PREFIX + stem + "_" + a
            nb = COMMAND_PREFIX + stem + "_" + b
            if na not in outputs or nb not in outputs:
                print("FAIL %s/%s: missing output for %s or %s" %
                      (arch, stem, na, nb))
                failed += 1
                continue
            oa, ob = outputs[na], outputs[nb]
            if not oa:
                print("FAIL %s/%s: %s produced no output" % (arch, stem, a))
                failed += 1
                continue
            if oa != ob:
                print("DIFF %s/%s: toscc_%s vs clang_%s" %
                      (arch, stem, a, b))
                for line in difflib.unified_diff(
                        oa.splitlines(), ob.splitlines(),
                        fromfile=na, tofile=nb, lineterm=""):
                    print("  " + line)
                failed += 1
            elif verbose:
                print("ok  %s/%-10s %s == %s" % (arch, stem, a, b))
    if failed:
        return 1
    print("PASS: %s toscc == clang (%d samples, %d artifact(s), %d pair(s))" %
          (arch, len(samples), len(all_commands), len(samples) * len(pairs)))
    if verbose:
        for src in samples:
            print("  %s" % src.name)
    return 0


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--arch", choices=("all", "rv32", "arm"), default="all")
    ap.add_argument("--sample", action="append",
                    help="only run the named sample stem (repeatable)")
    ap.add_argument("--keep-log", action="store_true")
    ap.add_argument("--verbose", action="store_true")
    args = ap.parse_args()

    samples = sorted(SAMPLES.glob("*.c"))
    if args.sample:
        wanted = set(args.sample)
        samples = [s for s in samples if s.stem in wanted]
    if not samples:
        raise SystemExit("no samples in " + str(SAMPLES))

    toscc, tos = build_tools()
    rc = 0
    if args.arch in ("all", "rv32"):
        rc |= run_arch("rv32", RV32_CASES, RV32_PAIRS, samples, toscc, tos,
                       args.keep_log, args.verbose)
    if args.arch in ("all", "arm"):
        rc |= run_arch("arm", ARM_CASES, ARM_PAIRS, samples, toscc, tos,
                       args.keep_log, args.verbose)
    if rc == 0:
        print("ALL TESTS PASS: toscc vs clang differential")
    return 1 if rc else 0


if __name__ == "__main__":
    sys.exit(main())
