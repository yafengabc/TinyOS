"""Parse a USBPcap .pcap and print the bulk IN/OUT URB timeline.

Focused on the ESP32-P4 CDC-ACM interface:
  ep 0x81 = CDC bulk IN,  ep 0x01 = CDC bulk OUT
  ep 0x82 = JTAG interrupt IN
  func 9 = URB_FUNCTION_BULK_OR_INTERRUPT_TRANSFER
  info 0 = SUBMIT, 1 = COMPLETE
  status 0xc0010000 = STATUS_CANCELLED (URB never completed normally)

Usage: python scripts/esp32p4/usbcap_parse.py <file.pcap>
"""
import struct
import sys

USBP_HDR = "HQIH BHHBBI".replace(" ", "")  # 27 bytes, no endian prefix


def main():
    path = sys.argv[1] if len(sys.argv) > 1 else (
        "build/diag/p4-piperace-hub2.pcap")
    data = open(path, "rb").read()
    magic = data[:4]
    endian = "<" if magic == b"\xd4\xc3\xb2\xa1" else ">"
    off = 24  # pcap global header
    t0 = None
    n = 0
    while off + 16 <= len(data):
        ts_sec, ts_usec, incl, orig = struct.unpack(endian + "IIII", data[off:off + 16])
        off += 16
        pkt = data[off:off + incl]
        off += incl
        if len(pkt) < 27:
            continue
        hl, irp, status, func, info, bus, dev, ep, xfer, dlen = struct.unpack(
            endian + USBP_HDR, pkt[:27])
        payload = pkt[hl:hl + min(dlen, 48)]
        if t0 is None:
            t0 = ts_sec + ts_usec / 1e6
        t = ts_sec + ts_usec / 1e6 - t0
        n += 1
        tag = "CMP" if info == 1 else "SUB"
        st = "OK" if status == 0 else ("CANCELLED" if status == 0xC0010000
                                       else "0x%08x" % status)
        txt = ""
        if ep in (0x81, 0x01) and dlen:
            txt = " " + repr(payload.decode("ascii", "replace")[:40])
        print("%2d %9.6f %s ep=0x%02x dlen=%-3d %-9s%s" % (
            n, t, tag, ep, dlen, st, txt))
    print("packets:", n)


if __name__ == "__main__":
    main()
