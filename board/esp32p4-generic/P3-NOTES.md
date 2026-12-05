# ESP32-P4 P3 working notes (uncommitted)

State: **first kernel boots to the shell attempt**.  Nothing here is
committed; 0.8.1 must not include it.

## Working

```
go run ./cmd/tos build -target esp32p4-generic
esptool --port COM9 --before default-reset --after hard-reset write-flash \
  0x2000 build/tinyos-esp32p4-generic.bin
python board/esp32p4-generic/probe/read.py COM9 5
```

- Build: chip esp32p4, image at flash 0x2000, 3 segments, kernel at
  0x4FF40000, `__kernel_end` ~0x4FFAF6C0, `__app_base` 0x4FFB0000.
- Console: USB-Serial/JTAG pad-only (as the B-5a probe).
- Watchdogs: TIMG0 flashboot + LP_WDT (`0x50116000`, config0 bit31/bit12)
  + SuperWDT auto-feed (`swd_config` bit18) cleared in `platform.c`.
- FS: embedded ramdisk (512 sectors = 256 KiB) so no SPI flash driver yet.
- Log:

  ```
  TinyOS - a tiny multi-platform operating system
  kernel heap: 48 KiB arena
  tick self-check: 0 tick(s) after boot
  starting /bin/sh ...
  ```

## Blocker: first U-mode entry faults below the window

```
elf: base=0x4ffb0000 link_lo=0x0 e_entry=0x0 bias=0x4ffb0000
[pid 1] instruction access fault at 0x4ffafa40
```

- `e_entry` is 0 for the user PIE on the C3 too; `elf.c` computes
  `entry = e_entry + bias = 0x4FFB0000`, and the window is valid.
- The faulting PC is `0x4FFAFA40 = base - 0x5C0`.  0x5C0 is a plausible
  displacement inside the user image (`build/user/bin/sh`, first LOAD at
  file 0x1A0); this looks like a **PC-relative call or relocation applied
  with the wrong sign/offset**, not a PMP deny (that would report the
  address inside the window).
- Experiments already run (both reverted):
  - clear `MPIE` in `plat_prepare_user_frame` (mask U-mode interrupts):
    cause changes from `0x08000001` to `0x1`, PC stays the same.  So the
    first trap was a **CLIC interrupt**, followed by the real fetch fault.
  - LP_WDT/SuperWDT off: cause still appeared, so the CLIC line was already
    pending; disabling the source does not clear the pending bit.
- P4 CLIC interrupt encoding is **`0x08000000 | line`**, not
  `0x80000000 | line` (C3).  `trap_handler` only tests bit 31 today; this
  must become a board/arch hook before interrupts are enabled.

## Next concrete checks

1. Disassemble the first bytes of `build/user/bin/sh` with RVC enabled and
   compare P4 vs C3; confirm `_start` calls `main` forward, and find what
   0x5C0 is (main offset? GOT entry?).
2. Dump the relocation table from the PIE (`.rela.dyn` via PT_DYNAMIC) and
   compare the P4 and C3 shells; the loader's `apply_relocations_view` is
   shared, so a difference means the P4 build emits a type it does not
   handle.
3. Try a minimal user program (a `write(1, "hi", 2); exit(0);`) on P4 to
   separate crt0/relocation from the shell.
4. Add a board IRQ decode: treat `0x08000000` as an interrupt on P4, map
   line → source, and clear the CLIC pending bit; only then wire TIMG0.
5. Once user mode runs: TIMG0 tick + INTMTX/CLIC, then shell.

## Files touched (uncommitted)

- `targets/esp32p4-generic.conf` (new)
- `board/esp32p4-generic/{board.conf,layout.c,kernel.ld,platform.c}`
- `internal/build/{espimage.go,build.go}` (P4 chip id 0x12, flat packer,
  flash 0x2000; board skeleton/chip entry already committed in 3671e55)
