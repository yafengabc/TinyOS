# ESP32-P4 P3 working notes

State: **the kernel boots to an interactive shell.**  1 kHz tick from the
machine timer, polled console input over USB-Serial/JTAG, process switch on
a finished console line.  Built-ins run end to end (`echo hi`, `pwd`).

## Boot

```
go run ./cmd/tos build -target esp32p4-generic
esptool --port COM9 --before default-reset --after hard-reset write-flash \
  0x2000 build/tinyos-esp32p4-generic.bin
python board/esp32p4-generic/probe/read.py COM9 5
```

```
p4 timer: mtime=... reload=200000 clic7=1fc00100
TinyOS - a tiny multi-platform operating system
kernel heap: 48 KiB arena
tick self-check: 9 tick(s) after boot
starting /bin/sh ...

TinyOS shell (pid 1). Type 'help' for commands.
tos> echo hi
hi
tos> pwd
/
tos>
```

- Image at flash 0x2000 (chip id 0x12, 16 MB/80 MHz), three segments into
  IRAM at 0x4FF40000; `__app_base=0x4FFB0000`.
- Console: USB-Serial/JTAG pad-only (B-5a probe), RX polled from the tick.
- Watchdogs: TIMG0 flashboot, LP_WDT (`0x50116000`, config0 bit31/bit12),
  SuperWDT auto-feed (`swd_config` bit18).
- FS: embedded ramdisk, 576 sectors (288 KiB); heap 48 KiB.
- Board window: 16 KiB grain, 8 KiB stack, 4 KiB guard, 16 KiB stack area.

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
drops the latches; RX is polled from the tick, which is enough for one
64-byte packet and the hardware NAK of the next OUT token.

## Fixed: `mret` after a wake stayed in M-mode (CLIC mcause)

The shell accepted input and echoed it, but no command ran: the resumed
task never executed one instruction after `mret`, and the timer stopped.
Root cause: the P4 CLIC restores part of the trap state from **mcause** on
`mret`.  A tick that nests inside the idle loop overwrites mcause with the
tick's value (MPP=M), and the frame we finally resume is the one saved by
the console read, whose context was U-mode.  `mcause.MPP`/`MPIE` are
read-only in software (writing 0x12345678 reads back 0x00340678), so the
only fix is to put the frame's own mcause back before `mret`.

`arch/rv32/start.S` `.Lrestore` now does `csrw mcause, frame->mcause`
(the word was already saved at offset 136).  Plain RISC-V ignores mcause
on `mret`, so the C3 and qemu-virt are unchanged.  Proof: with the restore,
`echo hi` prints `hi`, `pwd` prints `/`, and the prompt returns.

## Fixed earlier: the first user fetch read the previous image from cache

The original symptom was an invariant instruction-access fault at
`0x4FFAFA40 = base - 0x5C0`, even though `mepc` and the bytes at `base`
were correct.  The cache still held the stock ESP-IDF bootloader from these
addresses.  Board hook `plat_cache_sync_user()` (ROM
`Cache_WriteBack_Invalidate_All` `0x4FC0041C` + `Cache_Invalidate_All`
`0x4FC00404`) is called from `plat_enter_user()` before the first `mret`.

## PMP

P4 PMP supports TOR and NAPOT; granularity is **G=5** (`pmpaddr0` readback
of 0xFFFFFFFF is 0x3FFFFFE0), so TOR boundaries are 128-byte aligned.
The board hook rounds the whole user region outward and grants RWX for
bring-up; code RX / data+stack RW comes after the FS is out of SRAM.

## Limitation: only one user window fits

The embedded ramdisk is 288 KiB, so `__kernel_end` leaves a 48 KiB user
area (`0x4FFB0000-0x4FFBC000`).  The shell's window is 16 KiB, the stack
area 16 KiB and the allocator keeps one 16 KiB stack-area step free, so
`exec` of a second program fails with
`needs a 16 KiB window, the largest free block is 0 KiB`.  Built-ins work;
external programs need **P5** (littlefs on SPI flash), which removes the
288 KiB blob from SRAM and grows the user area by that much.

## Next

1. P5: SPI flash + littlefs, drop the embedded ramdisk, re-run the shell.
2. PMP split (code RX, data/stack RW).
3. P3 acceptance card; then `accept.py` (P6).

## Files

- `targets/esp32p4-generic.conf`
- `board/esp32p4-generic/{board.conf,layout.c,kernel.ld,platform.c}`
- `internal/build/{espimage.go,build.go}` (chip id 0x12, flat packer,
  flash 0x2000)
- `arch/rv32/platform.c` (CLIC mcause normalisation, cache-sync hook)
- `arch/rv32/start.S` (mcause restore before `mret`)

## P5 attempt: littlefs in SPI flash (blocked)

`fs_backing = flash` + `lfs_offset = 512k` builds (kernel 83 KiB instead of
377 KiB, user area 0x4FF68000-0x4FFBC000) and the ROM flash API works:

- `esp_rom_spiflash_read/write/erase_sector/config_param` at
  `0x4FC00158 / 0x4FC00154 / 0x4FC0014C / 0x4FC00168` (esp32p4.rom.ld,
  ROM eco >= 5).  `plat_flash_init()` sets the 16 MiB chip size (the ROM
  record defaults to 2 MiB and range-checks against it).
- The littlefs image flashed at 0x80000 mounts, and exec'd programs load
  and run (`hello`, `help`, `cat /proc/uptime` all print).

Blocker: after the first U-mode tick following an exec, the machine timer
stops delivering (`mcause 0x88000007` handled, task switch, then silence).
`tick_count` stops, so `sleep`/`wait` never wake and the shell stays in
`wait`.  Not PMP (open map reproduces it), not the cache sync (required for
the image, removing it gives `illegal instruction`), not the CLIC priority
(1 and 0xFF), not MPIE, and re-writing `mtimecmp`/the CLIC line does not
help.  The same kernel/T2 runs on C3/qemu/RP2350.

`board.conf` therefore stays `fs_backing = embedded`; the flash block device
is in `platform.c` under `#if TOS_HAS_FLASH`, ready to switch on once the
CLIC post-exec tick is fixed (see OPEN-ITEMS ¡ì38).
