"""USBPcap capture around a `piperace 3 1` stall, for OPEN-ITEMS §40.

Run this in an ADMINISTRATOR PowerShell/CMD (USBPcap needs admin to attach
its UpperFilters driver).  It:
  1. starts USBPcapCMD on EVERY root hub (1..4), so the P4's hub is covered
     without guessing the number,
  2. runs `piperace 3 1` on COM35 to reproduce the stall,
  3. waits 8s, sends one CR (OUT still works), waits 2s,
  4. stops all captures and reports the pcap sizes.

Note: USBPcap captures URB submit/complete events, not raw bus tokens, so it
cannot show the DATA0/DATA1 toggle PID directly.  What it does show is the
URB-level equivalent of a toggle stall: an IN URB submitted but never
completed (device NAKing every token), then completed only after the CR.

Usage (admin terminal):
  <abs-python> scripts/esp32p4/usbcap_run.py [COM-port] [out-prefix]
"""
import ctypes
import os
import subprocess
import sys
import time

USBPcap = r"C:\Program Files\USBPcap\USBPcapCMD.exe"
HUBS = range(1, 5)


def is_admin():
    try:
        return ctypes.windll.shell32.IsUserAnAdmin() != 0
    except Exception:
        return False


def main():
    port = sys.argv[1] if len(sys.argv) > 1 else "COM35"
    prefix = sys.argv[2] if len(sys.argv) > 2 else os.path.join(
        os.path.dirname(os.path.abspath(__file__)), "..", "..", "build", "diag",
        "p4-piperace-hub")
    prefix = os.path.abspath(prefix)

    if not is_admin():
        print("ERROR: NOT running as Administrator. USBPcap needs admin.")
        print("Open an administrator PowerShell/CMD and run this again.")
        return 1
    print("admin: OK")

    try:
        import serial
    except ImportError:
        print("ERROR: pyserial not installed for this Python.")
        return 1

    outdir = os.path.dirname(prefix)
    os.makedirs(outdir, exist_ok=True)

    caps = []
    for hub in HUBS:
        out = "%s%d.pcap" % (prefix, hub)
        cmd = [USBPcap, "-d", r"\\.\USBPcap%d" % hub,
               "-o", out, "-s", "128", "-b", "65536", "-A"]
        try:
            p = subprocess.Popen(cmd, stdout=subprocess.PIPE,
                                 stderr=subprocess.STDOUT)
        except Exception as e:
            print("hub %d: start failed: %s" % (hub, e))
            continue
        caps.append((hub, out, p))
        print("hub %d: capture started pid %d -> %s" % (hub, p.pid, out))
    if not caps:
        print("ERROR: no USBPcap instance could be started.")
        return 1
    time.sleep(1.0)
    for hub, out, p in caps:
        if p.poll() is not None:
            o = p.communicate()[0]
            print("hub %d exited early: %s" % (
                hub, o[:200].decode("utf-8", "replace")))

    s = serial.Serial(port, 115200, timeout=0.1, write_timeout=2.0)
    time.sleep(1.5)
    s.reset_input_buffer()

    def drain(sec):
        end = time.time() + sec
        buf = bytearray()
        while time.time() < end:
            try:
                if s.in_waiting:
                    buf += s.read(s.in_waiting)
                else:
                    time.sleep(0.01)
            except Exception:
                time.sleep(0.05)
        return buf.decode("utf-8", "replace")

    s.write(b"cat /proc/uptime\r\n")
    print("shell:", repr(drain(2)[-80:]))

    print(">>> piperace 3 1")
    s.write(b"piperace 3 1\r\n")
    out1 = drain(8)
    print("before CR:", repr(out1[-300:]))

    print(">>> CR")
    try:
        s.write(b"\r")
    except Exception as e:
        print("CR write failed:", e)
    out2 = drain(3)
    print("after CR:", repr(out2[-300:]))
    s.close()

    for hub, out, p in caps:
        p.terminate()
        try:
            o = p.communicate(timeout=8)[0]
            if o:
                print("hub %d output: %s" % (
                    hub, o[:200].decode("utf-8", "replace")))
        except subprocess.TimeoutExpired:
            p.kill()
            p.communicate()
        size = os.path.getsize(out) if os.path.exists(out) else -1
        print("hub %d pcap: %s (%d bytes)" % (hub, out, size))

    print("DONE. Give the non-empty pcap(s) to the assistant for analysis.")
    return 0


if __name__ == "__main__":
    sys.exit(main())
