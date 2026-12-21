package native32

import (
	"os"
	"strconv"
	"strings"
)

// Two folds for the shapes the allocator leaves in the hottest loops.
//
// rv32FoldBranchCopies: a value ends up copied into a scratch register only to
// be tested by the next branch (`andi s4, a4, 255; mv a4, s4; bne a4, t1, .L`).
// The branch can read the source register directly, and the copy goes.  The
// copy's destination has to be a register that is dead at block boundaries,
// elsewhere the branch target could still read it.
//
// rv32FoldAndiChains: two masks in a row on the same value (`andi a4, s0, 255;
// andi a0, a4, 1`).  One and of the intersection does the same work.
func rv32FoldBranchCopies(lines []string) []string {
	if os.Getenv("TOSCC_NO_BRNCOPY") != "" {
		return lines
	}
	out := make([]string, 0, len(lines))
	for i := 0; i < len(lines); i++ {
		d, s, ok := rv32Move(lines[i])
		if !ok || sameReg(d, s) || !rv32VolatileReg(d) {
			out = append(out, lines[i])
			continue
		}
		if _, comment, ok := rv32Body(lines[i]); !ok || comment != "" {
			out = append(out, lines[i])
			continue
		}
		// The branch has to be the very next instruction: anything in between
		// could write s and change what the test sees.
		j := i + 1
		for j < len(lines) {
			if _, _, ok := rv32Body(lines[j]); ok {
				break
			}
			if _, ok := armIsLabelName(lines[j]); ok {
				break
			}
			j++
		}
		if j >= len(lines) || j != i+1 {
			out = append(out, lines[i])
			continue
		}
		body, _, ok := rv32Body(lines[j])
		if !ok {
			out = append(out, lines[i])
			continue
		}
		if !rv32CondBranch(body) || rv32CountReg(body, d) != 1 || rv32CountReg(body, s) != 0 {
			out = append(out, lines[i])
			continue
		}
		if rv32ReadBeforeWrite(lines[j+1:], d) {
			out = append(out, lines[i])
			continue
		}
		nb, ok := rv32SubRegRead(lines[j], d, s)
		if !ok {
			out = append(out, lines[i])
			continue
		}
		out = append(out, nb)
		i = j
	}
	return out
}

// rv32CondBranch reports whether body is a conditional branch on a register
// pair, the only shape whose operands rv32SubRegRead can rewrite safely.
func rv32CondBranch(body string) bool {
	fields := strings.Fields(body)
	if len(fields) == 0 {
		return false
	}
	switch fields[0] {
	case "beq", "bne", "blt", "bge", "bltu", "bgeu", "bgt", "ble",
		"bgtu", "bleu", "beqz", "bnez", "bgtz", "blez":
		return true
	}
	return false
}

func rv32FoldAndiChains(lines []string) []string {
	if os.Getenv("TOSCC_NO_ANDICHAIN") != "" {
		return lines
	}
	out := make([]string, 0, len(lines))
	for i := 0; i < len(lines); i++ {
		t, x, m1, ok := rv32ParseAndi(lines[i])
		if !ok || !rv32VolatileReg(t) {
			out = append(out, lines[i])
			continue
		}
		if i+1 >= len(lines) {
			out = append(out, lines[i])
			continue
		}
		d, src, m2, ok := rv32ParseAndi(lines[i+1])
		if !ok || !sameReg(src, t) {
			out = append(out, lines[i])
			continue
		}
		if _, _, ok := rv32Body(lines[i+1]); !ok {
			out = append(out, lines[i])
			continue
		}
		m := m1 & m2
		if m < 0 || m > 2047 {
			out = append(out, lines[i])
			continue
		}
		// t may only be read by the second and; a later read would see the
		// unmasked value once the first one is gone.
		if rv32ReadBeforeWrite(lines[i+2:], t) {
			out = append(out, lines[i])
			continue
		}
		out = append(out, "\tandi "+d+", "+x+", "+strconv.FormatInt(m, 10))
		i++
	}
	return out
}

// rv32RematSpillLoads replaces a store/reload pair around a cheap computation
// with the computation itself.  A value that is stored to the frame, overwritten
// in its register by the next expression and then reloaded costs a store, a
// load and the store-forwarding stall in between; recomputing it costs one
// instruction and touches no memory.
func rv32RematSpillLoads(lines []string) []string {
	if os.Getenv("TOSCC_NO_REMAT") != "" {
		return lines
	}
	out := make([]string, 0, len(lines))
	for i := 0; i < len(lines); i++ {
		op, d, off, ok := rv32ParseSpAccess(lines[i])
		if !ok || op != "sw" {
			out = append(out, lines[i])
			continue
		}
		defIdx := -1
		var defBody string
		for k := i - 1; k >= 0; k-- {
			if _, ok := armIsLabelName(lines[k]); ok {
				break
			}
			b, _, ok := rv32Body(lines[k])
			if !ok {
				continue
			}
			if sameReg(rv32Writes(lines[k]), d) {
				defIdx, defBody = k, b
				break
			}
		}
		if defIdx < 0 || !rv32RematBody(defBody, d) {
			out = append(out, lines[i])
			continue
		}
		src := rv32RematSrc(defBody)
		use := -1
		bad := false
		clobbered := false
		for k := i + 1; k < len(lines); k++ {
			if _, ok := armIsLabelName(lines[k]); ok {
				bad = true
				break
			}
			b, _, ok := rv32Body(lines[k])
			if !ok {
				continue
			}
			switch {
			case strings.HasPrefix(b, "call ") || strings.HasPrefix(b, "tail "):
				bad = true
			case rv32BranchOrCall(b):
				bad = true
			}
			if bad {
				break
			}
			if sameReg(rv32Writes(lines[k]), src) {
				bad = true
				break
			}
			if o2, r2, off2, ok := rv32ParseSpAccess(lines[k]); ok && off2 == off {
				if o2 == "lw" && sameReg(r2, d) {
					use = k
					break
				}
				// Anything else on the slot before the reload means the store is
				// not a pure save.
				bad = true
				break
			}
			if rv32WritesSpAddr(b) {
				bad = true
				break
			}
			if sameReg(rv32Writes(lines[k]), d) {
				// d is overwritten before the reload; only the reload matters.
				clobbered = true
				continue
			}
		}
		if bad || use < 0 {
			out = append(out, lines[i])
			continue
		}
		// Emit the range with the store dropped.  When nothing overwrote d, the
		// value is still there and the reload goes too; otherwise the reload
		// recomputes the same expression.
		for k := i + 1; k < use; k++ {
			out = append(out, lines[k])
		}
		if !clobbered {
			i = use
			continue
		}
		out = append(out, "\t"+defBody)
		i = use
	}
	return out
}

// rv32RematBody reports whether body is cheap enough to recompute in place of a
// memory round trip, and that its destination is reg.
func rv32RematBody(body, reg string) bool {
	fields := strings.SplitN(body, " ", 2)
	if len(fields) != 2 {
		return false
	}
	ops := strings.Split(fields[1], ",")
	if len(ops) != 2 && len(ops) != 3 {
		return false
	}
	if !sameReg(strings.TrimSpace(ops[0]), reg) {
		return false
	}
	switch fields[0] {
	case "andi", "addi", "ori", "li", "xori":
		return true
	case "slli", "srli", "srai":
		return true
	}
	return false
}

// rv32RematSrc is the register operand a recomputed body reads.
func rv32RematSrc(body string) string {
	fields := strings.SplitN(body, " ", 2)
	if len(fields) != 2 {
		return ""
	}
	ops := strings.Split(fields[1], ",")
	if len(ops) < 2 {
		return ""
	}
	return strings.TrimSpace(ops[1])
}

// rv32WritesSpAddr reports whether body forms a pointer into the current frame,
// which would let an access reach the slot the store wrote.
func rv32WritesSpAddr(body string) bool {
	if !strings.HasPrefix(body, "addi ") {
		return false
	}
	ops := strings.Split(strings.TrimPrefix(body, "addi "), ",")
	if len(ops) != 3 {
		return false
	}
	return strings.TrimSpace(ops[1]) == "sp"
}

func rv32ParseSpAccess(line string) (op, reg string, off int64, ok bool) {
	body, _, ok := rv32Body(line)
	if !ok {
		return "", "", 0, false
	}
	fields := strings.SplitN(body, " ", 2)
	if len(fields) != 2 {
		return "", "", 0, false
	}
	switch fields[0] {
	case "lw", "sw", "lh", "lhu", "sh", "lb", "lbu", "sb":
	default:
		return "", "", 0, false
	}
	ops := strings.Split(fields[1], ",")
	if len(ops) != 2 {
		return "", "", 0, false
	}
	mem := strings.TrimSpace(ops[1])
	if !strings.HasSuffix(mem, "(sp)") {
		return "", "", 0, false
	}
	v, err := strconv.ParseInt(strings.TrimSuffix(mem, "(sp)"), 10, 64)
	if err != nil {
		return "", "", 0, false
	}
	return fields[0], strings.TrimSpace(ops[0]), v, true
}

func rv32ParseAndi(line string) (dst, src string, imm int64, ok bool) {	body, _, ok := rv32Body(line)
	if !ok {
		return "", "", 0, false
	}
	fields := strings.SplitN(body, " ", 2)
	if len(fields) != 2 || fields[0] != "andi" {
		return "", "", 0, false
	}
	ops := strings.Split(fields[1], ",")
	if len(ops) != 3 {
		return "", "", 0, false
	}
	v, err := strconv.ParseInt(strings.TrimSpace(ops[2]), 10, 64)
	if err != nil {
		return "", "", 0, false
	}
	return strings.TrimSpace(ops[0]), strings.TrimSpace(ops[1]), v, true
}
