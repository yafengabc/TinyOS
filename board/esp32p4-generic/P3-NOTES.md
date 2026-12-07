# ESP32-P4 P3 working notes

State: **the kernel boots to an interactive shell with the filesystem on SPI
flash.**  1 kHz tick from the machine timer, polled console input over
USB-Serial/JTAG, process switch on a finished console line, and exec'd
programs (ls/cat/help/sleep) run in real U-mode.

## Boot

```
go run ./cmd/tos build -target esp32p4-generic
python scripts/esp32p4/flash.py -p COM9 --target esp32p4-generic
python board/esp32p4-generic/probe/read.py COM9 5
```

**Do not use `esptool write-flash` directly.**  The kernel disables the
USB-Serial/JTAG chip reset at boot (a terminal close must not reboot the
board), so esptool's reset pulse no longer resets the chip; it recognises the
pulse followed by the SYNC byte instead and enters the ROM download mode
itself.  Plain esptool therefore can write, but leaves the board in download
mode: `FORCE_DOWNLOAD_BOOT` survives a chip reset and has to be cleared.
`scripts/esp32p4/flash.py` does the whole handshake host-side (no OpenOCD):
pulse + `0xC0`, write with `--before no-reset`, then one `write-mem` clears
the bit and the port close boots the application.  Pass `--fs` to rewrite the
filesystem image at 0x80000 as well (that replaces whatever the board has
stored).  See `docs/PORT-ESP32P4-2026-12-05.md` §7.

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

The P4 CLIC delivers interrupts **even with `mstatus.MIE` clear**, so the
old `.Lrestore` (write `mcause.MPP`, restore 25 registers, `mret`) had a
window in which a tick could overwrite `mcause.MPP` and resume a user task
privileged.  Both CSRs are now written as the last two instructions before
`mret`, and `from_user()` plus the ecall dispatch use the same sp rule, so
a task that still slips through is back in U-mode on its next trap
(OPEN-ITEMS §39/§40).

## Timer after a ROM call

Every ROM entry point this board uses (the cache routines *and* the
SPI-flash ones) clears `mie` and leaves the CLINT comparator behind.
`plat_cache_sync_user()` re-armed only after exec; a directory read was
enough to stop the tick for good (`mie=0`, `mip=0`, kernel idle over JTAG).
`plat_block_read/write/erase` now call `p4_timer_reready()` too.

## Known limitation: piperace

One pair passes end to end on the board:

```
tos> piperace 1 1
  spawn p0: w=3 r=4
piperace: 1 pair(s), 1 KiB each
  p0: sent 1 KiB, verified 1 KiB
piperace: 4 ms  250 KiB/s
piperace: ok
```

`piperace 2 8` and `4 32` still stall part way: the scheduler tick stops
mid-run (`tick_count` frozen at ~660 over 1.5 s) and the console stops on a
half line.  That is the CLIC timer line, not the pipe: the ROM flash entry
point leaves the line with `ip=1` (`0x1fc00100` -> `0x1fc00101`) while `mie`
reads 0 (per-line `ie` is the gate).  Re-arming the comparator is not
enough, and rewriting the whole line from a preemptible context breaks the
exec loader.  OPEN-ITEMS §40 has the evidence and the next step.

`piperace 1 1` only became observable after `plat_console_can_take()` was
overridden: the USJ IN FIFO was full and `usj_putc()` stored into it anyway
after its spin expired, so whole result lines vanished silently.

## Next

1. Ack the CLIC timer line properly so the tick survives a multi-process run.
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
