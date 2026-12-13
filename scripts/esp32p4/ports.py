"""Which COM port is which on the WT9932P4-TINY board.

The host assigns COM numbers and they drift across re-plugs and across
machines, so the scripts identify the port by USB identity instead - the same
approach scripts/rp2040/accept.py already uses for the Pico.

    usj     303A:1001  the chip's own USB-Serial/JTAG.  ROM download mode,
                       JTAG, and the CDC channel esptool talks over.
                       This host: COM35
    uart0   1A86:55D3  the CH343 bridge wired to GPIO37/38.  UART0 is the
                       board's console since P4_CONSOLE_USJ 0, so this is
                       where the shell prompt and accept.py belong.
                       This host: COM19

-s / --port still overrides, which is what a second board on the same host
needs.
"""

import serial.tools.list_ports as list_ports

IDS = {
    "usj": (0x303A, 0x1001),
    "uart0": (0x1A86, 0x55D3),
}

HELP = "default: auto-detect by USB id (%04X:%04X)"


def find(kind):
    vid, pid = IDS[kind]
    for p in list_ports.comports():
        if p.vid == vid and p.pid == pid:
            return p.device
    return None


def resolve(explicit, kind):
    if explicit:
        return explicit
    got = find(kind)
    if got:
        return got
    raise SystemExit("no %s port found (USB %04X:%04X); pass -p" %
                     ((kind,) + IDS[kind]))