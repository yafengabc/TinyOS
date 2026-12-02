package main

// Sender side of the TinyOS console transfer protocol.
//
// The board runs user/xfer.c; this file speaks its language over a plain
// 115200 8N1 serial port:
//
//	send "xfer put <path>\n"      wait for "READY <chunk>"
//	send "D <seq> <len> <b64>\n"  wait for "ACK <seq>" (or "NAK" -> resend)
//	...
//	send "E <crc32hex>\n"         wait for "DONE <crc32hex> <total>"
//
// A board old enough to have only the receiver is still accepted: when the
// shell reports "exec: 'xfer' not found", the command is retried as
// "rx <path>", which is what that program understood.
//
// The chunk size in READY is the protocol version.  The kernel and the user
// programs are flashed separately (--keep-fs), so a board can easily be
// running an xfer from an older build; a mismatched chunk size means every
// line gets truncated and the protocol degenerates into NAKs that look like
// lost bytes.  Refusing up front turns that into a one-line diagnosis.
//
// Chunks default to 4096 bytes (one ~5461-character base64 line; the board
// advertises the actual size and an older image answers 1024).  Stop-
// and-wait is the protocol: while xfer is inside write() programming a
// flash block, the board is not reading, so the sender must be silent
// until the ACK comes back.

import (
	"encoding/base64"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"os"
	"strconv"
	"strings"
	"time"

	"go.bug.st/serial"
	"go.bug.st/serial/enumerator"
)

const (
	// The board advertises the chunk it will actually use in READY.  Ask
	// for 4 KiB (one ACK per 4 KiB instead of per 1 KiB - the round trip,
	// not the wire, is the transfer's bottleneck); an older image ignores
	// the requested size and answers READY 1024, which this tool accepts
	// and then uses.
	defaultChunk = 4096
	minChunk     = 64
	readyWait    = 8 * time.Second
	ackWait    = 4 * time.Second
	ackRetries = 3
	promptWait = 5 * time.Second
)

var (
	errTimeout = errors.New("timeout")
	errAborted = errors.New("aborted")
)

// Sender owns the port and the line protocol.
type Sender struct {
	port serial.Port
	// rx holds bytes the port delivered beyond what the last line or pattern
	// needed.  Reading one byte at a time is a kernel round trip per
	// character (on Windows every Read opens an overlapped event and issues
	// a ReadFile), which dominated a 1377-byte xfer line; read in blocks and
	// keep the remainder.
	rx       []byte
	chunk    int // the size the board advertised in READY
	maxLine  int // this chunk's largest protocol line, base64 included
	logf     func(format string, args ...interface{})
	progress func(done, total int64)
	cancel   func() bool // returns true when the user asked to abort
}

// isRP2CDC reports whether name is a Raspberry Pi USB CDC port.  Those gate
// console output on DTR: with DTR low the board sees "no host" and drops it.
// The C3 devkit's CH343 is the opposite - DTR/RTS drive its auto-download
// circuit - so the VID is the discriminator, not the port name.
func isRP2CDC(name string) bool {
	ports, err := enumerator.GetDetailedPortsList()
	if err != nil {
		return false
	}
	for _, p := range ports {
		if strings.EqualFold(p.Name, name) && p.IsUSB &&
			strings.EqualFold(strings.TrimPrefix(p.VID, "0x"), "2e8a") {
			return true
		}
	}
	return false
}

func OpenSender(name string, baud, chunk int,
	logf func(string, ...interface{}),
	progress func(int64, int64),
	cancel func() bool) (*Sender, error) {

	if chunk < minChunk {
		chunk = defaultChunk
	}

	mode := &serial.Mode{
		BaudRate: baud,
		DataBits: 8,
		Parity:   serial.NoParity,
		StopBits: serial.OneStopBit,
	}
	p, err := serial.Open(name, mode)
	if err != nil {
		var pe *serial.PortError
		if errors.As(err, &pe) {
			return nil, fmt.Errorf("open %s: %s (code %v)", name, pe, pe.Code())
		}
		return nil, err
	}
	// Deassert RTS immediately: the C3 devkit wires EN/IO0 to DTR/RTS for
	// auto-download, and the pulse from opening the port would otherwise
	// reboot the board out from under the transfer.  DTR is different: the
	// C3 keeps it low, but a native RP2 CDC reads low as "no host" and drops
	// console output, so assert it for the 2e8a VID.
	_ = p.SetDTR(isRP2CDC(name))
	_ = p.SetRTS(false)
	// It resets anyway (the pulse happens inside the driver on open), so
	// give the boot a moment before the first protocol byte goes out.
	time.Sleep(1 * time.Second)
	_ = p.ResetInputBuffer()
	return &Sender{port: p, chunk: chunk, maxLine: chunk*4/3 + 64,
		logf: logf, progress: progress, cancel: cancel}, nil
}

// writePaced sends a protocol line in pieces with small gaps.  When the
// board drained its console from a 100 Hz tick, an unbroken burst longer
// than about 300 characters overran the 128-byte receive FIFO and rx
// never saw the newline; that forced 96 characters every 30 ms and a
// ~1 KiB/s ceiling.  The kernel now hands console input to a blocked
// reader from the receive interrupt (not the next tick) and the raw queue
// is 4 KiB, so most targets accept much larger bursts.
//
// A USB CDC console used to be the exception.  On the RP2040 port the console
// read path entered the USB state machine *per byte* (usb_cdc_poll() plus the
// cross-core lock around tud_cdc_read_char()), from the 1 ms tick with
// interrupts masked.  Draining one tick's worth therefore cost longer than a
// tick: 256 B per 1 ms outran it, the 511-byte raw queue filled, the byte that
// did not fit was dropped, and base64 turned that into "NAK r5" (the decoded
// block is short by a byte) - 2 of 3 measured 42 KiB uploads died at chunk
// 24-27.  At 256 B per 2 ms the drain fits: 9 consecutive runs (42 KiB and
// 128 KiB) took no NAK at all at 25-27 KiB/s.
//
// Measured on RP2040 CDC with the 128-byte FIFO and 512-byte raw queue:
// 64 bytes per 5 ms (~12.8 KiB/s) was already faster than the 115200 UART
// (~7 KiB/s).  xfer now fills a 128-byte block per read() instead of one
// byte per syscall, so 128 bytes per 2 ms is stable as well (6/6 at all
// three sizes, including 256 KiB) and is the default.  Pacing the host is
// the flow control: enlarging the buffers only postpones the same overflow.
//
// Every write is checked: the Windows driver may accept only part of a
// buffer, and a silently short write costs a whole retransmitted chunk.
func (s *Sender) writePaced(line []byte) error {
	const piece = 128
	const gap = 2 * time.Millisecond
	for off := 0; off < len(line); off += piece {
		end := off + piece
		if end > len(line) {
			end = len(line)
		}
		n, err := s.port.Write(line[off:end])
		if err != nil {
			return err
		}
		if n != end-off {
			return fmt.Errorf("short write: %d of %d bytes", n, end-off)
		}
		if end < len(line) {
			time.Sleep(gap)
		}
	}
	return nil
}

// rxBlock is the read size.  The board answers in 1377-byte xfer lines, so a
// block covers one line plus the ACK of the one before it.
const rxBlock = 4096

// The Windows driver completes a Read when the buffer is full or the per-call
// timeout expires - go.bug.st sets ReadIntervalTimeout to MAXDWORD, so "some
// bytes are available" does not end the call.  A 50 ms timeout therefore sat
// between the board's line and the ACK that unblocks the next one: with
// stop-and-wait that latency is on the critical path of every chunk.  The
// carry buffer makes partial reads free, so wait for a few milliseconds only.
const rxTimeout = 4 * time.Millisecond

// fill reads one more block into s.rx.  It returns errTimeout when the
// deadline passed with nothing new, errAborted when the user cancelled.
func (s *Sender) fill(deadline time.Time) error {
	var buf [rxBlock]byte

	if s.cancel != nil && s.cancel() {
		return errAborted
	}
	_ = s.port.SetReadTimeout(rxTimeout)
	n, err := s.port.Read(buf[:])
	if err != nil {
		return err
	}
	if n > 0 {
		s.rx = append(s.rx, buf[:n]...)
		return nil
	}
	if time.Now().After(deadline) {
		return errTimeout
	}
	return nil
}

// line reads one \n-terminated line with a deadline.  The trailing \r (if
// any) and \n are stripped.
func (s *Sender) line(timeout time.Duration) (string, error) {
	deadline := time.Now().Add(timeout)
	for {
		if i := strings.IndexByte(string(s.rx), '\n'); i >= 0 {
			ln := strings.TrimRight(string(s.rx[:i]), "\r")
			s.rx = s.rx[i+1:]
			if len(ln) > s.maxLine {
				return "", fmt.Errorf("line too long: %q", ln)
			}
			return ln, nil
		}
		if len(s.rx) > s.maxLine {
			return "", fmt.Errorf("line too long: %q", s.rx)
		}
		if err := s.fill(deadline); err != nil {
			if err == errTimeout && len(s.rx) > 0 {
				return "", fmt.Errorf("timeout with partial line %q", s.rx)
			}
			return "", err
		}
	}
}

// readUntil reads bytes until pattern shows up (no newline required - the
// shell's prompt is "tos> " and is not followed by one).
func (s *Sender) readUntil(pattern string, timeout time.Duration) (string, error) {
	deadline := time.Now().Add(timeout)
	for {
		if i := strings.Index(string(s.rx), pattern); i >= 0 {
			end := i + len(pattern)
			out := string(s.rx[:end])
			s.rx = s.rx[end:]
			return out, nil
		}
		if len(s.rx) > 8192 {
			s.rx = append(s.rx[:0], s.rx[4096:]...) // keep the tail
		}
		if err := s.fill(deadline); err != nil {
			return string(s.rx), err
		}
	}
}

// drainPrompt swallows shell noise until a fresh "tos> " prompt: opening
// the port may interrupt a half-typed command, and every command echoes.
func (s *Sender) drainPrompt() error {
	// Opening the port pulses DTR/RTS and the C3 devkit's auto-download
	// circuit turns that into a chip reset: the first second of output is
	// the bootloader, not the shell.  Let it settle, then try for a
	// prompt three times, each attempt a bare newline plus a fresh wait.
	// Boot after the open-reset runs ~2-5 s (the fs self-test erases a
	// block), so one generous window beats three short ones.
	_ = s.port.ResetInputBuffer()
	s.rx = nil
	if _, err := s.port.Write([]byte("\n")); err != nil {
		return err
	}
	if _, err := s.readUntil("tos> ", promptWait); err == nil {
		return nil
	} else if err == errAborted {
		return err
	}
	// One more try with a fresh newline before giving up.
	_, _ = s.port.Write([]byte("\n"))
	if _, err := s.readUntil("tos> ", promptWait); err == nil {
		return nil
	}
	return errors.New("no shell prompt (is the board running TinyOS?)")
}

// starts the board-side program and waits for its READY.  A shell line
// containing "not found" means this image predates the command (the shell
// reports exec failures itself), which is how the caller detects a board
// that still has only the receiver.
var errNoSuchCommand = errors.New("no such program")

func (s *Sender) startTransfer(command, remotePath string, wait time.Duration,
	requestChunk bool) (int, error) {
	line := fmt.Sprintf("%s %s", command, remotePath)
	if requestChunk {
		line += fmt.Sprintf(" %d", s.chunk)
	}
	if _, err := s.port.Write([]byte(line + "\n")); err != nil {
		return 0, err
	}
	deadline := time.Now().Add(wait)
	for time.Now().Before(deadline) {
		line, err := s.line(wait)
		if err != nil {
			if err == errAborted {
				return 0, err
			}
			continue
		}
		switch {
		case strings.HasPrefix(line, "READY"):
			f := strings.Fields(line)
			if len(f) < 2 {
				return 0, errors.New("board's xfer does not report its chunk size " +
					"(stale filesystem image): flash without --keep-fs")
			}
			v, err := strconv.Atoi(f[1])
			if err != nil || v < minChunk || v > s.chunk {
				return 0, fmt.Errorf("board's xfer speaks %s-byte chunks, this tool asked "+
					"for at most %d (stale filesystem image): flash without --keep-fs",
					f[1], s.chunk)
			}
			// The board may serve less than asked (an older image, or a
			// board that caps lower); use what it advertised.
			s.chunk = v
			s.maxLine = v*4/3 + 64
			return v, nil
		case strings.Contains(line, "not found") || strings.Contains(line, "unknown applet"):
			return 0, errNoSuchCommand
		case strings.HasPrefix(line, "ERR"):
			return 0, fmt.Errorf("board: %s", line)
		}
	}
	return 0, errors.New("no READY from xfer (is xfer in the image? flash the fs)")
}

// SendFile transfers the contents of localPath to remotePath on the board.
func (s *Sender) SendFile(localPath, remotePath string) error {
	f, err := os.Open(localPath)
	if err != nil {
		return err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return err
	}
	total := st.Size()
	data, err := io.ReadAll(f)
	if err != nil {
		return err
	}
	sum := crc32.ChecksumIEEE(data)

	s.logf("sending %s -> %s (%d bytes, crc32 %08x)", localPath, remotePath, total, sum)
	if err := s.drainPrompt(); err != nil {
		return err
	}
	chunk, err := s.startTransfer("xfer put", remotePath, readyWait, true)
	if err == errNoSuchCommand {
		// An image from before the rename: it has user/rx.c and no xfer.
		// The protocol is the same, only the program name differs - and it
		// predates the chunk argument, so do not send one.
		s.logf("board has no xfer; falling back to the legacy rx receiver")
		chunk, err = s.startTransfer("rx", remotePath, readyWait, false)
	}
	if err != nil {
		return err
	}

	// Raw (unpadded) base64: xfer's decoder accepts only that, and the
	// padding '=' would be dead weight on the wire anyway.
	enc := base64.RawStdEncoding
	for seq, off := 0, 0; off < len(data); seq++ {
		n := len(data) - off
		if n > chunk {
			n = chunk
		}
		block := data[off : off+n]

		ok := false
		for attempt := 0; attempt < ackRetries && !ok; attempt++ {
			if s.cancel != nil && s.cancel() {
				return errAborted
			}
			payload := []byte(fmt.Sprintf("D %d %d %s\n", seq, n, enc.EncodeToString(block)))
			if os.Getenv("TOSPUT_DEBUG") != "" {
				s.logf("chunk %d attempt %d: %d-byte line", seq, attempt+1, len(payload))
			}
			if err := s.writePaced(payload); err != nil {
				return err
			}
			deadline := time.Now().Add(ackWait)
			for time.Now().Before(deadline) {
				resp, err := s.line(ackWait)
				if err != nil {
					if err == errAborted {
						return err
					}
					break // retry the chunk
				}
				if resp == fmt.Sprintf("ACK %d", seq) {
					ok = true
					break
				}
				if strings.HasPrefix(resp, "NAK") || strings.HasPrefix(resp, "ERR") {
					s.logf("board said %q on chunk %d (attempt %d)", resp, seq, attempt+1)
					break // retry the chunk
				}
				if os.Getenv("TOSPUT_DEBUG") != "" {
					s.logf("ignoring %q while waiting for ACK %d", resp, seq)
				}
				// anything else (stale shell noise) is ignored
			}
		}
		if !ok {
			return fmt.Errorf("chunk %d not acknowledged", seq)
		}
		off += n
		if s.progress != nil {
			s.progress(int64(off), total)
		}
	}

	if _, err := s.port.Write([]byte(fmt.Sprintf("E %08x\n", sum))); err != nil {
		return err
	}
	deadline := time.Now().Add(ackWait)
	for time.Now().Before(deadline) {
		line, err := s.line(ackWait)
		if err != nil {
			if err == errAborted {
				return err
			}
			continue
		}
		if strings.HasPrefix(line, "DONE") {
			var got, gotTotal uint32
			if _, err := fmt.Sscanf(line, "DONE %8x %d", &got, &gotTotal); err != nil {
				return fmt.Errorf("bad DONE line: %q", line)
			}
			if got != sum {
				return fmt.Errorf("crc mismatch: board %08x, host %08x", got, sum)
			}
			if int64(gotTotal) != total {
				return fmt.Errorf("size mismatch: board %d, host %d", gotTotal, total)
			}
			s.logf("verified: %d bytes, crc32 %08x", total, sum)
			return nil
		}
		if strings.HasPrefix(line, "ERR") {
			return fmt.Errorf("board: %s", line)
		}
	}
	return errors.New("no DONE from xfer")
}

// Abort pokes ^C at the board and waits for the prompt: the tty kills the
// reading task on 0x03 even in raw mode.
func (s *Sender) Abort() {
	_, _ = s.port.Write([]byte{0x03})
	_, _ = s.port.Write([]byte("\n"))
	_ = s.drainPrompt()
}

func (s *Sender) Close() error {
	return s.port.Close()
}
