package native32

import (
	"os"
	"strings"
)

// Regenerating the low byte of a 16-bit field from its high byte.
//
// coremark's `cmp_idx` rewrites a node's `data16` word with
//
//	a->data16 = (a->data16 & 0xff00) | (0x00ff & (a->data16 >> 8));
//
// which is not a byte swap: the high byte stays where it is and is duplicated
// into the low half.  The emitter keeps both masked halves live across a spill,
// so the sequence comes out as a load, an `and`, a pool round trip, a second
// load, a shift, a mask, the reload, the `or` and a final 16-bit mask -
// thirteen instructions where five do the same job:
//
//	lhu  A, (S)
//	srli C, A, 8
//	andi A, A, -256
//	or   A, A, C
//	sh   A, (S)
//
// The store is 16 bits wide, so the halves cannot collide and the trailing
// `& 0xFFFF` has nothing left to remove.  A signed load is equivalent here
// because only bits 8..15 survive.

func rv32RegenLowByteIdiom(lines []string) []string {
	if os.Getenv("TOSCC_NO_REGENLOW") != "" {
		return lines
	}
	out := make([]string, 0, len(lines))
	for i := 0; i < len(lines); {
		if n, body, ok := rv32RegenLowByteAt(lines, i); ok {
			out = append(out, body...)
			i += n
			continue
		}
		out = append(out, lines[i])
		i++
	}
	return out
}

// rv32RegenLowByteAt matches the whole swap window starting at lines[i] and returns
// the replacement, or ok == false.
func rv32RegenLowByteAt(lines []string, i int) (int, []string, bool) {
	op, ops, ok := rv32Instr(lines, i)
	if !ok || (op != "lh" && op != "lhu") || len(ops) != 2 {
		return 0, nil, false
	}
	val, mem := ops[0], ops[1]

	// li m, 65280 / and val, val, m
	maskOp, maskOps, ok := rv32Instr(lines, i+1)
	if !ok || maskOp != "li" || len(maskOps) != 2 || maskOps[1] != "65280" {
		return 0, nil, false
	}
	andOp, andOps, ok := rv32Instr(lines, i+2)
	if !ok || andOp != "and" || len(andOps) != 3 ||
		!sameReg(andOps[0], val) || !sameReg(andOps[1], val) || !sameReg(andOps[2], maskOps[0]) {
		return 0, nil, false
	}

	// The kept half goes through the spill pool.
	spillOp, spillOps, ok := rv32Instr(lines, i+3)
	if !ok || spillOp != "sw" || len(spillOps) != 2 || !sameReg(spillOps[0], val) ||
		!strings.Contains(lines[i+3], "goc32pool") {
		return 0, nil, false
	}
	slot := spillOps[1]

	// The low half is read from memory again rather than from the mask result.
	againOp, againOps, ok := rv32Instr(lines, i+4)
	if !ok || againOp != op || len(againOps) != 2 || !sameReg(againOps[0], val) || againOps[1] != mem {
		return 0, nil, false
	}
	shiftOp, shiftOps, ok := rv32Instr(lines, i+5)
	if !ok || (shiftOp != "srai" && shiftOp != "srli") || len(shiftOps) != 3 ||
		!sameReg(shiftOps[1], val) || shiftOps[2] != "8" {
		return 0, nil, false
	}
	shifted := shiftOps[0]
	andiOp, andiOps, ok := rv32Instr(lines, i+6)
	if !ok || andiOp != "andi" || len(andiOps) != 3 ||
		!sameReg(andiOps[1], shifted) || andiOps[2] != "255" {
		return 0, nil, false
	}
	low := andiOps[0]
	reloadOp, reloadOps, ok := rv32Instr(lines, i+7)
	if !ok || reloadOp != "lw" || len(reloadOps) != 2 || !sameReg(reloadOps[0], val) || reloadOps[1] != slot {
		return 0, nil, false
	}
	orOp, orOps, ok := rv32Instr(lines, i+8)
	if !ok || orOp != "or" || len(orOps) != 3 ||
		!sameReg(orOps[0], val) || !sameReg(orOps[1], val) || !sameReg(orOps[2], low) {
		return 0, nil, false
	}

	// Optional `li m, 65535` / `and val, val, m` before the store.
	n := i + 9
	if liOp, liOps, ok := rv32Instr(lines, n); ok && liOp == "li" && len(liOps) == 2 && liOps[1] == "65535" {
		trOp, trOps, ok := rv32Instr(lines, n+1)
		if !ok || trOp != "and" || len(trOps) != 3 ||
			!sameReg(trOps[0], val) || !sameReg(trOps[1], val) || !sameReg(trOps[2], liOps[0]) {
			return 0, nil, false
		}
		n += 2
	}
	stOp, stOps, ok := rv32Instr(lines, n)
	if !ok || stOp != "sh" || len(stOps) != 2 || !sameReg(stOps[0], val) || stOps[1] != mem {
		return 0, nil, false
	}
	// No branch may enter the middle of the window: every line has to be a
	// plain instruction.
	for k := i; k <= n; k++ {
		if _, _, ok := rv32Body(lines[k]); !ok {
			return 0, nil, false
		}
	}
	body := []string{
		"\tlhu " + val + ", " + mem,
		"\tsrli " + low + ", " + val + ", 8",
		"\tandi " + val + ", " + val + ", -256",
		"\tor " + val + ", " + val + ", " + low,
		"\tsh " + val + ", " + mem,
	}
	return n - i + 1, body, true
}

// rv32Instr splits one assembly line into its opcode and operands.
func rv32Instr(lines []string, i int) (string, []string, bool) {
	if i < 0 || i >= len(lines) {
		return "", nil, false
	}
	body, _, ok := rv32Body(lines[i])
	if !ok {
		return "", nil, false
	}
	op, ops := rv32Operands(body)
	if op == "" {
		return "", nil, false
	}
	return op, ops, true
}
