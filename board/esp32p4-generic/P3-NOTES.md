# ESP32-P4 P3 working notes

State: **kernel boots, mounts the ramdisk and starts `/bin/sh`; the shell
prints its banner and prompt.**  No timer/interrupt ticks yet, so the
prompt does not accept input (USJ RX is not implemented) and `sleep`/`wait`
cannot advance.

## Boot

```
go run ./cmd/tos build -target esp32p4-generic
esptool --port COM9 --before default-reset --after hard-reset write-flash \
  0x2000 build/tinyos-esp32p4-generic.bin
python board/esp32p4-generic/probe/read.py COM9 5
```

```
TinyOS - a tiny multi-platform operating system
kernel heap: 48 KiB arena
tick self-check: 0 tick(s) after boot
starting /bin/sh ...

TinyOS shell (pid 1). Type 'help' for commands.
tos>
```

- Image at flash 0x2000 (chip id 0x12, 16 MB/80 MHz), three segments into
  IRAM at 0x4FF40000; `__app_base=0x4FFB0000`.
- Console: USB-Serial/JTAG pad-only (B-5a probe).
- Watchdogs: TIMG0 flashboot, LP_WDT (`0x50116000`, config0 bit31/bit12),
  SuperWDT auto-feed (`swd_config` bit18).
- FS: embedded ramdisk, 576 sectors (288 KiB); heap 48 KiB.
- Board window: 16 KiB grain, 8 KiB stack, 4 KiB guard, 16 KiB stack area.

## Fixed: the first user fetch read the previous image from cache

The old symptom was an invariant instruction-access fault at
`0x4FFAFA40 = base - 0x5C0`, even though `mepc` and the bytes at `base`
were correct.  The P4's L1/L2 cache still held the **stock ESP-IDF
bootloader** that had run from these addresses before the probe.  M-mode
loads saw our bytes, but instruction fetch returned the stale cached code,
which ran into the old image and faulted.

Proof: entering in M-mode at `base` with a one-word `j .` image executed
IDF code (`Assert failed in bootloader_sha256_data`) instead of looping.

Fix: board hook `plat_cache_sync_user()`, called from `plat_enter_user()`
before `mret`; the P4 implementation uses the ROM's
`Cache_WriteBack_Invalidate_All` (`0x4FC0041C`) and `Cache_Invalidate_All`
(`0x4FC00404`).  No-op on C3/qemu-virt (weak default).

## PMP and CLIC

- P4 PMP supports TOR and NAPOT; granularity is **G=5** (`pmpaddr0`
  readback of 0xFFFFFFFF is 0x3FFFFFE0), i.e. TOR boundaries are
  128-byte aligned.  Exact sub-128-byte segments cannot be TOR-mapped;
  the board hook rounds the whole user region outward and grants RWX for
  bring-up.
- CLIC mode is forced (`mtvec` reads back with mode 3).  Exceptions carry
  MPIE in mcause bit 27 (`0x08000008` is ecall 8, not an interrupt);
  interrupts keep bit 31 plus a 12-bit code.  `trap_handler` now masks the
  low 12 bits and rebuilds the interrupt bit; C3/qemu-virt values are
  unchanged.

## Next

1. USJ RX: polled getchar / a receive interrupt, so the shell can take
   commands.
2. TIMG0 tick: configure the timer and route it through INTMTX to CLIC;
   add the P4 interrupt encoding to `plat_irq_*` rather than assuming the
   C3's `0x80000000 | line`.  Then `sleep`/`wait` and `ps` timing work.
3. After the shell is interactive: PMP split (code RX, data/stack RW) and
   then SPI flash + littlefs (P5).
4. P3 acceptance card once a command runs end to end.

## Files

- `targets/esp32p4-generic.conf`
- `board/esp32p4-generic/{board.conf,layout.c,kernel.ld,platform.c}`
- `internal/build/{espimage.go,build.go}` (chip id 0x12, flat packer,
  flash 0x2000)
- `arch/rv32/platform.c` (CLIC mcause normalisation, cache-sync hook)
