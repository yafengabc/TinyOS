package native32

import (
	"os"
	"strings"
)

// Range-test promotion in front of an equality test.
//
// A state machine emits the case body as a chain of character tests:
//
//	.L13: xori a4, s0, 46       # c == '.'
//	      bnez a4, .L39
//	.L37: li a2, 5 ...          # '.' body
//	.L39: addi a4, s0, -48      # isdigit(c)
//	      bgeu t0, a4, .L3_st4
//	.L40: li a2, 1 ...          # invalid body
//
// When the digits dominate, the range test is the hot one and it sits behind the
// equality test: every digit pays `xori` + `bnez` before its own two
// instructions.  Copying the range test in front costs nothing on the hot path
// (the taken branch skips the rest) and removes two instructions from every
// character that satisfies it:
//
//	.L13: addi a4, s0, -48
//	      bgeu t0, a4, .L3_st4
//	      xori a4, s0, 46
//	      bnez a4, .L39
//	.L37: ...
//
// Only applied when the equality test is the range block's only entry and both
// use the same byte register and the same scratch register - so the copied pair
// cannot change what is live on either path.  The range block need not be
// adjacent: in the emitted shape the equality body sits in between, and that is
// exactly the body a digit never executes.

func rv32PromoteRangeTests(lines []string) []string {
	if os.Getenv("TOSCC_NO_RANGEFIRST") != "" {
		return lines
	}
	for pass := 0; pass < 4; pass++ {
		out, ok := rv32PromoteRangeOnce(lines)
		if !ok {
			return lines
		}
		lines = out
	}
	return lines
}

func rv32PromoteRangeOnce(lines []string) ([]string, bool) {
	labels := map[string]int{}
	for i, l := range lines {
		if n, ok := armIsLabelName(l); ok {
			labels[n] = i
		}
	}
	for i := 0; i+1 < len(lines); i++ {
		b1, _, ok1 := rv32Body(lines[i])
		if !ok1 {
			continue
		}
		xd, xs, _, okx := rv32ParseXori(b1)
		if !okx {
			continue
		}
		b2, _, ok2 := rv32Body(lines[i+1])
		if !ok2 {
			continue
		}
		op2, reg2, T, okb := rv32ParseBranch(b2)
		if !okb || op2 != "bnez" || !sameReg(reg2, xd) {
			continue
		}
		if rv32BranchTargets(lines, T) != 1 {
			continue
		}
		ti, okt := labels[T]
		if !okt {
			continue
		}
		// The target block has to be exactly the range test.
		r1 := -1
		for q := ti + 1; q < len(lines); q++ {
			if _, ok := armIsLabelName(lines[q]); ok {
				break
			}
			if _, _, okq := rv32Body(lines[q]); !okq {
				continue
			}
			if r1 < 0 {
				r1 = q
			}
			break
		}
		if r1 < 0 {
			continue
		}
		rb1, _, okr1 := rv32Body(lines[r1])
		if !okr1 {
			continue
		}
		rd, rs, off, okadd := rv32ParseAddi(rb1)
		if !okadd || off >= 0 || !sameReg(rd, xd) || !sameReg(rs, xs) {
			continue
		}
		// The next body instruction has to be the range branch.
		nb := -1
		for q := r1 + 1; q < len(lines); q++ {
			if _, ok := armIsLabelName(lines[q]); ok {
				break
			}
			if _, _, okq := rv32Body(lines[q]); okq {
				nb = q
				break
			}
		}
		if nb < 0 {
			continue
		}
		rb2, _, okr2 := rv32Body(lines[nb])
		if !okr2 {
			continue
		}
		rop, rops := rv32Operands(rb2)
		if rop != "bgeu" || len(rops) != 3 || !sameReg(rops[1], xd) {
			continue
		}
		// Already promoted once: the same pair sits right in front.
		if i >= 2 {
			p1, _, okp1 := rv32Body(lines[i-1])
			p2, _, okp2 := rv32Body(lines[i-2])
			if okp1 && okp2 && p1 == strings.TrimSpace(rb2) && p2 == strings.TrimSpace(rb1) {
				continue
			}
		}
		out := make([]string, 0, len(lines)+2)
		out = append(out, lines[:i]...)
		out = append(out, lines[r1], lines[nb])
		out = append(out, lines[i:]...)
		return out, true
	}
	return nil, false
}

