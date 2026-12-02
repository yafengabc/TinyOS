#!/usr/bin/env python3
"""Ctrl-D probe for the RP2040: watch UART0 while sending Ctrl-D over the CDC.

bootsel_enter_rom() prints "[bootsel] ROM reset_usb_boot()" straight to the
UART0 hardware before handing the chip to the ROM, so this tells the two
failure modes apart:

  line seen    -> the request reached bootsel_enter_rom(), so the chip is past
                  our code and the USB re-enumeration after the ROM call is
                  what fails (needs SWD to look at the DPRAM state);
  line absent  -> the request was never serviced (flag raised on core 1 and no
                  core-0 tick ran, or the byte was never read), which is a
                  scheduler/console problem, not a ROM one.

Usage:
  python scripts/rp2040/ctrl_d_probe.py --cdc COM29 --uart COM19 [--no-uart-use]

--no-uart-use skips opening UART0 before the Ctrl-D, which is the control run
(that combination is what reaches BOOTSEL).
"""
import argparse
import os
import string
import threading
import time

import serial
import serial.tools.list_ports


def uf2_volume():
    for d in string.ascii_uppercase:
        try:
            if os.path.exists(d + ":\\INFO_UF2.TXT"):
                return d
        except OSError:
            pass
    return None


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--cdc", default="COM29")
    ap.add_argument("--uart", default="COM19")
    ap.add_argument("--no-uart-use", action="store_true",
                    help="do not touch UART0 before the Ctrl-D (control run)")
    ap.add_argument("--uart-open-only", action="store_true",
                    help="open UART0 and read it, but send no bytes; separates "
                         "'the port was opened' from 'the board received a byte'")
    ap.add_argument("--uart-break", action="store_true",
                    help="hold TXD low (break) while the port is open: if the hang "
                         "only happens with TXD idle-high, the line is injecting "
                         "level into the board's RX pin")
    ap.add_argument("--seconds", type=float, default=6.0)
    args = ap.parse_args()

    lines = []
    stop = threading.Event()
    uart = None

    if not args.no_uart_use:
        uart = serial.Serial(args.uart, 115200, timeout=0.1)
        uart.dtr = True
        uart.rts = False
        if args.uart_break:
            uart.break_condition = True

        def reader():
            while not stop.is_set():
                try:
                    chunk = uart.read(4096)
                except Exception:
                    return
                if chunk:
                    for ln in chunk.decode("utf-8", "replace").replace("\r", "").split("\n"):
                        if ln.strip():
                            lines.append(ln.strip())

        threading.Thread(target=reader, daemon=True).start()
        time.sleep(0.3)
        if not args.uart_open_only:
            uart.write(b"\r\n")
        time.sleep(0.8)
        print("uart0 lines before ctrl-d: %d" % len(lines))

    print("uf2 before:", uf2_volume())
    try:
        cdc = serial.Serial(args.cdc, 115200, timeout=0.2)
        cdc.dtr = True
        cdc.rts = False
        time.sleep(0.3)
        cdc.write(b"\x04")
        time.sleep(0.4)
        try:
            cdc.close()
        except Exception:
            pass
    except Exception as e:
        print("cdc open failed:", e)

    t0 = time.time()
    while time.time() - t0 < args.seconds:
        vol = uf2_volume()
        if vol:
            print("RESULT: BOOTSEL volume %s after %.1fs" % (vol, time.time() - t0))
            break
        time.sleep(0.2)
    else:
        print("RESULT: no BOOTSEL volume within %.0fs" % args.seconds)

    stop.set()
    time.sleep(0.2)
    if uart is not None:
        try:
            uart.close()
        except Exception:
            pass

    print("--- uart0 captured (%d lines) ---" % len(lines))
    for ln in lines[-40:]:
        print("  " + ln)
    bootsel = [ln for ln in lines if "[bootsel]" in ln]
    print("--- bootsel lines: %d ---" % len(bootsel))
    for ln in bootsel:
        print("  " + ln)

    ports = [(p.device, p.vid) for p in serial.tools.list_ports.comports()]
    print("ports now:", [p for p in ports if p[1] in (0x2E8A, 0x1A86)])


if __name__ == "__main__":
    main()
