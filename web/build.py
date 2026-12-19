#!/usr/bin/env python3
"""Build the static TinyOS browser demo.

Usage:
    python web/build.py            # build C3 kernel + ramdisk + emu.wasm
    python web/build.py --skip-tos # only compile the WASM emulator

Outputs go to web/site/assets/ and are intentionally not committed; the
GitHub Pages workflow runs this script before uploading web/site.

The WASM target is wasm32-wasip1 (WASI reactor).  It needs clang and a
wasi-libc sysroot; set WASI_SDK to a wasi-sdk directory, or install
MSYS2's mingw-w64-ucrt-x86_64-wasi-libc (clang is already in ucrt64).
"""
import argparse
import os
import shutil
import subprocess
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
EMU_DIR = ROOT / "web" / "emu"
OUT_DIR = ROOT / "web" / "site" / "assets"

SOURCES = [
    "block.c",
    "cpu.c",
    "mem.c",
    "perip.c",
    "c3more.c",
    "cache.c",
    "rom.c",
    "rom_service.c",
    "systimer.c",
    "elf.c",
    "web_emu.c",
]


def find_clang():
    sdk = os.environ.get("WASI_SDK")
    if sdk:
        for name in ("clang", "clang.exe"):
            p = Path(sdk) / "bin" / name
            if p.exists():
                return str(p)
    env = os.environ.get("CLANG")
    if env:
        return env
    exe = "clang.exe" if os.name == "nt" else "clang"
    found = shutil.which(exe) or shutil.which("clang")
    if found:
        return found
    if os.name == "nt":
        for p in (r"C:\msys64\ucrt64\bin\clang.exe",
                  r"C:\msys64\clang64\bin\clang.exe"):
            if Path(p).exists():
                return p
    raise SystemExit("clang not found; set CLANG or install clang")


def find_sysroot():
    env = os.environ.get("WASI_SYSROOT")
    if env:
        return env
    sdk = os.environ.get("WASI_SDK")
    if sdk:
        p = Path(sdk) / "share" / "wasi-sysroot"
        if p.is_dir():
            return str(p)
    candidates = [
        Path(r"C:\msys64\ucrt64\share\wasi-sysroot"),
        Path("/usr/share/wasi-sysroot"),
        Path("/usr/local/share/wasi-sysroot"),
    ]
    for p in candidates:
        if p.is_dir():
            return str(p)
    raise SystemExit(
        "wasi-libc sysroot not found; set WASI_SYSROOT or WASI_SDK "
        "(on MSYS2: pacman -S mingw-w64-ucrt-x86_64-wasi-libc)"
    )


def run(cmd, cwd=None):
    print("+", " ".join(str(x) for x in cmd), flush=True)
    subprocess.run(cmd, cwd=cwd, check=True)


def build_tinyos():
    run(["go", "run", "./cmd/tos", "build", "-target", "esp32c3-generic"],
        cwd=str(ROOT))


def build_wasm():
    OUT_DIR.mkdir(parents=True, exist_ok=True)
    clang = find_clang()
    sysroot = find_sysroot()
    out = OUT_DIR / "emu.wasm"
    cmd = [
        clang,
        "--target=wasm32-wasip1",
        f"--sysroot={sysroot}",
        "-mexec-model=reactor",
        "-O3",
        "-ffunction-sections",
        "-fdata-sections",
        "-Wl,--gc-sections",
        "-Wl,--strip-all",
        "-Wl,--no-entry",
        f"-I{EMU_DIR}",
        "-o", str(out),
    ] + [str(EMU_DIR / s) for s in SOURCES]
    run(cmd)
    print(f"built {out.relative_to(ROOT)} ({out.stat().st_size:,} bytes)")


def stage_assets():
    OUT_DIR.mkdir(parents=True, exist_ok=True)
    pairs = [
        (ROOT / "build" / "kernel-esp32c3-generic.elf", OUT_DIR / "kernel.elf"),
        (ROOT / "build" / "tinyos-ramdisk-esp32c3-generic.bin",
         OUT_DIR / "ramdisk.bin"),
    ]
    for src, dst in pairs:
        if not src.exists():
            raise SystemExit(f"missing {src}; build the esp32c3-generic target first")
        shutil.copyfile(src, dst)
        print(f"staged {dst.relative_to(ROOT)} ({dst.stat().st_size:,} bytes)")


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--skip-tos", action="store_true",
                    help="do not run `go run ./cmd/tos build -target esp32c3-generic`")
    args = ap.parse_args()
    if not args.skip_tos:
        build_tinyos()
    stage_assets()
    build_wasm()
    total = sum(p.stat().st_size for p in OUT_DIR.iterdir() if p.is_file())
    print(f"assets total: {total:,} bytes (before HTTP compression)")


if __name__ == "__main__":
    main()
