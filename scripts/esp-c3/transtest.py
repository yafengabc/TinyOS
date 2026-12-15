#!/usr/bin/env python3
"""Regression test for the console file-transfer path (xfer + the usj console).

Why this exists
---------------
The native USB-Serial/JTAG console (usj) used to block with interrupts off
while waiting for a USB host: with nothing plugged in, every console byte spun
~40000 iterations, and because the kernel prints from inside a trap (interrupts
disabled) that starved the UART0 receive FIFO and truncated incoming file
transfers.  The symptom was "tosput stuck at chunk 0" -- see docs/OPEN-ITEMS.md
item 10 and docs/FILE-TRANSFER.md.  The fix made the console never block on
USB (a 1 KiB ring drained by the SERIAL_IN_EMPTY interrupt, dropping like a full
UART transmitter when no host reads).

This test is the guard against that regressing: it speaks the xfer protocol over
the wired console (COM4 / UART0) and checks the board-computed CRC32 of every
transferred file against the host's.  Crucially, even though the bytes arrive
over UART0, *every* board-side print (READY / ACK / DONE) is also pushed through
usj_putc(); so if usj_putc ever goes back to blocking-with-IRQs-off, the UART0
receiver is starved mid-transfer and the CRC check fails.  A large transfer
exercises a sustained ACK storm; a 1-chunk file reproduces the original
chunk-0 stall.  Either way the regression is caught.

Every put is followed by a get of the same path, so both directions of
user/xfer.c are exercised and the file that comes back has to be
byte-identical to the one that went out.

It is a self-contained third implementation of the protocol (the others are
tools/tosput/sender.go on the host and user/xfer.c on the board), which also
cross-checks both of those.

    scripts/esp-c3/transtest.py COM4
    scripts/esp-c3/transtest.py COM4 --sizes 1024,16384,65536
    scripts/esp-c3/transtest.py COM4 --no-reset      # board already booted
    scripts/esp-c3/transtest.py COM29 --dtr --no-reset   # RP2040/Pico 2 CDC
    scripts/esp-c3/transtest.py socket://127.0.0.1:5599 --no-reset   # QEMU

DTR matters: on the native USB CDC console a low DTR reads as "no host" and
the board drops its console output (READY/ACK/DONE all vanish).  The C3
devkit's CH343 instead wires DTR/RTS to the auto-download circuit, which is
why the default is low and CDC ports must pass --dtr.

The board must be flashed with a TinyOS image that contains bin/xfer in its
littlefs ramdisk (rebuild with: go run ./cmd/tos build -target esp32c3-generic).
The QEMU form works on any target image (rv32 is enough) and is the fastest
way to exercise both directions of the protocol without hardware.

Protocol mirror of tools/tosput/sender.go + user/xfer.c
put:
    host: "xfer put <path>\\n"     -> board "READY <chunk>\\n"  (or "ERR ...")
    host: "D <seq> <len> <b64>\\n" -> board "ACK <seq>\\n" / "NAK <seq> ..\\n"
    host: "E <crc32hex>\\n"        -> board "DONE <crc32hex> <total>\\n"
get:
    host: "xfer get <path>\\n"     -> board "READY <chunk> <size>\\n"
    board "D <seq> <len> <b64>\\n" -> host "ACK <seq>\\n"
    board "E <crc32hex> <total>\\n" -> host "OK <crc32hex> <total>\\n"
                                    -> board "DONE <crc32hex> <total>\\n"
Chunks default to 4096 bytes (--chunk), base64 raw (unpadded).  Stop-and-wait: the next chunk is
not sent until the previous ACK lands, because the board is inside write()
programming flash and cannot read while that happens.
"""

import argparse
import base64
import os
import re
import sys
import time
import zlib

import serial
import serial.tools.list_ports as list_ports

PROMPT = b"tos> "
DEFAULT_CHUNK = 4096
MIN_CHUNK = 64
LINE_TIMEOUT = 6.0       # per-line read budget
ACK_WAIT = 6.0           # time to wait for an ACK after a chunk
READY_WAIT = 12.0        # xfer may create + the fs self-test on first use
RETRIES = 4              # chunk retransmits on NAK / lost ACK


def b64_raw(b):
    # Raw (unpadded) base64, exactly what xfer.c decodes and what
    # base64.RawStdEncoding produces on the Go side.
    return base64.b64encode(b).rstrip(b"=").decode("ascii")


def is_native_cdc(port):
    """True for the native USB-Serial/JTAG / USB CDC ports (RP2 2e8a,
    ESP32-C3/S3/P4 303a).  USB-UART bridges (1a86 CH340/CH343, ...) are
    paced by the baud rate instead: their small FIFO drops bytes when the
    host writes a 4 KiB chunk at USB speed into a 115200 line."""
    if "://" in port:
        return False
    try:
        for p in list_ports.comports():
            if p.device == port and p.vid in (0x2E8A, 0x303A):
                return True
    except Exception:
        pass
    return False


class Board:
    def __init__(self, port, baud=115200, dtr=False, chunk=DEFAULT_CHUNK):
        self.chunk = chunk
        self.baud = baud
        self.is_cdc = is_native_cdc(port)
        # pyserial's URL form also accepts a QEMU chardev:
        #   socket://127.0.0.1:5599
        # 2 ms, not 100: pyserial's read(n) returns when n bytes arrived *or*
        # the timeout expires, so the timeout is the latency floor of every
        # block read.  The buffer below makes partial reads free.
        if "://" in port:
            self.s = serial.serial_for_url(port, baudrate=baud, timeout=0.002)
            self.socket = True
        else:
            self.s = serial.Serial(port, baud, timeout=0.002)
            self.socket = False
        # Bytes the port delivered beyond what the last line needed.  Read in
        # blocks: read(1) is a driver round trip per character, and a 1377-
        # byte xfer line paid 1377 of them on top of the USB transfer itself.
        self.rx = bytearray()
        try:
            # DTR low means "no host" to the native USB CDC console, which
            # then drops output.  The C3 devkit's CH343 needs it low (it is
            # wired to the auto-download circuit), hence the flag.
            self.s.dtr = bool(dtr)
            self.s.rts = False
        except (AttributeError, OSError):
            pass                     # socket:// has no modem lines

    def reset(self, settle=0.3):
        # RTS pulse == EN on the devkit's auto-download circuit.  A socket
        # session has no such line, and QEMU already starts the guest when
        # the client connects (server=on,wait=on).
        try:
            self.s.rts = True
        except (AttributeError, OSError):
            return
        time.sleep(0.15)
        self.s.reset_input_buffer()
        self.rx.clear()
        self.s.rts = False
        time.sleep(settle)

    def close(self):
        self.s.close()

    def _read_more(self):
        """Move whatever the port has into self.rx."""
        chunk = self.s.read(4096)
        if chunk:
            self.rx += chunk
            return True
        return False

    def _take_line(self):
        """Pop one line from self.rx, or None when it holds no newline."""
        i = self.rx.find(b"\n")
        if i < 0:
            return None
        line = bytes(self.rx[:i])
        del self.rx[:i + 1]
        return line.decode("utf-8", "replace").rstrip("\r")

    def read_line(self, timeout):
        """Return one \\n-terminated line (newline stripped), or None on
        timeout.  CRLF is normalised to LF by the line discipline."""
        end = time.time() + timeout
        while time.time() < end:
            line = self._take_line()
            if line is not None:
                return line
            self._read_more()
        return None

    def read_until_prompt(self, timeout=20.0):
        buf = bytearray()
        end = time.time() + timeout
        while time.time() < end:
            if self.rx:
                buf += self.rx
                self.rx.clear()
            if buf.rstrip().endswith(PROMPT):
                break
            self._read_more()
        return buf.decode("utf-8", "replace")

    def write_paced(self, data, piece=None, gap=None):
        """Send a protocol line in small writes with tiny gaps.  Mirrors
        sender.go: 128 bytes per 2 ms (~64 KiB/s) is the default now that
        xfer reads a 128-byte block per syscall instead of one byte at a
        time; the 128-byte CDC FIFO plus the tty's 512-byte raw queue keep
        up at that cadence.  A socket session has no baud rate, so QEMU
        hands the whole write to the 16550 at once and its 16-byte FIFO
        overruns on anything larger; 8-byte pieces keep the model alive.
        XFER_PIECE/XFER_GAP override the cadence for tests.  A USB-UART
        bridge cannot swallow 64 KiB/s into a 115200 line: the host must pace
        at the wire rate or the bridge's FIFO drops the start of the line -
        measured on the C3 CH340K, where the default 128 B / 2 ms cadence
        lost the first 213 bytes of a 1024-byte chunk at 115200 (NAK r1
        n=1162).  32-byte pieces with a 5 ms floor also pass the 1 Mbaud
        CH340K case (128 B / 2 ms still lost the first 384 bytes there)."""
        if piece is None:
            env_piece = int(os.environ.get("XFER_PIECE", "0"))
            if env_piece > 0:
                piece = env_piece
            elif self.socket:
                piece = 8
            elif self.is_cdc:
                piece = 128
            else:
                piece = 32
        if gap is None:
            env_gap = os.environ.get("XFER_GAP")
            if env_gap:
                gap = float(env_gap)
            elif self.socket:
                gap = 0.005
            elif self.is_cdc:
                gap = 0.002
            else:
                wire = piece * 10.0 / max(self.baud, 1)
                gap = max(0.005, wire * 1.5)
        for off in range(0, len(data), piece):
            end = min(off + piece, len(data))
            self.s.write(data[off:end])
            if end < len(data):
                time.sleep(gap)

    def recover(self):
        """Stop a stuck xfer and wait out the tty's one-second held ^C.
        Sending ^C and immediately starting a new program would deliver the
        held key to that program (the tty keeps it for 100 ticks when no
        task is reading), which looks like a spontaneous kill."""
        self.s.write(b"\x03")
        time.sleep(1.3)
        self.s.write(b"\n")
        return self.read_until_prompt(10.0)

    def expect(self, pred, timeout):
        """Read lines until pred(line) is true, or return None on timeout."""
        end = time.time() + timeout
        while time.time() < end:
            line = self.read_line(0.5)
            if line is None:
                continue
            if pred(line):
                return line
        return None

    def transfer(self, data, remote):
        """Run the xfer put protocol for `data`, returning (ok, detail)."""
        crc = zlib.crc32(data) & 0xFFFFFFFF
        total = len(data)

        self.s.write(("xfer put %s %d\n" % (remote, self.chunk)).encode())
        line = self.expect(lambda l: l.startswith("READY") or l.startswith("ERR")
                           or "not found" in l,
                           READY_WAIT)
        if line is None:
            return False, "no READY from xfer (is bin/xfer in the image?)"
        if "not found" in line:
            return False, "bin/xfer is missing from the image: " + line
        if line.startswith("ERR"):
            return False, "board: " + line
        # READY carries the board's chunk size: the kernel and the user
        # programs are flashed separately, so a stale filesystem image is a
        # real possibility and it fails exactly like lost bytes (line
        # truncated at the old LINE_MAX, NAK r1 mid-base64).  Check it here
        # so the failure names the cause instead of looking like a UART bug.
        fields = line.split()
        if len(fields) < 2:
            return False, "board's xfer does not report its chunk size: " \
                          "stale filesystem image, flash without --keep-fs"
        try:
            chunk = int(fields[1])
        except ValueError:
            return False, "bad chunk size in READY: %r" % line
        if chunk < MIN_CHUNK or chunk > self.chunk:
            return False, "board's xfer speaks %d-byte chunks, host asked for " \
                          "at most %d: stale filesystem image, flash without " \
                          "--keep-fs" % (chunk, self.chunk)
        self.chunk = chunk

        for seq in range(0, (total + chunk - 1) // chunk):
            block = data[seq * chunk:(seq + 1) * chunk]
            payload = ("D %d %d %s\n" % (seq, len(block), b64_raw(block))).encode()
            ok = False
            last = ""
            for _ in range(RETRIES):
                self.write_paced(payload)
                resp = self.expect(
                    lambda l, s=seq: l == ("ACK %d" % s)
                    or l.startswith("NAK") or l.startswith("ERR"),
                    ACK_WAIT)
                if resp is None:
                    last = "timeout waiting for ACK %d" % seq
                    continue
                if resp == ("ACK %d" % seq):
                    ok = True
                    break
                last = resp  # NAK / ERR -> retransmit same chunk
            if not ok:
                return False, "chunk %d: %s" % (seq, last)

        self.s.write(("E %08x\n" % crc).encode())
        done = self.expect(lambda l: l.startswith("DONE") or l.startswith("ERR"),
                           ACK_WAIT)
        if done is None:
            return False, "no DONE from xfer"
        if done.startswith("ERR"):
            return False, "board: " + done
        m = re.match(r"DONE ([0-9a-fA-F]{8}) (\d+)", done)
        if not m:
            return False, "bad DONE line: %r" % done
        got_crc = int(m.group(1), 16)
        got_total = int(m.group(2))
        if got_crc != crc:
            return False, "crc mismatch board=%08x host=%08x" % (got_crc, crc)
        if got_total != total:
            return False, "size mismatch board=%d host=%d" % (got_total, total)
        return True, "crc32 %08x, %d bytes" % (crc, total)

    def fetch(self, remote):
        """Run xfer get and return (ok, bytes, detail).  The caller compares
        the bytes; this only enforces the protocol and the CRC the board
        reports, which is the same number the put side wrote."""
        self.s.write(("xfer get %s %d\n" % (remote, self.chunk)).encode())
        line = self.expect(lambda l: l.startswith("READY") or l.startswith("ERR")
                           or "not found" in l, READY_WAIT)
        if line is None:
            return False, None, "no READY from xfer get"
        if "not found" in line:
            return False, None, "bin/xfer is missing from the image: " + line
        if line.startswith("ERR"):
            return False, None, "board: " + line
        fields = line.split()
        if len(fields) < 3:
            return False, None, "get READY does not carry a size: %r" % line
        try:
            chunk = int(fields[1])
        except ValueError:
            return False, None, "bad chunk size in READY: %r" % line
        if chunk < MIN_CHUNK or chunk > self.chunk:
            return False, None, "board's xfer get speaks %d-byte chunks, host " \
                                "asked for at most %d" % (chunk, self.chunk)
        self.chunk = chunk
        board_size = int(fields[2])

        data = bytearray()
        seq = 0
        misses = 0
        while True:
            line = self.expect(lambda l: l.startswith("D ") or l.startswith("E ")
                               or l.startswith("ERR"), READY_WAIT)
            if line is None:
                # No frame arrived: nudge the board with a NAK so it knows
                # its last chunk was not taken, then retry the wait.
                misses += 1
                if misses > RETRIES:
                    return False, None, "get stalled at chunk %d" % seq
                self.s.write(("NAK %d\n" % seq).encode())
                continue
            misses = 0
            if line.startswith("ERR"):
                return False, None, "board: " + line
            if line.startswith("E "):
                m = re.match(r"E ([0-9a-fA-F]{8}) (\d+)$", line)
                if not m:
                    return False, None, "bad E line: %r" % line
                got_crc = int(m.group(1), 16)
                got_total = int(m.group(2))
                crc = zlib.crc32(bytes(data)) & 0xFFFFFFFF
                if got_total != len(data) or got_total != board_size:
                    self.s.write(("FAIL size %d\n" % len(data)).encode())
                    return False, None, "size mismatch board=%d got=%d READY=%d" \
                                        % (got_total, len(data), board_size)
                if got_crc != crc:
                    self.s.write(("FAIL crc %08x\n" % crc).encode())
                    return False, None, "crc mismatch board=%08x host=%08x" \
                                        % (got_crc, crc)
                self.s.write(("OK %08x %d\n" % (got_crc, got_total)).encode())
                done = self.expect(
                    lambda l: l.startswith("DONE") or l.startswith("ERR"), ACK_WAIT)
                if done is None:
                    return False, None, "no DONE from xfer get"
                if done.startswith("ERR"):
                    return False, None, "board: " + done
                return True, bytes(data), "crc32 %08x, %d bytes" % (crc, len(data))

            m = re.match(r"D (\d+) (\d+) ([A-Za-z0-9+/]+)$", line)
            if not m:
                self.s.write(("NAK %d\n" % seq).encode())
                continue
            nseq, blen = int(m.group(1)), int(m.group(2))
            raw = m.group(3)
            block = base64.b64decode(raw + "=" * (-len(raw) % 4))
            if nseq < seq:
                self.s.write(("ACK %d\n" % nseq).encode())  # duplicate frame
                continue
            if nseq != seq or len(block) != blen:
                self.s.write(("NAK %d\n" % seq).encode())
                continue
            data += block
            seq += 1
            self.s.write(("ACK %d\n" % nseq).encode())


def main():
    ap = argparse.ArgumentParser(description="esp32c3-generic console file-transfer regression test")
    ap.add_argument("port", nargs="?", default="COM4")
    ap.add_argument("--sizes", default="1024,16384,65536",
                    help="comma-separated file sizes in bytes to transfer")
    ap.add_argument("--remote", default="/transtest.bin",
                    help="remote path the board writes to")
    ap.add_argument("--no-reset", action="store_true")
    ap.add_argument("--dtr", action="store_true",
                    help="assert DTR: required on the native USB CDC console, "
                         "where DTR low makes the board drop console output")
    ap.add_argument("--baud", type=int, default=115200,
                    help="console baud rate (default 115200)")
    ap.add_argument("--chunk", type=int, default=DEFAULT_CHUNK,
                    help="requested xfer chunk size (default %d; the board "
                         "advertises the actual one)" % DEFAULT_CHUNK)
    args = ap.parse_args()

    try:
        sizes = [int(x) for x in args.sizes.split(",") if x.strip()]
    except ValueError:
        print("bad --sizes: %r" % args.sizes, file=sys.stderr)
        return 2
    if not sizes:
        sizes = [1024]

    b = Board(args.port, dtr=args.dtr, baud=args.baud, chunk=args.chunk)
    if not args.no_reset:
        b.reset()
        boot = b.read_until_prompt(25.0)
        if PROMPT.decode() not in boot:
            print("FAIL  board did not reach a shell prompt after reset")
            print("       --- boot tail ---")
            for line in boot.splitlines()[-15:]:
                print("       " + line)
            b.close()
            return 1
    else:
        # An already-booted board may have left its prompt in our buffer; a
        # socket session starts the guest when the client connects, so this
        # also waits out a boot we joined halfway.
        b.s.write(b"\n")
        b.read_until_prompt(25.0)

    # Confirm bin/xfer is in the image before blaming the transfer path.
    b.s.write(b"ls bin\n")
    ls = b.read_until_prompt(10.0)
    if "xfer" not in ls:
        print("FAIL  bin/xfer not found in the ramdisk image")
        print("       rebuild with: go run ./cmd/tos build -target esp32c3-generic")
        print("       --- ls bin ---")
        for line in ls.splitlines():
            if line.strip():
                print("       " + line)
        b.close()
        return 1

    results = []
    for size in sizes:
        data = os.urandom(size)
        t0 = time.time()
        ok, detail = b.transfer(data, args.remote)
        dt = time.time() - t0
        kibs = (size / 1024.0) / dt if dt > 0 else 0.0
        print("PUT   %7d bytes  %.1f KiB/s  %s" % (size, kibs, detail))
        results.append((size, ok, detail))
        if not ok:
            b.recover()
            continue

        t0 = time.time()
        got_ok, got, gdetail = b.fetch(args.remote)
        dt = time.time() - t0
        kibs = (size / 1024.0) / dt if dt > 0 else 0.0
        if not got_ok:
            print("GET   %7d bytes  %.1f KiB/s  %s" % (size, kibs, gdetail))
            results.append((size, False, "get: " + gdetail))
            b.recover()
        elif got != data:
            print("GET   %7d bytes  %.1f KiB/s  byte mismatch" % (size, kibs))
            results.append((size, False, "get: byte mismatch"))
        else:
            print("GET   %7d bytes  %.1f KiB/s  %s round-trip" % (size, kibs, gdetail))
            results.append((size, True, "get: " + gdetail))

    # Tidy up the scratch file (best effort; do not fail on it).
    b.s.write(("rm %s\n" % args.remote).encode())
    b.read_until_prompt(5.0)
    b.close()

    failed = [r for r in results if not r[1]]
    print("\n%d/%d transfer check(s) verified" % (len(results) - len(failed), len(results)))
    return 1 if failed else 0


if __name__ == "__main__":
    sys.exit(main())
