# TinyOS

[![Build flashable images](https://github.com/yafengabc/TinyOS/actions/workflows/images.yml/badge.svg)](https://github.com/yafengabc/TinyOS/actions/workflows/images.yml)
[![Latest release](https://img.shields.io/github/v/release/yafengabc/TinyOS)](https://github.com/yafengabc/TinyOS/releases)
[![Online demo](https://img.shields.io/badge/demo-browser-74d99f)](https://yafengabc.github.io/TinyOS/)

**English** | [中文](README.zh-CN.md)

**TinyOS is a from-scratch embedded operating system for resource-constrained MCUs, built with resource footprint as its first design goal.**
From the scheduler, task control blocks and memory allocator down to the synchronisation primitives, every layer trades features for a lower static RAM, flash and stack-peak footprint — at a cost that is measured rather than guessed.

The kernel is written in **C and assembly**. One kernel plus one user-space tree covers **18 build targets**, from a 264 KiB Cortex-M0+ up to QEMU and a PC. Programs run in **user mode** (x86 ring 3 / RISC-V U-mode / ARM Thread+PSP); each process gets its own **data window** and each thread its own **stack window**, so a crash takes down only itself.

It is not a Linux clone. It is a complete system you can actually read: scheduler, MMU-less memory protection, filesystem, shell, drivers, and a build/test toolchain written in Go — small enough to read end to end.

> [!NOTE]
> The design priority is **resources > performance > features**. Every concession made to save resources is written down in [`docs/DESIGN-TRADEOFFS.md`](docs/DESIGN-TRADEOFFS.md), together with its cost and the condition that triggers it. If you need hard real-time or POSIX compatibility, read the evaluation section of [`docs/FAQ.md`](docs/FAQ.md) first.

## Core strengths

### Resources first — every claim has a measurement

| Capability | What it buys | What it costs |
|---|---|---|
| **Static TCBs** | `threads[]` / `procs[]` are fixed-length `.bss` arrays and windows are cut from a static bitmap at 4 KiB — **zero heap allocation at runtime, so no TCB fragmentation** | Capacity is a compile-time bound; when it is full, `exec` fails explicitly instead of degrading silently |
| **A single kernel stack** | One per core; a task's state *is* `thread_t.saved`. This removes a per-task kernel stack (8 tasks × 4 KiB = 32 KiB, i.e. 12% of RP2040's RAM) | Overflow is a **system-wide** failure, not a per-task one — which is why the sentinel is checked in the tick |
| **Streaming load straight into the window** | `exec` reads a 28-byte envelope, then stream-decompresses **directly into `win_base`** without ever touching the kernel heap. C3 heap 56 → 15 KiB, task area 240 → **320 KiB** | The image format is the only one there is (ELF32 PIE + LZ4TOS); there is no compatibility branch |
| **Compile-time trimming** | A module that is not enabled disappears **together with its static buffers**: `TOS_DISPLAY` saves 608 B RAM + 1,220 B flash, `panel` 960 B + 1,544 B, the ktask pool 1,024 B | Trimming happens at build time; turning something on temporarily means rebuilding the image |
| **Kernel `-Os` / `-Oz` chosen per target by measurement** | On M33, `-O2` makes pipe 54% faster but costs +39% text; on RV32, `-O2` buys **nothing** and pipe is 15.8% *slower* — so it is not used | M33 gives up 54% of pipe throughput to keep 30% of its flash |

### Isolation: real boundaries without an MMU

| Port | Mechanism | Data-window granularity | Stack area |
|---|---|---|---|
| ESP32-C3 (RV32IMC) | **PMP TOR**, 5 entries + 1 trap vector | 4 KiB | 16 KiB initial |
| RP2350 Hazard3 | **PMP NAPOT** | 4 KiB | 16 KiB initial |
| RP2350 Cortex-M33 | **PMSAv8 MPU** | 4 KiB | 16 KiB initial |
| RP2040 Cortex-M0+ | Software stack sentinel (no MPU) | 4 KiB | 16 KiB initial |
| x86 / QEMU virt / mps2 | Privilege levels, no paging | 64 KiB | No stack area (legacy path) |

No page tables, no TLB, no address-translation cost in kernel mode. The 4 KiB granularity means a small tool's data window is only a few KiB (image plus declared heap); its stack comes from the **stack area** at the top of the user region.
The C3 task area is **320 KiB**, of which **300 KiB / 75 4-KiB grains** are available for data windows (the 16 KiB stack area and a 4 KiB hole are carved off the top).

> [!WARNING]
> **M0+ and x86 have no real memory isolation** — M0+ has only a stack sentinel, x86 only privilege levels, so a malicious program can read and write kernel memory. TinyOS isolation protects a program *from corrupting itself*, **not** the kernel *from a program*. This is a deliberate trade-off; do not rely on it as a security boundary.

### Lightweight SMP: a single-core image does not pay a byte for it

SMP is a separate target (`*-smp`, `cpus = 2`): a run queue per core, IPI wakeups, a flash-park handshake (so two cores never deadlock on XIP flash), and per-core SCB/MPU state. `cpus[]` is sized by `TOS_MAX_CPUS`, so a single-core board allocates exactly one entry.

`smpbench` measured: RP2040 **2.04×**, RP2350 M33 **1.96×**, RP2350 Hazard3 **2.00×**.

> [!WARNING]
> Flashing a single-core image by mistake only shows `smp: 1 CPU(s)`, which looks like "the second core never came up". `*-smp` is a distinct target, not a switch on the single-core image.

### Observability: footprint and latency are both quantifiable

```sh
tos> free               # kernel / tasks / heap(used,peak) / unused
tos> cat /proc/stack    # per-core kernel-stack high-water mark — the only basis for sizing kstack
tos> cat /proc/lfs      # littlefs stats + bounce counter (was the unaligned fallback ever taken?)
tos> ps                 # wink data window / stk+sz stack window / cpu time column / %CPU
```

Plus `mbench` / `fsbench` / `piperace` (self-timed on the board, with a selfcheck) and `scripts/esp-c3/bench.py` (host side, median of 5).
**Every release image ships a `build-config.txt`** recording heap / max_procs / kstack / opt / features **and which layer each value came from** — "this passed acceptance" cannot be carried over to a different configuration.

### No SDK: a board is a directory

All 18 targets are built by the same `clang` + `ld.lld`. There is **no pico-sdk, no ESP-IDF, no vendor build system**. The boot2 stub, ROM call tables, pad registers and the pico-sdk-shaped facade that TinyUSB expects are all vendored under `third_party/` and `board/`.

The only prebuilt binaries in the tree are the 252-byte RP2040 boot2 and the optional ESP32-C3 WiFi blob.

### A C compiler inside the tree

`toscc` (the `goc32/` tree) turns a single C file into **exactly the same LZ4TOS blob** that `tos build` puts into littlefs — window hint, stack/heap ask and LZ4 block included. It brings its own assembler and linker (`internal/as`, `internal/ld`), with **no libLLVM, no cgo and no external toolchain**, and supports RV32IMC / Thumb-1 / ARMv7-M / ARMv8-M.

clang still produces smaller code, so **release images are built with clang**; `toscc` is the ten-second iteration loop.

## Measured resource usage

Units: bytes. `.text` / `.rodata` live in XIP flash and **do not occupy SRAM**.

| Target | CPU | Cores | `.text` | `.bss` | SRAM total | Task area | Data-window grains |
|---|---|---:|---:|---:|---:|---:|---:|
| `esp32c3-generic` | RV32IMC | 1 | 59,704 | 47,344 | **48,816** | **320 KiB** | 75 |
| `rpi-pico` | Cortex-M0+ | 1 | 128,272 | 49,408 | **51,464** | **192 KiB** | 43 |
| `rpi-pico2-smp` | Cortex-M33 | 2 | 97,196 | 116,752 | **118,500** | **384 KiB** | 91 |
| `atk-dnr2350am-rv32-smp` | Hazard3 | 2 | 106,424 | 93,664 | **98,544** | **400 KiB** | 95 |

> Data-window grains = (task area − 16 KiB initial stack area − 4 KiB hole) / 4 KiB.
> **The task area is not the data-window capacity**; the number drops as the stack area grows in 16 KiB steps.

On the C3 board, `free` reports `kernel 48816 / tasks 327680 / heap 15360 (peak 784) / unused 2144`, and `/proc/stack` shows **1.7 KiB of 8 KiB**.

Full breakdown, how heap and kernel stack are sized, and the trimming table: [`docs/RESOURCE-BUDGET.md`](docs/RESOURCE-BUDGET.md).

## Supported hardware

| Target | CPU | Board | RAM | Flash | Status |
|---|---|---|---|---|---|
| `rpi-pico`, `rpi-pico-smp` | 2× Cortex-M0+ | Raspberry Pi Pico | 264 KiB | 2 MiB | Hardware |
| `rpi-pico2`, `rpi-pico2-smp` | 2× Cortex-M33 | Raspberry Pi Pico 2 | 520 KiB | 8 MiB | Hardware, **RP2350 gate** |
| `rpi-pico2-rv32`, `-rv32-smp` | 2× Hazard3 | Pico 2, the other ISA | 520 KiB | 8 MiB | Hardware, **RP2350 gate** |
| `atk-dnr2350am`, `-smp` | 2× Cortex-M33 | ATK-DNRP2350AM | 520 KiB | 4 MiB | Reference board |
| `atk-dnr2350am-rv32`, `-rv32-smp` | 2× Hazard3 | ATK, the other ISA | 520 KiB | 4 MiB | Reference board |
| `esp32c3-generic` | RV32IMC | ESP32-C3 devkit | 400 KiB | 4 MiB | Hardware |
| `rv32`, `rv32smp`, `rv32nc` | RV32IMC(+A) | QEMU virt | 256 KiB heap | — | CI smoke + soak |
| `arm` | Cortex-M3 | QEMU mps2-an385 | — | — | CI smoke |
| `x86` | i386 | PC / QEMU | — | disk image | Local only (see OPEN-ITEMS) |

`*smp` targets run two cores; the single-core target on the same board is the baseline for telling an "SMP-specific bug" from an ordinary one.

## Quick start

**Requirements: Go 1.21+ (what `go.mod` declares; CI builds with `stable`), `clang` and `ld.lld` on `PATH` — nothing else.** There is no SDK to install.

```sh
# Build any target
go run ./cmd/tos build -target atk-dnr2350am        # -> build/tinyos-atk-dnr2350am.uf2
go run ./cmd/tos build -target esp32c3-generic      # -> .bin + -full.bin
go run ./cmd/tos build all                          # all 18 targets

# RP2040 / RP2350: hold BOOTSEL, plug in USB, copy the .uf2 onto the drive
cp build/tinyos-atk-dnr2350am.uf2 /media/$USER/RP2350/

# ESP32-C3: one shot (kernel and filesystem in the same file)
python scripts/esp-c3/flash.py --full -p /dev/ttyACM0

# QEMU: boot and drive the shell
go run ./cmd/tostest smoke -target rv32
```

> [!WARNING]
> **`-target` defaults to x86.** Without it you only get `tinyos.img`; `build/esp32c3.bin` is not rebuilt. Flashing a stale image **fails silently** (no `[clk]` line, TIMG dividers running wild).

The shell you land in is `sh`. Try `ls`, `cat readme.txt`, `ps`, `free`, `echo hi > /f`, `cat /f | wc`, `deep 3`, `prot stack`.

### Fast loop (no re-flash)

A program is just a file in littlefs, so a one-line change does not need a new 300 KiB filesystem image:

```sh
toscc user/foo.c -target rp2350 -o build/foo.tos   # C -> LZ4TOS blob
tosput COM14 build/foo.tos /bin/foo                # base64 + CRC32 over the console
tos> foo
```

`tosput` speaks the same line protocol as the on-board `xfer put` (raw mode, stop-and-wait, CRC32 over what actually reached flash), so it works on any board with a console — the only kernel dependency is `ttyraw()`. The protocol, and why stop-and-wait is mandatory, is in [`docs/FILE-TRANSFER.md`](docs/FILE-TRANSFER.md).

### Desktop loop: tosstudio + csc / rvm / rcc

[tosstudio](https://github.com/yafengabc/tosstudio) is a Windows editor for the same loop: connect to the console, open a `.c` file in littlefs, **F5** runs the on-board `csc`, **F6** interprets it with `rvm`, **F7** compiles it to native code with `rcc` and runs it. **Save**/**Get** go through `xfer put/get`, so files move both ways without a re-flash.

A `rir` image already carries `csc` / `rvm` / `rcc` and `xfer`; no host compiler is needed.

## Where to start

| You are | Start here |
|---|---|
| **A user** (driving a board, using the shell, writing programs) | [`docs/SHELL-GUIDE.md`](docs/SHELL-GUIDE.md) → [`docs/GUIDE.zh-CN.md`](docs/GUIDE.zh-CN.md) |
| **A porter** (bringing TinyOS to a new board) | [`docs/PLATFORM-CONTRACT.md`](docs/PLATFORM-CONTRACT.md) → [`docs/PLATFORM-DESIGN.md`](docs/PLATFORM-DESIGN.md) |
| **A kernel contributor** (scheduler, memory, locking) | [`docs/CONCURRENCY.md`](docs/CONCURRENCY.md) → [`docs/PROC-THREAD-MODEL.md`](docs/PROC-THREAD-MODEL.md) |
| **Evaluating it** (should we use this?) | [`docs/DESIGN-TRADEOFFS.md`](docs/DESIGN-TRADEOFFS.md) → [`docs/RESOURCE-BUDGET.md`](docs/RESOURCE-BUDGET.md) |

**Full index**: [`docs/README.md`](docs/README.md) (layered by audience, including the "process record" archive).

## Testing

```sh
go run ./cmd/tostest smoke -target rv32            # QEMU: boot + command script
python scripts/esp-c3/accept.py -p COM4            # ESP32-C3: 42 acceptance checks
python scripts/rp2350/accept33.py --image atk-dnr2350am-rv32-smp \
       --uf2 build/tinyos-atk-dnr2350am-rv32-smp.uf2
python scripts/soak.py --cycles 8                  # exec/heap/segment churn; free must not drift
```

Hardware results are recorded run by run in [`docs/acceptance/`](docs/acceptance/) (357 cards): ESP32-C3 **42/42**, RP2350 M33 16/16 SMP (`smpbench` 1.96×), RP2350 Hazard3 17/17 SMP (2.00×), PIO 17/17, RP2040 SMP `smpbench` 2.04×, 1000 rounds of `dd`+`rm`. All four ATK images pass a byte-for-byte USB CDC check of a 21,200-byte `cat`.

Regression discipline lives in [`AGENTS.md`](AGENTS.md) and [`docs/TESTING.md`](docs/TESTING.md); the contribution flow is in [`docs/CONTRIBUTING.md`](docs/CONTRIBUTING.md).

## Known limitations

> [!WARNING]
> **x86 does not page**: privilege-level isolation only, no per-task memory protection.
>
> **RP2040 (M0+) has no MPU**: a software stack sentinel only — it catches stack overflow, not arbitrary writes.
>
> **Interrupts are masked for ~20 ms during a flash erase**: at 115200 baud that is about 100 bytes of **pasted serial input** lost. The file protocol is stop-and-wait (`rx` writes, then ACKs), so **no file data is lost**. Do not "fix" this with a yielding erase — that would break the `fs_lock` invariant "never block while holding it".
>
> **On the C3, both `deep 3` (6 KiB) and `deep 6` (12 KiB) are killed**: the default stack is 4 KiB and there is **no implicit growth** — a stack does not get bigger because it faulted. The guard (the 4 KiB hole below the stack area, or the software sentinel) kills the task and prints `declare TOS_STACK() for the depth you need`. Declare `TOS_STACK()` if you need deep recursion (`stk` is the program that verifies the declaration itself).
>
> **The RP2350 8 KiB-kernel-stack images still have `accept33` = `NOT RUN`**: the readings come from 16 KiB images, which by `AGENTS.md` is not a closed loop. Read `/proc/stack` on the target board before changing `kstack`.
>
> **No MMU**: "protection" means one data window per process plus one stack window per thread, not virtual memory. No `mmap`, no fork with COW.
>
> **No hard real-time**: three priority levels and a 1 ms time slice, with no priority-inheritance mechanism.

Full list: [`docs/DESIGN-TRADEOFFS.md`](docs/DESIGN-TRADEOFFS.md) §9 (performance concessions) and [`docs/OPEN-ITEMS.md`](docs/OPEN-ITEMS.md) (open items).

## Repository layout

```
kernel/     scheduler, processes, tty/console, littlefs glue, devfs, procfs
arch/       three ports — x86 / rv32 / arm (trap entry, user mode, PMP/MPU)
board/      one directory per board: clocks, console, layout, flash
drivers/    uart, gpio, adc, pwm, spi, i2c, dma, pio, usb, wifi, display
user/       user space: sh, 80+ programs, libc (msh is frozen; py is not in the default image)
cmd/        tos (build / flash / package) and tostest (QEMU harness)
internal/   build system, image packer, filesystem image generator
goc32/      toscc: the in-tree C compiler (no libLLVM / no cgo)
docs/       design, guides, open/history logs, acceptance/ cards
```

## License

TinyOS is licensed under the Apache License 2.0 — see [`LICENSE`](LICENSE) and [`NOTICE`](NOTICE). Third-party components and their full licence texts are listed in [`THIRD_PARTY_NOTICES.md`](THIRD_PARTY_NOTICES.md) and `LICENSES/`.

## Related projects

- [tosstudio](https://github.com/yafengabc/tosstudio) — Windows editor speaking the same `xfer` protocol
- [goc32](https://github.com/yafengabc/goc32) — the standalone repo for `toscc` (the in-tree `goc32/` is the same code)
- [RV32EMU](https://github.com/yafengabc/RV32EMU) and [RV32EMU-C](https://github.com/yafengabc/RV32EMU-C) — ESP32-C3 emulators (Go / C); both can boot a TinyOS image
