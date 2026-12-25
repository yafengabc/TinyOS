package native32

import "strings"

// armDropDeadAlu removes an ARM ALU instruction whose destination is
// overwritten before any read in the same straight-line block.  The emitter
// leaves dead address computations behind when a fused indexing or alloca path
// is optimised away; they are pure, do not set flags, and a later write to the
// same register kills them.  Labels, branches, calls and unknown instructions
// stop the scan.
func armDropDeadAlu(src string) string {
	lines := strings.Split(src, "\n")
	out := make([]string, 0, len(lines))
	for i, line := range lines {
		if !armDeadAluCandidate(line) {
			out = append(out, line)
			continue
		}
		body := armStripComment(strings.TrimSpace(line))
		dest := armWrites(body)
		if dest == "" || dest == "sp" || dest == "lr" || dest == "pc" || armReadsReg(body, dest) {
			out = append(out, line)
			continue
		}
		if armDeadAluKilled(lines, i+1, dest) {
			continue
		}
		out = append(out, line)
	}
	return strings.Join(out, "\n")
}

// armDeadAluKilled reports whether dest is written again before it is read.
func armDeadAluKilled(lines []string, start int, reg string) bool {
	for i := start; i < len(lines); i++ {
		line := lines[i]
		if line == "" {
			continue
		}
		if !strings.HasPrefix(line, "\t") {
			return false
		}
		body := armStripComment(strings.TrimSpace(line))
		if body == "" || strings.HasPrefix(body, ".") {
			continue
		}
		f := strings.Fields(body)
		if len(f) == 0 {
			continue
		}
		op := f[0]
		if op == "bl" || op == "blx" || op == "bx" || op == "b" || op == "pop" ||
			armCondMnemonics[op] || op == "cbz" || op == "cbnz" || op == "it" ||
			strings.HasPrefix(op, "it") {
			return false
		}
		// push/pop/ldm/stm carry register lists that armReadsReg does not
		// parse; conservatively keep the earlier value if the list names it.
		if op == "push" || strings.HasPrefix(op, "ldm") || strings.HasPrefix(op, "stm") {
			if armHasReg(body, reg) {
				return false
			}
			continue
		}
		// movt keeps the low half of its destination, so it reads the
		// destination register even though it is written.
		if op == "movt" && armWrites(body) == reg {
			return false
		}
		if armReadsReg(body, reg) {
			return false
		}
		if armWrites(body) == reg {
			return true
		}
		// A store can read its address/base or value operands via armReadsReg;
		// unrelated stores do not affect the destination register.
	}
	return false
}

func armDeadAluCandidate(line string) bool {
	if !strings.HasPrefix(line, "\t") {
		return false
	}
	body := armStripComment(strings.TrimSpace(line))
	if body == "" || strings.HasPrefix(body, ".") {
		return false
	}
	f := strings.Fields(body)
	if len(f) == 0 {
		return false
	}
	switch f[0] {
	case "add", "sub", "and", "orr", "eor", "mov", "mvn", "lsl", "lsr",
		"asr", "rsb", "mul", "mla", "mls", "movw", "movt", "uxtb", "uxth",
		"sxtb", "sxth", "ubfx", "sbfx", "clz", "rev", "rev16", "revsh":
		return true
	}
	return false
}
