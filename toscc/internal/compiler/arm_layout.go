package compiler

import "strings"

// estimateARMBodyBytes approximates the assembled size of an ARM/Thumb
// function body so the block layout search can pick the cheapest layout.
// Ordinary instruction sizes only matter for branch reach decisions; layout
// differences themselves come from fallthrough and branch elimination.
func estimateARMBodyBytes(body string, thumb1 bool) int {
	lines := strings.Split(body, "\n")
	labels := map[string]int{}
	isCondBranch := func(op string) bool {
		switch op {
		case "beq", "bne", "bhs", "blo", "bmi", "bpl", "bvs", "bvc",
			"bhi", "bls", "bge", "blt", "bgt", "ble":
			return true
		}
		return false
	}
	hasHighReg := func(fields []string) bool {
		for _, f := range fields[1:] {
			for _, h := range []string{"r8", "r9", "r10", "r11", "r12"} {
				if strings.Contains(f, h) {
					return true
				}
			}
		}
		return false
	}
	lineSize := func(s string, pos int) int {
		f := strings.Fields(s)
		if len(f) == 0 {
			return 0
		}
		op := f[0]
		if strings.HasPrefix(op, ".") {
			switch op {
			case ".word":
				return 4
			case ".short":
				return 2
			case ".byte":
				return len(f) - 1
			}
			return 0
		}
		if op == "bl" {
			return 4
		}
		if op == "blx" {
			if len(f) >= 2 && strings.HasPrefix(f[1], "r") {
				return 2
			}
			return 4
		}
		if op == "b" || isCondBranch(op) {
			if thumb1 {
				return 2
			}
			size := 2
			if len(f) >= 2 {
				if l, ok := labels[f[len(f)-1]]; ok {
					off := l - pos
					if op == "b" {
						if off < -2040 || off > 2040 {
							size = 4
						}
					} else if off < -250 || off > 250 {
						size = 4
					}
				}
			}
			return size
		}
		if thumb1 {
			return 2
		}
		high := hasHighReg(f)
		switch op {
		case "push", "pop":
			if high {
				return 4
			}
			return 2
		case "mov", "movs", "ite", "bx":
			return 2
		case "adds", "subs", "ands", "orrs", "eors", "lsls", "lsrs", "asrs", "muls", "mvns":
			if high {
				return 4
			}
			return 2
		case "add", "sub", "and", "orr", "eor", "lsl", "lsr", "asr", "mul", "mvn":
			if len(f) >= 3 && (strings.Contains(s, "sp,") || strings.Contains(s, ", sp")) {
				return 2
			}
			return 4
		case "cmp":
			if high {
				return 2
			}
			if len(f) >= 3 && strings.HasPrefix(f[2], "#") {
				if len(f[2]) > 2 {
					return 4
				}
			}
			return 2
		case "ldr", "str", "ldrb", "strb", "ldrh", "strh", "ldrsb", "ldrsh":
			if strings.Contains(s, "=") {
				return 2
			}
			if high {
				return 4
			}
			return 2
		case "movw", "movt":
			return 4
		}
		return 3
	}
	for pass := 0; pass < 3; pass++ {
		newLabels := map[string]int{}
		pos := 0
		for _, line := range lines {
			s := strings.TrimSpace(line)
			if s == "" {
				continue
			}
			if !strings.HasPrefix(line, "\t") && strings.HasSuffix(s, ":") {
				newLabels[strings.TrimSuffix(s, ":")] = pos
				continue
			}
			if !strings.HasPrefix(line, "\t") {
				continue
			}
			pos += lineSize(s, pos)
		}
		labels = newLabels
	}
	pos := 0
	for _, line := range lines {
		s := strings.TrimSpace(line)
		if s == "" || !strings.HasPrefix(line, "\t") {
			continue
		}
		pos += lineSize(s, pos)
	}
	if pos == 0 {
		return 1
	}
	return pos
}
