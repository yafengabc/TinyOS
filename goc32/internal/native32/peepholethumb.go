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

// armExpandCondSet expands the opaque goc32itset pseudo instruction emitted by
// emitICmp into a compare plus a branchless IT-block set.  It runs only after
// every peephole pass, because those passes must not rewrite the
// conditionally executed instruction or fold a following move into it.
// Format: goc32itset <out> <lhs> <rhs> <cond>
func armExpandCondSet(src string) string {
	return armExpandCondSetSize(src, 0)
}

func armExpandCondSetSize(src string, sizeLevel int) string {
	if !strings.Contains(src, "goc32itset") {
		return src
	}
	lines := strings.Split(src, "\n")
	out := make([]string, 0, len(lines)+3)
	for _, line := range lines {
		f := strings.Fields(armStripComment(strings.TrimSpace(line)))
		if !strings.HasPrefix(line, "\t") || len(f) != 5 || f[0] != "goc32itset" {
			out = append(out, line)
			continue
		}
		reg, lhs, rhs, cond := f[1], f[2], f[3], f[4]
		if sizeLevel > 0 && armLow(reg) && !armOperandUsesReg(lhs, reg) && !armOperandUsesReg(rhs, reg) {
			// The 16-bit MOVS immediate needs flags clear of a live compare,
			// so set the false result before CMP instead: MOVS #0; CMP;
			// IT; MOVS #1 is two bytes shorter than CMP; MOVW #0; IT; MOVS #1.
			out = append(out,
				"\tmovs "+reg+", #0",
				"\tcmp "+lhs+", "+rhs,
				"\tit "+cond,
				"\tmovs "+reg+", #1",
			)
			continue
		}
		out = append(out,
			"\tcmp "+lhs+", "+rhs,
			"\tmovw "+reg+", #0",
			"\tit "+cond,
		)
		if armLow(reg) {
			out = append(out, "\tmovs "+reg+", #1")
		} else {
			out = append(out, "\tmovw "+reg+", #1")
		}
	}
	return strings.Join(out, "\n")
}

// armOperandUsesReg reports whether an AT&T-ish Thumb operand string names
// reg as a whole register token (so r1 does not match r10).
func armOperandUsesReg(s, reg string) bool {
	for i := 0; i+len(reg) <= len(s); i++ {
		if s[i:i+len(reg)] != reg {
			continue
		}
		okBefore := i == 0 || !armIdentChar(s[i-1])
		okAfter := i+len(reg) == len(s) || !armIdentChar(s[i+len(reg)])
		if okBefore && okAfter {
			return true
		}
	}
	return false
}

func armIdentChar(c byte) bool {
	return c == '_' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

// armPeepholeRet is armPeephole for a function whose return value lives in
// r0/r1.  Fold rules must then keep a setting of those registers alive across
// labels/branches, because the shared epilogue returns whatever is in r0.
func armPeepholeRet(src string, wide bool, keepRet bool) string {
	return armPeepholeRetSize(src, wide, keepRet, 0)
}

func armPeepholeRetSize(src string, wide bool, keepRet bool, sizeLevel int) string {
	thr := armThreadBlocks(armShrinkTrampolines(src, wide), wide)
	// Fold stack-address temporaries before the slot passes so they can see the
	// access.  Both directions run: armSlotForward now treats a slot whose
	// address was taken into a register as read, so a folded store is no longer
	// deleted as dead when the reader is a callee.
	thr = armSpAddrFoldModeSize(thr, true, sizeLevel)
	slotted := armSlotForwardMode(thr, sizeLevel > 0)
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
		if sizeLevel == 0 {
			peep = armUnrollLoops(peep, wide)
		}
		peep = armDeferColdArms(peep, wide)
		// Moving a cold arm out of line can expose a rotated latch whose exit
		// target is now the immediately following label (the loop's early-exit
		// subtract block used to sit between them).  Retry after deferral.
		if sizeLevel == 0 {
			peep = armUnrollLoops(peep, wide)
		}
		peep = armJumpPeephole(peep)
		peep = armShrinkWrapEarlyReturn(peep)
	}
	// Loop rotation, unrolling and cold-arm movement can expose loops and
	// fresh store/reload pairs.  Finish with one cleanup pass so the hot loop
	// bodies benefit from the same folding; if that cleanup exposes a
	// pointerizable indexed loop, give it a second chance before cbz lowering.
	peep = armSlotForwardMode(peep, sizeLevel > 0)
	peep = armFoldReload(peep)
	peep = armFoldToFixpointRet(peep, wide, keepRet)
	peep = armPropagateMoves(peep)
	peep = armDropDeadArgSpills(peep)
	peep = armForwardTailCalls(peep)
	peep = armShrinkBitfields(peep)
	peep = armDropRedundantExtend(peep)
	if wide {
		peep = armPointerizeLoops(peep, wide)
		if sizeLevel == 0 {
			peep = armUnrollLoops(peep, wide)
		}
	}
	peep = armHoistLoopInvariants(peep)
	peep = armHoistLoopSlotLoads(peep)
	peep = armJumpPeephole(peep)
	peep = armCbzBranches(peep)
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
		nxt := armFoldAddrBases(cur, wide)
		nxt = armFoldMovesRet(nxt, wide, keepRet)
		if nxt == cur {
			break
		}
		cur = nxt
	}
	return cur
}

// armFoldAddrBases folds a scratch address computation (`adds rX, rB, #imm`
// or `mov rX, rB`) into every memory access that uses rX as its base before rX
// is redefined.  The single-use form is also handled by armFoldMovesRet; this
// pass covers hot struct/array update shapes such as
//
//	adds r2, r7, #4
//	ldr  r0, [r2]
//	adds r0, r0, #1
//	str  r0, [r2]
//
// where r2 is live across the whole update.  It stays conservative: rX must
// be volatile, rX must not be used as a value, rB must not be written between
// the definition and the last use, and removing a flag-setting `adds` is
// refused if a conditional branch can still observe those flags.
func armFoldAddrBases(src string, wide bool) string {
	if !wide {
		return src
	}
	lines := strings.Split(src, "\n")
	drop := map[int]bool{}
	changed := false
	for i := 0; i < len(lines); i++ {
		line := lines[i]
		if !strings.HasPrefix(line, "\t") {
			continue
		}
		body := armStripComment(strings.TrimSpace(line))
		var xreg, base string
		imm := 0
		addKind := false
		if m := armMovRe.FindStringSubmatch(body); m != nil && m[1] != m[2] {
			xreg, base = m[1], m[2]
		} else if m := armAddrAddRe.FindStringSubmatch(body); m != nil {
			xreg, base = m[1], m[2]
			if xreg == base {
				continue
			}
			imm, _ = strconv.Atoi(m[3])
			addKind = true
		} else {
			continue
		}
		if base == "sp" || !armVolatile(xreg) {
			continue
		}
		type rewrite struct {
			idx  int
			line string
		}
		var rw []rewrite
		ok := true
		flagsSet := false
		for j := i + 1; j < len(lines); j++ {
			lj := lines[j]
			if !strings.HasPrefix(lj, "\t") {
				break
			}
			bj := armStripComment(strings.TrimSpace(lj))
			if bj == "" {
				break
			}
			fields := strings.Fields(bj)
			if len(fields) == 0 {
				break
			}
			op := fields[0]
			if armCondMnemonics[op] {
				if addKind && len(rw) > 0 && !flagsSet {
					ok = false
				}
				break
			}
			if op == "b" || op == "bx" || op == "bl" || op == "blx" ||
				op == "pop" || op == "cbz" || op == "cbnz" || op == "it" {
				if armHasReg(bj, xreg) {
					ok = false
				}
				break
			}
			// Memory access using xreg as its base.
			if mm := armMemImmRe.FindStringSubmatch(bj); mm != nil && mm[3] == xreg {
				val := mm[2]
				off := 0
				if mm[4] != "" {
					off, _ = strconv.Atoi(mm[4])
				}
				total := imm + off
				isLoad := strings.HasPrefix(mm[1], "ldr")
				if total < 0 || total > 4095 || (!isLoad && val == xreg) {
					ok = false
					break
				}
				addr := "[" + base + "]"
				if total != 0 {
					addr = "[" + base + ", #" + strconv.Itoa(total) + "]"
				}
				nl := "\t" + mm[1] + " " + val + ", " + addr
				if c := strings.IndexByte(lj, '@'); c >= 0 {
					nl += " " + strings.TrimSpace(lj[c:])
				}
				rw = append(rw, rewrite{idx: j, line: nl})
				if isLoad && val == xreg {
					break
				}
				if isLoad && val == base {
					// The base itself is overwritten; later uses of xreg
					// would need the old base and are unsafe to fold.
					ok = false
					break
				}
				continue
			}
			if armReadsReg(bj, xreg) || armHasReg(bj, xreg) {
				if armWrites(bj) != xreg || armReadsReg(bj, xreg) {
					ok = false
					break
				}
			}
			if armWrites(bj) == xreg {
				// rX is overwritten without reading the address; old uses are
				// complete, so folding the prefix is safe.
				break
			}
			if armWrites(bj) == base ||
				(strings.HasPrefix(op, "ldm") || strings.HasPrefix(op, "stm")) && armHasReg(bj, base) {
				// The base is overwritten.  Folding is still safe if the
				// address register rX is dead before any later read (volatile
				// registers do not survive a block boundary or call).
				dead := true
				for k := j + 1; k < len(lines); k++ {
					lk := lines[k]
					if !strings.HasPrefix(lk, "\t") {
						break
					}
					bk := armStripComment(strings.TrimSpace(lk))
					if bk == "" {
						break
					}
					fk := strings.Fields(bk)
					if len(fk) == 0 {
						break
					}
					opk := fk[0]
					if opk == "b" || opk == "bx" || opk == "pop" || opk == "it" ||
						armCondMnemonics[opk] || opk == "cbz" || opk == "cbnz" {
						if armHasReg(bk, xreg) {
							dead = false
						}
						break
					}
					if opk == "bl" || opk == "blx" {
						if armHasReg(bk, xreg) {
							dead = false
						}
						break
					}
					if armReadsReg(bk, xreg) || (armHasReg(bk, xreg) && armWrites(bk) != xreg) {
						dead = false
						break
					}
					if armWrites(bk) == xreg {
						break
					}
				}
				if !dead {
					ok = false
				}
				break
			}
			if armSetsFlags(bj) {
				flagsSet = true
			}
		}
		if !ok || len(rw) == 0 {
			continue
		}
		for _, r := range rw {
			lines[r.idx] = r.line
		}
		drop[i] = true
		changed = true
	}
	if !changed {
		return src
	}
	out := make([]string, 0, len(lines))
	for i, line := range lines {
		if drop[i] {
			continue
		}
		out = append(out, line)
	}
	return strings.Join(out, "\n")
}

func armSetsFlags(body string) bool {
	f := strings.Fields(body)
	if len(f) == 0 {
		return false
	}
	op := f[0]
	switch op {
	case "cmp", "cmn", "tst", "teq":
		return true
	}
	return len(op) > 1 && strings.HasSuffix(op, "s") &&
		op != "ldrs" && !strings.HasPrefix(op, "str")
}

// armFoldMemsetBlocks rewrites the hot four-word memset loop into a rotated
// STMIA loop:
//
//	H: cmp n, #16; blo T
//	B: str  v, [d]; str v, [d,#4]; str v, [d,#8]; str v, [d,#12]
//	   adds d, d, #16; subs n, n, #16; b H
//
// The four stores are replaced by one STMIA after copying v into r0-r3 once.
// Like armFoldMemcpyBlocks this is applied only to the libc memset function.
func armFoldMemsetBlocks(src string) string {
	lines := strings.Split(src, "\n")
	out := make([]string, 0, len(lines))
	for i := 0; i < len(lines); i++ {
		line := lines[i]
		if i < 4 || i+7 >= len(lines) || !strings.HasPrefix(lines[i], "\t") {
			out = append(out, line)
			continue
		}
		hLabel := strings.TrimSpace(lines[i-4])
		cmpLine := armStripComment(strings.TrimSpace(lines[i-3]))
		bloLine := armStripComment(strings.TrimSpace(lines[i-2]))
		bLabel := strings.TrimSpace(lines[i-1])
		if !strings.HasSuffix(hLabel, ":") || !strings.HasSuffix(bLabel, ":") {
			out = append(out, line)
			continue
		}
		cm := armCmpRe.FindStringSubmatch(cmpLine)
		bf := strings.Fields(bloLine)
		if cm == nil || cm[2] != "#16" || len(bf) != 2 || bf[0] != "blo" ||
			bf[1]+":" != strings.TrimSpace(lines[i+7]) {
			out = append(out, line)
			continue
		}
		countReg := cm[1]
		var base, val string
		ok := true
		for k := 0; k < 4; k++ {
			l := lines[i+k]
			if !strings.HasPrefix(l, "\t") || strings.Contains(l, "@") {
				ok = false
				break
			}
			m := armMemImmRe.FindStringSubmatch(armStripComment(strings.TrimSpace(l)))
			if m == nil || m[1] != "str" {
				ok = false
				break
			}
			if k == 0 {
				val, base = m[2], m[3]
			} else if m[2] != val || m[3] != base {
				ok = false
				break
			}
			off := 0
			if m[4] != "" {
				off, _ = strconv.Atoi(m[4])
			}
			if off != k*4 {
				ok = false
				break
			}
		}
		if !ok {
			out = append(out, line)
			continue
		}
		adds := armAluImmRe.FindStringSubmatch(armStripComment(strings.TrimSpace(lines[i+4])))
		subs := armAluImmRe.FindStringSubmatch(armStripComment(strings.TrimSpace(lines[i+5])))
		back := strings.Fields(armStripComment(strings.TrimSpace(lines[i+6])))
		if adds == nil || subs == nil || len(back) != 2 || back[0] != "b" ||
			back[1]+":" != hLabel || adds[1] != "adds" || adds[2] != base ||
			adds[3] != base || adds[4] != "16" || subs[1] != "subs" ||
			subs[2] != countReg || subs[3] != countReg || subs[4] != "16" {
			out = append(out, line)
			continue
		}
		lowConflict := false
		for _, r := range []string{"r0", "r1", "r2", "r3"} {
			if r == base || r == val {
				lowConflict = true
			}
		}
		if base == "sp" || val == "sp" || base == val || lowConflict ||
			strings.Contains(lines[i-1], "@") {
			out = append(out, line)
			continue
		}
		// The loop body label must not be reached from outside.
		bName := strings.TrimSuffix(bLabel, ":")
		refs := 0
		for _, l := range lines {
			if strings.Contains(l, bName) {
				refs++
			}
		}
		if refs > 1 {
			out = append(out, line)
			continue
		}
		// The header check and B label were already emitted by earlier
		// iterations; drop the old B label and emit the rotated body.
		if len(out) > 0 && strings.TrimSpace(out[len(out)-1]) == bLabel {
			out = out[:len(out)-1]
		}
		out = append(out,
			"\tmov r0, "+val,
			"\tmov r1, "+val,
			"\tmov r2, "+val,
			"\tmov r3, "+val,
			bLabel,
			"\tstmia "+base+"!, {r0, r1, r2, r3}",
			"\tsubs "+countReg+", "+countReg+", #16",
			"\tcmp "+countReg+", #16",
			"\tbhs "+bName,
		)
		i += 6
	}
	return strings.Join(out, "\n")
}

func armRedundantLoadExtend(load, ext string) bool {
	switch load {
	case "ldrb":
		return ext == "uxtb"
	case "ldrh":
		return ext == "uxth"
	case "ldrsb":
		return ext == "sxtb"
	case "ldrsh":
		return ext == "sxth"
	}
	return false
}

// armFoldMemcpyBlocks groups a four-word copy sequence produced by
// armFoldAddrBases into a single LDMIA/STMIA pair.  It is used only for the
// libc memcpy/memmove functions: both have defined non-overlap contracts
// (memmove handles overlap by direction), so reading all four words before
// storing them is valid; moving the writes past the reads would not be safe
// for an arbitrary C loop that may alias.
func armFoldMemcpyBlocks(src string) string {
	lines := strings.Split(src, "\n")
	drop := map[int]bool{}
	changed := false
	for i := 0; i+7 < len(lines); i++ {
		if !strings.HasPrefix(lines[i], "\t") {
			continue
		}
		var srcReg, dstReg, tmp string
		desc := false
		ok := true
		for k := 0; k < 4; k++ {
			l1, l2 := lines[i+2*k], lines[i+2*k+1]
			if !strings.HasPrefix(l1, "\t") || !strings.HasPrefix(l2, "\t") ||
				strings.Contains(l1, "@") || strings.Contains(l2, "@") {
				ok = false
				break
			}
			m1 := armMemImmRe.FindStringSubmatch(armStripComment(strings.TrimSpace(l1)))
			m2 := armMemImmRe.FindStringSubmatch(armStripComment(strings.TrimSpace(l2)))
			if m1 == nil || m2 == nil || m1[1] != "ldr" || m2[1] != "str" {
				ok = false
				break
			}
			if m1[2] != m2[2] {
				ok = false
				break
			}
			if k == 0 {
				tmp, srcReg, dstReg = m1[2], m1[3], m2[3]
			} else if m1[2] != tmp || m1[3] != srcReg || m2[3] != dstReg {
				ok = false
				break
			}
			o1, o2 := 0, 0
			if m1[4] != "" {
				o1, _ = strconv.Atoi(m1[4])
			}
			if m2[4] != "" {
				o2, _ = strconv.Atoi(m2[4])
			}
			if k == 0 {
				desc = o1 == 12
			}
			want := k * 4
			if desc {
				want = 12 - k*4
			}
			if o1 != want || o2 != want {
				ok = false
				break
			}
		}
		if !ok {
			continue
		}
		// Keep the four value registers distinct from both bases and in the
		// low set so the encoding is compact and unambiguous.
		if srcReg == dstReg || srcReg == "sp" || dstReg == "sp" {
			continue
		}
		usesLow := false
		for _, r := range []string{"r0", "r1", "r2", "r3"} {
			if r == srcReg || r == dstReg {
				usesLow = true
			}
		}
		if usesLow {
			continue
		}
		useWB := false
		if !desc && i+9 < len(lines) && strings.HasPrefix(lines[i+8], "\t") &&
			strings.HasPrefix(lines[i+9], "\t") &&
			!strings.Contains(lines[i+8], "@") && !strings.Contains(lines[i+9], "@") {
			a0 := armAluImmRe.FindStringSubmatch(armStripComment(strings.TrimSpace(lines[i+8])))
			a1 := armAluImmRe.FindStringSubmatch(armStripComment(strings.TrimSpace(lines[i+9])))
			isAdd16 := func(a []string, reg string) bool {
				return a != nil && a[1] == "adds" && a[2] == reg && a[3] == reg && a[4] == "16"
			}
			if (isAdd16(a0, srcReg) && isAdd16(a1, dstReg)) ||
				(isAdd16(a0, dstReg) && isAdd16(a1, srcReg)) {
				// The consumed adds set flags; only drop them when no
				// conditional branch can observe those flags before the next
				// flag-setting instruction / block boundary.
				useWB = true
				for k := i + 10; k < len(lines); k++ {
					lk := lines[k]
					if !strings.HasPrefix(lk, "\t") {
						break
					}
					bk := armStripComment(strings.TrimSpace(lk))
					if bk == "" {
						break
					}
					fk := strings.Fields(bk)
					if len(fk) == 0 {
						break
					}
					if armSetsFlags(bk) {
						break
					}
					opk := fk[0]
					if armCondMnemonics[opk] || opk == "cbz" || opk == "cbnz" {
						useWB = false
						break
					}
					if opk == "b" || opk == "bx" || opk == "bl" || opk == "blx" || opk == "pop" {
						break
					}
				}
			}
		}
		after := lines[i+8:]
		if useWB {
			after = lines[i+10:]
		}
		live := false
		for _, r := range []string{"r0", "r1", "r2", "r3", tmp} {
			if armReadBeforeWrite(after, r) {
				live = true
				break
			}
		}
		if live {
			continue
		}
		if useWB {
			lines[i] = "\tldmia " + srcReg + "!, {r0, r1, r2, r3}"
			lines[i+1] = "\tstmia " + dstReg + "!, {r0, r1, r2, r3}"
			for k := 2; k < 10; k++ {
				drop[i+k] = true
			}
		} else {
			lines[i] = "\tldmia " + srcReg + ", {r0, r1, r2, r3}"
			lines[i+1] = "\tstmia " + dstReg + ", {r0, r1, r2, r3}"
			for k := 2; k < 8; k++ {
				drop[i+k] = true
			}
		}
		changed = true
	}
	if !changed {
		return src
	}
	out := make([]string, 0, len(lines))
	for i, line := range lines {
		if drop[i] {
			continue
		}
		out = append(out, line)
	}
	return strings.Join(out, "\n")
}

var armWordSp = regexp.MustCompile(`^(str|ldr) (r(?:[0-9]|1[0-2])), \[sp(?:, #(-?[0-9]+))?\]$`)

var armSizeSp = regexp.MustCompile(`^((?:ldrb|ldrh|ldrsb|ldrsh)) (r(?:[0-9]|1[0-2])), \[sp(?:, #(-?[0-9]+))?\]$`)

var armMovsImmRe = regexp.MustCompile(`^movs (r(?:[0-9]|1[0-2])), #(-?[0-9]+)$`)
var armMovsRegRe = regexp.MustCompile(`^movs (r(?:[0-9]|1[0-2])), (r(?:[0-9]|1[0-2]))$`)
var armAluImm2Re = regexp.MustCompile(`^(adds|subs) (r(?:[0-9]|1[0-2])), #(-?[0-9]+)$`)
var armMemDestRe = regexp.MustCompile(`^(ldr|ldrb|ldrh|ldrsb|ldrsh) (r(?:[0-9]|1[0-2])), (.+)$`)
var armAddrAddRe = regexp.MustCompile(`^adds (r(?:[0-9]|1[0-2])), (sp|r(?:[0-9]|1[0-2])), #([0-9]+)$`)
var armMemImmRe = regexp.MustCompile(`^(ldr|ldrb|ldrh|ldrsb|ldrsh|str|strb|strh) (r(?:[0-9]|1[0-2])), \[(sp|r(?:[0-9]|1[0-2]))(?:, #(-?[0-9]+))?\]$`)
var armMovwRe = regexp.MustCompile(`^movw (r(?:[0-9]|1[0-2])), #(-?[0-9]+)$`)
var armMovtRe = regexp.MustCompile(`^movt (r(?:[0-9]|1[0-2])), #(-?[0-9]+)$`)
var armMovRe = regexp.MustCompile(`^mov (r(?:[0-9]|1[0-2])), (r(?:[0-9]|1[0-2]))$`)
var armAlu3Re = regexp.MustCompile(`^(adds|subs) (r(?:[0-9]|1[0-2])), (r(?:[0-9]|1[0-2])), (r(?:[0-9]|1[0-2]))(, (?:lsl|lsr|asr) #[0-9]+)?$`)
var armAluImmRe = regexp.MustCompile(`^(adds|subs) (r(?:[0-9]|1[0-2])), (r(?:[0-9]|1[0-2])), #(-?\d+)$`)
var armCmpRe = regexp.MustCompile(`^cmp (r(?:[0-9]|1[0-2])), (#-?[0-9]+|r(?:[0-9]|1[0-2]))$`)
var armStrOpRe = regexp.MustCompile(`^(str|strb|strh) (r(?:[0-9]|1[0-2])), (.+)$`)
var armMemBaseRe = regexp.MustCompile(`^(ldr|ldrb|ldrh|ldrsb|ldrsh|str|strb|strh) (r(?:[0-9]|1[0-2])), \[(r(?:[0-9]|1[0-2]))(, #-?[0-9]+)?\]$`)
var armUnaryRe = regexp.MustCompile(`^(sxtb|sxth|uxtb|uxth|mvn|mvns) (r(?:[0-9]|1[0-2])), (r(?:[0-9]|1[0-2]))$`)
var armMlsRe = regexp.MustCompile(`^mls (r(?:[0-9]|1[0-2])), (r(?:[0-9]|1[0-2])), (r(?:[0-9]|1[0-2])), (r(?:[0-9]|1[0-2]))$`)
var armMul3Re = regexp.MustCompile(`^mul (r(?:[0-9]|1[0-2])), (r(?:[0-9]|1[0-2])), (r(?:[0-9]|1[0-2]))$`)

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

// armAddSpAny matches a frame-slot address materialised into a scratch register
// (r4 is handled separately by armAddR4).  Such an address escapes the
// straight-line view of the function: whoever receives it may read the slot.
var armAddSpAny = regexp.MustCompile(`^add (r(?:[0-3]|1[0-2])), sp, #(-?[0-9]+)$`)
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
				"uxtb", "uxth", "sxtb", "sxth", "ldr.w", "ldrpc":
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
		if armCondMnemonics[f[0]] {
			target := ""
			if len(f) > 1 {
				target = f[1]
			}
			// Narrow Thumb synthetic branch: b<inv> skip; jump target; skip:.
			// Its fall-through continuation is after the skip label.  A normal
			// direct conditional branch simply falls through to the next line.
			if len(lines) > i+2 && strings.HasPrefix(lines[i+1], "\t") {
				nb := strings.TrimSpace(lines[i+1])
				if strings.HasPrefix(nb, "b ") && strings.TrimSpace(lines[i+2]) == target+":" {
					i += 2
					continue
				}
				if strings.HasPrefix(nb, "ldr r3, .Lbr") {
					found := -1
					for j := i + 1; j < i+8 && j < len(lines); j++ {
						if strings.TrimSpace(lines[j]) == target+":" {
							found = j
							break
						}
					}
					if found >= 0 {
						i = found
						continue
					}
				}
			}
			continue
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
			s := strings.TrimSpace(line)
			if strings.HasPrefix(s, ".Lret_") {
				return true
			}
			// Other labels do not carry volatile registers by themselves;
			// keep scanning for an explicit jump to the epilogue or a read.
			continue
		}
		body := armStripComment(strings.TrimSpace(line))
		if body == "" {
			continue
		}
		f := strings.Fields(body)
		if len(f) == 0 {
			continue
		}
		// The register is live if a branch can reach the function epilogue.
		if len(f) == 2 && (f[0] == "b" || armCondMnemonics[f[0]]) &&
			strings.HasPrefix(f[1], ".Lret_") {
			return true
		}
		if f[0] == "b" || f[0] == "bx" || f[0] == "pop" {
			return false
		}
		if f[0] == "bl" || f[0] == "blx" {
			// Calls clobber r0-r3; the old return value is gone.
			return false
		}
		if armReadsReg(body, reg) {
			return true
		}
		// If the register is overwritten before being read again, the old
		// return value is dead.
		if armWrites(body) == reg {
			return false
		}
	}
	return false
}

func armFoldMoves(src string, wide bool) string {
	return armFoldMovesRet(src, wide, false)
}

// armFoldCopyIntoALU folds a scratch copy directly into a following
// two-operand ALU instruction on Thumb-2, whose three-operand forms can name
// the original source:
//
//	mov r0, r1 ; adds r0, r0, #1  ->  adds r0, r1, #1
//	mov r0, r1 ; lsls r0, r2      ->  lsls r0, r1, r2
//	mov r0, r1 ; uxtb r0, r0      ->  uxtb r0, r1
func armFoldCopyIntoALU(rd, rs, next string, wide bool) (string, bool) {
	if m := armUnaryRe.FindStringSubmatch(next); m != nil && m[2] == rd && m[3] == rd {
		dst := rd
		if !wide && !armLow(dst) {
			return "", false
		}
		return "\t" + m[1] + " " + dst + ", " + rs, true
	}
	if !wide {
		return "", false
	}
	f := strings.FieldsFunc(next, func(r rune) bool {
		return r == ' ' || r == '\t' || r == ','
	})
	if len(f) < 3 {
		return "", false
	}
	op := f[0]
	if f[1] != rd {
		return "", false
	}
	switch op {
	case "adds", "subs":
		if len(f) == 3 {
			// adds rd, #imm / adds rd, rm
			if strings.HasPrefix(f[2], "#") {
				v, err := strconv.Atoi(strings.TrimPrefix(f[2], "#"))
				if err != nil || v < 0 || !armModImmOK(uint32(v)) {
					return "", false
				}
				return "\t" + op + " " + rd + ", " + rs + ", #" + strconv.Itoa(v), true
			}
			if !armRegRe.MatchString(f[2]) {
				return "", false
			}
			return "\t" + op + " " + rd + ", " + rs + ", " + f[2], true
		}
		if len(f) == 4 && f[2] == rd {
			if strings.HasPrefix(f[3], "#") {
				v, err := strconv.Atoi(strings.TrimPrefix(f[3], "#"))
				if err != nil || v < 0 || !armModImmOK(uint32(v)) {
					return "", false
				}
				return "\t" + op + " " + rd + ", " + rs + ", #" + strconv.Itoa(v), true
			}
			if !armRegRe.MatchString(f[3]) {
				return "", false
			}
			return "\t" + op + " " + rd + ", " + rs + ", " + f[3], true
		}
	case "lsls", "lsrs", "asrs":
		if len(f) == 3 {
			// Variable shift: lsls rd, rm reads rd as the value.
			if !armRegRe.MatchString(f[2]) {
				return "", false
			}
			return "\t" + op + " " + rd + ", " + rs + ", " + f[2], true
		}
		if len(f) == 4 && f[2] == rd && strings.HasPrefix(f[3], "#") {
			v, err := strconv.Atoi(strings.TrimPrefix(f[3], "#"))
			if err != nil || v < 0 || v > 31 {
				return "", false
			}
			return "\t" + op + " " + rd + ", " + rs + ", #" + strconv.Itoa(v), true
		}
	}
	return "", false
}

// armSubstCopyInALU drops a scratch copy when the following three-operand
// add/sub only reads the copy destination as an operand:
//
//	mov r1, r0 ; adds r0, r12, r1  ->  adds r0, r12, r0
func armSubstCopyInALU(rd, rs, next string, wide bool) (string, bool) {
	if !wide {
		return "", false
	}
	m := armAlu3Re.FindStringSubmatch(next)
	if m == nil {
		return "", false
	}
	op, dst, rn, rm, shift := m[1], m[2], m[3], m[4], m[5]
	changed := false
	if rn == rd {
		rn = rs
		changed = true
	}
	if rm == rd {
		rm = rs
		changed = true
	}
	if !changed {
		return "", false
	}
	// A three-operand encoding can still require Thumb-2 (already wide), and
	// all operands are general registers here.
	return "\t" + op + " " + dst + ", " + rn + ", " + rm + shift, true
}

func armFoldMovesRet(src string, wide bool, keepRet bool) string {
	lines := strings.Split(src, "\n")
	out := make([]string, 0, len(lines))
	for i := 0; i < len(lines); i++ {
		line := lines[i]
		body := armStripComment(strings.TrimSpace(line))
		if strings.HasPrefix(line, "\t") {
			// movs rV, rH ; subs/adds rV, #imm ; mov rH, rV  ->
			// subs/adds rH, rH, #imm.  The emitter uses the three-line form
			// to update a pointer or counter in place; folding it removes two
			// copies from pointer decrement loops (memmove/memcpy tails).
			if wide && i+2 < len(lines) && strings.HasPrefix(lines[i+1], "\t") &&
				strings.HasPrefix(lines[i+2], "\t") {
				if mv := armMovsRegRe.FindStringSubmatch(body); mv != nil && mv[1] != mv[2] {
					vreg, hreg := mv[1], mv[2]
					b1 := armStripComment(strings.TrimSpace(lines[i+1]))
					b2 := armStripComment(strings.TrimSpace(lines[i+2]))
					a1 := armAluImm2Re.FindStringSubmatch(b1)
					m2 := armMovRe.FindStringSubmatch(b2)
					if armVolatile(vreg) && a1 != nil && a1[2] == vreg &&
						m2 != nil && m2[1] == hreg && m2[2] == vreg &&
						!armReadBeforeWrite(lines[i+3:], vreg) &&
						(!keepRet || !armReturnValueLive(lines[i+3:], vreg)) {
						out = append(out, "\t"+a1[1]+" "+hreg+", "+hreg+", #"+a1[3])
						i += 2
						continue
					}
				}
			}
			// mul rT, rA, rB ; adds rD, rAcc, rT  ->  mla rD, rA, rB, rAcc
			if wide && i+1 < len(lines) && strings.HasPrefix(lines[i+1], "\t") {
				if mm := armMul3Re.FindStringSubmatch(body); mm != nil {
					nb := armStripComment(strings.TrimSpace(lines[i+1]))
					if ma := armAlu3Re.FindStringSubmatch(nb); ma != nil && ma[1] == "adds" && ma[5] == "" {
						treg, a, b := mm[1], mm[2], mm[3]
						dst, an, bn := ma[2], ma[3], ma[4]
						acc := ""
						if an == treg {
							acc = bn
						} else if bn == treg {
							acc = an
						}
						flagsSafe := true
						if i+2 < len(lines) && strings.HasPrefix(lines[i+2], "\t") {
							nb2 := strings.TrimSpace(lines[i+2])
							if f2 := strings.Fields(nb2); len(f2) > 0 && armCondMnemonics[f2[0]] {
								flagsSafe = false
							}
						}
						if acc != "" && dst != a && dst != b && flagsSafe &&
							(dst == treg || (!armReadBeforeWrite(lines[i+2:], treg) &&
								(!keepRet || !armReturnValueLive(lines[i+2:], treg)))) {
							finalDst := dst
							consume := 1
							if i+2 < len(lines) && strings.HasPrefix(lines[i+2], "\t") {
								nb2 := armStripComment(strings.TrimSpace(lines[i+2]))
								if mv := armMovRe.FindStringSubmatch(nb2); mv != nil &&
									mv[2] == dst && mv[1] != dst && mv[1] != a && mv[1] != b &&
									!armReadBeforeWrite(lines[i+3:], dst) &&
									(!keepRet || !armReturnValueLive(lines[i+3:], dst)) {
									finalDst = mv[1]
									consume = 2
								}
							}
							out = append(out, "\tmla "+finalDst+", "+a+", "+b+", "+acc)
							i += consume
							continue
						}
					}
				}
			}
			// Fold a constant base+offset address computation into the
			// immediately following memory access:
			//   adds r2, r7, #4 ; str r8, [r2]  ->  str r8, [r7, #4]
			if wide && i+1 < len(lines) && strings.HasPrefix(lines[i+1], "\t") {
				if m := armAddrAddRe.FindStringSubmatch(body); m != nil {
					xreg, base := m[1], m[2]
					imm, _ := strconv.Atoi(m[3])
					nb := armStripComment(strings.TrimSpace(lines[i+1]))
					if mm := armMemImmRe.FindStringSubmatch(nb); mm != nil && mm[3] == xreg &&
						xreg != base && armVolatile(xreg) {
						off := 0
						if mm[4] != "" {
							off, _ = strconv.Atoi(mm[4])
						}
						total := imm + off
						op, val := mm[1], mm[2]
						isLoad := strings.HasPrefix(op, "ldr")
						if total >= 0 && total <= 4095 {
							ok := true
							if isLoad && val == xreg {
								// The load overwrites the address register.
							} else {
								if !isLoad && val == xreg {
									ok = false
								}
								if ok && (armReadBeforeWrite(lines[i+2:], xreg) ||
									(keepRet && armReturnValueLive(lines[i+2:], xreg))) {
									ok = false
								}
							}
							if ok {
								nl := "\t" + op + " " + val + ", [" + base + ", #" + strconv.Itoa(total) + "]"
								if j := strings.IndexByte(lines[i+1], '@'); j >= 0 {
									nl += " " + strings.TrimSpace(lines[i+1][j:])
								}
								out = append(out, nl)
								i++
								continue
							}
						}
					}
				}
			}
			// Load into a scratch followed by a redundant width extension:
			//   ldrb r0, [r8] ; uxtb r6, r0  ->  ldrb r6, [r8]
			// (ldrb/ldrh/ldrsb/ldrsh already extend to 32 bits).
			if m := armMemDestRe.FindStringSubmatch(body); m != nil && i+1 < len(lines) &&
				strings.HasPrefix(lines[i+1], "\t") && !strings.Contains(line, "@") {
				nb := armStripComment(strings.TrimSpace(lines[i+1]))
				if u := armUnaryRe.FindStringSubmatch(nb); u != nil && u[3] == m[2] &&
					armRedundantLoadExtend(m[1], u[1]) {
					if u[2] == m[2] {
						out = append(out, line)
						i++
						continue
					}
					if armVolatile(m[2]) && !armHasReg(m[3], u[2]) &&
						!armReadBeforeWrite(lines[i+2:], m[2]) &&
						(!keepRet || !armReturnValueLive(lines[i+2:], m[2])) {
						nl := "\t" + m[1] + " " + u[2] + ", " + m[3]
						if j := strings.IndexByte(lines[i+1], '@'); j >= 0 {
							nl += " " + strings.TrimSpace(lines[i+1][j:])
						}
						out = append(out, nl)
						i++
						continue
					}
				}
			}
			// Load into a scratch followed by a home copy: load directly into
			// the home register.
			if m := armMemDestRe.FindStringSubmatch(body); m != nil && armVolatile(m[2]) && i+1 < len(lines) &&
				strings.HasPrefix(lines[i+1], "\t") {
				nb := armStripComment(strings.TrimSpace(lines[i+1]))
				if mv := armMovRe.FindStringSubmatch(nb); mv != nil && mv[2] == m[2] && mv[1] != m[2] &&
					(wide || armLow(mv[1])) && !armReadBeforeWrite(lines[i+2:], m[2]) &&
					(!keepRet || !armReturnValueLive(lines[i+2:], m[2])) {
					nl := "\t" + m[1] + " " + mv[1] + ", " + m[3]
					if j := strings.IndexByte(line, '@'); j >= 0 {
						nl += " " + strings.TrimSpace(line[j:])
					}
					out = append(out, nl)
					i++
					continue
				}
			}
			// movw/movt into a scratch followed by a home copy: build the
			// constant directly in the home register.
			if mw := armMovwRe.FindStringSubmatch(body); mw != nil && i+2 < len(lines) &&
				strings.HasPrefix(lines[i+1], "\t") && strings.HasPrefix(lines[i+2], "\t") {
				b1 := armStripComment(strings.TrimSpace(lines[i+1]))
				b2 := armStripComment(strings.TrimSpace(lines[i+2]))
				mt := armMovtRe.FindStringSubmatch(b1)
				mv := armMovRe.FindStringSubmatch(b2)
				if mt != nil && mv != nil && mt[1] == mw[1] && mv[2] == mw[1] && mv[1] != mw[1] &&
					armVolatile(mw[1]) && !armReadBeforeWrite(lines[i+3:], mw[1]) &&
					(!keepRet || !armReturnValueLive(lines[i+3:], mw[1])) &&
					(wide || armLow(mv[1])) {
					nl := "\tmovw " + mv[1] + ", #" + mw[2]
					if j := strings.IndexByte(lines[i], '@'); j >= 0 {
						nl += " " + strings.TrimSpace(lines[i][j:])
					}
					out = append(out, nl, "\tmovt "+mv[1]+", #"+mt[2])
					i += 2
					continue
				}
			}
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
				if i+1 < len(lines) && strings.HasPrefix(lines[i+1], "\t") {
					nb := armStripComment(strings.TrimSpace(lines[i+1]))
					if nl, ok := armFoldCopyIntoALU(rd, rs, nb, wide); ok {
						if j := strings.IndexByte(lines[i+1], '@'); j >= 0 {
							nl += " " + strings.TrimSpace(lines[i+1][j:])
						}
						out = append(out, nl)
						i++
						continue
					}
					if armVolatile(rd) {
						if nl, ok := armSubstCopyInALU(rd, rs, nb, wide); ok &&
							!armReadBeforeWrite(lines[i+2:], rd) &&
							(!keepRet || !armReturnValueLive(lines[i+2:], rd)) {
							if j := strings.IndexByte(lines[i+1], '@'); j >= 0 {
								nl += " " + strings.TrimSpace(lines[i+1][j:])
							}
							out = append(out, nl)
							i++
							continue
						}
					}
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

	if mw := armMovwRe.FindStringSubmatch(body); mw != nil {
		cm := armMovRe.FindStringSubmatch(movBody)
		if cm == nil || cm[2] != mw[1] || cm[1] == mw[1] {
			return "", false
		}
		rd, dst := mw[1], cm[1]
		if !armVolatile(rd) || armReadBeforeWrite(after, rd) ||
			(keepRet && armReturnValueLive(after, rd)) || (!wide && !armLow(dst)) {
			return "", false
		}
		return "\tmovw " + dst + ", #" + mw[2], true
	}
	if mi := armMovsImmRe.FindStringSubmatch(body); mi != nil {
		cm := armMovRe.FindStringSubmatch(movBody)
		if cm == nil || cm[2] != mi[1] || cm[1] == mi[1] {
			return "", false
		}
		rd, dst := mi[1], cm[1]
		imm, err := strconv.Atoi(mi[2])
		if err != nil || imm < 0 || imm > 255 || !armVolatile(rd) ||
			armReadBeforeWrite(after, rd) || (keepRet && armReturnValueLive(after, rd)) {
			return "", false
		}
		if armLow(dst) {
			return "\tmovs " + dst + ", #" + strconv.Itoa(imm), true
		}
		if wide {
			return "\tmovw " + dst + ", #" + strconv.Itoa(imm), true
		}
		return "", false
	}
	if mu := armUnaryRe.FindStringSubmatch(body); mu != nil {
		cm := armMovRe.FindStringSubmatch(movBody)
		if cm == nil || cm[2] != mu[2] || cm[1] == mu[2] {
			return "", false
		}
		rd, dst := mu[2], cm[1]
		if !armVolatile(rd) || armReadBeforeWrite(after, rd) ||
			(keepRet && armReturnValueLive(after, rd)) || (!wide && !armLow(dst)) {
			return "", false
		}
		return "\t" + mu[1] + " " + dst + ", " + mu[3], true
	}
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
var armLabelRefRe = regexp.MustCompile(`\.L[A-Za-z0-9_.$]+`)

func armSlotForward(src string) string {
	return armSlotForwardMode(src, false)
}

func armSlotForwardMode(src string, size bool) string {
	lines := strings.Split(src, "\n")
	targets := map[string]bool{}
	for _, l := range lines {
		s := armStripComment(strings.TrimSpace(l))
		if s == "" || strings.HasSuffix(s, ":") {
			continue
		}
		for _, m := range armLabelRefRe.FindAllString(s, -1) {
			targets[m] = true
		}
	}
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
			if size {
				if name, ok := armBlockName(strings.TrimSpace(line)); ok && !targets[name] {
					out = append(out, line)
					continue
				}
			}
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
		// A slot address escaping into a scratch register means someone else may
		// read that slot; the dead-store sweep below must not rely on this
		// function's own loads alone.  Without this the store-side sp fold lost
		// the escape (the fold eats the `add`, and the pointer passed to the
		// callee is the only reader), which is round 74's `crcfinal` 0xcc42.
		if m := armAddSpAny.FindStringSubmatch(body); m != nil {
			if off, _ := strconv.Atoi(m[2]); off >= 0 {
				used[off] = true
			}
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
		// Same escape rule as armAddSpAny, for the r4-addressed frame window: a
		// line that mentions r4 but is not one of the tracked accesses above is
		// passing the address on, so every slot in that window may be read.
		// Re-basing r4 (`adds r4, #4`) stays inside the window and is not an
		// escape.
		if r4Off >= 0 && armHasReg(body, "r4") && !strings.HasPrefix(body, "adds r4,") && !strings.HasPrefix(body, "add r4,") {
			used[r4Off] = true
		}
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

// armCbzBranches turns cmp rX, #0 followed by an adjacent conditional branch
// into the 16-bit CBZ/CBNZ form when the forward target is close enough.
// Only safe after all loop-motion passes: unrolling would otherwise move the
// target out of CBZ's reach.
func armCbzBranches(src string) string {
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
		if strings.HasPrefix(line, "\t") {
			body := armStripComment(strings.TrimSpace(line))
			f := strings.Fields(body)
			// cmp rX, #0; beq/bne target -> cbz/cbnz rX, target for a nearby
			// forward target (Thumb-2 has a 16-bit compare-and-branch).
			if len(f) == 3 && f[0] == "cmp" && f[2] == "#0" && i+1 < len(lines) &&
				strings.HasPrefix(lines[i+1], "\t") {
				reg := strings.TrimSuffix(f[1], ",")
				nf := strings.Fields(strings.TrimSpace(lines[i+1]))
				if armLow(reg) && len(nf) == 2 && (nf[0] == "beq" || nf[0] == "bne") {
					if pos, ok := labelPos[nf[1]]; ok && pos > i+1 && pos-i <= 25 {
						bytes, insns, good := 0, 0, true
						for j := i + 1; j < pos; j++ {
							l := lines[j]
							t := strings.TrimSpace(l)
							if t == "" || (strings.HasSuffix(t, ":") && !strings.HasPrefix(l, "\t")) {
								continue
							}
							if !strings.HasPrefix(l, "\t") {
								good = false
								break
							}
							b := armStripComment(t)
							if strings.HasPrefix(b, ".") || strings.Contains(b, "=") {
								good = false
								break
							}
							bytes += 4
							insns++
						}
						if good && insns >= 2 && bytes <= 100 {
							mn := "cbz"
							if nf[0] == "bne" {
								mn = "cbnz"
							}
							out = append(out, "\t"+mn+" "+reg+", "+nf[1])
							i++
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
