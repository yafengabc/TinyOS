package native32

import "strings"

// This file holds the late peepholes that clean up shapes the pool, loop-slot
// and spill passes introduce after the main copy folding has already run.
//
//	rv32FoldLatchCopies     add d, iv, step ; mv iv, d ; blt d, lim  ->  add iv, iv, step ; blt iv, lim
//	rv32FoldSubsumedMasks   andi x, z, 0xff ; and d, x, 0xffff       ->  mv d, x
//	rv32DropDeadLoadImms    li a5, 65535 ; <never reads a5>          ->  (dropped)
//	rv32InvertBranchesLoose the same inversion as rv32InvertBranches, but it
//	                        looks past the .balign directives the emitter puts
//	                        between a jump and its target.

// rv32FoldLatchCopies collapses a loop latch's induction-variable copy:
//
//	add  a4, a7, s5
//	mv   a7, a4
//	bgeu a4, s6, .Lexit
//	j    .Lhead
//
// The copy exists because the two-address form keeps the new value in a
// temporary and the latch then moves it back into the induction register.  Both
// sides of the move carry the same value, so the producer can write the
// induction register directly and the branch can test it there.  That removes
// one instruction per element and lets rv32InvertBranchesLoose trade the jump
// for a fall-through.
func rv32FoldLatchCopies(lines []string) []string {
	live := rv32LiveAfter(lines)
	out := make([]string, 0, len(lines))
	for i := 0; i < len(lines); i++ {
		if i > 0 && i+1 < len(lines) {
			// mv iv, t : the move copies the freshly computed temporary t back
			// into the induction register iv.
			if iv, t, ok := rv32Move(lines[i]); ok && !sameReg(iv, t) && rv32TmpReg(t) && !sameReg(iv, "sp") {
				pb, _, pok := rv32Body(lines[i-1])
				nb, _, nok := rv32Body(lines[i+1])
				if pok && nok &&
					sameReg(rv32Writes(lines[i-1]), t) &&
					rv32ReadsReg(pb, iv) && !rv32ReadsReg(pb, t) &&
					rv32ReadsReg(nb, t) && !rv32ReadsReg(nb, iv) &&
					rv32RegDeadAt(live, i+1, t) {
					np, ok1 := rv32Retarget(lines[i-1], t, iv)
					nn, ok2 := rv32SubRegRead(lines[i+1], t, iv)
					if ok1 && ok2 && len(out) > 0 {
						out[len(out)-1] = np
						out = append(out, nn)
						i++ // the move is gone and the branch is already emitted
						continue
					}
				}
			}
		}
		out = append(out, lines[i])
	}
	return out
}

// rv32FoldSubsumedMasks removes a mask that a narrower mask already implies:
//
//	andi a3, s4, 255
//	li   a5, 65535
//	and  a2, a3, a5
//
// The second mask is wider, so the result is a3 itself.  The rewrite leaves a
// move that the copy folding removes; the constant load then has no reader and
// rv32DropDeadLoadImms drops it.  Masks are tracked per register so a chain of
// three also collapses, and when the new mask is the narrower one the result
// keeps the intersection.
func rv32FoldSubsumedMasks(lines []string) []string {
	live := rv32LiveAfter(lines)
	mask := map[string]int64{}   // register -> mask its last definition applied
	consts := map[string]int64{} // register -> value of its last `li`
	clearVolatile := func() {
		for r := range mask {
			if rv32VolatileReg(canonReg(r)) || canonReg(r) == "ra" {
				delete(mask, r)
			}
		}
		for r := range consts {
			if rv32VolatileReg(canonReg(r)) || canonReg(r) == "ra" {
				delete(consts, r)
			}
		}
	}
	out := make([]string, 0, len(lines))
	for i := 0; i < len(lines); i++ {
		line := lines[i]
		body, _, ok := rv32Body(line)
		if !ok {
			if !strings.HasPrefix(line, "\t") {
				// A label ends the straight-line reasoning.
				mask = map[string]int64{}
				consts = map[string]int64{}
			}
			out = append(out, line)
			continue
		}
		if op, _ := rv32Operands(body); op == "call" || op == "tail" || op == "jal" ||
			op == "jalr" || op == "ecall" {
			clearVolatile()
			out = append(out, line)
			continue
		}
		if imm, ok := rv32LoadImm(body); ok {
			consts[imm.dst] = imm.val
			delete(mask, imm.dst)
			out = append(out, line)
			continue
		}
		if d, s, _, okm := rv32MaskField(body, consts); okm {
			if mv := rv32MaskValue(body, consts); mv >= 0 {
				if mx, okx := mask[s]; okx && !sameReg(d, s) {
					u1, u2 := uint32(mx), uint32(mv)
					if u1&^u2 == 0 {
						// s is already masked at least as narrowly: d == s.
						// A store that consumes d right away can take s
						// directly when nothing later reads d; anything else
						// goes through a move that copy folding can remove.
						if i+1 < len(lines) && rv32RegDeadAt(live, i+1, d) {
							if nb, okn := rv32StoreReads(lines[i+1], d, s); okn {
								out = append(out, nb)
								i++
								mask[d] = mx
								continue
							}
						}
						out = append(out, "\tmv "+d+", "+s)
						mask[d] = mx
						continue
					}
					mask[d] = int64(u1 & u2)
				} else {
					mask[d] = mv
				}
			} else {
				delete(mask, d)
			}
			out = append(out, line)
			continue
		}
		if w := rv32Writes(line); w != "" {
			delete(mask, w)
			delete(consts, w)
		}
		out = append(out, line)
	}
	return out
}

// rv32StoreReads rewrites the value operand of a store so that it reads src
// instead of old, and reports whether the line was a store that read old exactly
// once.  The store consumes the value, so no liveness question is left open.
func rv32StoreReads(line, old, nu string) (string, bool) {
	body, _, ok := rv32Body(line)
	if !ok {
		return "", false
	}
	fields := strings.Fields(body)
	if len(fields) == 0 {
		return "", false
	}
	switch fields[0] {
	case "sb", "sh", "sw":
		return rv32SubRegRead(line, old, nu)
	}
	return "", false
}

// rv32DropDeadLoadImms deletes a constant load whose destination is written
// again before anything reads it.  The pool and slot passes leave these behind
// whenever they delete the only consumer of a mask constant:
//
//	li   a5, 65535
//	slli s6, a4, 16     ; neither instruction reads a5
//	srli s6, s6, 16
//
// Only the straight-line part of a block is considered: a label, a jump, or a
// branch ends the analysis and keeps the load.
func rv32DropDeadLoadImms(lines []string) []string {
	out := make([]string, 0, len(lines))
	for i, line := range lines {
		r, _, ok := rv32ParseLi(line)
		if !ok || r == "sp" || r == "ra" || r == "zero" {
			out = append(out, line)
			continue
		}
		if rv32LoadImmDeadAfter(lines[i+1:], r) {
			continue
		}
		out = append(out, line)
	}
	return out
}

func rv32LoadImmDeadAfter(lines []string, reg string) bool {
	cr := canonReg(reg)
	argReg := len(cr) == 2 && cr[0] == 'a' && cr[1] >= '0' && cr[1] <= '7'
	for _, line := range lines {
		if !strings.HasPrefix(line, "\t") {
			return false
		}
		body, _, ok := rv32Body(line)
		if !ok {
			continue
		}
		fields := strings.Fields(body)
		if len(fields) == 0 {
			continue
		}
		if rv32ReadsReg(body, reg) {
			return false
		}
		switch fields[0] {
		case "call", "tail", "jal", "jalr":
			// Calls read argument registers and preserve callee-saved ones; only
			// another volatile register is certainly dead at the call.
			return !argReg && rv32VolatileReg(cr)
		case "j", "jr", "ret":
			return false
		}
		if sameReg(rv32Writes(line), reg) {
			return true
		}
		if rv32BlockEndsFlow(fields[0]) {
			return false
		}
	}
	return false
}

// rv32InvertBranchesLoose is rv32InvertBranches with the target label looked up
// past alignment directives:
//
//	bgeu a7, s6, .Lexit
//	j    .Lhead
//	.balign 4
//	.Lexit:
//
// becomes
//
//	bltu a7, s6, .Lhead
//	.Lexit:
//
// The emitter aligns branch targets, so the strict form of the check never
// fires on the shapes produced after the last folding round.
func rv32InvertBranchesLoose(lines []string) []string {
	labelPos := map[string]int{}
	for i, line := range lines {
		if !strings.HasPrefix(line, "\t") {
			s := strings.TrimSpace(line)
			if strings.HasSuffix(s, ":") {
				labelPos[strings.TrimSuffix(s, ":")] = i
			}
		}
	}
	nextLabel := func(i int) (string, bool) {
		for j := i; j < len(lines); j++ {
			s := strings.TrimSpace(lines[j])
			if s == "" {
				continue
			}
			if !strings.HasPrefix(lines[j], "\t") {
				if strings.HasSuffix(s, ":") {
					return strings.TrimSuffix(s, ":"), true
				}
				return "", false
			}
			if strings.HasPrefix(s, ".") {
				// An alignment directive between the jump and its target.
				continue
			}
			return "", false
		}
		return "", false
	}
	out := make([]string, 0, len(lines))
	for i := 0; i < len(lines); i++ {
		body, _, ok := rv32Body(lines[i])
		if ok && i+1 < len(lines) {
			mn, args, l1, okb := rv32SplitCondBranch(body)
			nxt, _, ok2 := rv32Body(lines[i+1])
			if okb && ok2 && strings.HasPrefix(nxt, "j ") {
				l2 := strings.TrimSpace(strings.TrimPrefix(nxt, "j "))
				if label, ok3 := nextLabel(i + 2); ok3 && label == l1 {
					if pos, ok4 := labelPos[l2]; ok4 && absInt(pos-i) <= 512 {
						out = append(out, "\t"+rv32BranchInv[mn]+" "+args+", "+l2)
						i++ // drop the jump
						continue
					}
				}
			}
		}
		out = append(out, lines[i])
	}
	return out
}
