# TinyOS browser demo

A static, client-side demo of TinyOS running on an emulated ESP32-C3
(RV32IMC).  The emulator core (`RV32EMU-C`) is compiled to WebAssembly and
runs in a Web Worker; the whole page is an 80x24 terminal (no separate input
box) with an ANSI CSI parser (cursor positioning, erase, cursor visibility)
and direct PuTTY-style keyboard capture.  On touch devices an invisible
textarea receives focus from the tap gesture so the OS soft keyboard can be
summoned; its input/composition/beforeinput events are forwarded to the UART.
Browsers cannot open a soft keyboard without a user gesture, so it never pops
up on page load.  The terminal font scales from 16px to
20px to fill the available width (the sidebar stacks below the terminal under
1100px so the 80-column grid stays readable).  The quick buttons include
full-screen `edit` on `/tests/cover.c` and `/demo.txt` (`Ctrl+S` saves,
`Ctrl+X` exits; press `Ctrl+X` twice if the buffer is modified).

## What it runs

- `build/kernel-esp32c3-generic.elf` (the real TinyOS ESP32-C3 kernel)
- `build/tinyos-ramdisk-esp32c3-generic.bin` (the littlefs image)

No TinyOS source was ported to WebAssembly: the real C3 kernel executes
inside the emulator, including U-mode, PMP, the ELF loader, littlefs, the
shell and the on-target tools (`csc` / `rvm` / `rcc`).

Not modelled: WiFi/BLE, real SPI flash timing and physical pins.  File writes
live in the emulated flash for the current page session; the "reset
filesystem" button restores the pristine ramdisk.

## Build locally

Requirements:

- Go (to build the C3 kernel/ramdisk with `cmd/tos`)
- clang 23+ with `wasm32-wasip1` target and a wasi-libc sysroot

On MSYS2/ucrt64:

```sh
pacman -S mingw-w64-ucrt-x86_64-wasi-libc mingw-w64-ucrt-x86_64-wasi-compiler-rt
python web/build.py
python -m http.server 8765 --directory web/site
# open http://127.0.0.1:8765/
```

Using a wasi-sdk checkout instead:

```sh
WASI_SDK=/path/to/wasi-sdk python web/build.py
```

`web/build.py` builds the `esp32c3-generic` target, copies the ELF and ramdisk
to `web/site/assets/`, and compiles `web/site/assets/emu.wasm` (about 100 KB).
Generated assets are ignored by git; only source and the static page are
committed.

## Files

```
web/
  build.py           build C3 images + emu.wasm + stage assets
  emu/               vendored RV32EMU-C core + WASI wrapper (web_emu.c)
  site/
    index.html       page shell
    style.css        layout and terminal styling
    app.js          80x24 terminal emulator, keyboard/CSI, quick commands
    worker.js        WASM loader, WASI imports, run loop, UART I/O
    assets/          generated at build time (ignored)
```

## Deployment

`.github/workflows/pages.yml` builds the demo on pushes to `main` (and manual
dispatches) and deploys the static `web/site` artifact to GitHub Pages.

Expected URL for this repository: <https://yafengabc.github.io/TinyOS/>.

One-time repository setting: **Settings → Pages → Build and deployment →
Source: GitHub Actions** (the workflow needs `pages: write` and
`id-token: write`, both declared in the workflow).
