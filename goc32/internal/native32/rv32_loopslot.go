package native32

import (
	"strconv"
	"strings"
)

// Loop slot caching.
//
// A local whose address is taken (the classic `char *str` handed to a helper
// each iteration) lives in the frame, and the emitter reloads it for every
// use:
//
//	.L9:                          .L9:
//	  lw   a4, 84(sp)               mv   a4, t5
//	  lbu  a4, 0(a4)                lbu  a4, 0(a4)
//	  xori a4, a4, 44        ==>    xori a4, a4, 44
//	  beqz a4, .L12                 beqz a4, .L12
//	  lw   a0, 84(sp)               mv   a0, t5
//	  ...
//	  lw   a4, 84(sp)
//	  add  a4, a4, s7
//	  sw   a4, 84(sp)               mv   t5, a4
//	  lw   a4, 84(sp)               (copy folded away)
//	  bltu a4, s5, .L9              bltu a4, s5, .L9
//
// One reload per use plus one store per update, against one register copy.
// The slot is kept in a register that the function never mentions, memory is
// written once on the way out of the loop and read once on the way in.
//
// The proof obligations are the escaping-local ones: the block must hold no
// call (a callee could write the slot through the pointer it was given), the
// block must not compute the slot's address (nothing else in the block can
// then reach it), and no branch from outside may enter the block in the
// middle (that would skip the load in the preheader).
//
// A conditional back edge is split first: `bltu a4, s5, .L9` becomes
// `bgeu a4, s5, .L9_ls` / `j .L9` / `.L9_ls:`, so that the back edge carries
// no write-back and the way out has a slot for one.

func rv32CacheLoopSlots(lines []string) []string {
	for pass := 0; pass < 16; pass++ {
		next, ok := rv32CacheOneLoopSlot(lines)
		if !ok {
			return lines
		}
		lines = next
	}
	return lines
}

func rv32CacheOneLoopSlot(lines []string) ([]string, bool) {
	labelAt := map[string]int{}
	for i, line := range lines {
		if name, ok := rv32BlockName(line); ok {
			labelAt[name] = i
		}
	}
	spare := rv32SparePoolRegs(lines)
	if len(spare) == 0 {
		return nil, false
	}
	for j := 0; j < len(lines); j++ {
		body, _, ok := rv32Body(lines[j])
		if !ok {
			continue
		}
		tgt, cond := "", false
		if t, okp := rv32BranchInfo(body); okp {
			tgt, cond = t, true
		} else if f := strings.Fields(body); len(f) == 2 && f[0] == "j" {
			tgt = f[1]
		}
		if tgt == "" {
			continue
		}
		start, ok := labelAt[tgt]
		if !ok || start >= j || rv32BranchTargets(lines, tgt) != 1 {
			continue
		}
		// A tail call back to the function symbol is not a loop: the entry
		// point is reached from outside, so a preheader load placed before
		// the label would be skipped on entry.
		if !strings.HasPrefix(tgt, ".L") {
			continue
		}
		if out, ok := rv32CacheSlotInBlock(lines, start, j, cond, labelAt, spare[0]); ok {
			return out, true
		}
	}
	return nil, false
}

// rv32CacheSlotInBlock rewrites the self-loop block whose label is at start
// and whose back edge is at j, caching its hottest word slot in reg.
func rv32CacheSlotInBlock(lines []string, start, j int, cond bool, labelAt map[string]int, reg string) ([]string, bool) {
	type access struct {
		at    int
		store bool
	}
	byOff := map[int][]access{}
	taken := map[int]bool{}
	for i := start + 1; i < j; i++ {
		body, cmt, ok := rv32Body(lines[i])
		if !ok {
			continue
		}
		if rv32IsCallBody(body) {
			return nil, false
		}
		// Nothing in the block may build the slot's address, or an unrelated
		// pointer store could reach it.
		if _, src, off, ok := rv32ParseAddi(body); ok && src == "sp" {
			taken[off] = true
			continue
		}
		op, val, base, off, okm := rv32SplitMem(body)
		if !okm || base != "sp" {
			continue
		}
		_ = val
		if op != "lw" && op != "sw" {
			// A byte or halfword access to the same slot is a different
			// variable sharing the frame offset: leave it alone.
			taken[off] = true
			continue
		}
		if strings.Contains(cmt, "goc32pool") {
			taken[off] = true
		}
		byOff[off] = append(byOff[off], access{at: i, store: op == "sw"})
	}
	best, bestScore := 0, 0
	for off, list := range byOff {
		if taken[off] || len(list) < 3 {
			continue
		}
		loads := 0
		for _, a := range list {
			if !a.store {
				loads++
			}
		}
		if loads < 2 {
			continue
		}
		if score := len(list); score > bestScore {
			best, bestScore = off, score
		}
	}
	if bestScore == 0 {
		return nil, false
	}
	// Every label inside the block must be reachable only from inside it.
	for i := start + 1; i < j; i++ {
		name, ok := rv32BlockName(lines[i])
		if !ok {
			continue
		}
		for k, line := range lines {
			if k > start && k < j {
				continue
			}
			body, _, okb := rv32Body(line)
			if !okb {
				continue
			}
			tgt := ""
			if t, okp := rv32BranchInfo(body); okp {
				tgt = t
			} else if f := strings.Fields(body); len(f) == 2 && f[0] == "j" {
				tgt = f[1]
			}
			if tgt == name {
				return nil, false
			}
		}
	}

	// A conditional back edge has its way out on the fall-through side, where
	// no write-back can be placed.  Split it into an inverted exit branch plus
	// an unconditional jump back.
	if cond {
		back := tgtOf(lines, j)
		exitLabel := ""
		for k := 0; k < 8 && exitLabel == ""; k++ {
			cand := back + "_ls"
			if k > 0 {
				cand = back + "_ls" + strconv.Itoa(k+1)
			}
			clash := false
			for _, line := range lines {
				if name, ok := rv32BlockName(line); ok && name == cand {
					clash = true
					break
				}
			}
			if !clash {
				exitLabel = cand
			}
		}
		if exitLabel == "" {
			return nil, false
		}
		body, _, _ := rv32Body(lines[j])
		inv, ok := rv32InvertBranch(body, exitLabel)
		if !ok {
			return nil, false
		}
		spliced := make([]string, 0, len(lines)+2)
		spliced = append(spliced, lines[:j]...)
		spliced = append(spliced, "\t"+inv, "\tj "+back, exitLabel+":")
		spliced = append(spliced, lines[j+1:]...)
		lines = spliced
		j++
		labelAt = map[string]int{}
		for i, line := range lines {
			if name, ok := rv32BlockName(line); ok {
				labelAt[name] = i
			}
		}
	}

	slot := strconv.Itoa(best)
	out := make([]string, 0, len(lines)+4)
	// The load has to run once per entry, not once per iteration, so it goes
	// in the preheader, in front of the loop head's alignment directive.
	ins := start
	for ins > 0 {
		t := strings.TrimSpace(lines[ins-1])
		if strings.HasPrefix(t, ".balign") || strings.HasPrefix(t, ".p2align") {
			ins--
			continue
		}
		break
	}
	flushAfter := map[string]bool{}
	for i, line := range lines {
		if i == ins {
			out = append(out, "\tlw "+reg+", "+slot+"(sp)")
		}
		if i > start && i < j {
			if body, _, ok := rv32Body(line); ok {
				if op, val, base, off, okm := rv32SplitMem(body); okm && base == "sp" && off == best {
					if op == "lw" {
						if sameReg(val, reg) {
							continue
						}
						out = append(out, "\tmv "+val+", "+reg)
						continue
					}
					if op == "sw" {
						out = append(out, "\tmv "+reg+", "+val)
						continue
					}
				}
				// Leaving the block: the value has to be in memory again
				// before anything outside can look at the slot.  When the exit
				// target has this branch as its only way in, the write-back is
				// cheaper on the far side: once per exit instead of once per
				// iteration.
				if leave, ok2 := rv32LeavesBlock(body, labelAt, start, j); ok2 && leave {
					tgt := tgtOf(lines, i)
					if at, known := labelAt[tgt]; known && rv32BranchTargets(lines, tgt) == 1 &&
						at > 0 && isUncondJump(lines[at-1]) {
						flushAfter[tgt] = true
					} else {
						out = append(out, "\tsw "+reg+", "+slot+"(sp)")
					}
				}
			}
		}
		out = append(out, line)
		if flushAfter[blockNameOf(line)] {
			out = append(out, "\tsw "+reg+", "+slot+"(sp)")
		}
	}
	return rv32DropCachedReloads(out, reg), true
}

// rv32DropCachedReloads removes the `mv x, R` that follows `mv R, x`: the
// value never left x, so the reload is dead.  Only this exact pattern is
// folded - rv32FoldCopies must not run here, because it would also fold the
// write-back `mv R, x` away whenever x still holds the value, and R is live
// across the loop.
func rv32DropCachedReloads(lines []string, reg string) []string {
	out := make([]string, 0, len(lines))
	holder := ""
	for _, line := range lines {
		body, _, ok := rv32Body(line)
		if !ok {
			out = append(out, line)
			continue
		}
		if dst, src, okm := rv32Move(line); okm {
			if sameReg(dst, reg) {
				holder = src
				out = append(out, line)
				continue
			}
			if holder != "" && sameReg(dst, holder) && sameReg(src, reg) {
				// The value never left holder; the reload is dead.
				continue
			}
			if holder != "" && (sameReg(dst, holder) || sameReg(dst, reg)) {
				holder = ""
			}
			out = append(out, line)
			continue
		}
		if holder != "" {
			if w := rv32Writes("\t" + body); sameReg(w, holder) || sameReg(w, reg) {
				holder = ""
			}
		}
		out = append(out, line)
	}
	return out
}

func isUncondJump(line string) bool {
	body, _, ok := rv32Body(line)
	if !ok {
		return false
	}
	f := strings.Fields(body)
	return len(f) == 2 && f[0] == "j"
}

func blockNameOf(line string) string {
	if name, ok := rv32BlockName(line); ok {
		return name
	}
	return ""
}

// tgtOf returns the branch target of the instruction at index j, which the
// caller has already checked is a branch or a jump.
func tgtOf(lines []string, j int) string {
	body, _, _ := rv32Body(lines[j])
	if t, ok := rv32BranchInfo(body); ok {
		return t
	}
	if f := strings.Fields(body); len(f) == 2 && f[0] == "j" {
		return f[1]
	}
	return ""
}

// rv32BranchInfo reports the target of any conditional branch the RV32 backend
// emits.  rv32ParseBranch only understands the single-register forms, which is
// all the setcc folding needs, but a loop back edge is usually `bltu`/`bgeu`.
func rv32BranchInfo(body string) (string, bool) {
	f := strings.Fields(strings.ReplaceAll(body, ",", " "))
	if len(f) < 3 {
		return "", false
	}
	switch f[0] {
	case "beq", "bne", "blt", "bge", "bltu", "bgeu",
		"bgt", "ble", "bgtu", "bleu", "beqz", "bnez":
	default:
		return "", false
	}
	return f[len(f)-1], true
}

// rv32InvertBranch flips a conditional branch so that it transfers control to
// target when the original condition is false.
func rv32InvertBranch(body, target string) (string, bool) {
	f := strings.Fields(body)
	op := f[0]
	inv := ""
	switch op {
	case "beqz":
		inv = "bnez"
	case "bnez":
		inv = "beqz"
	case "beq":
		inv = "bne"
	case "bne":
		inv = "beq"
	case "blt":
		inv = "bge"
	case "bge":
		inv = "blt"
	case "bltu":
		inv = "bgeu"
	case "bgeu":
		inv = "bltu"
	case "bgt":
		inv = "ble"
	case "ble":
		inv = "bgt"
	case "bgtu":
		inv = "bleu"
	case "bleu":
		inv = "bgtu"
	default:
		return "", false
	}
	if len(f) < 3 {
		return "", false
	}
	// Drop the opcode and the original target, keep the operands.
	ops := strings.TrimSuffix(strings.Join(f[1:len(f)-1], " "), ",")
	return inv + " " + ops + ", " + target, true
}

// rv32LeavesBlock reports whether body is a control transfer whose target is
// outside the block [start, j], and whether body transfers control at all.
func rv32LeavesBlock(body string, labelAt map[string]int, start, j int) (leaves bool, ok bool) {
	tgt := ""
	if t, okp := rv32BranchInfo(body); okp {
		tgt = t
	} else if f := strings.Fields(body); len(f) == 2 && f[0] == "j" {
		tgt = f[1]
	} else {
		return false, false
	}
	at, known := labelAt[tgt]
	if !known {
		return true, true
	}
	return at < start || at > j, true
}
