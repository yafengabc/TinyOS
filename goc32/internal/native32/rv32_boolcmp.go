package native32

import (
	"os"
	"strconv"
	"strings"
)

// A boolean that is compared against a constant and then branched on costs three
// instructions where the branch alone can carry the test.  The front end lowers
// `p != NULL` as
//
//	snez a4, s0
//	li   a5, 1
//	bne  a4, a5, .L__        ->  beqz s0, .L__
//
// and coremark's mergesort runs that shape twice per element it advances.
//
// `bne v, 1` is taken exactly when the boolean is false and `beq v, 1` exactly
// when it is true, so comparing against the constant turns back into the branch
// that already produced the boolean's condition.

// rv32FoldBoolCompare folds a boolean compared against 0 or 1 into the branch
// that test already implies.
func rv32FoldBoolCompare(lines []string) []string {
	if os.Getenv("TOSCC_NO_BOOLCMP") != "" {
		return lines
	}
	out := make([]string, 0, len(lines))
	for i := 0; i < len(lines); i++ {
		if i+2 < len(lines) {
			if repl, ok := rv32BoolCompareAt(lines, i); ok {
				out = append(out, repl...)
				i += 2
				continue
			}
		}
		out = append(out, lines[i])
	}
	return out
}

func rv32BoolCompareAt(lines []string, i int) ([]string, bool) {
	setOp, setOps, ok := rv32Instr(lines, i)
	if !ok || (setOp != "snez" && setOp != "seqz") || len(setOps) != 2 {
		return nil, false
	}
	// The boolean and the constant both disappear, so neither may be read later;
	// both live in scratch registers, which are what a block boundary kills.
	if !rv32VolatileReg(setOps[0]) {
		return nil, false
	}
	liOp, liOps, ok := rv32Instr(lines, i+1)
	if !ok || liOp != "li" || len(liOps) != 2 || !rv32VolatileReg(liOps[0]) ||
		sameReg(liOps[0], setOps[0]) {
		return nil, false
	}
	lit, err := strconv.Atoi(liOps[1])
	if err != nil || (lit != 0 && lit != 1) {
		return nil, false
	}
	brOp, brOps, ok := rv32Instr(lines, i+2)
	if !ok || len(brOps) != 3 || (brOp != "beq" && brOp != "bne") {
		return nil, false
	}
	paired := (sameReg(brOps[0], setOps[0]) && sameReg(brOps[1], liOps[0])) ||
		(sameReg(brOps[1], setOps[0]) && sameReg(brOps[0], liOps[0]))
	if !paired {
		return nil, false
	}
	if rv32ReadsAhead(lines[i+3:], setOps[0]) || rv32ReadsAhead(lines[i+3:], liOps[0]) {
		return nil, false
	}
	// Does the branch fire when the source satisfies the setcc's own test?
	fireOnCond := (brOp == "bne" && lit == 0) || (brOp == "beq" && lit == 1)
	// That test is `Rs != 0` for snez and `Rs == 0` for seqz.
	nonzero := (setOp == "snez") == fireOnCond
	cond := "beqz "
	if nonzero {
		cond = "bnez "
	}
	return []string{"\t" + cond + setOps[1] + ", " + brOps[2]}, true
}

// rv32DestOnly lists the mnemonics whose first operand is written and never
// read, so seeing one of them on the folded register means the boolean is dead
// rather than live.
var rv32DestOnly = map[string]bool{
	"li": true, "mv": true, "la": true, "lui": true,
	"lw": true, "lh": true, "lhu": true, "lb": true, "lbu": true,
	"snez": true, "seqz": true,
}

// rv32ReadsAhead reports whether reg is still read before something overwrites
// it.  A block boundary does not make a scratch register free: the register
// file is shared with whatever the next block does, so the scan keeps going
// across labels until the register is written.
func rv32ReadsAhead(lines []string, reg string) bool {
	for j := 0; j < len(lines); j++ {
		op, ops, ok := rv32Instr(lines, j)
		if !ok || len(ops) == 0 {
			continue
		}
		if rv32DestOnly[op] && sameReg(ops[0], reg) {
			return false
		}
		for k, o := range ops {
			if k == 0 && rv32DestOnly[op] {
				continue
			}
			if sameReg(o, reg) || strings.HasSuffix(o, "("+reg+")") {
				return true
			}
		}
	}
	return false
}
