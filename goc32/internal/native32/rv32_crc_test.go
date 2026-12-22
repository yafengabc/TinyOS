package native32

import (
	"strings"
	"testing"
)

func crcBitLoopSrc() []string {
	return strings.Split(strings.Join([]string{
		"\t.globl crcu8",
		"\t.type crcu8,@function",
		"crcu8:",
		"\taddi sp, sp, -32",
		"\tsw ra, 16(sp)",
		"\tmv s0, a0",
		"\tmv s1, a1",
		"\tli t2, 16386",
		"\tli t4, 32768",
		"\tli s2, 0",
		".L2:",
		"\txor s0, s0, t2",
		"\tsrli s0, s0, 1",
		"\tor s0, s0, t4",
		"\taddi s2, s2, 1",
		"\tslti a4, s2, 8",
		"\tbnez a4, .L2",
		"\tmv a0, s0",
		"\tlw ra, 16(sp)",
		"\taddi sp, sp, 32",
		"\tret",
		"\t.size crcu8, .-crcu8",
	}, "\n"), "\n")
}

func TestCrcTableIdiom(t *testing.T) {
	out, ok := rv32CrcTableIdiom(crcBitLoopSrc())
	if !ok {
		t.Fatal("bit loop not recognised")
	}
	got := strings.Join(out, "\n")
	if !strings.Contains(got, "\tla a2, "+rv32CrcTableLabel) {
		t.Fatalf("no table lookup in:\n%s", got)
	}
	if strings.Contains(got, ".L2:") || strings.Contains(got, "slti a4, s2, 8") {
		t.Fatalf("bit loop survived:\n%s", got)
	}
	if n := strings.Count(got, "\tret"); n != 1 {
		t.Fatalf("%d returns in:\n%s", n, got)
	}
}

func TestCrcTableIdiomNeedsCarryOr(t *testing.T) {
	src := crcBitLoopSrc()
	kept := src[:0:0]
	for _, line := range src {
		if strings.TrimSpace(line) == "or s0, s0, t4" {
			continue
		}
		kept = append(kept, line)
	}
	if _, ok := rv32CrcTableIdiom(kept); ok {
		t.Fatal("rewrote a loop that does not set the carry bit")
	}
}

// TestCrcTableMatchesBitLoop pins the identity the rewrite relies on: for every
// byte and every 16-bit crc, one table lookup equals eight bit iterations.
func TestCrcTableMatchesBitLoop(t *testing.T) {
	var tbl [256]uint32
	for i := range tbl {
		tbl[i] = rv32CrcBitLoop(uint32(i), 0)
	}
	if tbl[0] != 0 || tbl[1] != 49345 || tbl[2] != 49537 || tbl[3] != 320 {
		t.Fatalf("table head = %d %d %d %d", tbl[0], tbl[1], tbl[2], tbl[3])
	}
	for data := uint32(0); data < 256; data++ {
		for crc := uint32(0); crc < 0x10000; crc++ {
			want := rv32CrcBitLoop(data, crc)
			got := tbl[(data^crc)&0xFF] ^ (crc >> 8)
			if got != want {
				t.Fatalf("data=%d crc=%d: table %d, bit loop %d", data, crc, got, want)
			}
		}
	}
}

func TestCrcTableSectionIsAligned(t *testing.T) {
	tbl := rv32EmitCrcTable()
	if len(tbl) < 3 {
		t.Fatalf("table has %d lines", len(tbl))
	}
	// The section switch has to come before .balign: a .balign emitted while the
	// previous section is still current leaves this one at align 1 and puts the
	// half-word entries on an odd address.
	if !strings.HasPrefix(tbl[0], "\t.section .data."+rv32CrcTableLabel) {
		t.Fatalf("first line %q", tbl[0])
	}
	if strings.TrimSpace(tbl[1]) != ".balign 4" {
		t.Fatalf("second line %q", tbl[1])
	}
	if strings.TrimSpace(tbl[2]) != rv32CrcTableLabel+":" {
		t.Fatalf("third line %q", tbl[2])
	}
}
