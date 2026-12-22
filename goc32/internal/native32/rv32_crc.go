package native32

import (
	"os"
	"strconv"
	"strings"
)

// Byte-wise tables for the bit-serial CRC-16 loop.
//
// A reflected CRC-16 written as a bit loop
//
//	for (i = 0; i < 8; i++) {
//	    x16 = (data & 1) ^ (crc & 1);
//	    data >>= 1;
//	    if (x16) crc ^= 0x4002;
//	    crc >>= 1;
//	    if (x16) crc |= 0x8000; else crc &= 0x7fff;
//	}
//
// is, for every (data, crc), exactly
//
//	crc = table[(data ^ crc) & 0xFF] ^ (crc >> 8)
//
// with table[i] the loop's result for data=i and crc=0.  Eight iterations of
// five to seven instructions each (and three branches per bit) collapse into
// six instructions and one table load:
//
//	xor a0, a0, a1 / andi a0, a0, 255 / slli a0, a0, 1 / la a2, table
//	add a0, a2, a0 / lhu a0, 0(a0) / srli a1, a1, 8 / xor a0, a1, a0
//
// This is the transformation LLVM's loop-idiom recognizer performs for the same
// loop.  It costs 512 bytes of table, which is why it is a whole-function
// rewrite and not something applied speculatively.

const rv32CrcTableLabel = "__toscc_crc16_tbl"

func rv32CrcTableIdiom(lines []string) ([]string, bool) {
	if os.Getenv("TOSCC_NO_CRCTABLE") != "" {
		return lines, false
	}
	for _, line := range lines {
		if strings.TrimSpace(line) == rv32CrcTableLabel+":" {
			return lines, false
		}
	}
	start, end, ok := rv32FindCrcLoop(lines)
	if !ok {
		return lines, false
	}
	body := []string{
		"\txor a0, a0, a1",
		"\tandi a0, a0, 255",
		"\tslli a0, a0, 1",
		"\tla a2, " + rv32CrcTableLabel,
		"\tadd a0, a2, a0",
		"\tlhu a0, 0(a0)",
		// The caller's crc is an `unsigned short`; truncate it the same way the
		// bit loop did, so a wider live range cannot leak into crc >> 8.
		"\tslli a1, a1, 16",
		"\tsrli a1, a1, 24",
		"\txor a0, a1, a0",
		"\tret",
	}
	out := make([]string, 0, len(lines)+2)
	out = append(out, lines[:start]...)
	out = append(out, body...)
	out = append(out, lines[end:]...)
	return out, true
}

// rv32FindCrcLoop locates the body of a function that carries the bit loop and
// returns the half-open range [start, end) to replace.
func rv32FindCrcLoop(lines []string) (int, int, bool) {
	for i := 0; i < len(lines); i++ {
		if !isFunctionStart(lines[i]) {
			continue
		}
		j := i + 1
		for j < len(lines) && !strings.HasPrefix(lines[j], "\t.size ") {
			j++
		}
		if j >= len(lines) {
			return 0, 0, false
		}
		if s, e, ok := rv32CrcLoopBody(lines[i:j]); ok {
			return i + s, i + e, true
		}
	}
	return 0, 0, false
}

func rv32CrcLoopBody(funcLines []string) (int, int, bool) {
	name := ""
	for _, line := range funcLines {
		if isFunctionStart(line) {
			name = strings.TrimSuffix(strings.TrimSpace(strings.TrimPrefix(line, "\t.type ")), ",@function")
			break
		}
	}
	if name == "" {
		return 0, 0, false
	}
	label := -1
	for i, line := range funcLines {
		if strings.TrimSpace(line) == name+":" {
			label = i
			break
		}
	}
	if label < 0 {
		return 0, 0, false
	}
	consts := map[string]int64{}
	for _, line := range funcLines[label+1:] {
		body, _, ok := rv32Body(line)
		if !ok {
			continue
		}
		if op, ops := rv32Operands(body); op == "li" && len(ops) == 2 {
			if v, err := strconv.ParseInt(ops[1], 0, 64); err == nil {
				consts[ops[0]] = v
			}
		}
	}
	// The loop: `xor d, d, K` with the reflected polynomial, a `srli d, d, 1`,
	// an `or d, d, M` with the carry bit and an 8-iteration bound.
	xorAt := -1
	crcReg := ""
	for i := label + 1; i < len(funcLines); i++ {
		body, _, ok := rv32Body(funcLines[i])
		if !ok {
			continue
		}
		op, ops := rv32Operands(body)
		if op != "xor" || len(ops) != 3 || !sameReg(ops[0], ops[1]) {
			continue
		}
		if consts[ops[2]] == 0x4002 {
			xorAt = i
			crcReg = ops[0]
			break
		}
	}
	if xorAt < 0 {
		return 0, 0, false
	}
	sawShift, sawOr, sawBound := false, false, false
	for i := xorAt; i < len(funcLines); i++ {
		body, _, ok := rv32Body(funcLines[i])
		if !ok {
			continue
		}
		op, ops := rv32Operands(body)
		switch op {
		case "call", "jalr", "jal":
			return 0, 0, false
		case "srli":
			if len(ops) == 3 && sameReg(ops[0], crcReg) && sameReg(ops[1], crcReg) && ops[2] == "1" {
				sawShift = true
			}
		case "or":
			if len(ops) == 3 && sameReg(ops[0], crcReg) && sameReg(ops[1], crcReg) && consts[ops[2]] == 0x8000 {
				sawOr = true
			}
		case "slti":
			if len(ops) == 3 && ops[2] == "8" {
				sawBound = true
			}
		}
	}
	if !sawShift || !sawOr || !sawBound {
		return 0, 0, false
	}
	// The replacement is a leaf with no frame: the old prologue and the pool use
	// go away with the bit loop, which is sound because nothing else in the
	// function is kept.
	if !rv32UsesArgPair(funcLines[label+1:]) {
		return 0, 0, false
	}
	// Everything from the body's first line to the end of the function is
	// replaced, including the old return: the template ends in its own `ret`.
	return label + 1, len(funcLines), true
}

// rv32UsesArgPair reports whether the body reads both a0 and a1 before writing
// them, which is what the two-argument crcu8 shape does.
func rv32UsesArgPair(body []string) bool {
	readA0, readA1 := false, false
	for _, line := range body {
		b, _, ok := rv32Body(line)
		if !ok {
			continue
		}
		if rv32HasReg(b, "a0") {
			readA0 = true
		}
		if rv32HasReg(b, "a1") {
			readA1 = true
		}
		if readA0 && readA1 {
			return true
		}
	}
	return false
}

// rv32EmitCrcTable renders the 256-entry half-word table as bytes.
func rv32EmitCrcTable() []string {
	out := []string{
		// The section switch comes first: a .balign before it would pad the
		// previous section and leave this one at the default alignment of 1,
		// which puts a half-word table at an odd address.
		"\t.section .data." + rv32CrcTableLabel + ",\"aw\",@progbits",
		"\t.balign 4",
		rv32CrcTableLabel + ":",
	}
	var tbl [256]uint32
	for i := 0; i < 256; i++ {
		tbl[i] = rv32CrcBitLoop(uint32(i), 0)
	}
	var toks []string
	for _, v := range tbl {
		toks = append(toks, strconv.Itoa(int(v&0xFF)), strconv.Itoa(int((v>>8)&0xFF)))
	}
	for len(toks) > 0 {
		n := 16
		if n > len(toks) {
			n = len(toks)
		}
		out = append(out, "\t.byte "+strings.Join(toks[:n], ", "))
		toks = toks[n:]
	}
	return out
}

// rv32CrcBitLoop is the reference CRC-8 step the loop in the source performs,
// used to build the table.
func rv32CrcBitLoop(data, crc uint32) uint32 {
	for i := 0; i < 8; i++ {
		x16 := (data & 1) ^ (crc & 1)
		data >>= 1
		if x16 == 1 {
			crc ^= 0x4002
		}
		crc >>= 1
		if x16 == 1 {
			crc |= 0x8000
		} else {
			crc &= 0x7fff
		}
	}
	return crc & 0xFFFF
}

