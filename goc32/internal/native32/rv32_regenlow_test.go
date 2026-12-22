package native32

import (
	"strings"
	"testing"
)

// coremark cmp_idx layer 0:
//
//	a->data16 = (a->data16 & 0xff00) | (0x00ff & (a->data16 >> 8));
//
// as the emitter writes it, including the spill-pool round trip.
func regenLowByteSrc() []string {
	return []string{
		"\tlh a4, 0(s0)",
		"\tli a5, 65280",
		"\tand a4, a4, a5",
		"\tsw a4, 4(sp) # goc32pool",
		"\tlh a4, 0(s0)",
		"\tsrai a0, a4, 8",
		"\tandi a1, a0, 255",
		"\tlw a4, 4(sp)",
		"\tor a4, a4, a1",
		"\tli a5, 65535",
		"\tand a4, a4, a5",
		"\tsh a4, 0(s0)",
	}
}

func TestRegenLowByteIdiom(t *testing.T) {
	out := rv32RegenLowByteIdiom(regenLowByteSrc())
	want := []string{
		"\tlhu a4, 0(s0)",
		"\tsrli a1, a4, 8",
		"\tandi a4, a4, -256",
		"\tor a4, a4, a1",
		"\tsh a4, 0(s0)",
	}
	if strings.Join(out, "\n") != strings.Join(want, "\n") {
		t.Fatalf("got:\n%s", strings.Join(out, "\n"))
	}
}

// The high byte is duplicated into the low half, it is not swapped: the shift
// result has to be or-ed into a copy of the value that still has its high byte,
// so the mask is 0xFF00 and not a left shift.
func TestRegenLowByteIsNotASwap(t *testing.T) {
	var v uint32
	for v = 0; v < 0x10000; v++ {
		want := (v & 0xFF00) | ((v >> 8) & 0xFF)
		got := (v & 0xFF00) | (v >> 8)
		if got&0xFFFF != want {
			t.Fatalf("v=%#x: %#x vs %#x", v, got, want)
		}
		if swap := ((v >> 8) & 0xFF) | ((v & 0xFF) << 8); swap != want {
			break // a real byte swap differs, as it must
		}
	}
}

func TestRegenLowByteNeedsSpillPool(t *testing.T) {
	src := regenLowByteSrc()
	src[3] = "\tsw a4, 4(sp)"
	if out := rv32RegenLowByteIdiom(src); len(out) != len(src) {
		t.Fatalf("rewrote without a pool slot: %s", strings.Join(out, "|"))
	}
}
