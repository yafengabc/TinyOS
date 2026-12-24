package native32

import (
	"os"
	"strings"
)

// Two ways the spill pool costs instructions that the store width or a
// duplicated computation already makes unnecessary.
//
// 1. A 16-bit field assignment ends the emitter's expression with `& 0xFFFF`,
//    and the store that follows is a `sh`, which keeps the low 16 bits anyway:
//
//	li  m, 65535
//	and v, v, m
//	sh  v, 0(a4)
//
//    The pair can go.
//
// 2. When a value has to survive a spill, the emitter sometimes recomputes it
//    instead of keeping it, and then loads the spilled copy over the top:
//
//	P1 P2
//	sw v, N(sp) # goc32pool
//	P1 P2            <- the same two instructions again
//	...
//	lw v, N(sp)      <- and the spilled copy comes back
//
//    If nothing between the second copy and the reload touched `v`, the value is
//    already there, so the spill, the duplicate and the reload can all go.

// rv32MaskOf matches `li m, imm` followed by `and d, d, m` and returns the
// immediate and the destination register.
func rv32MaskOf(lines []string, i int) (string, string, bool) {
	if i+1 >= len(lines) {
		return "", "", false
	}
	liOp, liOps, ok := rv32Instr(lines, i)
	if !ok || liOp != "li" || len(liOps) != 2 {
		return "", "", false
	}
	andOp, andOps, ok := rv32Instr(lines, i+1)
	if !ok || andOp != "and" || len(andOps) != 3 ||
		!sameReg(andOps[0], andOps[1]) || !sameReg(andOps[2], liOps[0]) {
		return "", "", false
	}
	return liOps[1], andOps[0], true
}

func rv32DropPoolDuplicates(lines []string) []string {
	if os.Getenv("TOSCC_NO_POOLDUP") != "" {
		return lines
	}
	out := make([]string, 0, len(lines))
	for i := 0; i < len(lines); {
		if n, body, ok := rv32PoolDuplicateAt(lines, i); ok {
			out = append(out, body...)
			i += n
			continue
		}
		out = append(out, lines[i])
		i++
	}
	return out
}

// rv32PoolDuplicateAt matches "compute, spill, compute the same thing again,
// reload" and returns the replacement.
func rv32PoolDuplicateAt(lines []string, i int) (int, []string, bool) {
	if i+5 >= len(lines) {
		return 0, nil, false
	}
	if _, _, ok := rv32Body(lines[i]); !ok {
		return 0, nil, false
	}
	firstOp, firstOps, ok := rv32Instr(lines, i)
	if !ok {
		return 0, nil, false
	}
	secondOp, secondOps, ok := rv32Instr(lines, i+1)
	if !ok || len(secondOps) == 0 {
		return 0, nil, false
	}
	// The pair has to write the register that gets spilled, and the first
	// instruction has to feed it (same source register as the second one reads).
	reg := secondOps[0]
	if len(secondOps) > 1 && !sameReg(secondOps[1], reg) {
		return 0, nil, false
	}
	if len(firstOps) == 0 || !sameReg(firstOps[0], reg) {
		return 0, nil, false
	}
	if firstOp == secondOp && len(firstOps) > 1 && len(secondOps) > 1 && firstOps[1] != secondOps[1] {
		return 0, nil, false
	}

	spillOp, spillOps, ok := rv32Instr(lines, i+2)
	if !ok || spillOp != "sw" || len(spillOps) != 2 || !sameReg(spillOps[0], reg) ||
		!strings.Contains(lines[i+2], "goc32pool") {
		return 0, nil, false
	}
	slot := spillOps[1]
	if strings.TrimSpace(lines[i+3]) != strings.TrimSpace(lines[i]) ||
		strings.TrimSpace(lines[i+4]) != strings.TrimSpace(lines[i+1]) {
		return 0, nil, false
	}
	for j := i + 5; j < len(lines); j++ {
		body, _, ok := rv32Body(lines[j])
		if !ok {
			return 0, nil, false // a label ends the block
		}
		op, ops := rv32Operands(body)
		if op == "lw" && len(ops) == 2 && sameReg(ops[0], reg) && ops[1] == slot {
			// Keep the computation and everything the block did between the
			// duplicate and the reload; drop only the spill, the duplicate pair
			// and the reload itself.
			body := append([]string{}, lines[i:i+2]...)
			body = append(body, lines[i+5:j]...)
			return j + 1 - i, body, true
		}
		if op == "call" || op == "jalr" || op == "jal" {
			return 0, nil, false
		}
		if rv32DestReg(body) != "" && sameReg(rv32DestReg(body), reg) {
			return 0, nil, false
		}
	}
	return 0, nil, false
}

// rv32DestReg returns the register an instruction writes, or "" when it writes
// memory or nothing.
func rv32DestReg(body string) string {
	op, ops := rv32Operands(body)
	if len(ops) == 0 {
		return ""
	}
	switch op {
	case "sw", "sh", "sb", "beq", "bne", "beqz", "bnez", "bge", "blt", "bgeu",
		"bltu", "bgt", "ble", "bgtu", "bleu", "bgtz", "blez", "bgez", "bltz",
		"j", "jr", "ret", "call", "jalr", "jal", "tail", "nop":
		return ""
	}
	return ops[0]
}
