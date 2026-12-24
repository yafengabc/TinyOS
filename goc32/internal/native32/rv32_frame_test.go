package native32

import (
	"reflect"
	"testing"
)

func TestRV32ShrinkFrameSpace(t *testing.T) {
	in := []string{
		"f:",
		"\taddi sp, sp, -48",
		"\tsw ra, 44(sp)",
		"\tlw ra, 44(sp)",
		"\taddi sp, sp, 48",
		"\tret",
	}
	want := []string{
		"f:",
		"\taddi sp, sp, -48",
		"\tsw ra, 44(sp)",
		"\tlw ra, 44(sp)",
		"\taddi sp, sp, 48",
		"\tret",
	}
	if got := rv32ShrinkFrameSpace(in); !reflect.DeepEqual(got, want) {
		t.Fatalf("used high offset changed:\n got %q\nwant %q", got, want)
	}

	in = []string{
		"f:",
		"\taddi sp, sp, -48",
		"\tsw a0, 4(sp)",
		"\tlw a0, 4(sp)",
		"\taddi sp, sp, 48",
		"\tret",
	}
	want = []string{
		"f:",
		"\taddi sp, sp, -16",
		"\tsw a0, 4(sp)",
		"\tlw a0, 4(sp)",
		"\taddi sp, sp, 16",
		"\tret",
	}
	if got := rv32ShrinkFrameSpace(in); !reflect.DeepEqual(got, want) {
		t.Fatalf("frame not shrunk:\n got %q\nwant %q", got, want)
	}

	// No sp-relative references at all: drop the adjustment entirely.
	in = []string{
		"f:",
		"\taddi sp, sp, -32",
		"\tli a0, 1",
		"\taddi sp, sp, 32",
		"\tret",
	}
	want = []string{
		"f:",
		"\tli a0, 1",
		"\tret",
	}
	if got := rv32ShrinkFrameSpace(in); !reflect.DeepEqual(got, want) {
		t.Fatalf("empty frame not removed:\n got %q\nwant %q", got, want)
	}
}

func TestRV32ShrinkFrameSpaceBailsOnUnknownSP(t *testing.T) {
	cases := [][]string{
		// addi to address a local pointer uses sp in a non-memory form.
		{"f:", "\taddi sp, sp, -32", "\taddi a0, sp, 8", "\taddi sp, sp, 32", "\tret"},
		// Mismatched epilogue.
		{"f:", "\taddi sp, sp, -32", "\tlw a0, 4(sp)", "\taddi sp, sp, 16", "\tret"},
		// Chunked/large frame adjustment uses li+add instead of addi.
		{"f:", "\tli q0, -2064", "\tadd sp, sp, q0", "\taddi sp, sp, 2064", "\tret"},
	}
	for i, in := range cases {
		cp := append([]string{}, in...)
		if got := rv32ShrinkFrameSpace(in); !reflect.DeepEqual(got, cp) {
			t.Errorf("case %d changed:\n%q", i, got)
		}
	}
}
