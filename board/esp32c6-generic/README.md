# ESP32-C6 generic bring-up port

TinyOS port for the ESP32-C6 (`-target esp32c6-generic`): RV32IMAC single HP
core, 512 KiB SRAM, 8 MiB SPI flash, UART0 (CH343) console, native
USB-Serial/JTAG, one WS2812 RGB LED, ADC1, SPI2, I2C and LEDC PWM.

## Hardware facts used by the port

- SRAM: one window at `0x40800000..0x40880000`; the kernel is linked at
  `0x40800000` and the ROM image at flash offset 0 copies it there.  The ROM
  boot stack/download area at the top of SRAM is left unused; the user area
  stops at `0x4087c000`.
- Console: UART0 at `0x60000000`, left by the ROM at 115200 8N1 on XTAL.
- CPU clock: early boot brings up the 480 MHz BBPLL over the analog I2C
  master and switches `SOC_CLK_SEL` to SPLL. The fixed `/3` HP_ROOT divider
  gives 160 MHz; `CPU_HS_DIV_NUM=0` keeps CPU at 160 MHz, `AHB_HS_DIV_NUM=3`
  gives 40 MHz AHB/APB, and the MSPI fast HS divider is set to `/6` (80 MHz)
  before the root mux moves. `/proc/cpuinfo` reports 160.000 MHz.
- Tick: SYSTIMER target0 at `0x6000A000` runs in period mode on unit0
  (fixed 16 MHz = 40 MHz XTAL / 2.5), source 57 routed through INTMTX
  (`0x60010000 + 4*57`) to CPU line 2.  The C6 PLIC at `0x20001000` enables
  line 2 (`priority=1`, `threshold=1`).  Unit0 is also the free-running
  timebase behind `plat_now_ns()`; the handler only clears target0's pending
  bit, so there is no TIMG0 tick setup or software re-arm.
- Interrupts: the C6 reports the routed CPU line as the interrupt number
  (`mcause = 0x80000000 | line`) through the vectored `mtvec` table
  (`mtvec = trap_vectors | 1`); `mideleg` is cleared and `mie` enables the
  three line bits.  UART0 is source 43 on CPU line 3 and USJ is source 48 on
  CPU line 4.
- Flash: ROM `esp_rom_spiflash_read/write/erase_sector/config_param`
  (`0x40000150/0x4000014c/0x40000144/0x40000160`); the C6 ROM's
  `erase_sector(sector_index)` really erases, unlike the C3 ROM.  At boot
  the port reads the JEDEC ID from the ROM's legacy record pointer
  (`rom_spiflash_legacy_data` at `0x4087ffec`, low byte = capacity code)
  before `config_param` overwrites the record, then programs the ROM's
  chip size with the detected value: `/proc/flash` reports `detected`, and
  a 4 MiB part is sized as 4 MiB instead of the 8 MiB board default while a
  failed probe falls back to the configured 8 MiB.  littlefs lives at flash
  `0x80000` (8 MiB part: 1920 4 KiB blocks; 4 MiB part: 896).
- Watchdogs: TIMG0 WDT (`0x60008048`) and LP_WDT (`0x600B1C00`) are cleared
  and the LP super-watchdog auto-feed is enabled at boot.
- Software reboot: `LP_AON_SYS_CFG` bit 31 (`0x600B1034`), observed as
  `rst:0x3 (LP_SW_HPSYS)`.
- RGB LED: one WS2812 pixel on GPIO8 (the dual-Type-C CH343P carrier's
  on-board LED; its resistor strap selects on-board vs external LED).  It is
  exposed as `rgb0` in `/proc/dev` and `/dev/rgb0`; `rgb red|green|blue|white|
  RRGGBB|off` sets a colour, and `echo ff8000 > /dev/rgb0` uses the device file
  directly.  The frame is sent with the C3-calibrated timing loop in
  `.text.iram` (GPIO8 is held low before the first frame because it is a
  strapping pin with a pull-up).  By default the LED runs a status animation:
  a slow blue/cyan breath while idle, and a ~5 Hz red flash while console
  bytes move on UART0 or USJ (TX or RX) and for 200 ms after the last byte.
  The 1 kHz tick refreshes it at ~30 Hz and sends only changed frames.  A
  manual colour write overrides the animation until `rgb auto` or reset.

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

## ADC1

`drivers/adc/esp32c6/adc.c` drives the single 12-bit SAR ADC on
`GPIO0..GPIO6` (channels 0..6), 12 dB attenuation (~0..3.3 V).  `/proc/dev`
lists `adc0..adc6`, `adc` samples all channels, `adc <ch>` reads one, and
`/dev/adc0..6` are device nodes.

The C6 needs several non-obvious bring-up steps that a bare ROM boot does not
provide:

- The analog front end is in the modem power domain, so the driver opens the
  modem APB / I2C-master / LP-APB clock gates in PMU_ACTIVE, latches the modem
  ICG code (IMM update) and enables `FE_APB`/`FE_80M`.
- The SAR front end is clocked from `PLL_F80M`.  The board platform's
  `c6_pll_enable()` brings BBPLL (480 MHz) up at boot through the analog I2C
  master (`0x600AF800`) and powers the HP active bias/regulator
  (`PMU_HP_ACTIVE_BIAS`, `PMU_HP_ACTIVE_HP_REGULATOR0`); the ADC driver
  reuses that PLL and only configures its own SARADC clock mux.
- SAR power is forced by software (`APB_SARADC_CTRL.XPD_SAR_FORCE = 3`) with
  `saradc2_pwdet_drv` (bit 29) left **clear**.  Forcing SAR power through PWDET
  left every conversion railed at 4081 on this board.
- The offset trim (`INITIAL_CODE`) is in the internal I2C SAR registers
  (slave `0x69`), not eFuse.  Self-calibration runs at boot on channel `0xF`
  with `ENCAL_GND` asserted and stores the 12-bit code.

ADC pins must be high-Z for analog sampling (`MCU_SEL=1`, `FUN_IE=0`, no
pulls); the driver applies that on first use.  A plain digital output can
still drive the pad and the ADC reads it (useful for `accept.py`).

## SPI2, I2C and PWM

The protocol cores are shared across the ESP32 ports:
`drivers/i2c/bitbang/i2c.c`, `drivers/spi/gpspi/spi.c` and
`drivers/pwm/ledc/pwm.c`.  This chip's register/clock backends live in
`drivers/spi/esp32c6/gpspi_hw.c` and `drivers/pwm/esp32c6/ledc_hw.c`;
`board/esp32c6-generic/board_internal.h` holds the register/memmap header
and the pin assignment macros (`TOS_SPI_*`, `TOS_I2C_*`, `TOS_PWM_PIN_OK`).

- **SPI** (`drivers/spi/gpspi/spi.c`, C6 backend
  `drivers/spi/esp32c6/gpspi_hw.c`): SPI2 at `0x60081000`, master,
  modes 0..3, divider
  2..64 from the 40 MHz XTAL source; `mode 4` is the
  userland "internal loopback" convention (FSPIQ input routed from the MOSI
  pad, no jumper needed).  Pins: SCK = GPIO4, MOSI = GPIO5, MISO = GPIO2;
  chip select is a caller-owned GPIO (`spi send/loop` pass it, or `-1`).
  `spi loopback 0 1000000` returns `55 aa 00 ff`.
- **I2C** (`drivers/i2c/bitbang/i2c.c`): bit-banged master on SDA = GPIO6,
  SCL = GPIO7 (open-drain
  style with internal pull-ups, clock stretching bounded).  `i2c scan 0`
  probes 0x08..0x77; `i2c read/write` use the same bus.  GPIO6 doubles as
  ADC1 channel 6, so do not sample `adc 6` while I2C is wired.
- **PWM** (`drivers/pwm/ledc/pwm.c`, C6 backend
  `drivers/pwm/esp32c6/ledc_hw.c`): LEDC at `0x60007000`, 6 channels
  (0..5) on 4 timers
  (0..3), 20-bit resolution, 40 MHz XTAL source.  Pin -> channel = `gpio % 6`,
  timer = channel % 4; allowed pins 0..23 except the USB PHY (12/13) and
  UART0 console (16/17).  `pwm 10 1000 50` / `pwm 10 off`.

## USB-Serial/JTAG secondary console

`platform.c` wires the shared `drivers/serial/usj` driver at `0x6000F000`
(interrupt mode, source 48 -> CPU line 4) through `console_sink`, so the
UART0 (CH343) and native USB CDC consoles can both be active.  `usb0` is
listed in `/proc/dev`.  The native USB pair (GPIO12/13) enumerates as
`303A:1001` (COM12 on the test host); boot log, host commands, dual
UART0+USB consoles and `xfer` 1024..65536 B put/get have been verified
on hardware (`scripts/esp-c6/accept.py --usb-port COM12`,
`scripts/esp-c3/transtest.py COM12 --dtr --no-reset`).

## Build and flash

```bash
go run ./cmd/tos build -target esp32c6-generic
python scripts/esp-c6/flash.py -p COM11 --build
python scripts/esp-c6/accept.py -p COM11
python scripts/esp-c6/accept.py -p COM11 --usb-port COM12
```

Outputs: `build/tinyos-esp32c6-generic.bin` (kernel image at flash 0, with
the XIP blob at 0x4000), `build/tinyos-ramdisk-esp32c6-generic.bin` (littlefs
at flash 0x80000) and `build/tinyos-esp32c6-generic-full.bin` (both in one
file).

## Not implemented yet

WiFi/BLE (no radio stack on any TinyOS target); the BOOT button is not yet a
`key0` device in the board table (the RGB LED is wired as above).

## Not verified on hardware

Flash detection has only been exercised on the 8 MiB reference module
(JEDEC `C8 40 17`); a 4 MiB module run is NOT RUN.  The 4 MiB path follows
the same JEDEC capacity decode as the ESP32-C3 port (`0x16` -> 4 MiB) and
the kernel clamps the filesystem to the smaller detected size.
