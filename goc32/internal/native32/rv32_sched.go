package native32

import "strings"

// rv32ScheduleLoadUse hides load-use latency in straight-line assembly blocks.
// If an independent ALU instruction after a load consumer overwrites the
// loaded register (WAR/WAW), rename it into an unused caller-saved register
// and move it between the load and its consumer.

func rv32ScheduleLoadUse(lines []string) []string {
	for pass := 0; pass < 64; pass++ {
		if out, changed := rv32ScheduleLoadUseOnce(lines); changed {
			lines = out
			continue
		}
		break
	}
	return lines
}

func rv32SchedPureOp(op string) bool {
	switch op {
	case "add", "addi", "sub", "and", "andi", "or", "ori", "xor", "xori",
		"mul", "sll", "slli", "srl", "srli", "sra", "srai", "slt", "slti", "sltu", "sltiu":
		return true
	}
	return false
}

func rv32SchedLoadOp(op string) bool {
	switch op {
	case "lw", "lbu", "lb", "lhu", "lh":
		return true
	}
	return false
}

func rv32SchedIsABarrier(body string) bool {
	fields := strings.Fields(body)
	if len(fields) == 0 {
		return true
	}
	mn := fields[0]
	if mn == "call" || mn == "tail" || mn == "jal" || mn == "jalr" || mn == "ret" ||
		mn == "j" || mn == "jr" || mn == "ecall" || mn == "ebreak" || mn == "fence" ||
		mn == "unreachable" || mn == "unimp" {
		return true
	}
	_, _, _, ok := rv32SplitCondBranch(body)
	return ok
}

func rv32SchedMentions(lines []string, reg string) bool {
	for _, l := range lines {
		if body, _, ok := rv32Body(l); ok && rv32HasReg(body, reg) {
			return true
		}
	}
	return false
}

func rv32SchedReplaceBody(line, old, nu string) string {
	body, comment, ok := rv32Body(line)
	if !ok {
		return line
	}
	nb := "\t" + rv32ReplaceReg(body, old, nu)
	if comment != "" {
		nb += " " + comment
	}
	return nb
}

func rv32ScheduleLoadUseOnce(lines []string) ([]string, bool) {
	for start := 0; start < len(lines); {
		if body, _, ok := rv32Body(lines[start]); !ok || rv32SchedIsABarrier(body) {
			start++
			continue
		}
		end := start
		for end < len(lines) {
			body, _, ok := rv32Body(lines[end])
			if !ok || rv32SchedIsABarrier(body) {
				break
			}
			end++
		}
		if changed := rv32ScheduleRun(lines[start:end], lines); changed != nil {
			out := make([]string, 0, len(lines))
			out = append(out, lines[:start]...)
			out = append(out, changed...)
			out = append(out, lines[end:]...)
			return out, true
		}
		start = end + 1
	}
	return lines, false
}

func rv32SchedUses(xs []int, v int) bool {
	for _, x := range xs {
		if x == v {
			return true
		}
	}
	return false
}

func rv32ScheduleRun(run, fnLines []string) []string {
	for i := 0; i < len(run); i++ {
		lbody, _, ok := rv32Body(run[i])
		if !ok {
			continue
		}
		op, _ := rv32Operands(lbody)
		if !rv32SchedLoadOp(op) {
			continue
		}
		r := rv32Writes(run[i])
		if r == "" || r == "sp" || r == "ra" || r == "zero" || !rv32VolatileReg(r) {
			continue
		}
		u := -1
		for j := i + 1; j < len(run); j++ {
			body, _, ok := rv32Body(run[j])
			if !ok {
				break
			}
			if rv32ReadsReg(body, r) {
				u = j
				break
			}
			if sameReg(rv32Writes(run[j]), r) {
				break
			}
		}
		if u < 0 {
			continue
		}
		k := -1
		for j := u + 1; j < len(run); j++ {
			body, _, ok := rv32Body(run[j])
			if !ok || rv32SchedIsABarrier(body) {
				break
			}
			if !sameReg(rv32Writes(run[j]), r) {
				continue
			}
			cop, _ := rv32Operands(body)
			if !rv32SchedPureOp(cop) || rv32ReadsReg(body, r) {
				k = -1
				break
			}
			k = j
			break
		}
		if k < 0 {
			continue
		}
		cbody, _, _ := rv32Body(run[k])
		_, cargs := rv32Operands(cbody)
		conflict := false
		for _, tok := range cargs[1:] {
			if !rv32Reg.MatchString(tok) {
				continue
			}
			for j := i + 1; j < k; j++ {
				if sameReg(rv32Writes(run[j]), tok) {
					conflict = true
					break
				}
			}
			if conflict {
				break
			}
		}
		if conflict {
			continue
		}
		var uses []int
		for j := k + 1; j < len(run); j++ {
			body, _, ok := rv32Body(run[j])
			if !ok {
				break
			}
			if rv32ReadsReg(body, r) {
				if sameReg(rv32Writes(run[j]), r) {
					uses = nil
					break
				}
				uses = append(uses, j)
			}
			if sameReg(rv32Writes(run[j]), r) {
				break
			}
		}
		if len(uses) == 0 {
			continue
		}
		f := ""
		for _, cand := range []string{"a2", "a3", "a6", "a7", "a1"} {
			if sameReg(cand, r) || rv32SchedMentions(fnLines, cand) {
				continue
			}
			f = cand
			break
		}
		if f == "" {
			continue
		}
		newCand := rv32SchedReplaceBody(run[k], r, f)
		newRun := make([]string, 0, len(run)+1)
		for idx, line := range run {
			if idx == i+1 {
				newRun = append(newRun, newCand)
			}
			if idx == k {
				continue
			}
			if rv32SchedUses(uses, idx) {
				newRun = append(newRun, rv32SchedReplaceBody(line, r, f))
				continue
			}
			newRun = append(newRun, line)
		}
		return newRun
	}
	return nil
}
