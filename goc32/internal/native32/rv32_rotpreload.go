package native32

import (
	"os"
	"strconv"
	"strings"
)

// Rotated loop-head reload folding.
//
// The emitter rotates `for (; *p; p++)` so the next byte is loaded at the
// bottom of the loop and tested by the back edge:
//
//	.L1: lbu a4, 0(a3)          # first byte
//	     beqz a4, .L4
//	.L5: beq a2, t2, .L4        # loop condition, state != CORE_INVALID
//	.L2: lbu s0, 0(a3)          # <- the same byte, loaded again for the body
//	     xori a4, s0, 44
//	  ...  case bodies read s0 ...
//	.L3: lbu a4, 1(a3)          # preload of the next byte
//	     addi a3, a3, 1
//	     bnez a4, .L5
//
// The preloaded byte is exactly what the body needs, but a4 is reused as the
// ',' compare scratch one instruction later, so the emitter re-reads the byte
// into the register the case bodies scan.  Carrying it in that register from
// the preload on removes one load per character: rename the preload (and the
// entry load that falls into the same join) to the body's register and delete
// the reload.
//
// The fold only runs when the join has exactly one branch predecessor (the
// back edge) plus the fall-through block, when nothing between the preload and
// the reload mentions either register, when the reload's block is not entered
// from anywhere else, and when the preload register is rewritten before
// anything reads it again.

// rotReg strips the operand separator from a field of an instruction body.
func rotReg(tok string) string {
	return strings.TrimSuffix(strings.TrimSpace(tok), ",")
}

func rv32FoldRotatedReloads(lines []string) []string {
	if os.Getenv("TOSCC_NO_ROTRELOAD") != "" {
		return lines
	}
	for pass := 0; pass < 8; pass++ {
		out, ok := rv32FoldRotatedReloadOnce(lines)
		if !ok {
			return lines
		}
		lines = out
	}
	return lines
}

func rv32FoldRotatedReloadOnce(lines []string) ([]string, bool) {
	labels := map[string]int{}
	targets := map[string]bool{}
	for i, l := range lines {
		if n, ok := armIsLabelName(l); ok {
			labels[n] = i
		}
		if b, _, ok := rv32Body(l); ok {
			if _, t, okb := rv32BranchTarget(b); okb {
				targets[t] = true
			}
		}
	}

	for i := 0; i+2 < len(lines); i++ {
		bi, _, ok := rv32Body(lines[i])
		if !ok {
			continue
		}
		op, R, B, k, okm := rv32SplitMem(bi)
		if !okm || op != "lbu" || k <= 0 || k > 8 {
			continue
		}
		b2, _, ok2 := rv32Body(lines[i+1])
		if !ok2 {
			continue
		}
		f2 := strings.Fields(b2)
		if len(f2) != 4 || f2[0] != "addi" || !sameReg(rotReg(f2[1]), B) || !sameReg(rotReg(f2[2]), B) || f2[3] != strconv.Itoa(k) {
			continue
		}
		b3, _, ok3 := rv32Body(lines[i+2])
		if !ok3 {
			continue
		}
		f3 := strings.Fields(b3)
		J := ""
		switch {
		case len(f3) == 3 && f3[0] == "bnez" && sameReg(rotReg(f3[1]), R):
			J = f3[2]
		case len(f3) == 3 && f3[0] == "beqz" && sameReg(rotReg(f3[1]), R):
			// Inverted form: branch to the exit, then jump back to the join.
			nx := -1
			for q := i + 3; q < len(lines) && q <= i+5; q++ {
				if _, _, okq := rv32Body(lines[q]); okq {
					nx = q
					break
				}
			}
			if nx < 0 {
				continue
			}
			bn, _, okn := rv32Body(lines[nx])
			if !okn {
				continue
			}
			fn := strings.Fields(bn)
			if len(fn) != 2 || fn[0] != "j" {
				continue
			}
			J = fn[1]
		}
		if J == "" {
			continue
		}
		if rv32BranchTargets(lines, J) != 1 {
			continue
		}
		jIdx, okj := labels[J]
		if !okj {
			continue
		}

		// Walk the unique fall-through path from the join to the reload.
		reload, S := -1, ""
		var crossed []string
		dead := false
		for q := jIdx + 1; q < len(lines) && !dead; q++ {
			line := lines[q]
			if n, ok := armIsLabelName(line); ok {
				if targets[n] {
					dead = true
				}
				continue
			}
			bq, _, okq := rv32Body(line)
			if !okq {
				continue
			}
			if o, v, base, off, okr := rv32SplitMem(bq); okr {
				if o == "lbu" && off == 0 && sameReg(base, B) {
					reload, S = q, v
				}
				break
			}
			fq := strings.Fields(bq)
			switch fq[0] {
			case "j", "jr", "ret", "call", "tail", "jal", "jalr", "ecall", "ebreak", "unreachable":
				dead = true
				continue
			}
			if _, tq, okc := rv32BranchTarget(bq); okc {
				crossed = append(crossed, tq)
				continue
			}
			if w := rv32Writes(line); w != "" && (sameReg(w, B) || sameReg(w, R)) {
				dead = true
			}
		}
		if dead || reload < 0 || S == "" || sameReg(S, R) || !rv32Reg.MatchString(S) {
			continue
		}
		// The registers the rename touches must be untouched in between.
		clean := true
		for q := i + 3; q < reload; q++ {
			bq, _, okq := rv32Body(lines[q])
			if !okq {
				continue
			}
			if rv32HasReg(bq, R) || rv32HasReg(bq, S) {
				clean = false
				break
			}
		}
		if !clean {
			continue
		}
		// Nothing may enter the reload sideways and expect the old register.
		for _, t := range crossed {
			if rv32RotBlockReads(lines, labels, t, S) || rv32RotBlockReads(lines, labels, t, R) {
				clean = false
			}
		}
		if !clean {
			continue
		}
		// The preload register has to be dead: its next mention must be a write.
		if !rv32RotPreloadDeadAfter(lines, reload+1, R) {
			continue
		}
		// The fall-through block into the join has to reach it with the same byte.
		prev := -1
		for q := jIdx - 1; q >= 0; q-- {
			if _, ok := armIsLabelName(lines[q]); ok {
				prev = q
				break
			}
		}
		if prev < 0 {
			continue
		}
		pLoad := -1
		last := ""
		for q := prev + 1; q < jIdx; q++ {
			bq, _, okq := rv32Body(lines[q])
			if !okq {
				continue
			}
			last = bq
			if rv32HasReg(bq, S) {
				clean = false
			}
			if o, v, base, off, okr := rv32SplitMem(bq); okr {
				if o == "lbu" && off == 0 && sameReg(base, B) && sameReg(v, R) {
					pLoad = q
				}
			}
		}
		// The block has to reach the join by falling through, and its own exit
		// must not read the register the renamed load now writes.
		entryTarget := ""
		if f := strings.Fields(last); len(f) > 0 {
			switch f[0] {
			case "j", "jr", "ret", "unreachable":
				clean = false
			}
			if _, t, okb := rv32BranchTarget(last); okb {
				entryTarget = t
			}
		}
		if entryTarget != "" && rv32RotBlockReads(lines, labels, entryTarget, S) {
			clean = false
		}
		if !clean || pLoad < 0 {
			continue
		}

		out := make([]string, 0, len(lines))
		for q, line := range lines {
			if q == reload {
				continue
			}
			if q >= i && q <= i+2 {
				line = rv32ReplaceRegInLine(line, R, S)
			}
			if q >= pLoad && q < jIdx {
				line = rv32ReplaceRegInLine(line, R, S)
			}
			out = append(out, line)
		}
		return out, true
	}
	return nil, false
}

// rv32RotPreloadDeadAfter reports that the first instruction mentioning reg at
// or after pos only writes it.
func rv32RotPreloadDeadAfter(lines []string, pos int, reg string) bool {
	for q := pos; q < len(lines); q++ {
		line := lines[q]
		if _, ok := armIsLabelName(line); ok {
			continue
		}
		b, _, okb := rv32Body(line)
		if !okb {
			continue
		}
		if !rv32HasReg(b, reg) {
			continue
		}
		if w := rv32Writes(line); w != "" && sameReg(w, reg) {
			rest := b
			if p := strings.Index(b, ","); p > 0 {
				rest = b[p:]
			}
			return !rv32HasReg(rest, reg)
		}
		return false
	}
	return true
}

// rv32RotBlockReads reports whether the block that starts at label reads reg
// before writing it.  A block that only overwrites the register (the epilogue
// reloading a callee-saved value, say) is harmless.
func rv32RotBlockReads(lines []string, labels map[string]int, label, reg string) bool {
	start, ok := labels[label]
	if !ok {
		return true
	}
	for q := start + 1; q < len(lines); q++ {
		if _, ok := armIsLabelName(lines[q]); ok {
			return false
		}
		b, _, okb := rv32Body(lines[q])
		if !okb || !rv32HasReg(b, reg) {
			continue
		}
		if w := rv32Writes(lines[q]); w != "" && sameReg(w, reg) && !rv32ReadsReg(b, reg) {
			return false
		}
		return true
	}
	return false
}
