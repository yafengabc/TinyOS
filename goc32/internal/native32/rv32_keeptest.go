package native32

import (
	"os"
	"strings"
)

// Keep the tested byte alive across its own test.
//
// A `if (*p != c)` test reaches the backend as `xori d, d, c` + `beqz d`, which
// destroys the very value the arm behind the branch needs, so the emitter
// reloads it:
//
//	lbu  a4, 0(a7)              lbu  a4, 0(a7)
//	xori a4, a4, 44             xori t6, a4, 44
//	beqz a4, .L12          ==>  beqz t6, .L12
//	lbu  a4, 0(a7)              xor  a4, a4, s7
//	xor  a4, a4, s7             sb   a4, 0(a7)
//	sb   a4, 0(a7)
//
// Making the comparison write a register the function does not otherwise use
// keeps the byte in place, so the reload disappears: one instruction off every
// character of a scan loop.  Only the exact shape is rewritten - the test has to
// look at a value this block loaded and nothing may write the register or the
// memory in between - and the spare register has to be unused in the whole
// function.

type rv32LoadedValue struct {
	op  string
	mem string
}

func rv32KeepTestValue(lines []string) []string {
	if os.Getenv("TOSCC_NO_KEEPTEST") != "" {
		return lines
	}
	spare := rv32SparePoolRegs(lines)
	if len(spare) == 0 {
		return lines
	}
	drop := map[int]bool{}
	rewrite := map[int]string{}
	facts := map[string]rv32LoadedValue{}
	spareAt := 0
	for i := 0; i < len(lines); i++ {
		body, comment, ok := rv32Body(lines[i])
		if !ok {
			continue
		}
		if rv32IsCallBody(body) || rv32BodyMayStore(body) {
			facts = map[string]rv32LoadedValue{}
			continue
		}
		if op, dst, mem, isLoad := rv32ParseLoadMem(body); isLoad {
			facts[dst] = rv32LoadedValue{op, mem}
			continue
		}
		if op, ops := rv32Operands(body); op == "xori" && len(ops) == 3 && sameReg(ops[0], ops[1]) {
			d := ops[0]
			if _, held := facts[d]; !held {
				continue
			}
			if i+1 >= len(lines) {
				continue
			}
			branch, _, okb := rv32Body(lines[i+1])
			// The branch must test the comparison result directly; a directive
			// in between means the shape is not the one this pass understands.
			if !okb {
				continue
			}
			bop, breg, btarget, okp := rv32ParseBranch(branch)
			if !okp || (bop != "beqz" && bop != "bnez") || !sameReg(breg, d) {
				continue
			}
			// The arm behind the branch reloads the same location into the same
			// register; nothing else may reach it.
			k := i + 2
			blocked := false
			for ; k < len(lines); k++ {
				if name, isLabel := rv32BlockName(lines[k]); isLabel {
					if rv32BranchTargets(lines, name) != 0 {
						blocked = true
						break
					}
					continue
				}
				break
			}
			if blocked || k >= len(lines) {
				continue
			}
			reload, _, okr := rv32Body(lines[k])
			if !okr {
				continue
			}
			rop, rdst, rmem, okl := rv32ParseLoadMem(reload)
			if !okl || !sameReg(rdst, d) || rop != facts[d].op || rmem != facts[d].mem {
				continue
			}
			tmp := spare[spareAt%len(spare)]
			spareAt++
			newBody := "xori " + tmp + ", " + ops[1] + ", " + ops[2]
			newBranch := bop + " " + tmp + ", " + btarget
			if comment != "" {
				rewrite[i] = "\t" + newBody + " # " + comment
			} else {
				rewrite[i] = "\t" + newBody
			}
			rewrite[i+1] = "\t" + newBranch
			drop[k] = true
			continue
		}
		if rv32InstrWritesReg(body, rv32Operands0(body)) {
			delete(facts, rv32Operands0(body))
		}
	}
	if len(drop) == 0 && len(rewrite) == 0 {
		return lines
	}
	out := make([]string, 0, len(lines))
	for i, line := range lines {
		if drop[i] {
			continue
		}
		if nu, okn := rewrite[i]; okn {
			out = append(out, nu)
			continue
		}
		out = append(out, line)
	}
	return out
}

func rv32Operands0(body string) string {
	_, ops := rv32Operands(body)
	if len(ops) == 0 {
		return ""
	}
	return ops[0]
}

// rv32ParseLoadMem splits a load into its opcode, destination and the memory
// operand, which is compared textually (the address must be identical).
func rv32ParseLoadMem(body string) (op, dst, mem string, ok bool) {
	f := strings.Fields(body)
	if len(f) != 3 {
		return "", "", "", false
	}
	switch f[0] {
	case "lb", "lbu", "lh", "lhu", "lw":
	default:
		return "", "", "", false
	}
	if !strings.HasSuffix(f[1], ",") {
		return "", "", "", false
	}
	dst = strings.TrimSuffix(f[1], ",")
	mem = strings.TrimSpace(f[2])
	if !strings.Contains(mem, "(") {
		return "", "", "", false
	}
	return f[0], dst, mem, true
}

// rv32BodyMayStore reports whether the instruction can write memory.
func rv32BodyMayStore(body string) bool {
	f := strings.Fields(body)
	if len(f) == 0 {
		return false
	}
	switch f[0] {
	case "sb", "sh", "sw":
		return true
	}
	return false
}

// rv32InstrWritesReg reports whether the instruction defines reg as a result.
func rv32InstrWritesReg(body, reg string) bool {
	if reg == "" {
		return false
	}
	op, ops := rv32Operands(body)
	if len(ops) == 0 {
		return false
	}
	switch op {
	case "sb", "sh", "sw", "beq", "bne", "blt", "bge", "bltu", "bgeu",
		"beqz", "bnez", "blez", "bgez", "bltz", "bgtz", "bgt", "ble",
		"j", "ret", "jal":
		return false
	}
	return sameReg(ops[0], reg)
}



