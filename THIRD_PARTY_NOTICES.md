# Third-party notices

TinyOS contains code and headers from the projects below.  Each component
remains under its own license; the TinyOS project does not relicense it.
The full license texts are in `LICENSES/`.

| Component | Location | Copyright / version | License |
| --- | --- | --- | --- |
| littlefs | `third_party/littlefs/` | littlefs authors 2022, Arm 2017; 2.9.3 | BSD-3-Clause |
| TinyUSB | `third_party/tinyusb/` | Ha Thach 2019 / contributors; 0.18.0 | MIT |
| ESP32-C3 SoC headers | `third_party/esp32c3-soc/` | Espressif 2018-2025 | Apache-2.0 OR MIT (used under MIT) |
| ESP32-C3 Wi-Fi OSI header | `drivers/wifi/esp32c3/wifi_osi.h` | Espressif 2018-2023 | Apache-2.0 |
| Pawn Abstract Machine | `user/pvm/` | CompuPhase 1997-2024 | Apache-2.0 (see `user/pvm/osdefs.h` for the no-restriction platform header) |
| Protothreads (macro model) | `user/pt.h` | SICS 2004-2005; Adam Dunkels | BSD-3-Clause |
| goc32 / toscc | `goc32/` | yafeng 2026 | MIT (see `goc32/LICENSE`) |
| CoreMark | `user/coremark/` | EEMBC 2018 | EEMBC Acceptable Use Agreement + Apache-2.0 (see `user/coremark/LICENSE.md`) |
| Pico boot2 binary | `board/rpi-pico/boot2.bin` | Raspberry Pi (Trading) Ltd. 2020 | BSD-3-Clause |
| pico-sdk register/clock reference | `board/rp2350-generic/*.h`, `board/rp2350rv-generic/*.h` | constants reimplemented from pico-sdk/datasheet | No copied code; pico-sdk is BSD-3-Clause where a value/sequence originated there |

## littlefs

```text
Copyright (c) 2022, The littlefs authors.
Copyright (c) 2017, Arm Limited. All rights reserved.
SPDX-License-Identifier: BSD-3-Clause
```

The files in `third_party/littlefs/` are the littlefs v2.9.3 sources
(`LFS_VERSION 0x00020009`).  License text: `LICENSES/BSD-3-Clause.txt`.

## TinyUSB

```text
Copyright (c) 2019 Ha Thach (tinyusb.org)
Copyright (c) 2020 Raspberry Pi (Trading) Ltd.
Copyright (c) 2020-2022 the TinyUSB contributors
```

The files in `third_party/tinyusb/` are TinyUSB 0.18.0 and its RP2040 port.
Some files carry their own copyright lines in the source header; those
notices are retained.  License text: `LICENSES/MIT.txt`.

## ESP32-C3 headers

`third_party/esp32c3-soc/` carries `Apache-2.0 OR MIT`; this tree uses the
**MIT** option of that dual license.  License text: `LICENSES/MIT.txt`.

`drivers/wifi/esp32c3/wifi_osi.h` is Apache-2.0 only:

```text
SPDX-FileCopyrightText: 2018-2023 Espressif Systems (Shanghai) CO LTD
SPDX-License-Identifier: Apache-2.0
```

License text: `LICENSES/Apache-2.0.txt`.

## Pawn Abstract Machine (user/pvm)

`user/pvm/amx.c` and `amx.h` are the Pawn Abstract Machine by CompuPhase,
Apache-2.0.  `user/pvm/osdefs.h` says "No usage restrictions, no warranties";
the rest of the Pawn files retain their own headers.  License text:
`LICENSES/Apache-2.0.txt`.

## Protothreads

`user/pt.h` is a compact TinyOS reimplementation, not a vendored copy of the
upstream library.  The `PT_*` macro names and the `switch` / `__LINE__`
continuation technique follow Adam Dunkels' protothreads:

```text
Copyright (c) 2004-2005, Swedish Institute of Computer Science.
All rights reserved.
BSD-3-Clause
```

License text: `LICENSES/BSD-3-Clause.txt`.

## goc32 / toscc

`goc32/` is the TinyOS user-space C compiler (`toscc`).  Its own license is
in `goc32/LICENSE` (MIT).

## CoreMark

`user/coremark/` carries the EEMBC CoreMark Acceptable Use Agreement and the
Apache-2.0 terms in `user/coremark/LICENSE.md`; do not relicense it under the
TinyOS terms.  License text for the Apache-2.0 part:
`LICENSES/Apache-2.0.txt`.

## Pico boot2 binary

`board/rpi-pico/boot2.bin` is the Raspberry Pi pico-sdk stage-2 boot block:

```text
Copyright (c) 2020 Raspberry Pi (Trading) Ltd.
BSD-3-Clause
```

License text: `LICENSES/BSD-3-Clause.txt`.

## pico-sdk register/clock references

The RP2350 headers and comments cite pico-sdk and the RP2350 datasheet for
register layouts and clock sequences; the values are reimplemented in this
tree rather than copied as a source file.  Where a sequence originated in
pico-sdk, pico-sdk is BSD-3-Clause by Raspberry Pi (Trading) Ltd.
