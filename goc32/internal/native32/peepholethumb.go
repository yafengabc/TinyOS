package native32

import (
	"regexp"
	"strconv"
	"strings"
)

// armPeephole is the small text pass over the finished Thumb assembly.  The
// emitter lays blocks out in order, so a jump to the next label is redundant.
// A conditional branch followed by an unconditional jump can be inverted when
// the branch target is the fallthrough, which removes the jump; the distance
// guard respects Thumb's small conditional range.  Blocks that still need a
// literal pool keep their `.ltorg` between the two, so they are left alone.

var armInvert = map[string]string{
	"beq": "bne", "bne": "beq",
	"bhs": "blo", "blo": "bhs",
	"bmi": "bpl", "bpl": "bmi",
	"bvs": "bvc", "bvc": "bvs",
	"bhi": "bls", "bls": "bhi",
	"bge": "blt", "blt": "bge",
	"bgt": "ble", "ble": "bgt",
}

func armPeephole(src string, wide bool) string {
	return armPeepholeRet(src, wide, false)
}

// armPeepholeRet is armPeephole for a function whose return value lives in
// r0/r1.  Fold rules must then keep a setting of those registers alive across
// labels/branches, because the shared epilogue returns whatever is in r0.
func armPeepholeRet(src string, wide bool, keepRet bool) string {
	thr := armThreadBlocks(armShrinkTrampolines(src, wide), wide)
	slotted := armSlotForward(thr)
	slotted = armFoldReload(slotted)
	// A fold can expose a fresh copy for a later sweep: materializing a small
	// constant into an immediate ALU consumes the original ALU line, so the
	// following move is only adjacent once that rewrite lands.  Run the
	// move/ALU folder to a fixed point before the branch peepholes.
	folded := armFoldToFixpointRet(slotted, wide, keepRet)
	peep := armJumpPeephole(folded)
	// Rotate while-shaped loops so the body falls through and only the back edge
	// branches.  Thumb-1 handles only compact loops inside armRotateLoops.
	peep = armRotateLoops(peep, wide)
	if wide {
		peep = armPointerizeLoops(peep, wide)
		peep = armUnrollLoops(peep, wide)
		peep = armDeferColdArms(peep, wide)
		// Moving a cold arm out of line can expose a rotated latch whose exit
		// target is now the immediately following label (the loop's early-exit
		// subtract block used to sit between them).  Retry after deferral.
		peep = armUnrollLoops(peep, wide)
		peep = armJumpPeephole(peep)
		peep = armShrinkWrapEarlyReturn(peep)
	}
	return peep
}

// armFoldFixpointRounds bounds the number of fold sweeps.  Every rewrite only
// removes instructions or retargets operands, so the text is monotone and
// converges after a couple of rounds; the cap is purely defensive.
const armFoldFixpointRounds = 4

func armFoldToFixpoint(src string, wide bool) string {
	return armFoldToFixpointRet(src, wide, false)
}

func armFoldToFixpointRet(src string, wide bool, keepRet bool) string {
	cur := src
	for i := 0; i < armFoldFixpointRounds; i++ {
		nxt := armFoldMovesRet(cur, wide, keepRet)
		if nxt == cur {
			break
		}
		cur = nxt
	}
	return cur
}

var armWordSp = regexp.MustCompile(`^(str|ldr) (r(?:[0-9]|1[0-2])), \[sp(?:, #(-?[0-9]+))?\]$`)

var armSizeSp = regexp.MustCompile(`^((?:ldrb|ldrh|ldrsb|ldrsh)) (r(?:[0-9]|1[0-2])), \[sp(?:, #(-?[0-9]+))?\]$`)

var armMovsImmRe = regexp.MustCompile(`^movs (r(?:[0-9]|1[0-2])), #(-?[0-9]+)$`)
var armMovRe = regexp.MustCompile(`^mov (r(?:[0-9]|1[0-2])), (r(?:[0-9]|1[0-2]))$`)
var armAlu3Re = regexp.MustCompile(`^(adds|subs) (r(?:[0-9]|1[0-2])), (r(?:[0-9]|1[0-2])), (r(?:[0-9]|1[0-2]))(, (?:lsl|lsr|asr) #[0-9]+)?$`)
var armAluImmRe = regexp.MustCompile(`^(adds|subs) (r(?:[0-9]|1[0-2])), (r(?:[0-9]|1[0-2])), #(-?\d+)$`)
var armCmpRe = regexp.MustCompile(`^cmp (r(?:[0-9]|1[0-2])), (#-?[0-9]+|r(?:[0-9]|1[0-2]))$`)
var armStrOpRe = regexp.MustCompile(`^(str|strb|strh) (r(?:[0-9]|1[0-2])), (.+)$`)
var armMemBaseRe = regexp.MustCompile(`^(ldr|ldrb|ldrh|ldrsb|ldrsh|str|strb|strh) (r(?:[0-9]|1[0-2])), \[(r(?:[0-9]|1[0-2]))(, #-?[0-9]+)?\]$`)
var armUnaryRe = regexp.MustCompile(`^(sxtb|sxth|uxtb|uxth|mvn|mvns) (r(?:[0-9]|1[0-2])), (r(?:[0-9]|1[0-2]))$`)
var armMlsRe = regexp.MustCompile(`^mls (r(?:[0-9]|1[0-2])), (r(?:[0-9]|1[0-2])), (r(?:[0-9]|1[0-2])), (r(?:[0-9]|1[0-2]))$`)

// armFoldReload removes the extra spill/reload around the two-call pattern
//
//	str rX, [sp, #A]   ; second call result
//	ldr rX, [sp, #B]   ; first call result clobbers the register
//	ldr rY, [sp, #A]   ; reload second result
//
// by saving rX in rY before the clobber.  The following add can then consume
// the second result directly, and pool DSE deletes the now-unread store.  It
// also folds the copy+load+adds into a load of B and a commutative adds:
//
//	mov rT, rA; ldr rA, [sp, #B]; adds rD, rA, rT
//	-> ldr rT, [sp, #B]; adds rD, rA, rT
func armFoldReload(src string) string {
	cur := src
	for i := 0; i < 3; i++ {
		nxt := armFoldReloadOnce(cur)
		if nxt == cur {
			break
		}
		cur = nxt
	}
	return cur
}

func armFoldReloadOnce(src string) string {
	lines := strings.Split(src, "\n")
	type lineInfo struct {
		kind int // 1=word sp op, 2=mov, 3=adds, 0/other=not interesting
		op   string
		reg  string
		reg2 string
		off  int
	}
	info := make([]lineInfo, len(lines))
	for i, line := range lines {
		body := armStripComment(strings.TrimSpace(line))
		if body == "" || !strings.HasPrefix(line, "\t") || strings.HasPrefix(body, ".") {
			continue
		}
		if m := armWordSp.FindStringSubmatch(body); m != nil {
			info[i] = lineInfo{kind: 1, op: m[1], reg: m[2], off: armPoolOffset(m[3])}
			continue
		}
		if m := armMovRe.FindStringSubmatch(body); m != nil && m[1] != m[2] {
			info[i] = lineInfo{kind: 2, op: "mov", reg: m[1], reg2: m[2]}
			continue
		}
		if m := armAlu3Re.FindStringSubmatch(body); m != nil && m[1] == "adds" && m[5] == "" {
			info[i] = lineInfo{kind: 3, op: "adds", reg: m[2], reg2: m[3] + "," + m[4]}
		}
	}
	out := make([]string, 0, len(lines))
	for i := 0; i < len(lines); {
		// Pattern 1: str rX,[A]; ldr rX,[B]; ldr rY,[A]
		if i+2 < len(lines) {
			a, b, c := info[i], info[i+1], info[i+2]
			if a.kind == 1 && b.kind == 1 && c.kind == 1 &&
				a.op == "str" && b.op == "ldr" && c.op == "ldr" &&
				a.reg == b.reg && c.reg != a.reg && a.off != b.off && a.off == c.off {
				out = append(out, lines[i])
				out = append(out, "\tmov "+c.reg+", "+a.reg)
				out = append(out, lines[i+1])
				i += 3
				continue
			}
		}
		// Pattern 2: mov rT,rA; ldr rA,[B]; adds rD, rA, rT (either order)
		if i+2 < len(lines) {
			a, b, c := info[i], info[i+1], info[i+2]
			if a.kind == 2 && b.kind == 1 && b.op == "ldr" && c.kind == 3 &&
				a.reg2 == b.reg {
				regT, regA := a.reg, a.reg2
				parts := strings.Split(c.reg2, ",")
				if len(parts) == 2 &&
					((parts[0] == regA && parts[1] == regT) || (parts[0] == regT && parts[1] == regA)) {
					// The rewrite swaps which of rA/rT holds mem[B] and which
					// holds the old rA. Only the adds destination is guaranteed
					// to end with the sum; any other register that changed
					// value must be dead before its next write.
					after := lines[i+3:]
					if (c.reg == regA || !armReadBeforeWrite(after, regA)) &&
						(c.reg == regT || !armReadBeforeWrite(after, regT)) {
						out = append(out, "\tldr "+regT+", [sp, #"+strconv.Itoa(b.off)+"]")
						out = append(out, "\tadds "+c.reg+", "+regA+", "+regT)
						i += 3
						continue
					}
				}
			}
		}
		out = append(out, lines[i])
		i++
	}
	return strings.Join(out, "\n")
}

var armAddR4 = regexp.MustCompile(`^add r4, sp, #(-?[0-9]+)$`)
var armR4Word = regexp.MustCompile(`^(str|ldr) (r(?:[0-9]|1[0-2])), \[r4\]$`)
var armR4Sized = regexp.MustCompile(`^(strb|ldrb|ldrsb|strh|ldrh|ldrsh) (r(?:[0-9]|1[0-2])), \[r4\]$`)

func armStripComment(s string) string {
	if i := strings.IndexByte(s, '@'); i >= 0 {
		return strings.TrimSpace(s[:i])
	}
	return s
}

var armRegRe = regexp.MustCompile(`^r(?:[0-9]|1[0-2])$`)

// armNoDest lists the instructions whose first operand is not a destination.
var armNoDest = map[string]bool{
	"str": true, "strb": true, "strh": true, "strd": true,
	"cmp": true, "cmn": true, "tst": true, "teq": true,
	"b": true, "bl": true, "bx": true, "blx": true,
	"nop": true, "svc": true, "dmb": true, "dsb": true, "isb": true,
}

func armWrites(body string) string {
	f := strings.Fields(body)
	if len(f) < 2 || armNoDest[f[0]] {
		return ""
	}
	reg := strings.TrimSuffix(f[1], ",")
	if !armRegRe.MatchString(reg) {
		return ""
	}
	return reg
}

// armVolatile reports a register that is dead at labels and clobbered by
// calls.  The emitter keeps function-wide variables only in r5-r11.
func armVolatile(reg string) bool {
	switch reg {
	case "r0", "r1", "r2", "r3", "r12":
		return true
	}
	return false
}

func armLow(reg string) bool {
	return len(reg) == 2 && reg[0] == 'r' && reg[1] >= '0' && reg[1] <= '7'
}

func armLoadOp(op string) bool {
	return op == "ldrb" || op == "ldrh" || op == "ldrsb" || op == "ldrsh"
}

func armHasReg(s, reg string) bool {
	for _, tok := range strings.FieldsFunc(s, func(r rune) bool {
		return !(r >= 'a' && r <= 'z') && !(r >= '0' && r <= '9')
	}) {
		if tok == reg {
			return true
		}
	}
	return false
}

// armReadsReg reports whether an instruction reads reg as a source.  A
// two-operand ALU form reads its destination; mov/load/shift-extend forms and
// three-operand ALU forms only write it.
func armReadsReg(body, reg string) bool {
	fields := strings.FieldsFunc(body, func(r rune) bool {
		return r == ',' || r == '[' || r == ']' || r == ' ' || r == '\t'
	})
	if len(fields) < 2 {
		return false
	}
	op := fields[0]
	ops := fields[1:]
	start := 0
	destRead := false
	if !armNoDest[op] && len(ops) > 0 {
		start = 1
		if len(ops) == 2 {
			switch op {
			case "mov", "movs", "ldr", "ldrb", "ldrh", "ldrsb", "ldrsh", "adr",
				"movw", "movt", "mvn", "mvns", "rev", "rev16", "revsh",
				"uxtb", "uxth", "sxtb", "sxth", "ldr.w":
				destRead = false
			default:
				destRead = true
			}
		}
	}
	if destRead && strings.TrimSuffix(ops[0], ",") == reg {
		return true
	}
	for _, op := range ops[start:] {
		if strings.TrimSuffix(op, ",") == reg {
			return true
		}
	}
	return false
}

// armReadBeforeWrite reports whether reg's current value is needed again in
// this block.  Volatile registers die at labels and calls.
func armReadBeforeWrite(lines []string, reg string) bool {
	for i := 0; i < len(lines); i++ {
		line := lines[i]
		if !strings.HasPrefix(line, "\t") {
			return false
		}
		body := armStripComment(strings.TrimSpace(line))
		if body == "" {
			continue
		}
		f := strings.Fields(body)
		if len(f) == 0 {
			continue
		}
		if f[0] == "bl" || f[0] == "blx" {
			// A call consumes r0-r3 as arguments (and blx may name its
			// target), so folding this value away before the call would
			// delete a live argument.
			if reg == "r0" || reg == "r1" || reg == "r2" || reg == "r3" || armReadsReg(body, reg) {
				return true
			}
			return false
		}
		if armInvert[f[0]] != "" {
			// A synthetic short branch (condBranch) jumps over an
			// unconditional jump to the following label; execution then
			// continues at that label, so a volatile register can still be
			// read there.  Follow the branch's fall-through continuation.
			target := ""
			if len(f) > 1 {
				target = f[1]
			}
			found := -1
			for j := i + 1; j < len(lines); j++ {
				if strings.TrimSpace(lines[j]) == target+":" {
					found = j
					break
				}
				if strings.HasPrefix(lines[j], "\t") {
					b := armStripComment(strings.TrimSpace(lines[j]))
					if b != "" && armReadsReg(b, reg) {
						return true
					}
				}
			}
			if found >= 0 {
				i = found
				continue
			}
			return false
		}
		if f[0] == "bx" || f[0] == "b" || f[0] == "pop" {
			return false
		}
		if armReadsReg(body, reg) {
			return true
		}
		if armWrites(body) == reg {
			return false
		}
	}
	return false
}

// armFoldMoves folds the register copies introduced by slot forwarding (and
// by the emitter) into the next comparison or store when the copy destination
// is a scratch register that is dead afterwards.
// armReturnValueLive reports whether r0/r1 can still carry a function return
// value past lines.  The emitter's ret sequence loads the value into r0 (or
// r0:r1) and branches to the shared epilogue label; a move that sets the
// return register must not be folded into a store just because no ordinary
// instruction reads it before that boundary.
func armReturnValueLive(lines []string, reg string) bool {
	if reg != "r0" && reg != "r1" {
		return false
	}
	for _, line := range lines {
		if !strings.HasPrefix(line, "\t") {
			return true
		}
		body := armStripComment(strings.TrimSpace(line))
		if body == "" {
			continue
		}
		f := strings.Fields(body)
		if len(f) == 0 {
			continue
		}
		if f[0] == "b" || f[0] == "bx" || f[0] == "pop" {
			return true
		}
		if f[0] == "bl" || f[0] == "blx" {
			// Calls clobber r0-r3; the old return value is gone.
			return false
		}
		// If the register is overwritten before being read again, the old
		// return value is dead.
		if armWrites(body) == reg && !armReadsReg(body, reg) {
			return false
		}
	}
	return false
}

func armFoldMoves(src string, wide bool) string {
	return armFoldMovesRet(src, wide, false)
}

func armFoldMovesRet(src string, wide bool, keepRet bool) string {
	lines := strings.Split(src, "\n")
	out := make([]string, 0, len(lines))
	for i := 0; i < len(lines); i++ {
		line := lines[i]
		body := armStripComment(strings.TrimSpace(line))
		if strings.HasPrefix(line, "\t") {
			// ALU result immediately copied from a scratch register into its
			// home register: retarget the ALU destination and drop the move.
			if i+1 < len(lines) {
				if nl, ok := armCoalesceHomeCopy(line, lines[i+1], lines[i+2:], wide, keepRet); ok {
					out = append(out, nl)
					i++
					continue
				}
			}
			if m := armMovsImmRe.FindStringSubmatch(body); m != nil {
				reg := m[1]
				imm, _ := strconv.Atoi(m[2])
				if armVolatile(reg) && i+1 < len(lines) && strings.HasPrefix(lines[i+1], "\t") &&
					!armReadBeforeWrite(lines[i+2:], reg) {
					nb := armStripComment(strings.TrimSpace(lines[i+1]))
					if m2 := armCmpRe.FindStringSubmatch(nb); m2 != nil && m2[1] != reg && m2[2] == reg &&
						imm >= 0 && imm <= 255 {
						out = append(out, "\tcmp "+m2[1]+", #"+strconv.Itoa(imm))
						i++
						continue
					}
					if m3 := armAlu3Re.FindStringSubmatch(nb); m3 != nil && m3[4] == reg &&
						imm >= 0 && imm <= 7 {
						out = append(out, "\t"+m3[1]+" "+m3[2]+", "+m3[3]+", #"+strconv.Itoa(imm))
						i++
						continue
					}
				}
			}
			if m := armMovRe.FindStringSubmatch(body); m != nil {
				rd, rs := m[1], m[2]
				if rd == rs {
					continue
				}
				if armVolatile(rd) && i+1 < len(lines) && strings.HasPrefix(lines[i+1], "\t") &&
					!armReadBeforeWrite(lines[i+2:], rd) &&
					(!keepRet || !armReturnValueLive(lines[i+2:], rd)) {
					nb := armStripComment(strings.TrimSpace(lines[i+1]))
					if m2 := armCmpRe.FindStringSubmatch(nb); m2 != nil && m2[1] == rd && m2[2] != rd {
						out = append(out, "\tcmp "+rs+", "+m2[2])
						i++
						continue
					}
					if m3 := armStrOpRe.FindStringSubmatch(nb); m3 != nil && m3[2] == rd &&
						!armHasReg(m3[3], rd) && (wide || armLow(rs)) {
						nl := "\t" + m3[1] + " " + rs + ", " + m3[3]
						if strings.Contains(lines[i+1], "@") {
							nl += " " + lines[i+1][strings.Index(lines[i+1], "@"):]
						}
						out = append(out, nl)
						i++
						continue
					}
					if m4 := armMemBaseRe.FindStringSubmatch(nb); m4 != nil && m4[3] == rd &&
						(wide || armLow(rs)) && !(strings.HasPrefix(m4[1], "str") && m4[2] == rd) {
						out = append(out, "\t"+m4[1]+" "+m4[2]+", ["+rs+m4[4]+"]")
						i++
						continue
					}
					if m5 := armUnaryRe.FindStringSubmatch(nb); m5 != nil && m5[3] == rd {
						out = append(out, "\t"+m5[1]+" "+m5[2]+", "+rs)
						i++
						continue
					}
					if m6 := armMovRe.FindStringSubmatch(nb); m6 != nil && m6[2] == rd {
						out = append(out, "\tmov "+m6[1]+", "+rs)
						i++
						continue
					}
				}
			}
		}
		out = append(out, line)
	}
	return strings.Join(out, "\n")
}

// armCoalesceHomeCopy folds the emitter's scratch-to-home copy shape:
//
//	adds r0, rN, rM      ->   adds rX, rN, rM
//	mov  rX, r0
//
// It is the Thumb counterpart of the RV32 copy retargeting: the stack-machine
// emitter writes an ALU result into a volatile scratch and then copies it to
// the register that owns the value.  Only an immediate `mov` (not `movs`) is
// folded, because `movs` rewrites the flags a later branch may read.
//
// The source operands are copied verbatim.  When rX is also a source, the
// instruction reads the old rX before writing its result, which matches the
// original ALU-then-move order.  Folding is refused when the scratch is read
// after the copy before being redefined, or when an ARMv6-M destination is a
// high register the compact ALU encoding cannot target.
func armCoalesceHomeCopy(aluLine, movLine string, after []string, wide, keepRet bool) (string, bool) {
	body := armStripComment(strings.TrimSpace(aluLine))
	movBody := armStripComment(strings.TrimSpace(movLine))

	var op, rd, rn, last string
	shift := ""
	imm := false
	if mm := armMlsRe.FindStringSubmatch(body); mm != nil {
		cm := armMovRe.FindStringSubmatch(movBody)
		if cm == nil || cm[2] != mm[1] || cm[1] == mm[1] {
			return "", false
		}
		dst := cm[1]
		if !armVolatile(mm[1]) || armReadBeforeWrite(after, mm[1]) {
			return "", false
		}
		if !wide && !armLow(dst) {
			return "", false
		}
		rebuilt := "mls " + dst + ", " + mm[2] + ", " + mm[3] + ", " + mm[4]
		if i := strings.IndexByte(aluLine, '@'); i >= 0 {
			rebuilt += " " + strings.TrimSpace(aluLine[i:])
		}
		return "\t" + rebuilt, true
	}
	if m := armAlu3Re.FindStringSubmatch(body); m != nil {
		op, rd, rn, last, shift = m[1], m[2], m[3], m[4], m[5]
	} else if m := armAluImmRe.FindStringSubmatch(body); m != nil {
		op, rd, rn, last, imm = m[1], m[2], m[3], m[4], true
	} else {
		return "", false
	}

	cm := armMovRe.FindStringSubmatch(movBody)
	if cm == nil || cm[2] != rd || cm[1] == rd {
		return "", false
	}
	dst := cm[1]

	// Only the emitter's volatile scratch -> home copies are in scope; this
	// keeps the rule away from moves between allocated registers.
	if !armVolatile(rd) {
		return "", false
	}
	if !wide && !armLow(dst) {
		return "", false
	}
	// The scratch must be dead after the move: a later read before its next
	// definition needs the value the ALU wrote into rd.
	if armReadBeforeWrite(after, rd) || (keepRet && armReturnValueLive(after, rd)) {
		return "", false
	}

	var rebuilt string
	if imm {
		rebuilt = op + " " + dst + ", " + rn + ", #" + last
	} else {
		rebuilt = op + " " + dst + ", " + rn + ", " + last + shift
	}
	if i := strings.IndexByte(aluLine, '@'); i >= 0 {
		rebuilt += " " + strings.TrimSpace(aluLine[i:])
	}
	return "\t" + rebuilt, true
}

// armSlotForward tracks word-sized sp-relative stores within a basic block and
// turns a later load of the same slot into a register move (or removes it).
// Thumb has no equivalent of the RV32 slot cache, and the stack-machine
// emitter stores many SSA results that are read again a few instructions
// later.  Calls, labels and directives end the block and clear the cache.
//
// ARMv6-M addresses slots beyond 124 bytes (and byte/halfword slots) through
// r4; `add r4, sp, #off` plus `[r4]` is treated as the same slot as
// `[sp,#off]`, with r4's known offset invalidated by any other write to r4.
//
// Once a function has been processed, word stores to slots that no surviving
// load reads are deleted.  Stores marked with @ goc32keep (outgoing stack
// arguments and the vararg register save area) are never removed.
func armSlotForward(src string) string {
	lines := strings.Split(src, "\n")
	out := make([]string, 0, len(lines))
	slotReg := map[int]string{}
	used := map[int]bool{}
	storeOff := map[int]int{} // output index -> frame offset
	funcStart := 0
	r4Off := -1
	clear := func() {
		slotReg = map[int]string{}
	}
	kill := func(reg string) {
		for off, q := range slotReg {
			if q == reg {
				delete(slotReg, off)
			}
		}
	}
	offsetOf := func(m []string) int {
		if m[3] == "" {
			return 0
		}
		off, _ := strconv.Atoi(m[3])
		return off
	}
	// r4 address calculations are emitted lazily so that a load which is
	// folded away does not leave a dead `add r4, sp, #off` behind.
	pendR4 := ""
	flush := func() {
		if pendR4 != "" {
			out = append(out, pendR4)
			pendR4 = ""
		}
	}
	for _, line := range lines {
		if !strings.HasPrefix(line, "\t") {
			flush()
			clear()
			out = append(out, line)
			continue
		}
		body := strings.TrimSpace(line)
		if body == "" {
			flush()
			out = append(out, line)
			continue
		}
		if strings.HasPrefix(body, ".section .text.") {
			flush()
			used = map[int]bool{}
			storeOff = map[int]int{}
			r4Off = -1
			funcStart = len(out)
			clear()
			out = append(out, line)
			continue
		}
		if strings.HasPrefix(body, ".size ") {
			pendR4 = ""
			dead := map[int]bool{}
			for idx := funcStart; idx < len(out); idx++ {
				if off, ok := storeOff[idx]; ok && !used[off] {
					dead[idx] = true
				}
			}
			// A dead store also makes its address calculation dead when the
			// next surviving line recomputes r4 or leaves the block.
			for idx := funcStart; idx < len(out); idx++ {
				if !dead[idx] || idx <= funcStart || dead[idx-1] {
					continue
				}
				prev := strings.TrimSpace(out[idx-1])
				if !armAddR4.MatchString(prev) || strings.Contains(out[idx-1], "goc32keep") {
					continue
				}
				n := idx + 1
				for n < len(out) && dead[n] {
					n++
				}
				safe := true
				if n < len(out) {
					nb := strings.TrimSpace(out[n])
					if strings.HasPrefix(out[n], "\t") && !strings.HasPrefix(nb, ".") &&
						!armAddR4.MatchString(nb) && armHasReg(nb, "r4") {
						safe = false
					}
				}
				if safe {
					dead[idx-1] = true
				}
			}
			kept := out[:funcStart]
			for idx := funcStart; idx < len(out); idx++ {
				if dead[idx] {
					continue
				}
				kept = append(kept, out[idx])
			}
			out = kept
			used = map[int]bool{}
			storeOff = map[int]int{}
			funcStart = len(out)
			r4Off = -1
			clear()
			out = append(out, line)
			continue
		}
		if strings.HasPrefix(body, ".") {
			flush()
			if body == ".ltorg" {
				clear()
			}
			out = append(out, line)
			continue
		}
		if m := armAddR4.FindStringSubmatch(body); m != nil {
			r4Off, _ = strconv.Atoi(m[1])
			kill("r4")
			pendR4 = line
			continue
		}
		// Sp-relative word slot.
		if m := armWordSp.FindStringSubmatch(body); m != nil {
			flush()
			off := offsetOf(m)
			reg := m[2]
			if m[1] == "str" {
				slotReg[off] = reg
				storeOff[len(out)] = off
				out = append(out, line)
				continue
			}
			if q, ok := slotReg[off]; ok {
				if q == reg {
					continue
				}
				out = append(out, "\tmov "+reg+", "+q)
				kill(reg)
				slotReg[off] = reg
				continue
			}
			// The load overwrites reg, so it can no longer hold a cached
			// value for another slot; the loaded value is now its slot's.
			kill(reg)
			slotReg[off] = reg
			used[off] = true
			out = append(out, line)
			continue
		}
		// Byte/halfword sp loads are not forwarded but still read their slot.
		if m := armSizeSp.FindStringSubmatch(body); m != nil {
			used[offsetOf(m)] = true
		}
		// r4-addressed slot.
		if r4Off >= 0 {
			off := r4Off
			if m := armR4Word.FindStringSubmatch(body); m != nil {
				reg := m[2]
				if m[1] == "str" {
					flush()
					slotReg[off] = reg
					storeOff[len(out)] = off
					out = append(out, line)
					continue
				}
				if q, ok := slotReg[off]; ok {
					// The address calculation is dead once the load folds.
					pendR4 = ""
					if q == reg {
						continue
					}
					out = append(out, "\tmov "+reg+", "+q)
					kill(reg)
					slotReg[off] = reg
					if reg == "r4" {
						r4Off = -1
					}
					continue
				}
				flush()
				kill(reg)
				slotReg[off] = reg
				used[off] = true
				if reg == "r4" {
					r4Off = -1
				}
				out = append(out, line)
				continue
			}
			if m := armR4Sized.FindStringSubmatch(body); m != nil {
				flush()
				if armLoadOp(m[1]) {
					used[off] = true
					kill(m[2])
				}
				if m[2] == "r4" {
					r4Off = -1
				}
				out = append(out, line)
				continue
			}
		}
		flush()
		f := strings.Fields(body)
		if f[0] == "bl" || f[0] == "blx" || f[0] == "bx" || f[0] == "b" || f[0] == "pop" || armInvert[f[0]] != "" {
			clear()
		}
		if reg := armWrites(body); reg != "" {
			kill(reg)
			if reg == "r4" {
				r4Off = -1
			}
		}
		out = append(out, line)
	}
	return strings.Join(out, "\n")
}

// armShrinkTrampolines replaces the emitter's long-branch trampoline
//
//	ldr r3, .LbrN
//	mov pc, r3
//	.balign 4
//
// .LbrN:
//
//	.word TARGET
//
// with a direct branch when the target is in range.  On ARMv7-M/ARMv8-M a
// plain `b` assembles to the 32-bit form at any distance; on Thumb-1 the
// line-distance guard keeps it inside the short branch range.
func armShrinkTrampolines(src string, wide bool) string {
	lines := strings.Split(src, "\n")
	labelPos := map[string]int{}
	for i, line := range lines {
		if !strings.HasPrefix(line, "\t") {
			s := strings.TrimSpace(line)
			if strings.HasSuffix(s, ":") {
				labelPos[strings.TrimSuffix(s, ":")] = i
			}
		}
	}
	out := make([]string, 0, len(lines))
	for i := 0; i < len(lines); i++ {
		if i+4 < len(lines) {
			f := strings.Fields(strings.TrimSpace(lines[i]))
			g := strings.Fields(strings.TrimSpace(lines[i+1]))
			if len(f) == 3 && f[0] == "ldr" && strings.TrimSuffix(f[1], ",") == "r3" && strings.HasPrefix(f[2], ".Lbr") &&
				len(g) == 3 && g[0] == "mov" && strings.TrimSuffix(g[1], ",") == "pc" && g[2] == "r3" &&
				strings.TrimSpace(lines[i+2]) == ".balign 4" &&
				strings.TrimSpace(lines[i+3]) == f[2]+":" {
				w := strings.Fields(strings.TrimSpace(lines[i+4]))
				if len(w) == 2 && w[0] == ".word" {
					target := w[1]
					if pos, ok := labelPos[target]; wide || (ok && absInt(pos-i) <= 200) {
						out = append(out, "\tb "+target)
						i += 4
						continue
					}
				}
			}
		}
		out = append(out, lines[i])
	}
	return strings.Join(out, "\n")
}

func armJumpPeephole(src string) string {
	lines := strings.Split(src, "\n")
	labelPos := map[string]int{}
	for i, line := range lines {
		if !strings.HasPrefix(line, "\t") {
			s := strings.TrimSpace(line)
			if strings.HasSuffix(s, ":") {
				labelPos[strings.TrimSuffix(s, ":")] = i
			}
		}
	}
	out := make([]string, 0, len(lines))
	for i := 0; i < len(lines); i++ {
		line := lines[i]
		body := strings.TrimSpace(line)
		if strings.HasPrefix(line, "\t") {
			f := strings.Fields(body)
			// movs r0, r0 / adds r0, #0
			if len(f) == 3 && f[0] == "movs" && strings.TrimSuffix(f[1], ",") == f[2] {
				continue
			}
			if len(f) == 3 && (f[0] == "adds" || f[0] == "subs") && f[2] == "#0" {
				continue
			}
			// b L followed by L:
			if len(f) == 2 && f[0] == "b" && i+1 < len(lines) {
				if strings.TrimSpace(lines[i+1]) == f[1]+":" && !isLtorg(line) {
					continue
				}
			}
			// b<cond> L1; b L2; L1:
			if len(f) == 2 && armInvert[f[0]] != "" && i+2 < len(lines) {
				if nf := strings.Fields(strings.TrimSpace(lines[i+1])); len(nf) == 2 && nf[0] == "b" {
					if strings.TrimSpace(lines[i+2]) == f[1]+":" {
						if pos, ok := labelPos[nf[1]]; ok && absInt(pos-i) <= 40 {
							out = append(out, "\t"+armInvert[f[0]]+" "+nf[1])
							i++ // drop the unconditional jump
							continue
						}
					}
				}
			}
		}
		out = append(out, line)
	}
	return strings.Join(out, "\n")
}

func isLtorg(line string) bool { return strings.TrimSpace(line) == ".ltorg" }
