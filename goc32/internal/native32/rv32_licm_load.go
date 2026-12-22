package native32

import (
	"os"
	"strconv"
	"strings"
)

// Loop-invariant load hoisting.
//
// A pointer walk keeps reloading its compare key from a fixed address.  In
// core_list_find the inner loop is
//
//	lw  a4, 4(s0)
//	lh  a5, 2(a4)
//	lh  a0, 0(a2)     <- info->idx, invariant for the whole walk
//	beq a5, a0, done
//	lw  s0, 0(s0)
//	bnez s0, loop
//
// where clang hoists the third load and we do not: six instructions per node
// against five.  rv32HoistLoopInvariants only knows pure ALU ops, so loads
// need their own pass.  A load can be hoisted when nothing in the loop can
// change the memory it reads and the loaded register cannot be observed
// anywhere but the branch that consumes it here:
//
//   - the loop contains no store and no call,
//   - the load appears exactly once in the loop,
//   - its base register is written nowhere in the loop, and the offset is a
//     plain number,
//   - the instruction right after it is a conditional branch reading the
//     loaded register, and that branch is the only reader inside the loop,
//   - outside the loop the register is written before it is ever read,
//   - a t register is free across the whole loop span.
//
// The load is then emitted before the header against that t register and the
// branch reads the t register instead.

func rv32LICMLoadOp(op string) bool {
	switch op {
	case "lw", "lh", "lhu", "lb", "lbu":
		return true
	}
	return false
}

func rv32LICMStoreOp(op string) bool {
	switch op {
	case "sw", "sh", "sb":
		return true
	}
	return false
}

// rv32LICMLoadOperand splits "0(a2)" into its offset and base register.
func rv32LICMLoadOperand(tok string) (off, base string, ok bool) {
	i := strings.IndexByte(tok, '(')
	if i < 0 || !strings.HasSuffix(tok, ")") {
		return "", "", false
	}
	off = strings.TrimSpace(tok[:i])
	base = strings.TrimSpace(tok[i+1 : len(tok)-1])
	if !rv32Reg.MatchString(base) {
		return "", "", false
	}
	if off != "" {
		if _, err := strconv.ParseInt(off, 0, 64); err != nil {
			return "", "", false
		}
	}
	return off, base, true
}

// rv32LICMLoadSafeLoop reports whether the loop neither stores nor calls and
// whether `base` survives it untouched.
func rv32LICMLoadSafeLoop(lines []string, hPos, backIdx int, base string) bool {
	for j := hPos; j <= backIdx; j++ {
		ib, _, ok := rv32Body(lines[j])
		if !ok {
			continue
		}
		op := strings.Fields(ib)[0]
		switch op {
		case "sw", "sh", "sb":
			return false
		case "call", "tail", "jalr", "jal", "ecall", "ebreak":
			return false
		}
		if w := rv32Writes(lines[j]); w != "" && sameReg(w, base) {
			return false
		}
	}
	return true
}

// rv32LicmRegRewrittenAfter reports whether every read of reg after the loop
// is preceded by a write, so dropping the in-loop definition cannot be
// observed there.
func rv32LicmRegRewrittenAfter(lines []string, from int, reg string) bool {
	for j := from; j < len(lines); j++ {
		ib, _, ok := rv32Body(lines[j])
		if !ok {
			continue
		}
		if w := rv32Writes(lines[j]); w != "" && sameReg(w, reg) {
			return true
		}
		if rv32HasReg(ib, reg) {
			return false
		}
	}
	return true
}

func rv32HoistInvariantLoads(lines []string) []string {
	if os.Getenv("TOSCC_NO_LICMLOAD") != "" {
		return lines
	}
	for pass := 0; pass < 8; pass++ {
		live := rv32HoistTLiveness(lines)
		out, changed := rv32HoistInvariantLoadOnce(lines, live)
		if !changed {
			break
		}
		lines = out
	}
	return lines
}

func rv32HoistInvariantLoadOnce(lines []string, live []uint8) ([]string, bool) {
	for _, lp := range rv32FindLICMLoops(lines) {
		for j := lp.hPos; j <= lp.backIdx && j+1 < len(lines); j++ {
			body, _, ok := rv32Body(lines[j])
			if !ok {
				continue
			}
			op, ops := rv32Operands(body)
			if !rv32LICMLoadOp(op) || len(ops) != 2 {
				continue
			}
			dest, off, base := ops[0], "", ""
			if !rv32HoistDestReg(dest) {
				continue
			}
			var okOff bool
			off, base, okOff = rv32LICMLoadOperand(ops[1])
			if !okOff || base == dest {
				continue
			}
			// Exactly one occurrence of this load in the loop.
			count := 0
			for k := lp.hPos; k <= lp.backIdx; k++ {
				kb, _, kok := rv32Body(lines[k])
				if kok && kb == body {
					count++
				}
			}
			if count != 1 {
				continue
			}
			if !rv32LICMLoadSafeLoop(lines, lp.hPos, lp.backIdx, base) {
				continue
			}
			// The consumer: a conditional branch right below that reads dest,
			// and the only place inside the loop that reads it.
			bb, _, bok := rv32Body(lines[j+1])
			if !bok {
				continue
			}
			if _, _, _, okc := rv32SplitCondBranch(bb); !okc || !rv32ReadsReg(bb, dest) {
				continue
			}
			otherRead := false
			for k := lp.hPos; k <= lp.backIdx; k++ {
				if k == j || k == j+1 {
					continue
				}
				kb, _, kok := rv32Body(lines[k])
				if kok && rv32HasReg(kb, dest) {
					otherRead = true
					break
				}
			}
			if otherRead {
				continue
			}
			if !rv32LicmRegRewrittenAfter(lines, lp.backIdx+1, dest) {
				continue
			}
			free := rv32PickTRegs(lines, live, lp.hPos, lp.backIdx, 1)
			if len(free) == 0 {
				continue
			}
			tReg := free[0]
			hoisted := "\t" + op + " " + tReg
			if off != "" {
				hoisted += ", " + off + "(" + base + ")"
			} else {
				hoisted += ", (" + base + ")"
			}
			out := make([]string, 0, len(lines))
			for k, line := range lines {
				if k == lp.hPos {
					out = append(out, hoisted)
				}
				if k == j {
					continue
				}
				if k == j+1 {
					nb, comment, _ := rv32Body(line)
					nb = "\t" + rv32ReplaceReg(nb, dest, tReg)
					if comment != "" {
						nb += " " + comment
					}
					out = append(out, nb)
					continue
				}
				out = append(out, line)
			}
			return out, true
		}
	}
	return lines, false
}
