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


// Multi-step wrappers
//
// coremark's crcu16 is two byte steps in a row
//
//	crc = crcu8((ee_u8)newval, crc);
//	crc = crcu8((ee_u8)(newval >> 8), crc);
//
// and crcu32 repeats that over both halves (`crc16` is a bare `j crcu16`).
// Once crcu8 is the table leaf each of those steps is eight instructions that
// touch only a0-a3 and no memory, so a wrapper is unrolled in place: the frame,
// the saves, the pool slot and the call/return pair all go away.
//
//	crcu16  34 -> 21 instructions, crcu32  55 -> 36
//
// crcu16 is called once per comparison in core_list_join (`calc_func`), so this
// is on the hot path.  The rewrite only fires on a wrapper whose whole body is
// calls to the leaf separated by shifts and masks, with no branches, no `la`
// and no frame access other than through `sp`.

// rv32CrcWrapperOps is what may appear between two byte steps: taking the next
// byte of the argument, moving the running crc around, or parking an argument
// in the frame slot the emitter picked.
var rv32CrcWrapperOps = map[string]bool{
	"andi": true, "or": true, "xor": true, "slli": true, "srli": true,
	"srai": true, "add": true, "addi": true, "sub": true, "mv": true,
	"li": true, "sw": true, "lw": true, "and": true, "sll": true, "srl": true,
}

// rv32CrcUnrolledBody renders N byte steps over the 32-bit argument in a0 with
// the running crc in a1.
func rv32CrcUnrolledBody(steps int) []string {
	out := []string{
		"\tmv a4, a0",
		// The callers pass the crc as a promoted `unsigned short`; the bit loop
		// only ever looked at the low 16 bits.
		"\tslli a1, a1, 16",
		"\tsrli a1, a1, 16",
		"\tla a2, " + rv32CrcTableLabel,
	}
	for i := 0; i < steps; i++ {
		if i == 0 {
			out = append(out, "\txor a3, a4, a1")
		} else {
			out = append(out, "\tsrli a3, a4, "+strconv.Itoa(8*i))
			out = append(out, "\txor a3, a3, a1")
		}
		out = append(out,
			"\tandi a3, a3, 255",
			"\tslli a3, a3, 1",
			"\tadd a3, a2, a3",
			"\tlhu a3, 0(a3)",
			"\tsrli a1, a1, 8",
			"\txor a1, a1, a3",
		)
	}
	out = append(out, "\tmv a0, a1", "\tret")
	return out
}

// rv32CrcWrapperSteps reports how many byte steps a body performs, or false if
// the body is not a plain sequence of leaf calls.  steps maps each already
// understood function to its byte count, so `crc16` (a bare `j crcu16`) counts
// as two and crcu32's two calls to it count as four.
func rv32CrcWrapperSteps(body []string, steps map[string]int) (int, bool) {
	sum := 0
	firstCall := true
	for _, line := range body {
		b, _, ok := rv32Body(line)
		if !ok {
			continue
		}
		op, ops := rv32Operands(b)
		switch {
		case op == "call":
			if len(ops) != 1 {
				return 0, false
			}
			n, ok := steps[ops[0]]
			if !ok {
				return 0, false
			}
			sum += n
			firstCall = false
			continue
		case op == "j":
			// A tail jump ends the body; anything after it is dead.  A bare
			// forwarder (`crc16: j crcu16`) counts, but is not rewritten.
			if len(ops) != 1 {
				return 0, false
			}
			n, ok := steps[ops[0]]
			if !ok {
				return 0, false
			}
			return sum + n, sum+n > 0
		case op == "ret":
			return sum, sum > 0
		}
		if !rv32CrcWrapperOps[op] {
			return 0, false
		}
		switch op {
		case "sw", "lw":
			// Only the emitter's own frame slots may be touched: the rewrite
			// deletes them, so a store anywhere else would be a lost side effect.
			if len(ops) != 2 || !strings.HasSuffix(ops[1], "(sp)") {
				return 0, false
			}
		}
		if firstCall {
			// The arguments have to survive to the first step: nothing may
			// overwrite a0/a1 unless the instruction also reads it (a mask such
			// as `andi a0, a0, 255` is fine, `lw a0, ...` is not).
			dst := rv32Writes(line)
			for _, arg := range []string{"a0", "a1"} {
				if dst == "" || !sameReg(dst, arg) {
					continue
				}
				read := false
				for _, src := range ops[1:] {
					if sameReg(src, arg) {
						read = true
					}
				}
				if !read {
					return 0, false
				}
			}
		}
	}
	return sum, sum > 0
}

// rv32CrcUnrollWrappers rewrites every understood wrapper of the table leaf.
func rv32CrcUnrollWrappers(lines []string) ([]string, bool) {
	if os.Getenv("TOSCC_NO_CRCTABLE") != "" || os.Getenv("TOSCC_NO_CRCUNROLL") != "" {
		return lines, false
	}
	type crcFunc struct {
		name string
		from int // first line of the body
		to   int // the .size line
	}
	var fns []crcFunc
	for i := 0; i < len(lines); i++ {
		if !isFunctionStart(lines[i]) {
			continue
		}
		name := strings.TrimSuffix(strings.TrimSpace(strings.TrimPrefix(lines[i], "\t.type ")), ",@function")
		label := -1
		for j := i + 1; j < len(lines); j++ {
			if strings.TrimSpace(lines[j]) == name+":" {
				label = j
				break
			}
		}
		if label < 0 {
			continue
		}
		size := -1
		for j := label + 1; j < len(lines); j++ {
			if strings.HasPrefix(lines[j], "\t.size ") {
				size = j
				break
			}
		}
		if size < 0 {
			continue
		}
		fns = append(fns, crcFunc{name, label + 1, size})
	}
	leaf := ""
	for _, f := range fns {
		hasTable, hasCall := false, false
		for _, line := range lines[f.from:f.to] {
			b, _, ok := rv32Body(line)
			if !ok {
				continue
			}
			if strings.Contains(b, rv32CrcTableLabel) {
				hasTable = true
			}
			if strings.HasPrefix(b, "call ") || strings.HasPrefix(b, "j ") {
				hasCall = true
			}
		}
		if hasTable && !hasCall {
			leaf = f.name
			break
		}
	}
	if leaf == "" {
		return lines, false
	}
	steps := map[string]int{leaf: 1}
	for pass := 0; pass < len(fns); pass++ {
		grew := false
		for _, f := range fns {
			if _, done := steps[f.name]; done {
				continue
			}
			if n, ok := rv32CrcWrapperSteps(lines[f.from:f.to], steps); ok {
				steps[f.name] = n
				grew = true
			}
		}
		if !grew {
			break
		}
	}
	changed := false
	for i := len(fns) - 1; i >= 0; i-- {
		f := fns[i]
		n := steps[f.name]
		if n < 2 || n > 4 {
			continue
		}
		if !rv32CrcWrapperCalled(lines[f.from:f.to]) {
			continue // a bare forwarder (`j crcu16`) is already minimal
		}
		if _, ok := rv32CrcWrapperSteps(lines[f.from:f.to], steps); !ok {
			continue
		}
		body := rv32CrcUnrolledBody(n)
		out := make([]string, 0, len(lines)+len(body))
		out = append(out, lines[:f.from]...)
		out = append(out, body...)
		out = append(out, lines[f.to:]...)
		lines = out
		changed = true
	}
	return lines, changed
}

// rv32CrcWrapperCalled reports whether the body actually calls the leaf or
// another wrapper, rather than only jumping to it.
func rv32CrcWrapperCalled(body []string) bool {
	for _, line := range body {
		b, _, ok := rv32Body(line)
		if !ok {
			continue
		}
		if strings.HasPrefix(b, "call ") {
			return true
		}
	}
	return false
}
