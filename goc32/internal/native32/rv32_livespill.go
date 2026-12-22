package native32

import (
	"os"
	"strconv"
	"strings"
)

// A value that never leaves its register still gets reloaded from the spill
// slot that already holds it.  coremark's mergesort walk comes out as
//
//	sw   s6, 24(sp)        ; run length, stored once per run
//	...
//	.L8:
//	lw   s0, 0(s0)
//	addi s1, s1, 1
//	beqz s0, .L10
//	lw   a5, 24(sp)        ; <- reload of a register that never moved
//	addi s7, s7, 1
//	blt  s7, a5, .L8
//
// so the hottest loop of the benchmark pays a load for a value that is still
// sitting in s6.  The reload becomes a move, and the store leaves once nothing
// reads the slot any more; the copy folding that runs after this pass turns the
// move into a use of the original register where it can.

func rv32ForwardLiveSpills(lines []string) []string {
	if os.Getenv("TOSCC_NO_LIVESPILL") != "" {
		return lines
	}
	type slot struct {
		store int
		src   string
		loads []int
		bad   bool
	}
	slots := map[string]*slot{}
	get := func(off string) *slot {
		s := slots[off]
		if s == nil {
			s = &slot{store: -1}
			slots[off] = s
		}
		return s
	}
	for i := 0; i < len(lines); i++ {
		op, ops, ok := rv32Instr(lines, i)
		if !ok || len(ops) != 2 {
			continue
		}
		off, ok := rv32SpOffset(ops[1])
		if !ok {
			continue
		}
		switch op {
		case "sw":
			s := get(off)
			if s.store >= 0 {
				s.bad = true
			}
			s.store = i
			s.src = ops[0]
		case "lw":
			s := get(off)
			s.loads = append(s.loads, i)
		default:
			// A wider or narrower access to the same slot means the value in
			// the register is not what a reload would see.
			get(off).bad = true
		}
	}
	jumps := rv32BuildJumpIndex(lines)
	out := append([]string(nil), lines...)
	drop := map[int]bool{}
	for _, s := range slots {
		if s.bad || s.store < 0 || len(s.loads) == 0 || !rv32IsReg(s.src) {
			continue
		}
		done := 0
		for _, j := range s.loads {
			op, ops, ok := rv32Instr(out, j)
			if !ok || op != "lw" || len(ops) != 2 {
				continue
			}
			dst := ops[0]
			if !rv32IsReg(dst) || sameReg(dst, s.src) {
				continue
			}
			if !rv32SpillStillHolds(lines, jumps, s.store, j, s.src) {
				continue
			}
			out[j] = "\tmv " + dst + ", " + s.src
			done++
		}
		if done == len(s.loads) {
			drop[s.store] = true
		}
	}
	if len(drop) == 0 {
		return lines
	}
	res := make([]string, 0, len(out))
	for i, line := range out {
		if !drop[i] {
			res = append(res, line)
		}
	}
	return res
}

// rv32SpillStillHolds reports whether src still holds the value the store at
// lines[store] wrote by the time lines[load] runs.
func rv32SpillStillHolds(lines []string, jumps map[string][]int, store, load int, src string) bool {
	for i := store + 1; i < load; i++ {
		if name, ok := rv32LabelName(lines[i]); ok {
			// Nothing may enter this window from before the store: such a path
			// would read the slot without having written it.
			for _, from := range jumps[name] {
				if from < store {
					return false
				}
			}
			continue
		}
		op, ops, ok := rv32Instr(lines, i)
		if !ok || len(ops) == 0 {
			continue
		}
		if rv32WritesTo(op, ops, src) {
			return false
		}
		if tgt, isJump := rv32JumpLabel(op, ops); isJump {
			// A back edge to before the store may run code that rewrites src.
			if idx, ok := rv32LabelAt(lines, tgt); ok && idx <= store {
				return false
			}
		}
		if rv32VolatileReg(src) && (op == "call" || op == "jalr" || op == "ecall") {
			return false
		}
	}
	return true
}

// rv32BuildJumpIndex maps every label to the instructions that jump to it.
func rv32BuildJumpIndex(lines []string) map[string][]int {
	out := map[string][]int{}
	for i := 0; i < len(lines); i++ {
		op, ops, ok := rv32Instr(lines, i)
		if !ok || len(ops) == 0 {
			continue
		}
		if tgt, ok := rv32JumpLabel(op, ops); ok {
			out[tgt] = append(out[tgt], i)
		}
	}
	return out
}

// rv32JumpLabel returns the label a control-transfer instruction jumps to.
func rv32JumpLabel(op string, ops []string) (string, bool) {
	switch op {
	case "j", "b", "call":
		if len(ops) >= 1 {
			return ops[len(ops)-1], true
		}
		return "", false
	case "beqz", "bnez", "blez", "bgez", "bltz", "bgtz":
		if len(ops) == 2 {
			return ops[1], true
		}
		return "", false
	}
	if strings.HasPrefix(op, "b") && len(ops) >= 3 {
		return ops[2], true
	}
	return "", false
}

// rv32WritesTo reports whether the instruction writes reg.
func rv32WritesTo(op string, ops []string, reg string) bool {
	if len(ops) == 0 {
		return false
	}
	switch op {
	case "sw", "sh", "sb", "beq", "bne", "beqz", "bnez", "blt", "bge", "bltu", "bgeu",
		"j", "b", "ret", "call", "jalr", "ecall", "fence", "nop":
		return false
	}
	return sameReg(ops[0], reg)
}

// rv32SpOffset returns the frame offset of a `N(sp)` operand.
func rv32SpOffset(op string) (string, bool) {
	if !strings.HasSuffix(op, "(sp)") {
		return "", false
	}
	off := strings.TrimSuffix(op, "(sp)")
	if _, err := strconv.Atoi(off); err != nil {
		return "", false
	}
	return off, true
}

// rv32LabelName reports whether the line is a bare label.
func rv32LabelName(line string) (string, bool) {
	s := strings.TrimSpace(line)
	if !strings.HasSuffix(s, ":") || strings.ContainsAny(s, " \t") {
		return "", false
	}
	name := strings.TrimSuffix(s, ":")
	if name == "" {
		return "", false
	}
	return name, true
}

func rv32LabelLine(line string) bool {
	_, ok := rv32LabelName(line)
	return ok
}
