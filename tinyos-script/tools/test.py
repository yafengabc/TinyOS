#!/usr/bin/env python3
"""Build csc + rvm + rcc on the host and run the golden tests."""

import os
import subprocess
import sys
from pathlib import Path

from check_tos import check

ROOT = Path(__file__).resolve().parents[1]
USER = ROOT.parent / "user"
BUILD = ROOT / "build"
CC = os.environ.get("CC", "gcc")
EXE = ".exe" if os.name == "nt" else ""


def compile_one(src: Path, out: Path, extra=()) -> None:
    subprocess.check_call([
        CC, "-std=gnu11", "-O2", "-I", str(ROOT / "include"),
        "-I", str(USER), *extra, str(src), "-o", str(out),
    ])


def run(cmd) -> subprocess.CompletedProcess:
    return subprocess.run(cmd, stdout=subprocess.PIPE, stderr=subprocess.STDOUT,
                          text=True, errors="replace")


def main() -> int:
    BUILD.mkdir(exist_ok=True)
    csc = BUILD / ("csc" + EXE)
    rvm = BUILD / ("rvm" + EXE)
    print("building csc ...")
    compile_one(USER / "csc" / "csc.c", csc)
    print("building rvm ...")
    compile_one(USER / "rvm" / "rvm.c", rvm)
    print("building rcc (C native backend) ...")
    rcc = BUILD / ("rcc" + EXE)
    compile_one(USER / "rcc" / "rcc.c", rcc, ["-DRCC_ARCH_RV32"])

    cases = [
        ("bloop3", ["1783293664"]),
        ("sieve3", ["25"]),
        ("fib24", ["46368"]),
        ("sa3", ["q=6", "p3=16", "gs=15", "f=3.14", "f0=3", "result=4"]),
        ("many20", ["result=210"]),
        ("flow", ["26", "3", "4", "result=26"]),
        ("flow2", ["5", "30", "9", "result=44"]),
        ("switch", ["105", "2", "3", "result=105"]),
        ("fold", ["14", "3", "result=17"]),
        ("mod", ["2", "2", "2", "2", "result=6"]),
        ("loopbound", ["loopbound=1", "nested=3", "whilebound=1"]),
        ("str", ["Hi", "65", "hello", "from-fn", "4", "world!", "xorld!", "lit", "loc=loX", "g=Xy", "0", "-42", "name=Xy", "n=5", "result=5"]),
        ("ops", ["1", "0", "111", "222", "333", "555", "444", "result=3"]),
        ("floatfold", ["3.0", "1.5", "1.75", "result=0"]),
        ("copy", ["10", "7", "result=99"]),
        ("nest", ["3", "4", "5", "7", "11", "12", "62", "result=21"]),
        ("sret", ["3", "4", "13", "14", "23", "24", "7", "8", "result=17"]),
        ("native", ["6765", "result=55"]),
        ("fmt", ["3.14", "1.25", "0.50", "2.00", "result=0"]),
        ("arith", ["-3", "-2", "17", "9", "20", "14", "-14", "result=0"]),
        ("cmp2", ["1", "0", "7", "result=0"]),
        ("loops2", ["8", "4", "10", "13", "result=0"]),
        ("switch2", ["23", "99", "result=99"]),
        ("funcs", ["36", "720", "30", "37", "result=8"]),
        ("struct3", ["1", "4", "3", "7", "result=7"]),
        ("strings2", ["ab", "hello", "-1", "abcZ", "42", "-7", "result=0"]),
        ("float3", ["-0.75", "3.75", "-3.375", "-0.6667", "-1.5", "-1.25", "result=0"]),
        ("arrays2", ["30", "4", "13", "result=16"]),
        ("globals2", ["6", "7", "15", "ok", "result=7"]),
        ("bigarray", ["3", "result=0"]),
        ("spill", ["66", "395", "result=0"]),
        ("spillover", ["435", "result=0"]),
        ("divzero", ["-2147483648", "0", "0", "0"]),
        ("bom", ["42"]),
        ("deep", ["325", "result=55"]),
        ("deep40", ["820", "result=55"]),
        ("mixed", ["n=7", "2.0", "ok", "result=4"]),
        ("many25", ["120", "result=0"]),
        ("many32", ["496", "result=0"]),
        ("bigswitch", ["1836", "117", "result=0"]),
        ("bigbody", ["7432", "15", "result=0"]),
        ("mixbig", ["25", "97", "mixbig", "12", "134", "result=34"]),
        # These four used to be native-only because the interpreter stopped at
        # 256 instructions.  rvm now pages the image in, so it runs them too.
        ("bigcode", ["12829"]),          # 31 functions, ~6 KiB source
        ("many100", ["20009"]),          # 111 functions: the UFCS shape
        ("yield1", ["0"]),               # the cooperative-scheduling native
        ("bigir", ["1325"]),             # ~1.4k IR, board-compilable
        ("hugeir", ["1536"]),            # ~3k IR: 12 pages, 2-slot board cache

    ]

    failed = 0
    for name, needles in cases:
        src = ROOT / "tests" / (name + ".c")
        image = BUILD / name          # deliberately no extension
        if image.exists():
            image.unlink()
        r = run([str(csc), str(src), str(image)])
        if r.returncode != 0:
            print(f"FAIL {name}: csc\n{r.stdout}")
            failed += 1
            continue
        magic = image.read_bytes()[:4] if image.exists() else b""
        if magic != b"RIR8":
            print(f"FAIL {name}: output is not RIR8")
            failed += 1
            continue
        # Direct execution prints the program's own output only: no summary or
        # miss counters.  `-s` must append the summary on top of exactly the
        # same output; return-value needles (e.g. fib24) live there.
        r = run([str(rvm), str(image)])
        extra = [t for t in ("result=", " exec_ms=", "page_miss=", "chunk_miss=")
                 if t in r.stdout]
        if r.returncode != 0 or extra:
            print(f"FAIL {name}: rvm direct rc={r.returncode} "
                  f"extra={extra}\n{r.stdout}")
            failed += 1
            continue
        rs = run([str(rvm), "-s", str(image)])
        tail = rs.stdout[len(r.stdout):]
        missing = [n for n in needles if n not in rs.stdout]
        if (rs.returncode != 0 or not rs.stdout.startswith(r.stdout) or
                not tail.startswith("result=") or " exec_ms=" not in tail):
            print(f"FAIL {name}: rvm -s rc={rs.returncode} "
                  f"missing={missing}\n{rs.stdout}")
            failed += 1
            continue
        if missing:
            print(f"FAIL {name}: rvm -s missing={missing}\n{rs.stdout}")
            failed += 1
            continue
        print(f"PASS {name} (RIR8+rvm)")
        tos = BUILD / (name + ".tos")
        if tos.exists():
            tos.unlink()
        r = run([str(rcc), str(image), str(tos)])
        errors = check(tos, "rv32") if tos.exists() else ["no output"]
        if r.returncode != 0 or errors:
            print(f"FAIL {name}: rcc rc={r.returncode} {errors}\n{r.stdout}")
            failed += 1
        else:
            print(f"PASS {name} (+native, ELF OK)")

    for name in ("args", "args2"):
        src = ROOT / "tests" / (name + ".c")
        image = BUILD / name
        if image.exists():
            image.unlink()
        r = run([str(csc), str(src), str(image)])
        if r.returncode != 0 or not image.exists():
            print(f"FAIL {name}: csc\n{r.stdout}")
            failed += 1
            continue
        r = run([str(rvm), str(image), "-l", "foo"])
        want = ["arg=-l", "arg=foo", "argc=3", "LONG"]
        missing = [n for n in want if n not in r.stdout]
        extra = [t for t in ("result=", " exec_ms=", "page_miss=")
                 if t in r.stdout]
        if r.returncode != 0 or missing or extra:
            print(f"FAIL {name}: rvm args rc={r.returncode} missing={missing} "
                  f"extra={extra}\n{r.stdout}")
            failed += 1
            continue
        rs = run([str(rvm), "-s", str(image), "-l"])
        if (rs.returncode != 0 or "argc=2" not in rs.stdout or
                "result=0" not in rs.stdout):
            print(f"FAIL {name}: rvm -s args\n{rs.stdout}")
            failed += 1
            continue
        print(f"PASS {name} (RIR8+rvm args)")
        tos = BUILD / (name + ".tos")
        if tos.exists():
            tos.unlink()
        r = run([str(rcc), str(image), str(tos)])
        errors = check(tos, "rv32") if tos.exists() else ["no output"]
        if r.returncode != 0 or errors:
            print(f"FAIL {name}: rcc rc={r.returncode} {errors}\n{r.stdout}")
            failed += 1
        else:
            print(f"PASS {name} (+native, ELF OK)")

    # RIR8+ ALU opcodes (69..83) and RIR8 v2 (full-C byte memory model).
    # csc does not emit RIR8+ or v2 images, so keep fixed fixtures: rvm supplies
    # the golden output and all three rcc backends must compile them.
    rir_fixtures = [
        ("rir8plus", "RIR8+ ALU golden"),
        ("rir8v2", "RIR8 v2 full-C golden"),
        ("rir8v2mem", "RIR8 v2 memory golden"),
    ]
    for name, label in rir_fixtures:
        image = BUILD / name
        image.write_bytes((ROOT / "tests" / (name + ".rir")).read_bytes())
        want_out = (ROOT / "tests" / (name + ".expected")).read_text(encoding="utf-8")
        r = run([str(rvm), str(image)])
        got_out = r.stdout.replace("\r\n", "\n")
        if r.returncode != 0 or got_out.strip() != want_out.strip():
            print(f"FAIL {name}: rvm rc={r.returncode}\n{r.stdout}")
            failed += 1
        else:
            print(f"PASS {name} ({label})")
        tos = BUILD / (name + ".tos")
        if tos.exists():
            tos.unlink()
        r = run([str(rcc), str(image), str(tos)])
        errors = check(tos, "rv32") if tos.exists() else ["no output"]
        if r.returncode != 0 or errors:
            print(f"FAIL {name}: rcc rc={r.returncode} {errors}\n{r.stdout}")
            failed += 1
        else:
            print(f"PASS {name} (+native, ELF OK)")

    # Compile every image through the ARM backends too: build + ARM ELF
    # validation only, because the host harness does not execute ARM code.
    arm_names = ([name for name, _ in cases] + ["args", "args2"] +
                 [name for name, _ in rir_fixtures])
    for tag, flag in (("thumb2", "-DRCC_ARCH_THUMB2"),
                      ("thumb1", "-DRCC_ARCH_THUMB1")):
        print(f"building rcc ({tag}) ...")
        arm_rcc = BUILD / ("rcc-" + tag + EXE)
        compile_one(USER / "rcc" / "rcc.c", arm_rcc, [flag])
        bad = 0
        for name in arm_names:
            tos = BUILD / (tag + "-" + name + ".tos")
            if tos.exists():
                tos.unlink()
            r = run([str(arm_rcc), str(BUILD / name), str(tos)])
            errors = check(tos, "arm") if tos.exists() else ["no output"]
            if r.returncode != 0 or errors:
                print(f"FAIL {tag}/{name}: rcc rc={r.returncode} "
                      f"{errors}\n{r.stdout}")
                failed += 1
                bad += 1
        if not bad:
            print(f"PASS {tag} ARM ELF check ({len(arm_names)} images)")

    print("ALL TESTS PASS" if failed == 0 else f"{failed} TEST(S) FAILED")
    return 0 if failed == 0 else 1


if __name__ == "__main__":
    sys.exit(main())
