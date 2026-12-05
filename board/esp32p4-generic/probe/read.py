#!/usr/bin/env python3
"""Read the ESP32-P4 probe console without resetting the chip.

Opening the USB-Serial/JTAG port with DTR/RTS asserted makes the P4 reset
(rst:0x17 CHIP_USB_UART_RESET) and can look like "no output".  Deassert both
before and after opening.

    python read.py COM9 5
"""

import sys
import time

import serial

port = sys.argv[1] if len(sys.argv) > 1 else "COM9"
seconds = float(sys.argv[2]) if len(sys.argv) > 2 else 5.0

s = serial.Serial(port, 115200, timeout=0.2, dsrdtr=False, rtscts=False)
s.dtr = False
s.rts = False
time.sleep(1.0)

end = time.time() + seconds
buf = bytearray()
while time.time() < end:
    buf += s.read(256)
s.close()

print("bytes:", len(buf))
sys.stdout.write(buf.decode("utf-8", "replace"))
