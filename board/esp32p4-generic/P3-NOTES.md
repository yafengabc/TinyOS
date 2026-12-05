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
- The 16 bytes at the entry in memory match the file exactly
  (`004c4502 27a12f89 1101a001 cc22ce06`), and the user link map gives
  `_start=0`, `main=0x702`, `exit=0x6FA`; crt0 disassembles as
  `jal 702 <main>` / `jal 6fa <exit>`.  So entry and code bytes are not
  the problem.
- The faulting PC is `0x4FFAFA40 = base - 0x5C0`.  A raw trap print shows
  `mcause=0x08000001 epc=0x4ffafa40 tval=0x4ffafa40 mstatus=0x80`
  (MPP=U, MPIE=1): the CPU really fetched below the window.
- Experiments already run (all reverted):
  - clear `MPIE` in `plat_prepare_user_frame`: cause changes to `0x1`,
    PC stays the same, so the first `0x08000001` is a CLIC interrupt and
    the real fault follows.
  - disable LP_WDT/SuperWDT: no change.
  - set `PLAT_STACK_AREA=0` so the user stack is inside the window: `sp`
    becomes `0x4FFB7EF0` (inside), fault unchanged.  Not a stack mapping
    problem.
  - boot `/bin/hello` instead of the shell: same fault, so it is generic
    user startup, not the shell.
- P4 CLIC interrupt/exception encoding: **exceptions carry MPIE in bit 27**
  (`mcause=0x08000001` is instruction access fault, not an interrupt), and
  interrupts keep bit 31 plus a 12-bit code.  `trap_handler` now masks the
  low 12 bits and rebuilds the interrupt bit; this is a no-op for the C3
  and qemu-virt.
- PMP: both TOR and NAPOT stick; `pmpaddr0` readback with 0xFFFFFFFF
  gives 0x3FFFFFE0, so the granularity is **G=5 (32 B)**, not 4 KiB.
  Open-all (TOR 0..4 GiB RWX) makes U-mode start; the per-segment TOR map
  still faults, so the map itself needs a P4-specific layout rather than
  the C3 one.
- PMP experiment (reverted): a TOR entry covering 0..4 GiB RWX for U-mode
  changed the first fault from a fetch at the window base to a **load
  access fault at base-0x19A, tval=4, ra=base+0x26**.  So PMP is not the
  only cause: with permissions open the user code starts but jumps/returns
  through a bad pointer (address 4 is the classic null+offset load).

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
