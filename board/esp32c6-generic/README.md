# ESP32-C6 generic bring-up port

First working TinyOS port for the ESP32-C6 (`-target esp32c6-generic`):
RV32IMAC single HP core, 512 KiB SRAM, 8 MiB SPI flash, UART0 (CH343) console.

## Hardware facts used by the port

- SRAM: one window at `0x40800000..0x40880000`; the kernel is linked at
  `0x40800000` and the ROM image at flash offset 0 copies it there.  The ROM
  boot stack/download area at the top of SRAM is left unused; the user area
  stops at `0x4087c000`.
- Console: UART0 at `0x60000000`, left by the ROM at 115200 8N1 on XTAL.
- Tick: TIMG0 T0 at `0x60008000` (XTAL 40 MHz, divided to 1 MHz), source 51
  routed through INTMTX (`0x60010000 + 0xcc`) to CPU line 2.  The C6 PLIC at
  `0x20001000` enables line 2 (`priority=1`, `threshold=1`).
- Interrupts: the C6 reports the routed CPU line as the interrupt number
  (`mcause = 0x80000000 | line`) through the vectored `mtvec` table
  (`mtvec = trap_vectors | 1`); `mideleg` is cleared and `mie` enables the
  two line bits.  UART0 is source 43 on CPU line 3.
- Flash: ROM `esp_rom_spiflash_read/write/erase_sector/config_param`
  (`0x40000150/0x4000014c/0x40000144/0x40000160`); the C6 ROM's
  `erase_sector(sector_index)` really erases, unlike the C3 ROM.  littlefs
  lives at flash `0x80000` (8 MiB part, 1920 4 KiB blocks).
- Watchdogs: TIMG0 WDT (`0x60008048`) and LP_WDT (`0x600B1C00`) are cleared
  and the LP super-watchdog auto-feed is enabled at boot.
- Software reboot: `LP_AON_SYS_CFG` bit 31 (`0x600B1034`), observed as
  `rst:0x3 (LP_SW_HPSYS)`.

## XIP

The default image is XIP (`xip_flash_base = 0x4000`, `xip_map_base = 0`):
`.text` and `.rodata` link into the C6 flash window at `0x42004000` and are
fetched in place through the L1 cache.  Only `.text.boot` (entry stub, MMU
bring-up, trap vectors/handlers), `.data` and `.bss` stay in SRAM.  This cuts
kernel SRAM from ~117 KiB to ~48 KiB and gives the user area 432 KiB instead
of 368 KiB.

The C6 MMU is programmed through SPI0 (`0x60002000`) MMU item registers:
page size in `SPI_MEM_MMU_POWER_CTRL` (`+0x384`, 0 = 64 KiB), index at
`+0x380`, content at `+0x37C`; an entry is `(flash_offset >> 16) | 0x200`
(bit 9 = valid).  `arch/rv32/start.S` disables the cache, writes 64 entries
covering 4 MiB from flash, invalidates, clears `EXTMEM_L1_CACHE_CTRL`
(`0x600C8004`) SHUT_IBUS/DBUS bits, and calls `Cache_Enable_ICache(0)`.  The
C6 boot log prints `[xip] mmu[0]=200 want 200, window: e9 2 2 30`.

## GPIO

`drivers/gpio/esp32c6/gpio.c` exposes all 31 pins (GPIO0..GPIO30) through the
standard `plat_gpio_*` hooks, `gpio`/`/dev/gpioN`, and the user GPIO syscalls.
It uses the C6 register map: GPIO at `0x60091000` (`OUT_W1TS +0x08`,
`OUT_W1TC +0x0C`, `ENABLE_W1TS +0x24`, `ENABLE_W1TC +0x28`, `IN +0x3C`,
`FUNCn_OUT_SEL_CFG = 0x554 + 4n`) and IO_MUX at `0x60090000`
(`GPIOn = +0x04 + 4n`; function 1 = GPIO, `FUN_IE` bit 9, `FUN_PU` bit 8,
`FUN_PD` bit 7).  These are not the C3 addresses (`0x60004000` /
`0x60009000`); on the C6 the old C3 IO_MUX page is TIMERGROUP1.  On the
C6, `FUNCn_OUT_SEL_CFG` bit 9 (`OEN_SEL`) must be 1
so the output enable comes from `GPIO_ENABLE_REG[n]`; without it the pad is
not driven.  The pin table mirrors the chip: GPIO16/17 are the UART0 console,
GPIO24..30 are the SPI flash pads, GPIO12/13 are the native USB PHY pads, and
GPIO8/9/15 are strapping pins - usable as GPIO only with care.

```bash
gpio                        # 31 pins, 0..30
gpio mode 4 out             # configure
gpio 4 1                    # drive and read back: wrote 1, reads 1
gpio mode 4 up / down       # internal pull-up / pull-down
echo 1 > /dev/gpio4         # same path through the device node
```

## Build and flash

```bash
go run ./cmd/tos build -target esp32c6-generic
python scripts/esp-c6/flash.py -p COM11 --build
python scripts/esp-c6/accept.py -p COM11
```

Outputs: `build/tinyos-esp32c6-generic.bin` (kernel image at flash 0, with
the XIP blob at 0x4000), `build/tinyos-ramdisk-esp32c6-generic.bin` (littlefs
at flash 0x80000) and `build/tinyos-esp32c6-generic-full.bin` (both in one
file).

## Not implemented yet

ADC/SPI/I2C/PWM drivers, USB-Serial/JTAG secondary console, WiFi/BLE,
flash-size/JEDEC runtime detection, and the board carrier wiring (LED/button
table is deliberately minimal).
