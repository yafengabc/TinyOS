#!/usr/bin/env python3
"""Run toscc-built user programs in QEMU and compare their behaviour.

`toscc-user.py` covers the original user programs (hello, ls, help, ...);
this script covers the programs that exercise the harder compiler paths:
the C Script trio (csc -> rvm -> rcc), the AMX pair (csa + pvm), CoreMark,
floattest, mbench and smp.  Both toscc-built and clang-built images are run
in the same QEMU image and results are checked against each other or the
pinned expected transcripts in tests/onboard/.

Only explicitly dynamic fields are normalised:
  * floattest/mbench/coremark/smp benchmark timing and rate values
  * compiler identity lines in CoreMark (Clang vs goc32)
Every table value, checksum, CRC, status line and generated program output
is compared exactly.

The csc, csa and coremark sources currently need a larger TOS_STACK note
under toscc than clang (stack-frame allocation is being optimised
separately).  The script patches only its private build copies of those
three sources so this check isolates code-generation correctness; the tree
sources are untouched.

    python scripts/toscc-behavior.py
    python scripts/toscc-behavior.py --arch rv32 --keep-log
"""
import argparse
import contextlib
import os
import re
import shutil
import subprocess
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
WORK = ROOT / "build" / "toscc-behavior"
LOCAL = ROOT / "files.local"

SCRIPT_SMALL = r"""int fib(int n) {
    if (n < 2)
        return n;
    return fib(n - 1) + fib(n - 2);
}
int main() {
    int t0;
    int t1;
    int i;
    int j;
    int s;
    int a[16];
    t0 = uptime();
    s = fib(12);
    t1 = uptime();
    printf("fib=%d\n", s);
    s = 0;
    for (i = 0; i < 100; i = i + 1)
        s = s + i * 3;
    printf("loop=%d\n", s);
    s = 0;
    for (i = 0; i < 16; i = i + 1)
        a[i] = i * 2 + 1;
    for (j = 0; j < 3; j = j + 1)
        for (i = 0; i < 16; i = i + 1)
            s = s + a[i];
    printf("array=%d\n", s);
    s = 0;
    for (i = 1; i <= 100; i = i + 1)
        s = s + i % 7;
    printf("div=%d\n", s);
    printf("elapsed=%d\n", t1 >= t0);
    return 0;
}
"""
SCRIPT_SMALL_EXPECTED = [
    "fib=144", "loop=14850", "array=768", "div=297", "elapsed=1",
]
ARGS_EXPECTED = ["arg=-l", "arg=foo", "arg=bar", "argc=4", "LONG"]

RIR_PROGRAMS = [
    "csc", "rvm", "rcc", "coremark", "floattest", "mbench", "smp",
]
SCRIPT_PROGRAMS = ["csa", "pvm"]

BAD_MARKERS = (
    "KERNEL PANIC", "System halted", "access fault", "illegal instruction",
    "stack overflow", "exception frame", "panic", "prefetch abort",
    "MMU fault", "MPU fault",
)


def run(cmd, cwd=ROOT, timeout=600):
    p = subprocess.run(cmd, cwd=cwd, capture_output=True, text=True,
                       encoding="utf-8", errors="replace", timeout=timeout)
    return p.returncode, (p.stdout or "") + (p.stderr or "")


def build_toscc():
    WORK.mkdir(parents=True, exist_ok=True)
    exe = WORK / ("toscc.exe" if os.name == "nt" else "toscc")
    rc, out = run(["go", "build", "-o", str(exe), "."], cwd=ROOT / "goc32")
    if rc != 0:
        print(out)
        raise SystemExit("toscc build failed")
    return exe


def patch_stack(src, want_bytes, label):
    """Raise the TOS_STACK() byte count in a private test copy only."""
    pat = re.compile(r"TOS_STACK\(\s*(\d+)(?:\s*\*\s*(\d+))?\s*\)")

    def repl(m):
        a = int(m.group(1))
        b = int(m.group(2)) if m.group(2) else 1
        if a * b >= want_bytes:
            return m.group(0)
        return "TOS_STACK(%d * 1024)" % (want_bytes // 1024)

    new, n = pat.subn(repl, src, count=1)
    if n != 1:
        raise SystemExit("%s: no TOS_STACK() found to pad" % label)
    if new != src:
        print("NOTE: %s: private test copy pads TOS_STACK to %d KiB "
              "(tree source unchanged)" % (label, want_bytes // 1024))
    return new


def prepared_source(arch, name):
    """Return a source path, using private patched copies where needed."""
    dst_root = WORK / arch / "src"
    if name == "csc":
        dst = dst_root / "csc"
        if not dst.exists():
            shutil.copytree(ROOT / "user" / "csc", dst)
            p = dst / "csc.c"
            p.write_text(patch_stack(p.read_text(encoding="utf-8"),
                                     64 * 1024, "csc"),
                         encoding="utf-8")
        return dst
    if name == "csa":
        dst = dst_root / "csa"
        if not dst.exists():
            shutil.copytree(ROOT / "user" / "csa", dst)
            p = dst / "csa.c"
            p.write_text(patch_stack(p.read_text(encoding="utf-8"),
                                     64 * 1024, "csa"),
                         encoding="utf-8")
        return dst
    if name == "coremark":
        dst = dst_root / "coremark"
        if not dst.exists():
            shutil.copytree(ROOT / "user" / "coremark", dst)
            p = dst / "core_portme.c"
            p.write_text(patch_stack(p.read_text(encoding="utf-8"),
                                     32 * 1024, "coremark"),
                         encoding="utf-8")
        return dst
    if name in ("rvm", "rcc", "pvm"):
        return ROOT / "user" / name
    if name == "floattest":
        return ROOT / "user" / "floattest.c"
    if name == "mbench":
        return ROOT / "user" / "mbench.c"
    if name == "smp":
        return ROOT / "user" / "smp.c"
    raise ValueError(name)


def compile_one(toscc, arch, name):
    out_dir = WORK / arch / "tos"
    out_dir.mkdir(parents=True, exist_ok=True)
    out = out_dir / ("tu_" + name + ".tos")
    src = prepared_source(arch, name)
    if out.exists():
        out.unlink()
    rc, log = run([str(toscc), "-target", arch, "-tos", str(ROOT),
                   "-o", str(out), str(src)], timeout=180)
    if rc != 0 or not out.exists() or out.stat().st_size == 0:
        print("COMPILE FAIL %s/%s rc=%d\n%s" %
              (arch, name, rc, log[-3000:]))
        return None
    return out


@contextlib.contextmanager
def staged(files):
    """Temporarily write {relative-to-files.local: bytes}, then restore."""
    saved = []
    try:
        for rel, data in files.items():
            path = LOCAL / rel
            old = path.read_bytes() if path.exists() else None
            saved.append((path, old))
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_bytes(data)
        yield
    finally:
        for path, old in reversed(saved):
            if old is None:
                try:
                    path.unlink()
                except FileNotFoundError:
                    pass
            else:
                path.write_bytes(old)


def extract_outputs(log, commands):
    """Return {command: text} from a tostest smoke transcript."""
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


def lines_of(text):
    return [l.rstrip() for l in text.replace("\r", "").split("\n") if l.strip()]


def norm_bench_times(text):
    text = re.sub(r"^(fix16|float) \d+ ms  result",
                  r"\1 T ms  result", text, flags=re.M)
    return text


def compare_floattest(a, b, fail):
    a, b = norm_bench_times(a), norm_bench_times(b)
    if a != b:
        fail("floattest output differs:\n  clang:\n%s\n  toscc:\n%s" % (a, b))
    if "softfloat: IEEE binary32" not in a or "result 1.0000" not in a:
        fail("floattest missing expected table/result lines")


def parse_mbench(text):
    rows = {}
    for line in text.splitlines():
        m = re.match(r"^(memcpy|memset|memmove): (\d+) KiB in (\d+) ms"
                     r"(?:  (\d+) KiB/s)?$", line)
        if m:
            rows[m.group(1)] = (int(m.group(2)), int(m.group(3)))
    return rows


def compare_mbench(a, b, fail):
    la, lb = lines_of(a), lines_of(b)
    if not la or not la[0].startswith("mbench: selfcheck ok"):
        fail("mbench selfcheck line missing: %r" % a)
    if not lb or not lb[0].startswith("mbench: selfcheck ok"):
        fail("toscc mbench selfcheck line missing: %r" % b)
    if la[0] != lb[0]:
        fail("mbench selfcheck lines differ:\n  %s\n  %s" % (la[0], lb[0]))
    ra, rb = parse_mbench(a), parse_mbench(b)
    if sorted(ra) != ["memcpy", "memmove", "memset"] or \
       sorted(rb) != ["memcpy", "memmove", "memset"]:
        fail("mbench phases missing: clang=%r toscc=%r" % (ra, rb))
        return
    for tag in ("memcpy", "memset", "memmove"):
        if ra[tag][0] != rb[tag][0]:
            fail("mbench %s KiB differs: %r vs %r" %
                 (tag, ra[tag][0], rb[tag][0]))


def check_worker(text, label, fail):
    ls = lines_of(text)
    m = None
    if len(ls) == 1:
        m = re.match(r"^worker 0: cpu 0, (\d+) blocks, (\d+) calls in 50 ms$",
                     ls[0])
    if not m:
        fail("%s: unexpected worker output: %r" % (label, text))
        return
    blocks, calls = int(m.group(1)), int(m.group(2))
    if blocks <= 0 or calls != blocks + 1:
        fail("%s: inconsistent worker counts: %d blocks, %d calls" %
             (label, blocks, calls))


def coremark_behavior(text):
    keep = []
    for line in text.splitlines():
        if line.startswith(("CoreMark 1.0 - TinyOS", "2K performance run",
                            "CoreMark Size", "Iterations",
                            "Memory location", "seedcrc",
                            "[0]crclist", "[0]crcmatrix", "[0]crcstate",
                            "[0]crcfinal", "Errors detected")):
            keep.append(line)
    return keep


def compare_coremark(a, b, fail):
    ka, kb = coremark_behavior(a), coremark_behavior(b)
    if ka != kb:
        fail("coremark validation lines differ:\n  clang: %r\n  toscc: %r" %
             (ka, kb))
    want = ["seedcrc          : 0xe9f5",
            "[0]crclist       : 0xe714",
            "[0]crcmatrix     : 0x1fd7",
            "[0]crcstate      : 0x8e3a",
            "[0]crcfinal      : 0xe714"]
    for line in want:
        if line not in kb:
            fail("coremark missing %r" % line)


def parse_csc_msg(text, inp, out):
    want = "csc: %s -> %s" % (inp, out)
    if text.strip() != want:
        return "expected %r, got %r" % (want, text.strip())
    return None


def parse_rcc_msg(text):
    if not re.match(r"^rcc: \d+ text, \d+ elf, \d+ tos, \d+ labels$",
                    text.strip()):
        return "unexpected rcc output %r" % text.strip()
    return None


def expected_file(name):
    path = ROOT / "tests" / "onboard" / (name + ".expected")
    return lines_of(path.read_text(encoding="utf-8"))


def check_smoke(arch, label, rc, log, keep_log):
    if keep_log:
        (WORK / ("%s-%s.log" % (arch, label))).write_text(log, encoding="utf-8")
    bad = [m for m in BAD_MARKERS if m in log]
    if rc != 0 or "SMOKE TEST OK" not in log or bad:
        return "FAIL %s %s: rc=%d bad=%s\n%s" % (
            arch, label, rc, bad, log[-6000:])
    return None


def rir_commands():
    cmds = ["floattest", "tu_floattest", "mbench", "tu_mbench",
            "smp", "tu_smp", "smp -w 0 50", "tu_smp -w 0 50",
            "coremark 1", "tu_coremark 1"]
    scripts = [
        ("cover", "/tests/cover.c", expected_file("cover")),
        ("state", "/tests/state.c", expected_file("state")),
        ("ready", "/tests/ready.c", expected_file("ready")),
        ("small", "/script.c", SCRIPT_SMALL_EXPECTED),
    ]
    for name, src, _ in scripts:
        rir_ref = "/tests/beh_%s_ref.rir" % name
        rir_tu = "/tests/beh_%s_tu.rir" % name
        bin_ref = "/bin/beh_%s_ref" % name
        bin_tu = "/bin/beh_%s_tu" % name
        cmds += [
            "csc %s %s" % (src, rir_ref),
            "rvm %s" % rir_ref,
            "tu_rvm %s" % rir_ref,
            "tu_rcc %s %s" % (rir_ref, bin_ref),
            bin_ref,
            "tu_csc %s %s" % (src, rir_tu),
            "rvm %s" % rir_tu,
            "tu_rvm %s" % rir_tu,
            "tu_rcc %s %s" % (rir_tu, bin_tu),
            bin_tu,
        ]
    cmds += [
        "tu_csc /tests/args.c /tests/beh_args.rir",
        "tu_rvm /tests/beh_args.rir -l foo bar",
        "rvm /tests/beh_args.rir -l foo bar",
        "tu_rcc /tests/beh_args.rir /bin/beh_args",
        "beh_args -l foo bar",
    ]
    return cmds, scripts


def run_rir(arch, toscc, keep_log):
    built = {}
    for name in RIR_PROGRAMS:
        out = compile_one(toscc, arch, name)
        if out is None:
            return 1
        built[name] = out
    config = ROOT / "configs" / ("%s-rir.conf" % arch)
    if not config.exists():
        print("missing config:", config)
        return 1
    cmds, scripts = rir_commands()
    files = {("bin/tu_" + n): p.read_bytes() for n, p in built.items()}
    files["script.c"] = SCRIPT_SMALL.encode("utf-8")
    with staged(files):
        rc, log = run(["go", "run", "./cmd/tos", "build", "-config", str(config)])
        if rc != 0:
            print("FAIL image build %s rir\n%s" % (arch, log[-4000:]))
            return 1
        rc, log = run(["go", "run", "./cmd/tostest", "smoke",
                       "-target", arch, "-commands", ",".join(cmds),
                       "-commandwait-ms", "300000"], timeout=900)
    err = check_smoke(arch, "rir", rc, log, keep_log)
    if err:
        print(err)
        return 1
    outputs = extract_outputs(log, set(cmds))
    failures = []

    def fail(msg):
        failures.append(msg)

    for cmd in cmds:
        if cmd not in outputs:
            failures.append("missing output for %r" % cmd)

    compare_floattest(outputs.get("floattest", ""),
                      outputs.get("tu_floattest", ""), fail)
    compare_mbench(outputs.get("mbench", ""),
                   outputs.get("tu_mbench", ""), fail)
    if outputs.get("smp", "") != outputs.get("tu_smp", ""):
        fail("smp uniprocessor output differs:\n  clang: %r\n  toscc: %r" %
             (outputs.get("smp", ""), outputs.get("tu_smp", "")))
    check_worker(outputs.get("smp -w 0 50", ""), "clang smp", fail)
    check_worker(outputs.get("tu_smp -w 0 50", ""), "toscc smp", fail)
    compare_coremark(outputs.get("coremark 1", ""),
                     outputs.get("tu_coremark 1", ""), fail)

    for name, src, expected in scripts:
        rir_ref = "/tests/beh_%s_ref.rir" % name
        rir_tu = "/tests/beh_%s_tu.rir" % name
        bin_ref = "/bin/beh_%s_ref" % name
        bin_tu = "/bin/beh_%s_tu" % name
        c_ref = "csc %s %s" % (src, rir_ref)
        c_tu = "tu_csc %s %s" % (src, rir_tu)
        msg = parse_csc_msg(outputs.get(c_ref, ""), src, rir_ref)
        if msg:
            fail("clang %s: %s" % (c_ref, msg))
        msg = parse_csc_msg(outputs.get(c_tu, ""), src, rir_tu)
        if msg:
            fail("toscc %s: %s" % (c_tu, msg))
        for key, label in (("rvm " + rir_ref, "clang rvm on clang rir"),
                           ("tu_rvm " + rir_ref, "toscc rvm on clang rir"),
                           ("rvm " + rir_tu, "clang rvm on toscc rir"),
                           ("tu_rvm " + rir_tu, "toscc rvm on toscc rir")):
            got = lines_of(outputs.get(key, ""))
            if got != expected:
                fail("%s/%s %s:\n got: %r\nwant: %r" %
                     (arch, name, label, got, expected))
        for key, label in (("tu_rcc %s %s" % (rir_ref, bin_ref),
                            "toscc rcc on clang rir"),
                           ("tu_rcc %s %s" % (rir_tu, bin_tu),
                            "toscc rcc on toscc rir")):
            msg = parse_rcc_msg(outputs.get(key, ""))
            if msg:
                fail("%s/%s %s: %s" % (arch, name, label, msg))
        for key, label in ((bin_ref, "native from clang rir"),
                           (bin_tu, "native from toscc rir")):
            got = lines_of(outputs.get(key, ""))
            if got != expected:
                fail("%s/%s %s:\n got: %r\nwant: %r" %
                     (arch, name, label, got, expected))

    for key, label in (
        ("tu_rvm /tests/beh_args.rir -l foo bar", "toscc rvm args"),
        ("rvm /tests/beh_args.rir -l foo bar", "clang rvm args"),
        ("beh_args -l foo bar", "native rcc args"),
    ):
        got = lines_of(outputs.get(key, ""))
        if got != ARGS_EXPECTED:
            fail("%s arg script %s:\n got: %r\nwant: %r" %
                 (arch, label, got, ARGS_EXPECTED))

    if failures:
        print("FAIL %s behavior rir phase:" % arch)
        for f in failures:
            print("  " + f)
        return 1
    print("PASS: %s csc/rvm/rcc chains (cover, state, ready, small, args)" %
          arch)
    print("PASS: %s coremark, floattest, mbench, smp" % arch)
    return 0


def run_scripting(arch, toscc, keep_log):
    built = {}
    for name in SCRIPT_PROGRAMS:
        out = compile_one(toscc, arch, name)
        if out is None:
            return 1
        built[name] = out
    WORK.mkdir(parents=True, exist_ok=True)
    config = WORK / ("%s-scripting.conf" % arch)
    config.write_text("[build]\ntarget = %s\n[features]\n"
                      "scripting = true\nrir = false\n" % arch,
                      encoding="utf-8")
    cmds = [
        "csa /script.c /beh_sref.amx",
        "pvm /beh_sref.amx",
        "tu_csa /script.c /beh_stu.amx",
        "pvm /beh_stu.amx",
        "tu_pvm /beh_sref.amx",
        "tu_pvm /beh_stu.amx",
    ]
    files = {("bin/tu_" + n): p.read_bytes() for n, p in built.items()}
    files["script.c"] = SCRIPT_SMALL.encode("utf-8")
    with staged(files):
        rc, log = run(["go", "run", "./cmd/tos", "build", "-config", str(config)])
        if rc != 0:
            print("FAIL image build %s scripting\n%s" % (arch, log[-4000:]))
            return 1
        rc, log = run(["go", "run", "./cmd/tostest", "smoke",
                       "-target", arch, "-commands", ",".join(cmds),
                       "-commandwait-ms", "60000"], timeout=600)
    err = check_smoke(arch, "scripting", rc, log, keep_log)
    if err:
        print(err)
        return 1
    outputs = extract_outputs(log, set(cmds))
    failures = []
    for msg_cmd, inp, out in (
        ("csa /script.c /beh_sref.amx", "/script.c", "/beh_sref.amx"),
        ("tu_csa /script.c /beh_stu.amx", "/script.c", "/beh_stu.amx"),
    ):
        got = outputs.get(msg_cmd, "").strip()
        want = "csa: %s -> %s" % (inp, out)
        if got != want:
            failures.append("%s: expected %r got %r" % (msg_cmd, want, got))
    for key in ("pvm /beh_sref.amx", "pvm /beh_stu.amx",
                "tu_pvm /beh_sref.amx", "tu_pvm /beh_stu.amx"):
        got = lines_of(outputs.get(key, ""))
        if got != SCRIPT_SMALL_EXPECTED:
            failures.append("%s:\n got: %r\nwant: %r" %
                            (key, got, SCRIPT_SMALL_EXPECTED))
    if failures:
        print("FAIL %s behavior csa/pvm phase:" % arch)
        for f in failures:
            print("  " + f)
        return 1
    print("PASS: %s csa/pvm chains (clang/toscc x amx producers)" % arch)
    return 0


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--arch", choices=("all", "rv32", "arm"), default="all")
    ap.add_argument("--keep-log", action="store_true")
    args = ap.parse_args()
    toscc = build_toscc()
    rc = 0
    arches = ("rv32", "arm") if args.arch == "all" else (args.arch,)
    for arch in arches:
        # The private source copies are rebuilt from current tree sources
        # each invocation so edits are never hidden by a stale copy.
        src = WORK / arch / "src"
        if src.exists():
            shutil.rmtree(src)
        rc |= run_rir(arch, toscc, args.keep_log)
        rc |= run_scripting(arch, toscc, args.keep_log)
    if rc == 0:
        print("ALL TESTS PASS: toscc user program behavior")
    return 1 if rc else 0


if __name__ == "__main__":
    sys.exit(main())
