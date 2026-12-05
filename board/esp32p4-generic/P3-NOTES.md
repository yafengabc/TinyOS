# ESP32-P4 P3 working notes

State: **the kernel boots to an interactive shell with the filesystem on SPI
flash.**  1 kHz tick from the machine timer, polled console input over
USB-Serial/JTAG, process switch on a finished console line, and exec'd
programs (ls/cat/help/sleep) run in real U-mode.

## Boot

```
go run ./cmd/tos build -target esp32p4-generic
esptool --port COM9 --before default-reset --after hard-reset write-flash \
  0x2000 build/tinyos-esp32p4-generic.bin
esptool --port COM9 --before default-reset --after no-reset write-flash \
  0x80000 build/tinyos-ramdisk-esp32p4-generic.bin
python board/esp32p4-generic/probe/read.py COM9 5
```

```
p4 timer: mtime=... reload=200000 clic7=1fc00100
TinyOS - a tiny multi-platform operating system
kernel heap: 48 KiB arena
tick self-check: 11 tick(s) after boot
starting /bin/sh ...

TinyOS shell (pid 1). Type 'help' for commands.
tos> sleep 2000
tos> cat /proc/uptime
2.414
tos>
```

- Image at flash 0x2000 (chip id 0x12, 16 MB/80 MHz), three segments into
  IRAM at 0x4FF40000; `__app_base=0x4FF68000` (flash FS enabled: the kernel
  is 83 KiB instead of 377 KiB, so the user area is ~300 KiB).
- Console: USB-Serial/JTAG pad-only (B-5a probe), RX polled from the tick.
- Watchdogs: TIMG0 flashboot, LP_WDT (`0x50116000`, config0 bit31/bit12),
  SuperWDT auto-feed (`swd_config` bit18).
- FS: littlefs in SPI flash at 0x80000 (16 MiB part, grown to the partition
  on mount); heap 48 KiB.

## Tick: machine timer, not TIMG0

TIMG0 never counted (APB gate, reset and clock source all read back as
programmed, T0 stayed 0), so the tick is the standard RISC-V machine timer:

- `mtime` 0x2000BFF8, `mtimecmp` 0x20004000; mtime runs at the CPU clock
  (the B-5a probe measured mtime:mcycle 1:1 at 200 MHz), reload 200000 for
  1 kHz.
- CLIC line 7 must be programmed in the per-hart block
  (`0x20800000 + 0x1000 + 4*7`), one 32-bit word per line:
  `ip | ie<<8 | attr<<16 | ctl<<24`.  Writing the line word is what makes
  the interrupt reach the core at all; `mie.MTIE` alone does nothing.
- `plat_irq_is_tick(7)`; `plat_timer_tick()` re-arms from `mtime`.

## Console RX: polled, ROM interrupts masked

The ROM leaves the USB-Serial/JTAG packet interrupts enabled, routed
through INTMTX/CLIC.  With no ack handler the first packet latched and
re-entered the trap for ever (keystrokes echoed, no task made progress).
`plat_console_init()` now masks every USJ interrupt (`INT_ENA = 0`) and
drops the latches; RX is polled from the tick.

## Fixed: mret used mcause.MPP, so tasks ran privileged

The shell accepted input and echoed it, but external programs stalled and
the timer stopped.  JTAG (the USJ's built-in JTAG, `openocd -f
board/esp32p4-builtin.cfg`) showed the shell's syscall trap as **`ECALL
from M-mode`**: user tasks were running in M-mode all along.

The P4 CLIC takes the `mret` return privilege from **mcause.MPP (bits
29:28)**, not from `mstatus.MPP`.  A task woken from the M-mode idle loop
therefore kept the M bit, and a tick taken in M-mode never returned as the
U-mode interrupt the scheduler expected.

Fix in `arch/rv32/start.S` `.Lrestore`: copy the frame's `mstatus.MPP` into
`mcause.MPP` and set `MPIE` before `mret`.  Plain RISC-V ignores mcause on
mret, so the C3 and qemu-virt are unchanged.  After it, every syscall
traces as `ECALL_U`.

Two more P4 items were needed across exec: `plat_prepare_user_frame()`
flushes the caches after the loader writes the image (otherwise the first
fetch is stale), and `plat_cache_sync_user()` re-arms `mtimecmp` and
`mie.MTIE` after the ROM cache calls (the cache routines disturb the timer
path; JTAG showed `tick_count` frozen, mtimecmp in the past, CLIC ip=0).

## Fixed earlier: the first user fetch read the previous image from cache

The original symptom was an invariant instruction-access fault at
`0x4FFAFA40 = base - 0x5C0`, even though `mepc` and the bytes at `base`
were correct.  The cache still held the stock ESP-IDF bootloader from these
addresses.  Board hook `plat_cache_sync_user()` (ROM
`Cache_WriteBack_Invalidate_All` `0x4FC0041C` + `Cache_Invalidate_All`
`0x4FC00404`) is called before the first `mret` and after every exec load.

## PMP

P4 PMP supports TOR and NAPOT; granularity is **G=5** (`pmpaddr0` readback
of 0xFFFFFFFF is 0x3FFFFFE0), so TOR boundaries are 128-byte aligned.
The board hook rounds the whole user region outward and grants RWX for
bring-up; code RX / data+stack RW comes after the pipe bug is fixed.

## Privilege follows the stack

The CLIC return bug is deeper than `mcause.MPP`: a task can still come back
in M-mode after a U-mode ecall, so both the trap entry and `.Lrestore` now
decide from the **interrupted stack** instead of `mstatus.MPP`/`mcause.MPP`.
A stack at or above `__app_base` is a user task: the entry switches to the
kernel stack, and `.Lrestore` forces MPP=U in both mstatus and mcause.  A
kernel stack means M-mode.  This is identical to the old decision on
C3/qemu (user stacks live above `__app_base` there too).

## Known limitation: pipelines / piperace

`A | B` and `piperace` now spawn both ends (piperace prints both pairs and
its summary), but the pipe data/wait path still faults: JTAG shows an
instruction access fault at PC=0 with `ra=0` from M-mode, then the panic
handler.  Single exec (`ls`, `cat`, `help`, `sleep`, `hello`) works.
OPEN-ITEMS §39 has the current pointer.

## Next

1. Fix the pipeline/piperace hang (§39).
2. PMP split (code RX, data/stack RW).
3. P3 acceptance card; then `accept.py` (P6).

## Files

- `targets/esp32p4-generic.conf`
- `board/esp32p4-generic/{board.conf,layout.c,kernel.ld,platform.c}`
- `internal/build/{espimage.go,build.go}` (chip id 0x12, flat packer,
  flash 0x2000)
- `arch/rv32/platform.c` (CLIC mcause normalisation, cache-sync hook,
  exec cache flush)
- `arch/rv32/start.S` (mcause.MPP sync before `mret`)
