# scripts

The emulator / QEMU test harness lives in `cmd/tostest` (Go), not here:

    tostest smoke    QEMU TCP-serial smoke (was scripts/smoke.ps1)
    tostest compat   cross-target compatibility (was scripts/compat.ps1)
    tostest emu      build/smoke an rv32emu-c checkout (was scripts/emu.py)
    tostest emutest  full functional pass on RV32EMU-C (was scripts/esp-c3/emutest.py)
    tostest bench    guest bench timing on RV32EMU-C / QEMU (was scripts/bench.py + benchtime.py)

Only `esp-c3/` and `esp32p4/` remain here: **real-hardware** bring-up and
acceptance for the ESP32-C3 and ESP32-P4 boards.  They stay in Python (plus
the small probe shells in the same directory) on purpose — esptool and
pyserial are the ESP ecosystem standard, the chips can only be flashed through
the download-mode protocol, and there is no Go equivalent worth depending on.
`esp32p4/flash.py` is the P4 flash path: the kernel disables the USB-Serial/
JTAG chip reset so that closing a terminal cannot reboot the board, and it
recognises esptool's download request (DTR pulse + the `0xC0` SYNC byte)
instead, so the script needs no OpenOCD; `--openocd PATH` keeps the JTAG path
for a hung application.  A wedged console now needs a power cycle: the
`rescue.py` Ctrl-\ re-enumeration was removed in 2026-12-14 (it never fixed
the kernel-side stall it was added for and fired every 15 s with no reader,
OPEN-ITEMS section 49).
Everything a porter needs for build and CI is Go + a C toolchain; the board
scripts are the one documented exception (see README.md "环境准备").
