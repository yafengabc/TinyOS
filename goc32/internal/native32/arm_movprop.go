package native32

import (
	"os"
	"regexp"
	"strings"
)

// The emitter places an operand by copying it into the register the address
// mode or the instruction wants, which leaves a bare `mov` in front of a
// consumer that could have named the original register:
//
//	mov r1, r0
//	ldrsh r12, [r3, r1, lsl #1]     ; -> ldrsh r12, [r3, r0, lsl #1]
//
// or, when a value has to survive an instruction that reuses its register, the
// copy comes after the producer:
//
//	mul r0, r4, r12
//	mov r10, r0                     ; -> mul r10, r4, r12
//
// Both shapes appear in the innermost loop of `matrix_mul_matrix_bitextract`,
// which runs once per multiply-add of the matrix benchmark, so each removed
// copy is worth roughly twenty ticks of CoreMark.
//
// armPropagateMoves removes them.  The copy is only dropped when the copy
// destination is dead afterwards: a later write inside the same straight-line
// block kills it, and for a volatile register reaching a label (or a branch)
// also ends its life, because the emitter never keeps a volatile value across
// one.  Callee-saved registers need the explicit write.
//
// Kill switch: TOSCC_NO_ARMMOVPROP.

var (
	armMovCopyRe = regexp.MustCompile(`^mov (r(?:[0-9]|1[0-2])), (r(?:[0-9]|1[0-2]))$`)
	// base plus register index, e.g. `ldrsh r12, [r3, r1, lsl #1]`.
	armIndexMemRe = regexp.MustCompile(`^(ldr|ldrb|ldrh|ldrsb|ldrsh|str|strb|strh) (r(?:[0-9]|1[0-2])), \[(r(?:[0-9]|1[0-2])|sp), (r(?:[0-9]|1[0-2]))(, (?:lsl|lsr|asr) #[0-9]+)?\]$`)
	armMulRegRe   = regexp.MustCompile(`^mul (r(?:[0-9]|1[0-2])), (r(?:[0-9]|1[0-2])), (r(?:[0-9]|1[0-2]))$`)
	armMlaRegRe   = regexp.MustCompile(`^mla (r(?:[0-9]|1[0-2])), (r(?:[0-9]|1[0-2])), (r(?:[0-9]|1[0-2])), (r(?:[0-9]|1[0-2]))$`)
)

func armPropagateMoves(src string) string {
	if os.Getenv("TOSCC_NO_ARMMOVPROP") != "" {
		return src
	}
	if !strings.Contains(src, "\tmov ") {
		return src
	}
	lines := strings.Split(src, "\n")
	out := make([]string, 0, len(lines))
	for i := 0; i < len(lines); i++ {
		if !strings.HasPrefix(lines[i], "\t") {
			out = append(out, lines[i])
			continue
		}
		body := armStripComment(strings.TrimSpace(lines[i]))
		if body == "" {
			out = append(out, lines[i])
			continue
		}
		// The copy and its consumer collapse into one rewritten instruction.
		if next, ok := armForwardCopyInto(lines, i, body); ok {
			out = append(out, next)
			i++
			continue
		}
		// The copy moves the result of the previous instruction; rewrite that
		// already emitted producer instead.
		if renamed, ok := armRenameProducerThroughCopy(lines, i, body); ok {
			out[len(out)-1] = renamed
			continue
		}
		out = append(out, lines[i])
	}
	return strings.Join(out, "\n")
}

// armForwardCopyInto handles the copy-before-consumer shape: the caller's line
// i is `mov rD, rS`, the following instruction indexes memory with rD and can
// index it with rS instead.
func armForwardCopyInto(lines []string, i int, body string) (string, bool) {
	m := armMovCopyRe.FindStringSubmatch(body)
	if m == nil || m[1] == m[2] {
		return "", false
	}
	dst, src := m[1], m[2]
	if src == "sp" || i+1 >= len(lines) || !strings.HasPrefix(lines[i+1], "\t") {
		return "", false
	}
	nb := armStripComment(strings.TrimSpace(lines[i+1]))
	if mi := armIndexMemRe.FindStringSubmatch(nb); mi != nil && mi[4] == dst {
		if mi[2] == dst {
			return "", false // the access would read and overwrite the same register
		}
		if !armDeadAfter(lines, i+2, dst) {
			return "", false
		}
		return "\t" + mi[1] + " " + mi[2] + ", [" + mi[3] + ", " + src + mi[5] + "]", true
	}
	// `mla Rd, Rn, Rm, Ra` reads all three sources before writing Rd, so the
	// copy can sit in either the Rm or the Ra slot.
	if mm := armMlaRegRe.FindStringSubmatch(nb); mm != nil {
		rd, rn, rm, ra := mm[1], mm[2], mm[3], mm[4]
		if dst != rm && dst != ra {
			return "", false
		}
		if rd == rn || rd == dst {
			return "", false // invalid encoding, or the copy is simply dead
		}
		if !armDeadAfter(lines, i+2, dst) {
			return "", false
		}
		if dst == rm {
			return "\tmla " + rd + ", " + rn + ", " + src + ", " + ra, true
		}
		return "\tmla " + rd + ", " + rn + ", " + rm + ", " + src, true
	}
	return "", false
}

// armRenameProducerThroughCopy folds a copy of a fresh mul/mla result back into
// the producer, when the producer's own destination is dead afterwards.
func armRenameProducerThroughCopy(lines []string, i int, body string) (string, bool) {
	m := armMovCopyRe.FindStringSubmatch(body)
	if m == nil || m[1] == m[2] {
		return "", false
	}
	dst, src := m[1], m[2] // mov dst, src  -> producer result is src
	if i == 0 || !strings.HasPrefix(lines[i-1], "\t") {
		return "", false
	}
	p := armStripComment(strings.TrimSpace(lines[i-1]))
	if mm := armMulRegRe.FindStringSubmatch(p); mm != nil && mm[1] == src {
		if mm[2] == src || mm[3] == src {
			return "", false
		}
		if !armDeadAfter(lines, i+1, src) {
			return "", false
		}
		return "\tmul " + dst + ", " + mm[2] + ", " + mm[3], true
	}
	if mm := armMlaRegRe.FindStringSubmatch(p); mm != nil && mm[1] == src {
		if mm[2] == src || mm[3] == src || mm[4] == src || mm[2] == dst {
			return "", false
		}
		if !armDeadAfter(lines, i+1, src) {
			return "", false
		}
		return "\tmla " + dst + ", " + mm[2] + ", " + mm[3] + ", " + mm[4], true
	}
	return "", false
}

// armDeadAfter reports that reg cannot be read again on the straight-line path
// that starts at line i.
func armDeadAfter(lines []string, i int, reg string) bool {
	for j := i; j < len(lines) && j < i+8; j++ {
		line := lines[j]
		if !strings.HasPrefix(line, "\t") {
			// Label or directive: a volatile value never survives one, but a
			// callee-saved register may be live across the edge.
			return armVolatile(reg)
		}
		b := armStripComment(strings.TrimSpace(line))
		if b == "" {
			continue
		}
		f := strings.Fields(b)
		if len(f) == 0 {
			return false
		}
		switch f[0] {
		case "b", "bl", "bx", "blx", "pop", "it":
			return armVolatile(reg)
		}
		if armWrites(b) == reg {
			return true
		}
		if armHasReg(b, reg) {
			return false
		}
	}
	return armVolatile(reg)
}
