package native32

import (
	"strconv"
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

// crcWrapperSrc is the shape the emitter produces for coremark's crcu16 and
// crcu32 once crcu8 is the table leaf: a frame, a pool slot, one call per byte
// and a tail jump for the last one.
func crcWrapperSrc() []string {
	return strings.Split(strings.Join([]string{
		"\t.globl crcu8",
		"\t.type crcu8,@function",
		"crcu8:",
		"\txor a0, a0, a1",
		"\tandi a0, a0, 255",
		"\tslli a0, a0, 1",
		"\tla a2, __toscc_crc16_tbl",
		"\tadd a0, a2, a0",
		"\tlhu a0, 0(a0)",
		"\tslli a1, a1, 16",
		"\tsrli a1, a1, 24",
		"\txor a0, a1, a0",
		"\tret",
		"\t.size crcu8, .-crcu8",
		"\t.globl crcu16",
		"\t.type crcu16,@function",
		"crcu16:",
		"\taddi sp, sp, -32",
		"\tsw ra, 16(sp)",
		"\tsw s11, 12(sp)",
		"\tsw a0, 4(sp)",
		".Lcrcu16_entry:",
		"\tandi a0, a0, 255",
		"\tcall crcu8",
		"\tsw a0, 0(sp)",
		"\tlw a2, 4(sp)",
		"\tsrai s11, a2, 8",
		"\tandi a0, s11, 255",
		"\tlw a1, 0(sp)",
		"\tlw s11, 12(sp)",
		"\tlw ra, 16(sp)",
		"\taddi sp, sp, 32",
		"\tj crcu8",
		"\t.size crcu16, .-crcu16",
	}, "\n"), "\n")
}

func TestCrcUnrollWrappers(t *testing.T) {
	out, ok := rv32CrcUnrollWrappers(crcWrapperSrc())
	if !ok {
		t.Fatal("wrapper not recognised")
	}
	got := strings.Join(out, "\n")
	body := got[strings.Index(got, "crcu16:"):]
	if strings.Contains(body, "call crcu8") || strings.Contains(body, "\taddi sp, sp, -32") {
		t.Fatalf("wrapper kept its call or frame:\n%s", body)
	}
	if strings.Count(body, "\tlhu a3, 0(a3)") != 2 {
		t.Fatalf("expected two byte steps:\n%s", body)
	}
	if !strings.Contains(body, "\tsrli a3, a4, 8") {
		t.Fatalf("high byte never extracted:\n%s", body)
	}
}


// TestCrcUnrolledBodyMatchesSteps runs the emitted body through a small
// register machine and compares it with chained table steps: two steps are
// crcu16, four are crcu32.
func TestCrcUnrolledBodyMatchesSteps(t *testing.T) {
	var tbl [256]uint32
	for i := range tbl {
		tbl[i] = rv32CrcBitLoop(uint32(i), 0)
	}
	step := func(data, crc uint32) uint32 { return tbl[(data^crc)&0xFF] ^ ((crc & 0xFFFF) >> 8) }
	chained := func(v, crc uint32, steps int) uint32 {
		for i := 0; i < steps; i++ {
			crc = step((v>>(8*uint(i)))&0xFF, crc)
		}
		return crc
	}
	run := func(steps int, v, crc uint32) uint32 {
		reg := map[string]uint32{"a0": v, "a1": crc}
		for _, line := range rv32CrcUnrolledBody(steps) {
			body, _, ok := rv32Body(line)
			if !ok {
				continue
			}
			op, ops := rv32Operands(body)
			switch op {
			case "mv":
				reg[ops[0]] = reg[ops[1]]
			case "la":
				reg[ops[0]] = 0 // table base; `lhu` below indexes off it
			case "slli":
				reg[ops[0]] = reg[ops[1]] << imm(t, ops[2])
			case "srli":
				reg[ops[0]] = reg[ops[1]] >> imm(t, ops[2])
			case "xor":
				reg[ops[0]] = reg[ops[1]] ^ reg[ops[2]]
			case "add":
				reg[ops[0]] = reg[ops[1]] + reg[ops[2]]
			case "andi":
				reg[ops[0]] = reg[ops[1]] & imm(t, ops[2])
			case "lhu":
				// The body shifts the index left by one for the half-word load.
				reg[ops[0]] = tbl[reg["a3"]/2]
			case "ret":
				return reg["a0"]
			default:
				t.Fatalf("unexpected %q in body", body)
			}
		}
		t.Fatal("body has no return")
		return 0
	}
	for _, v := range []uint32{0, 1, 0xFF, 0x1234, 0xFFFF, 0x12345678, 0xFFFFFFFF} {
		for _, crc := range []uint32{0, 1, 0x8005, 0xFFFF, 0x12345678} {
			for steps := 2; steps <= 4; steps++ {
				if got, want := run(steps, v, crc), chained(v, crc, steps); got != want {
					t.Fatalf("v=%#x crc=%#x steps=%d: body %#x, chained %#x", v, crc, steps, got, want)
				}
			}
		}
	}
}

func imm(t *testing.T, s string) uint32 {
	t.Helper()
	n, err := strconv.ParseUint(s, 0, 32)
	if err != nil {
		t.Fatalf("operand %q is not an immediate", s)
	}
	return uint32(n)
}

