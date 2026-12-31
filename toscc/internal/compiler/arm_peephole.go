package compiler

import (
	"fmt"
	"regexp"
	"strings"
)

var armSpillMemRe = regexp.MustCompile(`^\t(ldr|str)\s+(r\d+),\s+\[sp,\s*#(\d+)\]$`)

func armRegWrittenBy(line string) []string {
	s := strings.TrimSpace(line)
	f := strings.Fields(s)
	if len(f) == 0 {
		return nil
	}
	op := f[0]
	switch op {
	case "str", "strb", "strh", "cmp", "cmn", "tst", "teq", "push", "pop",
		"bx", "bl", "blx", "b", "beq", "bne", "bge", "blt", "bgt", "ble",
		"bhi", "bls", "bhs", "blo", "bmi", "bpl", "bvs", "bvc":
		return nil
	}
	if strings.HasPrefix(op, "it") || (len(op) > 4 && strings.HasPrefix(op, "mov") &&
		op != "movs" && op != "movw" && op != "movt" && op != "mov.w") {
		return nil
	}
	writesFirst := map[string]bool{
		"mov": true, "movs": true, "movw": true, "movt": true, "mov.w": true,
		"mvn": true, "mvns": true, "add": true, "adds": true, "addw": true,
		"sub": true, "subs": true, "subw": true, "and": true, "ands": true,
		"and.w": true, "orr": true, "orrs": true, "orr.w": true, "eor": true,
		"eors": true, "eor.w": true, "bic": true, "bics": true, "lsl": true,
		"lsls": true, "lsr": true, "lsrs": true, "asr": true, "asrs": true,
		"mul": true, "muls": true, "mla": true, "mls": true, "sdiv": true,
		"udiv": true, "rsb": true, "rsbs": true, "neg": true, "negs": true,
		"uxtb": true, "uxth": true, "sxtb": true, "sxth": true, "ubfx": true,
		"sbfx": true, "clz": true, "ldr": true, "ldrb": true, "ldrh": true,
		"ldrsb": true, "ldrsh": true, "ldr.w": true,
	}
	if !writesFirst[op] {
		return nil
	}
	reg := strings.TrimSuffix(f[1], ",")
	return []string{reg}
}

func armIsStackSegmentBoundary(line string) bool {
	if !strings.HasPrefix(line, "\t") {
		return true
	}
	s := strings.TrimSpace(line)
	if s == "" || strings.HasPrefix(s, ".") || strings.HasPrefix(s, "#") || strings.HasPrefix(s, "@") {
		return true
	}
	f := strings.Fields(s)
	op := f[0]
	if strings.HasPrefix(op, "it") {
		return true
	}
	if op == "push" || op == "pop" || op == "bl" || op == "blx" || op == "bx" {
		return true
	}
	if strings.HasPrefix(op, "b") {
		// Any branch mnemonic (including conditional branches and b.w).
		return true
	}
	if len(op) > 4 && strings.HasPrefix(op, "mov") && op != "movs" && op != "movw" && op != "movt" && op != "mov.w" {
		return true
	}
	// If the write classifier does not recognize the mnemonic, end the segment
	// so an unknown register clobber cannot invalidate the cache.
	if strings.HasPrefix(op, "ldr") || strings.HasPrefix(op, "str") {
		return false
	}
	if op == "cmp" || op == "cmn" || op == "tst" || op == "teq" {
		return false
	}
	if len(f) >= 2 && armRegWrittenBy(line) == nil {
		return true
	}
	return false
}

// peepholeARMStackSpills performs a local cache of spill-slot loads/stores in
// straight-line blocks: repeated loads of an unchanged spill slot are forwarded
// from a register, and a store overwritten later in the same block after all
// intervening loads were forwarded is removed.
func peepholeARMStackSpills(body string, spillBase, numSpills int, thumb1 bool) string {
	if numSpills <= 0 {
		return body
	}
	spillEnd := spillBase + 4*numSpills
	inSpill := func(off int) bool {
		return off >= spillBase && off < spillEnd && (off-spillBase)%4 == 0
	}
	lines := strings.Split(body, "\n")
	var out []string
	segStart := 0
	flush := func(end int) {
		if end > segStart {
			out = append(out, optimizeSpillSegment(lines[segStart:end], inSpill, thumb1)...)
		}
	}
	for i := 0; i < len(lines); i++ {
		if armIsStackSegmentBoundary(lines[i]) {
			flush(i)
			out = append(out, lines[i])
			segStart = i + 1
		}
	}
	flush(len(lines))
	return strings.Join(out, "\n")
}

func optimizeSpillSegment(seg []string, inSpill func(int) bool, thumb1 bool) []string {
	type slotState struct {
		reg  string
		line int
	}
	cache := map[int]string{}
	pending := map[int]int{}
	needed := map[int]bool{}
	removed := map[int]bool{}
	replaced := map[int]string{}
	calleeSaved := func(r string) bool {
		switch r {
		case "r4", "r5", "r6", "r7", "r8", "r9", "r10", "r11":
			return true
		}
		return false
	}
	invalidateReg := func(reg string) {
		for off, r := range cache {
			if r == reg {
				delete(cache, off)
			}
		}
	}
	for i, line := range seg {
		if len(line) == 0 || line[0] != '\t' {
			continue
		}
		m := armSpillMemRe.FindStringSubmatch(line)
		if m != nil {
			op, reg := m[1], m[2]
			off := 0
			fmt.Sscanf(m[3], "%d", &off)
			if inSpill(off) {
				if op == "str" {
					if prev, ok := pending[off]; ok && !needed[prev] {
						removed[prev] = true
					}
					pending[off] = i
					cache[off] = reg
					continue
				}
				// ldr
				if creg, ok := cache[off]; ok {
					if creg == reg {
						removed[i] = true
					} else {
						replaced[i] = fmt.Sprintf("\tmov %s, %s", reg, creg)
						invalidateReg(reg)
						if calleeSaved(creg) && !calleeSaved(reg) {
							cache[off] = creg
						} else {
							cache[off] = reg
						}
					}
					continue
				}
				if prev, ok := pending[off]; ok {
					needed[prev] = true
				}
				invalidateReg(reg)
				cache[off] = reg
				continue
			}
		}
		// Non-spill instruction: invalidate registers it writes.
		for _, r := range armRegWrittenBy(line) {
			invalidateReg(r)
		}
	}
	// Any latest store may be live-out of this straight-line block.
	for _, idx := range pending {
		needed[idx] = true
	}
	// Stores that were never needed and are not the latest store for their slot
	// can be dropped. Overwritten intermediate stores were marked removed when a
	// newer store arrived; the tracking above only leaves latest pending stores.
	var res []string
	for i, line := range seg {
		if removed[i] {
			continue
		}
		if rep, ok := replaced[i]; ok {
			res = append(res, rep)
		} else {
			res = append(res, line)
		}
	}
	return res
}

// peepholeARMThumb2CBZ rewrites an adjacent CMP reg,#0 + BEQ/BNE into a
// 16-bit CBZ/CBNZ when the destination is a low register and the forward
// branch target is provably in range. Positions use conservative upper-bound
// instruction sizes (4 bytes) so an in-range estimate is always safe.
func peepholeARMThumb2CBZ(code string) string {
	lines := strings.Split(code, "\n")
	n := len(lines)
	if n == 0 {
		return code
	}
	posAt := make([]int, n)
	labelName := make([]string, n)
	labelPos := map[string]int{}
	ltorg := make([]bool, n)
	pos := 0
	for i, line := range lines {
		posAt[i] = pos
		labelName[i] = ""
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		if !strings.HasPrefix(line, "\t") && strings.HasSuffix(trimmed, ":") {
			name := strings.TrimSuffix(trimmed, ":")
			labelName[i] = name
			labelPos[name] = pos
			continue
		}
		if strings.HasPrefix(trimmed, ".ltorg") {
			ltorg[i] = true
			continue
		}
		if strings.HasPrefix(trimmed, ".") {
			f := strings.Fields(trimmed)
			cnt := len(f) - 1
			if cnt < 1 {
				cnt = 1
			}
			switch f[0] {
			case ".word", ".long":
				pos += 4 * cnt
			case ".short":
				pos += 2 * cnt
			case ".byte":
				pos += cnt
			case ".p2align", ".balign", ".align":
				pos += 4
			}
			continue
		}
		// Any Thumb instruction is at most 4 bytes.
		pos += 4
	}
	ltCount := make([]int, n+1)
	for i := 0; i < n; i++ {
		ltCount[i+1] = ltCount[i]
		if ltorg[i] {
			ltCount[i+1]++
		}
	}
	itCooldown := 0
	for i := 0; i+1 < n; i++ {
		line := lines[i]
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, ".") || !strings.HasPrefix(line, "\t") {
			if labelName[i] != "" {
				// IT blocks never span labels.
				itCooldown = 0
			}
			continue
		}
		f := strings.Fields(trimmed)
		if len(f) == 0 {
			continue
		}
		if strings.HasPrefix(f[0], "it") {
			if len(f[0]) == 2 {
				itCooldown = 4
			}
			continue
		}
		if itCooldown > 0 {
			itCooldown--
			continue
		}
		if len(f) != 3 || f[0] != "cmp" || f[2] != "#0" {
			continue
		}
		reg := strings.TrimSuffix(f[1], ",")
		if len(reg) != 2 || reg[0] != 'r' || reg[1] < '0' || reg[1] > '7' {
			continue
		}
		bf := strings.Fields(strings.TrimSpace(lines[i+1]))
		if len(bf) != 2 || (bf[0] != "beq" && bf[0] != "bne") {
			continue
		}
		// The conditional branch must be a block terminator: only a label,
		// pool directive, or unconditional jump may follow it.
		safeAfter := false
		for j := i + 2; j < n; j++ {
			t := strings.TrimSpace(lines[j])
			if t == "" {
				continue
			}
			if strings.HasSuffix(t, ":") || strings.HasPrefix(t, ".ltorg") || strings.HasPrefix(t, ".size") {
				safeAfter = true
			} else if strings.HasPrefix(t, "b ") || t == "b" {
				safeAfter = true
			}
			break
		}
		if !safeAfter {
			continue
		}
		target := bf[1]
		if _, ok := labelPos[target]; !ok {
			continue
		}
		tline := -1
		for j := i + 2; j < n; j++ {
			if labelName[j] == target {
				tline = j
				break
			}
		}
		if tline < 0 || ltCount[tline+1]-ltCount[i] > 0 {
			continue
		}
		// Leave generous room for alignment/literal-pool growth between the
		// estimate and the assembler's final layout.
		d := posAt[tline] - (posAt[i] + 4)
		if d < 0 || d > 64 {
			continue
		}
		if bf[0] == "beq" {
			lines[i] = fmt.Sprintf("\tcbz %s, %s", reg, target)
		} else {
			lines[i] = fmt.Sprintf("\tcbnz %s, %s", reg, target)
		}
		lines[i+1] = ""
	}
	return strings.Join(lines, "\n")
}

// peepholeARMRedundantCmp drops a CMP reg,#0 immediately before a branch that
// only depends on the N/Z flags already produced by the preceding flag-setting
// instruction writing that same register. Signed overflow conditions are not
// safe because CMP #0 also clears V.
func peepholeARMRedundantCmp(code string) string {
	lines := strings.Split(code, "\n")
	var out []string
	out = make([]string, 0, len(lines))
	for i := 0; i < len(lines); i++ {
		if i+2 < len(lines) {
			a := strings.TrimSpace(lines[i])
			b := strings.TrimSpace(lines[i+1])
			c := strings.TrimSpace(lines[i+2])
			af := strings.Fields(a)
			bf := strings.Fields(b)
			cf := strings.Fields(c)
			if len(af) >= 2 && len(bf) == 3 && len(cf) == 2 &&
				bf[0] == "cmp" && bf[2] == "#0" &&
				strings.TrimSuffix(bf[1], ",") == strings.TrimSuffix(af[1], ",") {
				switch af[0] {
				case "adds", "subs", "ands", "orrs", "eors", "lsls", "lsrs",
					"asrs", "rsbs", "negs", "muls", "mvns", "movs":
					switch cf[0] {
					case "beq", "bne", "bmi", "bpl":
						// Keep the arithmetic flags; drop the compare.
						out = append(out, lines[i])
						i++ // skip cmp
						continue
					}
				}
			}
		}
		out = append(out, lines[i])
	}
	return strings.Join(out, "\n")
}

func armIsScratchReg(reg string, thumb1 bool) bool {
	if thumb1 {
		return reg == "r3" || reg == "r7"
	}
	return reg == "r2" || reg == "r3" || reg == "r12"
}

var armRegTokRe = regexp.MustCompile(`\br(?:[0-9]|1[0-2])\b`)

func armReplaceReg(s, from, to string) string {
	return armRegTokRe.ReplaceAllStringFunc(s, func(m string) string {
		if m == from {
			return to
		}
		return m
	})
}

func armCountReg(s, reg string) int {
	n := 0
	for _, m := range armRegTokRe.FindAllString(s, -1) {
		if m == reg {
			n++
		}
	}
	return n
}

func armLineWritesReg(line, reg string) bool {
	for _, w := range armRegWrittenBy(line) {
		if w == reg {
			return true
		}
	}
	return false
}

// peepholeARMMovForward folds a scratch-register copy produced by spill-cache
// forwarding into the immediately following instruction when the scratch is
// dead afterwards and the source is a low register (so no encoding grows).
func peepholeARMMovForward(code string, thumb1 bool) string {
	lines := strings.Split(code, "\n")
	var out []string
	for i := 0; i < len(lines); i++ {
		line := lines[i]
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(line, "\t") && strings.HasPrefix(trimmed, "mov ") && i+1 < len(lines) {
			f := strings.Fields(trimmed)
			if len(f) == 3 && f[0] == "mov" {
				dst := strings.TrimSuffix(f[1], ",")
				src := f[2]
				if armIsScratchReg(dst, thumb1) && isLowReg(src) && dst != src {
					nxt := lines[i+1]
					nt := strings.TrimSpace(nxt)
					if strings.HasPrefix(nxt, "\t") && nt != "" && !strings.HasPrefix(nt, ".") {
						nf := strings.Fields(nt)
						op := nf[0]
						skip := strings.HasPrefix(op, "b") || strings.HasPrefix(op, "it") ||
							op == "push" || op == "pop" || op == "bl" || op == "blx" || op == "bx"
						if !skip && armCountReg(nt, dst) > 0 && !armLineWritesReg(nxt, dst) {
							safe := true
							for j := i + 2; j < len(lines); j++ {
								lj := lines[j]
								tj := strings.TrimSpace(lj)
								if tj == "" {
									continue
								}
								if !strings.HasPrefix(lj, "\t") || strings.HasPrefix(tj, ".") {
									break
								}
								fj := strings.Fields(tj)
								opj := fj[0]
								cnt := armCountReg(tj, dst)
								wr := armLineWritesReg(lj, dst)
								if cnt > 0 {
									if wr && cnt == 1 {
										break
									}
									safe = false
									break
								}
								if wr {
									break
								}
								if strings.HasPrefix(opj, "it") {
									safe = false
									break
								}
								if strings.HasPrefix(opj, "b") || opj == "push" || opj == "pop" ||
									opj == "bl" || opj == "blx" || opj == "bx" {
									break
								}
							}
							if safe {
								out = append(out, armReplaceReg(nxt, dst, src))
								i++
								continue
							}
						}
					}
				}
			}
		}
		out = append(out, line)
	}
	return strings.Join(out, "\n")
}
