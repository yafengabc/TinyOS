package native32

import (
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// rv32HoistLoopConstants moves loop-invariant `li qX, imm` materialisations
// out of a rotated loop into caller-saved t registers loaded once before the
// header.  The compiler's q0/q1 are block-local scratch (dead at labels), so
// only those registers are candidates; the replacement register is chosen from
// the t registers unused anywhere in the function, and the loop must contain
// no calls that could clobber it.
func rv32HoistLoopConstants(lines []string) []string {
	for pass := 0; pass < 16; pass++ {
		live := rv32HoistTLiveness(lines)
		if out, changed := rv32HoistOnce(lines, live); changed {
			lines = out
			continue
		}
		break
	}
	return lines
}

// rv32HoistTLiveness computes t0-t6 liveness at every line of a function
// over the assembly CFG.  A candidate register for loop-invariant hoisting
// must be dead on entry to the loop header: a value used by an enclosing loop
// on its next iteration is live across an inner loop even though no textual
// use appears after the inner loop's back edge.  Returns all-registers-live
// on control flow the linear scanner cannot model, which conservatively
// disables hoisting in that function.
func rv32HoistTLiveness(lines []string) []uint8 {
	n := len(lines)
	allMask := uint8(1<<7 - 1)
	labels := map[string]int{}
	for i, l := range lines {
		if name, ok := armIsLabelName(l); ok {
			labels[name] = i
		}
	}
	succ := make([][]int, n)
	use := make([]uint8, n)
	def := make([]uint8, n)
	for i, line := range lines {
		if _, ok := armIsLabelName(line); ok {
			if i+1 < n {
				succ[i] = []int{i + 1}
			}
			continue
		}
		body, _, ok := rv32Body(line)
		if !ok {
			if i+1 < n {
				succ[i] = []int{i + 1}
			}
			continue
		}
		fields := strings.Fields(body)
		if len(fields) == 0 {
			if i+1 < n {
				succ[i] = []int{i + 1}
			}
			continue
		}
		mn := fields[0]
		switch mn {
		case "call":
			def[i] = allMask
			if i+1 < n {
				succ[i] = []int{i + 1}
			}
			continue
		case "ret":
			continue
		case "j":
			t := strings.TrimSpace(strings.TrimPrefix(body, "j "))
			pos, ok := labels[t]
			if !ok {
				return allLiveMasks(n, allMask)
			}
			succ[i] = []int{pos}
			continue
		case "jalr", "jr", "tail":
			return allLiveMasks(n, allMask)
		}
		if _, _, tgt, okb := rv32SplitCondBranch(body); okb {
			pos, ok := labels[tgt]
			if !ok {
				return allLiveMasks(n, allMask)
			}
			succ[i] = []int{pos}
			if i+1 < n {
				succ[i] = append(succ[i], i+1)
			}
		} else if i+1 < n {
			succ[i] = []int{i + 1}
		}
		w := rv32Writes(line)
		for b := 0; b < 7; b++ {
			reg := "t" + strconv.Itoa(b)
			if sameReg(w, reg) {
				def[i] |= 1 << uint(b)
			}
			if rv32ReadsReg(body, reg) {
				use[i] |= 1 << uint(b)
			}
		}
	}
	liveIn := make([]uint8, n)
	liveOut := make([]uint8, n)
	for changed := true; changed; {
		changed = false
		for i := n - 1; i >= 0; i-- {
			var out uint8
			for _, s := range succ[i] {
				out |= liveIn[s]
			}
			in := use[i] | (out &^ def[i])
			if in != liveIn[i] || out != liveOut[i] {
				liveIn[i], liveOut[i] = in, out
				changed = true
			}
		}
	}
	return liveIn
}

func allLiveMasks(n int, mask uint8) []uint8 {
	out := make([]uint8, n)
	for i := range out {
		out[i] = mask
	}
	return out
}

// rv32SplitHoistAtom recognises a loop-invariant materialisation into one of
// the block-local scratch registers: `li qX, imm`, `la qX, sym`, or one of the
// two forms the emitter also writes into a t register for a repeated operand --
// `li tX, imm` and `addi tX, sp, imm`.  The last two need the extra
// rv32HoistTAtomOk check, because hoisting them means taking the register away
// from the code that would have written it inside the loop.
func rv32SplitHoistAtom(body string) (reg, key string, ok bool) {
	if reg, imm, ok := rv32SplitLi(body); ok {
		return reg, "i:" + imm, true
	}
	if reg, sym, ok := rv32SplitLa(body); ok && (reg == "q0" || reg == "q1") {
		return reg, "a:" + sym, true
	}
	if reg, imm, ok := rv32SplitLiT(body); ok {
		return reg, "i:" + imm, true
	}
	if reg, off, ok := rv32SplitAddiSp(body); ok {
		return reg, "s:" + off, true
	}
	return "", "", false
}

// rv32SplitLiT matches `li tX, imm`, the form the emitter uses when it folds a
// constant into a multiply or shift operand.
func rv32SplitLiT(body string) (reg, imm string, ok bool) {
	f := strings.Fields(body)
	if len(f) != 3 || f[0] != "li" {
		return "", "", false
	}
	reg = strings.TrimSuffix(f[1], ",")
	if !rv32TReg(reg) {
		return "", "", false
	}
	if _, err := strconv.ParseInt(f[2], 0, 64); err != nil {
		return "", "", false
	}
	return reg, f[2], true
}

// rv32SplitAddiSp matches `addi d, sp, imm`: the frame address of an alloca,
// materialised again for every access.  sp does not move inside a function
// body, so the value is loop invariant.  d may be a scratch register (a4/a5,
// i.e. q0/q1 before renaming) or a t register.
func rv32SplitAddiSp(body string) (reg, off string, ok bool) {
	f := strings.Fields(body)
	if len(f) != 4 || f[0] != "addi" {
		return "", "", false
	}
	reg = strings.TrimSuffix(f[1], ",")
	if !rv32TReg(reg) && !rv32ScratchReg(reg) || strings.TrimSuffix(f[2], ",") != "sp" {
		return "", "", false
	}
	if _, err := strconv.ParseInt(f[3], 0, 64); err != nil {
		return "", "", false
	}
	return reg, f[3], true
}

func canonQ(r string) string {
	if sameReg(r, "q0") {
		return "q0"
	}
	return "q1"
}

func rv32ScratchReg(r string) bool {
	switch r {
	case "q0", "q1", "a4", "a5":
		return true
	}
	return false
}

func rv32TReg(r string) bool {
	switch r {
	case "t0", "t1", "t2", "t3", "t4", "t5", "t6":
		return true
	}
	return false
}

// rv32HoistTSafe reports, for every t register, whether its uses inside the
// loop span can be redirected to a hoisted copy.  The rewrite deletes each
// in-loop materialisation and replaces the register in later operands, so a
// register is only safe when the first mention in *every* block of the loop is
// one of those materialisations: a block that reads the register before
// writing it would read the hoisted value, which is not what the code meant.
func rv32HoistTSafe(lines []string, hPos, backIdx int) map[string]bool {
	safe := map[string]bool{}
	blocked := map[string]bool{}
	first := map[string]bool{} // name -> this block already saw a mention
	for j := hPos; j <= backIdx && j < len(lines); j++ {
		if _, ok := armIsLabelName(lines[j]); ok {
			first = map[string]bool{}
			continue
		}
		ib, _, ok := rv32Body(lines[j])
		if !ok {
			continue
		}
		for _, r := range []string{"t0", "t1", "t2", "t3", "t4", "t5", "t6"} {
			if !rv32HasReg(ib, r) {
				continue
			}
			if !first[r] {
				first[r] = true
				reg, _, isAtom := rv32SplitHoistAtom(ib)
				if !isAtom || reg != r {
					blocked[r] = true
				}
			}
		}
	}
	for _, r := range []string{"t0", "t1", "t2", "t3", "t4", "t5", "t6"} {
		if !blocked[r] {
			safe[r] = true
		}
	}
	return safe
}

// rv32HoistQRegSafe checks that the block-local q scratch register is never
// read across a label before it is written.  The generic emitter keeps q0/q1
// block-local, but the lowered 64-bit shift branches to internal labels that
// still read q0/q1 from the predecessor block.  Removing a `li qX, imm` there
// and rewriting only uses up to the next label would leave those blocks reading
// a stale register.
func rv32HoistQRegSafe(lines []string, hPos, backIdx int, reg string) bool {
	first := true
	for j := hPos; j <= backIdx && j < len(lines); j++ {
		if _, ok := armIsLabelName(lines[j]); ok {
			first = true
			continue
		}
		ib, _, ok := rv32Body(lines[j])
		if !ok || !rv32HasReg(ib, reg) {
			continue
		}
		if !first {
			continue
		}
		first = false
		if r, _, isAtom := rv32SplitHoistAtom(ib); isAtom && sameReg(r, reg) {
			continue
		}
		w := rv32Writes(lines[j])
		if sameReg(w, reg) && !rv32ReadsReg(ib, reg) {
			continue
		}
		return false
	}
	return true
}

func rv32SplitLi(body string) (reg, imm string, ok bool) {
	f := strings.Fields(body)
	if len(f) != 3 || f[0] != "li" {
		return "", "", false
	}
	reg = strings.TrimSuffix(f[1], ",")
	imm = f[2]
	if reg != "q0" && reg != "q1" {
		return "", "", false
	}
	if _, err := strconv.ParseInt(imm, 0, 64); err != nil {
		return "", "", false
	}
	return reg, imm, true
}

func rv32ReplaceReg(body, old, nu string) string {
	re := regexp.MustCompile(`\b` + regexp.QuoteMeta(old) + `\b`)
	return re.ReplaceAllString(body, nu)
}

// rv32PickTRegs chooses up to n caller-saved t registers that are not mentioned
// inside [hPos, backIdx] and are dead on entry to the loop header at hPos by
// CFG liveness.  Liveness accounts for enclosing-loop backedges: a register
// used before an inner loop and needed again on the next outer iteration is
// live at the inner header even though it has no textual use after the inner
// loop.
func rv32PickTRegs(lines []string, live []uint8, hPos, backIdx, n int) []string {
	var out []string
	for b, cand := range []string{"t0", "t1", "t2", "t3", "t4", "t5", "t6"} {
		if hPos >= 0 && hPos < len(live) && live[hPos]&(1<<uint(b)) != 0 {
			continue
		}
		inside := false
		for j := hPos; j <= backIdx && j < len(lines); j++ {
			ib, _, ok := rv32Body(lines[j])
			if ok && rv32HasReg(ib, cand) {
				inside = true
				break
			}
		}
		if inside {
			continue
		}
		out = append(out, cand)
		if len(out) >= n {
			break
		}
	}
	return out
}

func rv32HoistOnce(lines []string, live []uint8) ([]string, bool) {
	// Find a rotated loop: body label F targeted by a single cond branch later,
	// preceded by a header label H whose block ends in a conditional exit.
	for fPos := 1; fPos < len(lines); fPos++ {
		F, ok := armIsLabelName(lines[fPos])
		if !ok || F == "" {
			continue
		}
		if rv32BranchTargets(lines, F) != 1 {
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
		// Header label and block right before F.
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
		// Header entered by fallthrough.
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
		// Loop span is [hPos, backIdx].
		spanLabels := map[string]bool{}
		for j := hPos; j <= backIdx; j++ {
			if name, ok := armIsLabelName(lines[j]); ok {
				spanLabels[name] = true
			}
		}
		// No branch from outside the loop may target a label inside it
		// (otherwise the hoisted constant would not dominate that path).
		outsideJump := false
		for j, l := range lines {
			if j >= hPos && j <= backIdx {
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
		if outsideJump {
			continue
		}
		// Collect constants and check for calls in the loop.  A materialisation
		// into a t register only counts when the whole loop can be rewritten.
		counts := map[string]int{}
		hasCall := false
		tsafe := rv32HoistTSafe(lines, hPos, backIdx)
		qsafe := map[string]bool{
			"q0": rv32HoistQRegSafe(lines, hPos, backIdx, "q0"),
			"q1": rv32HoistQRegSafe(lines, hPos, backIdx, "q1"),
		}
		for j := hPos; j <= backIdx; j++ {
			ib, _, ok := rv32Body(lines[j])
			if !ok {
				continue
			}
			mn := strings.Fields(ib)[0]
			if mn == "call" || mn == "tail" || mn == "jalr" || mn == "jal" || mn == "ecall" {
				hasCall = true
				break
			}
			if reg, key, ok := rv32SplitHoistAtom(ib); ok {
				if rv32TReg(reg) && !tsafe[reg] {
					continue
				}
				if (sameReg(reg, "q0") || sameReg(reg, "q1")) && !qsafe[canonQ(reg)] {
					continue
				}
				counts[key]++
			}
		}
		if hasCall || len(counts) == 0 {
			continue
		}
		free := rv32PickTRegs(lines, live, hPos, backIdx, 7)
		if len(free) == 0 {
			continue
		}
		// Pick the most frequent constants that fit in free registers.
		type cand struct {
			key string
			n   int
		}
		var cands []cand
		for key, n := range counts {
			cands = append(cands, cand{key, n})
		}
		sort.Slice(cands, func(i, j int) bool {
			if cands[i].n != cands[j].n {
				return cands[i].n > cands[j].n
			}
			return cands[i].key < cands[j].key
		})
		if len(cands) > len(free) {
			cands = cands[:len(free)]
		}
		chosen := map[string]string{}
		for k, c := range cands {
			chosen[c.key] = free[k]
		}
		// Rewrite the loop body, block by block (scratch q0/q1 do not live
		// across labels).
		active := map[string]string{}
		newLoop := make([]string, 0, backIdx-hPos+1)
		changed := false
		for j := hPos; j <= backIdx; j++ {
			if name, ok := armIsLabelName(lines[j]); ok {
				active = map[string]string{}
				newLoop = append(newLoop, lines[j])
				_ = name
				continue
			}
			ib, _, ok := rv32Body(lines[j])
			if !ok {
				newLoop = append(newLoop, lines[j])
				continue
			}
			if reg, key, ok := rv32SplitHoistAtom(ib); ok {
				// A t-register materialisation that the loop was not proved
				// safe for stays put; reading it later is then still correct.
				if rv32TReg(reg) && !tsafe[reg] {
					delete(active, reg)
					newLoop = append(newLoop, lines[j])
					continue
				}
				if (sameReg(reg, "q0") || sameReg(reg, "q1")) && !qsafe[canonQ(reg)] {
					delete(active, reg)
					newLoop = append(newLoop, lines[j])
					continue
				}
				if t, yes := chosen[key]; yes {
					active[reg] = t
					changed = true
					continue
				}
				delete(active, reg)
				newLoop = append(newLoop, lines[j])
				continue
			}
			nb := ib
			dst := rv32Writes(lines[j])
			if dst != "" && active[dst] != "" {
				sp := strings.IndexByte(ib, ' ')
				if sp > 0 {
					rest := ib[sp+1:]
					if comma := strings.IndexByte(rest, ','); comma >= 0 {
						src := rest[comma+1:]
						for old, nu := range active {
							src = rv32ReplaceReg(src, old, nu)
						}
						nb = ib[:sp+1] + rest[:comma+1] + src
					}
				}
				delete(active, dst)
			} else {
				for old, nu := range active {
					nb = rv32ReplaceReg(nb, old, nu)
				}
				if dst != "" {
					delete(active, dst)
				}
			}
			newLoop = append(newLoop, "\t"+nb)
		}
		if !changed {
			continue
		}
		// Emit the hoisted initialisers before the header label.
		out := make([]string, 0, len(lines)+len(cands))
		out = append(out, lines[:hPos]...)
		for k, c := range cands {
			switch {
			case strings.HasPrefix(c.key, "a:"):
				out = append(out, "\tla "+free[k]+", "+strings.TrimPrefix(c.key, "a:"))
			case strings.HasPrefix(c.key, "s:"):
				out = append(out, "\taddi "+free[k]+", sp, "+strings.TrimPrefix(c.key, "s:"))
			default:
				out = append(out, "\tli "+free[k]+", "+strings.TrimPrefix(c.key, "i:"))
			}
		}
		out = append(out, newLoop...)
		out = append(out, lines[backIdx+1:]...)
		return out, true
	}
	return lines, false
}
