# TinyOS port notes

The toolchain is no longer a separate repository with pinned copies.  Its
history lives in `tinyos-script/`, while the on-device sources have a single
canonical home in the TinyOS tree:

| TinyOS path | source of truth |
|---|---|
| `user/csc/csc.c` | C script compiler |
| `user/rvm/rvm.c` | RIR8 interpreter |
| `user/rcc/rcc.c` | RIR8 -> native driver |
| `user/rcc/rv32.inc`, `thumb2.inc`, `thumb1.inc` | native backends |
| `user/rir8.h` | shared wire format / record helpers |

`user/csc/csc.c` and `user/rvm/rvm.c` include `rir8.h` via the user include
directory; `user/rcc/rcc.c` includes `../rir8.h`.  There are no per-tool copies
of `rir8.h` any more.

## Host build and tests

From the repository root:

```sh
cd tinyos-script
make test          # builds ../user/{csc,rvm,rcc} with include/lib.h shim
```

`tools/check_target_build.py` defaults to the parent TinyOS checkout and checks
the canonical `user/` sources against the target headers:

```sh
python tinyos-script/tools/check_target_build.py --cc clang
```

## Integration rules

- The target build uses TinyOS `user/lib.h`, not `tinyos-script/include/lib.h`.
  Anything the sources use must exist in both, with the same name (for example
  `tos_stat_t` is defined by each side).
- `csc`, `rvm` and `rcc` are in `defaultUserExclude`; boards enable them with
  `rir` in `features` (release images include all three).  The legacy PVM
  configs that set `rir = false` exclude them again.
- The image format is detected by the `RIR8` magic; do not encode checks in
  filename suffixes.
- `rvm image [args...]` is the direct-execution form (program output only);
  `rvm -r reps image` is the benchmark form with a summary.  TinyOS routes RIR8
  images to `/bin/rvm <image> <args...>`.
- `rcc` reads RIR8 and writes ELF/LZ4TOS, selecting one backend with
  `-DRCC_ARCH_*`: `rv32` for RV32, `thumb2` for ARMv7-M/ARMv8-M, `thumb1` for
  ARMv6-M.  TinyOS `configs/arm-rir.conf` and `configs/rpi-pico2-rir.conf` are
  the image configurations that carry the native backends.
- `rcc` implements the RIR8+ ALU completion opcodes (69–83: `AND/OR/XOR/NOT`,
  `SHL/SHRU/SHR/LSRI`, `LTU/LEU/GTU/GEU`, `DIVU/MODU`, `PUTC`) and the
  RIR8 v2 byte-memory opcodes (84–97: `LD*/ST*`, `ENTER/LOCAL`, `CALLR`,
  `MEMCPY/MEMSET*`) on RV32, Thumb-2 and Thumb-1.  Native v2 output sizes the
  unified arena from the image's data/BSS/argument area plus the call-stack
  frame need computed from the IR (no fixed 64 KiB reservation); `rvm` remains
  the golden interpreter.

### Board numbers (ESP32-C3, `esp32c3-rir.conf`)

| binary | /bin size | window |
|---|---:|---:|
| `csc` | ~36.1 KiB | 96 KiB |
| `rvm` | ~10.8 KiB | 28 KiB |
| `rcc` | ~32.8 KiB | 112 KiB |

`rvm` limits: 1024 global words, 2 KiB strings, 1 KiB arena on board (64 KiB
arena on the host), 32 spill slots, 44 frames; instructions are paged from the
image (header cap 65,536).  `rcc` keeps larger input-side limits (4 KiB
strings, 2 KiB arena, 1024 functions, host 65,536 IR / board 8192 IR).

## Updating the toolchain

Edit the canonical `user/` sources directly, run `make test` in
`tinyos-script/`, then run TinyOS T0/T1/T2 (and a board acceptance run when
the change affects on-device behavior).  No copy step or pin update remains.
