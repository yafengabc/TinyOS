# targets/

One file per image.  A target names a board, an ISA and the image knobs; the
board's own facts live in `board/<board>/board.conf`, and the chip's facts in
`internal/build/chip.go`.  That is the three-layer split from
`docs/ARCHITECTURE-NEXT.md` (C1): chip, board, image.

```ini
[target]
name = atk-dnr2350am-smp      # optional; defaults to the file name
board = atk-dnr2350am # board/<board>/board.conf must exist
arch = arm            # must be an ISA of that board's chip
march = rv32imac      # optional; the chip table supplies the default
cpus = 2              # optional, 1 when absent
heap = 60k            # kernel heap, bytes or k/m suffix
max_procs = 8         # optional
kstack = 8k           # optional; per-arch default otherwise
opt = -Oz             # optional kernel C optimisation; -O2 when absent
```

Adding an image is a new file here.  Adding a board is a `board/<name>/`
directory with a `board.conf` (and, if it is a variant of another board,
`base = <board>` plus the files it replaces).  Neither needs a Go change.

`go run ./cmd/tos build all` builds every file in this directory (15 images
today, the two chip baselines included).  It ignores `-config` on purpose:
an image's config names the target it was written for.

## Why the files are not generated

They are source, not build output: heap sizes and process slots are decisions
with measurements behind them (see the entries below), and a generator would
have to read them from somewhere anyway.

## Notes worth keeping

- **opt**: per image, not per board - the same silicon can want `-Oz` where
  the image is short of flash and `-O2` where the hot loops decide throughput.
  A config's `[build] opt` and `TOS_OPT` still win, so experiments do not edit
  this list.  Only `esp32c3-generic` sets it today: 5 reps of `dd` (400K
  write / read+verify / 800K write) and `csc` came out within noise of `-O2`
  on COM4 while the app image went 100.7 -> 81.6 KiB (issue #56).
- **heap**: the kernel heap holds littlefs's working set, pipe rings, exec argv
  and the file caches.  Since exec() streams the LZ4 block straight into the
  task window, the old reason for a large arena ("one decompressed program
  image") is gone, and `free` reports the peak so the number can be checked
  instead of argued about: on the C3 the peak is 9568 bytes with three
  concurrent pipes plus every cache and argv buffer open.  A pipe is the
  largest single allocation (2088 B) and `MAX_THREADS` caps how many can exist,
  which is what makes the arithmetic worst case (~21 KiB) a bound rather than a
  guess.  Wifi is the exception: the C3 blob mallocs into this heap, so an
  image with `features = ... wifi` has to size its own number.
- **rpi-pico / rpi-pico-smp**: `max_procs = 8`, `kstack = 8k` - a proc_t is ~792 B
  and the shell only ever runs a few tasks; the four slots it drops return
  3 KiB of .bss.
- **esp32c3-generic**: `max_procs = 8` and a 16 KiB heap (peak 7496 B measured
  under three pipes plus a pipeline; twice what `rpi-pico` ships, see above -
  the arena is .bss, so each 16 KiB returned is another 16 KiB window);
  `board/esp32c3-generic/board.conf`
  supplies `xip_flash_base`, which is what selects `kernel-xip.ld`.
- **esp32p4-smp**: 12 KiB heap where the single-core image ships 16 KiB.  The
  second 8 KiB kernel stack makes the image 8 KiB larger and it still has to
  stay below the ROM's data at `0x4FFBC000`; 12 KiB keeps the measured peak
  (3888 B under the SMP soak: help/dd/exec/littlefs) at 3x.
- **rp2350 family**: `rpi-pico2` / `rpi-pico2-smp` use a **16 KiB shared arena**
  (validated 2026-12-21 with 10 min soak + 1 MiB dd/pipe stress; see
  `docs/acceptance/2026-12-21-pico2-heap16-8b31221.md`).  `atk-dnr2350am`,
  `atk-dnr2350am-smp` and `rp2350-generic` still use 60 KiB pending a
  same-board run; the RISC-V images use 32 KiB.  `atk-dnr2350am-rv32-smp`
  keeps the same 32 KiB: the second kernel stack comes out of .bss, not the
  heap.
- **rv32nc** exists so the cost of RVC can be measured; it is `rv32im`, no C
  extension, everything else identical to `rv32`.
