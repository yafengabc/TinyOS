# ESP32-P4 B-5a probe

Status: **PASS, 2026-12-05** on the remote board (COM9, ESP32-P4 rev v3.2,
16 MB flash).  This is the first step of
[`docs/PORT-ESP32P4-2026-12-05.md`](../../../docs/PORT-ESP32P4-2026-12-05.md):
prove the ROM image path, the USB-Serial/JTAG console and the recovery path
before any kernel code is written.

## What it proves

```
ESP-ROM:esp32p4-eco7-20260109
Build:Jan  9 2026
rst:0x17 (CHIP_USB_UART_RESET),boot:0x8 (SPI_FAST_FLASH_BOOT)
Core0 Saved PC:0x4ff40546
Core1 Saved PC:0x4fc06020
SPI mode:DIO, clock div:1
load:0x4ff40000,len:0x6f8
entry 0x4ff40000
TinyOS ESP32-P4 B-5a probe: alive
csr: misa=0x40903127 isa=rv32abcfimnux hart=0
csr: mvendorid=0x00000612 marchid=0x80000003 mimpid=0x00000001
clk: cpu_src_freq0=0x00000640 status0=0x0000000a
rom: cpu_mhz=200 reset_reason=0x00000017
perf: dcycle=1000013 dmtime=1000013
```

- The ROM reads the image at flash **0x2000**, not 0x0 (C3 is 0x0).
- The image is one segment copied to IRAM at `0x4FF40000`; entry is the
  same address.
- USB-Serial/JTAG at `0x500D2000` works with **pad enable only**; the ROM
  already leaves the clock and PHY configured, so this tree does not touch
  them.  Keeping that true is what keeps the download port recoverable.
- The ROM arms TIMG0's MWDT in flash-boot mode
  (`wdt_flashboot_mod_en`), which resets the chip about once a second with
  `rst:0x7 (HP_SYS_HP_WDT_RESET)`.  The probe clears it:

  ```
  TIMG0        0x500C2000     (TIMG1 is 0x500C3000)
  wdtconfig0   +0x48          bit31 wdt_en, bit14 flashboot, bit22 update
  wdtwprotect  +0x64          write 0x50D83AA1, then 0 to lock again
  ```

## P2: CSRs, clock and reset reason

The same probe prints what P3's clock/interrupt code will need:

- `misa=0x40903127` → `rv32abcfimnux`, `mhartid=0`,
  `mvendorid=0x612`, `marchid=0x80000003`, `mimpid=1`.
- `HP_SYS_CLKRST.CPU_SRC_FREQ0` (`0x500E60DC`) = `0x640`; the ROM's
  `ets_get_cpu_frequency()` reports **200 MHz** (`0x640` = 200 MHz at
  125 kHz per LSB).
- `rtc_get_reset_reason(0)` = `0x17` for a host-opened USB port
  (`CORE_USB_UART`); the watchdog case observed earlier is `0x07`.
- 65 s after opening the port: exactly one `ESP-ROM` and one banner, so
  clearing TIMG0 is enough to stay up.

## Build and flash

From the repository root:

```sh
clang --target=riscv32-unknown-elf -march=rv32imac -mabi=ilp32 \
  -mcmodel=medany -Os -ffreestanding -fno-builtin -nostdlib \
  -Wl,-T,board/esp32p4-generic/probe/link.ld -Wl,--gc-sections \
  -o build/p4-probe/probe.elf \
  board/esp32p4-generic/probe/start.S board/esp32p4-generic/probe/probe.c

esptool --chip esp32p4 elf2image --flash-mode dio --flash-size 16MB \
  --flash-freq 80m -o build/p4-probe/probe.bin build/p4-probe/probe.elf

esptool --port COM9 --before default-reset --after hard-reset write-flash \
  --flash-mode dio --flash-size 16MB --flash-freq 80m \
  0x2000 build/p4-probe/probe.bin
```

The probe image is 192 bytes; its SHA256 is recorded in the acceptance card
for the run.  `esptool image-info` must say:

```
Chip ID: 18 (ESP32-P4)
Flash size: 16MB, Flash freq: 80m, Flash mode: DIO
Entry point: 0x4ff40000
Segments: 1
Checksum: valid, Validation hash: valid
```

## Reading the console

`read.py` opens the port with **DTR and RTS deasserted**.  This matters:
asserting them resets the chip (`rst:0x17 CHIP_USB_UART_RESET`), which looks
like "no output" if the host opens the port and immediately reads.

```sh
python board/esp32p4-generic/probe/read.py COM9 5
```

## Recovery path (tested)

While this image is running, `esptool --before default-reset` still enters
the download mode.  Two consecutive `flash-id` runs were done as part of the
P1 acceptance; both connected, read the flash ID and hard-reset back into the
probe.  Do not select an external PHY, remap the USB pins, or disable the
USJ clock without re-testing this.

## Reference ("对拍")

The stock ESP-IDF bootloader was read back from flash (0x2000..0x20000, kept
locally under `build/p4-stock/`, not committed) and checked with
`esptool image-info`:

```
Entry point: 0x4ffab2ca, Segments: 3
Chip ID: 18 (ESP32-P4)
Minimal chip revision: v3.0, Maximal: v3.99
Flash size: 16MB, Flash freq: 80m, Flash mode: DIO
```

Our header uses the same chip ID, flash parameters, WP pin and segment
layout rules; esptool generated both images, so the packer difference is
isolated to the load addresses/entry.  When the kernel build grows its own
P4 packer, its output is compared against `esptool elf2image` for the same
ELF.
