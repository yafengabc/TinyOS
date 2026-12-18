package native32

import (
	"strconv"
	"strings"
)

// RV32 loop-invariant expression hoisting.
//
// After constant/address hoisting, a rotated loop often still recomputes an
// invariant value in its header and latch (for example the loop bound
// `add a0, t0, extra`).  When the destination is a volatile scratch register
// used only by the adjacent condition branch, the computation can be moved
// before the header into a free t register and the branch operands rewritten.
// Sources must be immediates or call-preserved s registers / hoisted t
// registers that are never written inside the loop.

type rv32LICMLoop struct {
	hPos, fPos, backIdx int
}

func rv32FindLICMLoops(lines []string) []rv32LICMLoop {
	var out []rv32LICMLoop
	for fPos := 1; fPos < len(lines); fPos++ {
		F, ok := armIsLabelName(lines[fPos])
		if !ok || F == "" || rv32BranchTargets(lines, F) != 1 {
			continue
		}
		backIdx := -1
		for j := fPos + 1; j < len(lines); j++ {
			ib, _, ok := rv32Body(lines[j])
			if !ok {
				continue
			}
			if _, _, tgt, okc := rv32SplitCondBranch(ib); okc && tgt == F {
				backIdx = j
				break
			}
		}
		if backIdx < 0 {
			continue
		}
		hPos := -1
		for j := fPos - 1; j >= 0; j-- {
			if _, ok := armIsLabelName(lines[j]); ok {
				hPos = j
				break
			}
			if strings.TrimSpace(lines[j]) == "" {
				continue
			}
			if _, _, ok := rv32Body(lines[j]); !ok {
				hPos = -2
				break
			}
		}
		if hPos < 0 || hPos+1 >= fPos {
			continue
		}
		H, ok := armIsLabelName(lines[hPos])
		if !ok || rv32BranchTargets(lines, H) != 0 {
			continue
		}
		hLast := ""
		hGood := true
		for j := hPos + 1; j < fPos; j++ {
			if strings.TrimSpace(lines[j]) == "" {
				continue
			}
			ib, _, ok := rv32Body(lines[j])
			if !ok {
				hGood = false
				break
			}
			hLast = ib
		}
		if !hGood || hLast == "" {
			continue
		}
		if _, _, _, ok := rv32SplitCondBranch(hLast); !ok {
			continue
		}
		if hPos-1 >= 0 {
			if _, isLab := armIsLabelName(lines[hPos-1]); isLab {
				continue
			}
			if pb, _, ok := rv32Body(lines[hPos-1]); ok {
				mn := strings.Fields(pb)[0]
				if rv32BlockEndsFlow(mn) || mn == "bl" || mn == "blx" {
					continue
				}
			}
		}
		spanLabels := map[string]bool{}
		for j := hPos; j <= backIdx; j++ {
			if name, ok := armIsLabelName(lines[j]); ok {
				spanLabels[name] = true
			}
		}
		outsideJump := false
		hasCall := false
		for j, l := range lines {
			if j >= hPos && j <= backIdx {
				if ib, _, ok := rv32Body(l); ok {
					mn := strings.Fields(ib)[0]
					if mn == "call" || mn == "tail" || mn == "jalr" || mn == "jal" || mn == "ecall" {
						hasCall = true
						break
					}
				}
				continue
			}
			ib, _, ok := rv32Body(l)
			if !ok {
				continue
			}
			if strings.HasPrefix(ib, "j ") {
				t := strings.TrimSpace(strings.TrimPrefix(ib, "j "))
				if spanLabels[t] {
					outsideJump = true
					break
				}
				continue
			}
			if _, _, t, okc := rv32SplitCondBranch(ib); okc && spanLabels[t] {
				outsideJump = true
				break
			}
		}
		if outsideJump || hasCall {
			continue
		}
		out = append(out, rv32LICMLoop{hPos, fPos, backIdx})
	}
	return out
}

func rv32HoistLoopInvariants(lines []string) []string {
	for pass := 0; pass < 16; pass++ {
		live := rv32HoistTLiveness(lines)
		if out, changed := rv32HoistInvariantOnce(lines, live); changed {
			lines = out
			continue
		}
		break
	}
	return lines
}

func rv32LICMLoopExit(lines []string, lp rv32LICMLoop) (int, bool) {
	hLast := ""
	for j := lp.hPos + 1; j < lp.fPos; j++ {
		if ib, _, ok := rv32Body(lines[j]); ok {
			hLast = ib
		}
	}
	if hLast == "" {
		return 0, false
	}
	_, _, exitT, ok := rv32SplitCondBranch(hLast)
	if !ok || exitT == "" {
		return 0, false
	}
	for i, l := range lines {
		if name, ok := armIsLabelName(l); ok && name == exitT {
			return i, true
		}
	}
	return 0, false
}

func rv32HoistTRegBit(reg string) int {
	if len(reg) == 2 && reg[0] == 't' && reg[1] >= '0' && reg[1] <= '6' {
		return int(reg[1] - '0')
	}
	return -1
}

// rv32InPlaceHoistSourceFree reports whether reg appears in the loop only in
// the invariant expression occurrences and their rewritten branches.
func rv32InPlaceHoistSourceFree(lines []string, hPos, backIdx int, occ, br map[int]bool, reg string) bool {
	for j := hPos; j <= backIdx; j++ {
		if occ[j] || br[j] {
			continue
		}
		if body, _, ok := rv32Body(lines[j]); ok && rv32HasReg(body, reg) {
			return false
		}
	}
	return true
}

func rv32PureLICMOp(op string) bool {
	switch op {
	case "add", "sub", "and", "or", "xor", "mul",
		"sll", "srl", "sra", "slt", "sltu",
		"addi", "andi", "ori", "xori", "slli", "srli", "srai", "slti", "sltiu":
		return true
	}
	return false
}

func rv32InvariantSourceToken(tok string) bool {
	if tok == "zero" {
		return true
	}
	if _, err := strconv.ParseInt(tok, 0, 64); err == nil {
		return true
	}
	if !rv32Reg.MatchString(tok) {
		return false
	}
	switch {
	case strings.HasPrefix(tok, "s"):
		return len(tok) >= 2 && tok[1] >= '0' && tok[1] <= '9'
	case strings.HasPrefix(tok, "t"):
		return len(tok) == 2 && tok[1] >= '0' && tok[1] <= '6'
	}
	return false
}

func rv32HoistDestReg(reg string) bool {
	if reg == "q0" || reg == "q1" {
		return true
	}
	return len(reg) == 2 && reg[0] == 'a' && reg[1] >= '0' && reg[1] <= '7'
}

func rv32HoistInvariantOnce(lines []string, live []uint8) ([]string, bool) {
	loops := rv32FindLICMLoops(lines)
	for _, lp := range loops {
		// Collect candidate pure instruction groups inside the loop.
		type cand struct {
			body  string
			dest  string
			pos   []int
			ready bool
		}
		groups := map[string]*cand{}
		var order []string
		for j := lp.hPos; j <= lp.backIdx; j++ {
			line := lines[j]
			body, _, ok := rv32Body(line)
			if !ok {
				continue
			}
			op, ops := rv32Operands(body)
			if !rv32PureLICMOp(op) || len(ops) < 3 {
				continue
			}
			dest := ops[0]
			if !rv32HoistDestReg(dest) {
				continue
			}
			if rv32ReadsReg(body, dest) {
				continue
			}
			c := groups[body]
			if c == nil {
				c = &cand{body: body, dest: dest}
				groups[body] = c
				order = append(order, body)
			}
			c.pos = append(c.pos, j)
		}
		for _, key := range order {
			c := groups[key]
			// Every occurrence must be followed directly by a conditional
			// branch reading the destination, and no other instruction in the
			// loop may read the destination.
			occ := map[int]bool{}
			br := map[int]bool{}
			valid := true
			for _, j := range c.pos {
				occ[j] = true
				if j+1 > lp.backIdx || j+1 >= len(lines) {
					valid = false
					break
				}
				bb, _, bok := rv32Body(lines[j+1])
				if !bok {
					valid = false
					break
				}
				if _, _, _, okb := rv32SplitCondBranch(bb); !okb || !rv32ReadsReg(bb, c.dest) {
					valid = false
					break
				}
				br[j+1] = true
			}
			if !valid {
				continue
			}
			// Removing the occurrence definitions is safe when every other read
			// of the destination is preceded by a write in the same basic
			// block (the emitter's scratch register pattern).  Resetting
			// `defined` at labels and occurrences keeps this conservative.
			defined := false
			for j := lp.hPos; j <= lp.backIdx && valid; j++ {
				line := lines[j]
				if _, ok := armIsLabelName(line); ok {
					defined = false
					continue
				}
				if strings.TrimSpace(line) == "" {
					continue
				}
				body, _, ok := rv32Body(line)
				if !ok {
					continue
				}
				if occ[j] {
					defined = false
					continue
				}
				if br[j] {
					continue
				}
				if rv32ReadsReg(body, c.dest) && !defined {
					valid = false
					break
				}
				if sameReg(rv32Writes(line), c.dest) {
					defined = true
				}
			}
			// Source operands must be immediates or registers never written
			// inside the loop.
			_, ops := rv32Operands(c.body)
			for _, tok := range ops[1:] {
				if !rv32InvariantSourceToken(tok) {
					valid = false
					break
				}
				if tok == "zero" {
					continue
				}
				if _, err := strconv.ParseInt(tok, 0, 64); err == nil {
					continue
				}
				for j := lp.hPos; j <= lp.backIdx; j++ {
					if w := rv32Writes(lines[j]); w != "" && sameReg(w, tok) {
						valid = false
						break
					}
				}
				if !valid {
					break
				}
			}
			if !valid {
				continue
			}
			free := rv32PickTRegs(lines, live, lp.hPos, lp.backIdx, 1)
			tReg := ""
			if len(free) > 0 {
				tReg = free[0]
			} else {
				// No untouched t register is free.  An invariant source t
				// register that is used only by this expression inside the
				// loop can be updated in place before the header, provided
				// its old value is dead at loop exit.
				exitPos, okExit := rv32LICMLoopExit(lines, lp)
				if !okExit {
					continue
				}
				_, ops := rv32Operands(c.body)
				for _, tok := range ops[1:] {
					bit := rv32HoistTRegBit(tok)
					if bit < 0 {
						continue
					}
					if exitPos >= 0 && exitPos < len(live) && live[exitPos]&(1<<uint(bit)) != 0 {
						continue
					}
					if !rv32InPlaceHoistSourceFree(lines, lp.hPos, lp.backIdx, occ, br, tok) {
						continue
					}
					tReg = tok
					break
				}
				if tReg == "" {
					continue
				}
			}
			expr := "\t" + rv32ReplaceReg(c.body, c.dest, tReg)
			out := make([]string, 0, len(lines)+1)
			for idx, line := range lines {
				if idx == lp.hPos {
					out = append(out, expr)
				}
				if occ[idx] {
					continue
				}
				if br[idx] {
					body, comment, _ := rv32Body(line)
					nb := "\t" + rv32ReplaceReg(body, c.dest, tReg)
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
