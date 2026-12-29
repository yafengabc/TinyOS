package compiler

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
)

// armOutlineLineBytes estimates the assembled size of a single straight-line
// Thumb instruction for machine-outliner profitability decisions.
func armOutlineLineBytes(line string, thumb1 bool) int {
	s := strings.TrimSpace(line)
	f := strings.Fields(s)
	if len(f) == 0 {
		return 0
	}
	op := f[0]
	if thumb1 {
		if op == "movw" || op == "movt" || strings.HasSuffix(op, ".w") || op == "ubfx" {
			return 4
		}
		return 2
	}
	low := func(tok string) bool {
		tok = strings.Trim(tok, ",[]")
		if len(tok) != 2 || tok[0] != 'r' {
			return false
		}
		n, err := strconv.Atoi(tok[1:])
		return err == nil && n <= 7
	}
	allLow := true
	regCount := 0
	for _, tok := range f[1:] {
		if len(tok) >= 2 && tok[0] == 'r' && tok[1] >= '0' && tok[1] <= '9' {
			regCount++
			if !low(tok) {
				allLow = false
			}
		}
	}
	if strings.HasSuffix(op, ".w") || op == "movw" || op == "movt" || op == "addw" || op == "subw" || op == "ubfx" || op == "sdiv" || op == "udiv" || op == "mls" || op == "mul" {
		return 4
	}
	switch op {
	case "mov":
		if strings.Contains(s, "#") {
			if allLow && strings.Contains(s, "#0") {
				return 2
			}
			return 4
		}
		return 2
	case "movs":
		if allLow {
			return 2
		}
		return 4
	case "adds", "subs", "ands", "orrs", "eors", "lsls", "lsrs", "asrs", "muls", "mvns":
		if allLow {
			return 2
		}
		return 4
	case "add", "sub":
		if len(f) >= 4 && f[2] == "sp," {
			if len(f[3]) > 1 && f[3][0] == '#' {
				if imm, err := strconv.Atoi(strings.TrimPrefix(f[3], "#")); err == nil && imm >= 0 && imm <= 1020 && imm%4 == 0 && low(f[1]) {
					return 2
				}
			}
		}
		return 4
	case "and", "orr", "eor", "lsl", "lsr", "asr", "mvn":
		if strings.Contains(s, "#") && len(f) <= 4 {
			return 4
		}
		return 4
	case "cmp":
		return 2
	case "uxtb", "uxth":
		if allLow {
			return 2
		}
		return 4
	case "ldr", "str", "ldrb", "strb", "ldrh", "strh", "ldrsb", "ldrsh":
		if strings.Contains(s, "=") {
			return 4
		}
		// Extract [base, ...] memory operand.
		lb := strings.Index(s, "[")
		if lb < 0 {
			return 4
		}
		inner := strings.TrimSuffix(strings.TrimSpace(s[lb+1:]), "]")
		parts := strings.Split(inner, ",")
		base := strings.TrimSpace(parts[0])
		if !low(f[1]) {
			return 4
		}
		if len(parts) == 1 {
			if low(base) {
				return 2
			}
			return 4
		}
		if len(parts) == 2 {
			off := strings.TrimSpace(parts[1])
			if strings.HasPrefix(off, "#") {
				imm, err := strconv.Atoi(strings.TrimPrefix(off, "#"))
				if err != nil {
					return 4
				}
				if base == "sp" {
					if (op == "ldr" || op == "str") && imm >= 0 && imm <= 1020 && imm%4 == 0 {
						return 2
					}
					return 4
				}
				if !low(base) {
					return 4
				}
				max := 124
				scale := 4
				switch op {
				case "ldrb", "strb", "ldrsb":
					max, scale = 31, 1
				case "ldrh", "strh", "ldrsh":
					max, scale = 62, 2
				}
				if imm >= 0 && imm <= max && imm%scale == 0 {
					return 2
				}
				return 4
			}
			// Register-offset form.
			idx := strings.TrimSpace(parts[1])
			if len(parts) >= 3 {
				// shifted register: LDR.W (always 32-bit except simple form)
				if strings.Contains(s, "lsl") {
					return 4
				}
			}
			if low(base) && low(idx) {
				return 2
			}
			return 4
		}
		return 4
	}
	return 2
}

// outlineARMRepeatedStraightLine finds repeated straight-line Thumb
// instruction sequences in functions that save lr and replaces them with
// calls to shared helpers ending in BX LR. The BL call and BX LR do not alter
// condition flags, so outlined sequences may end in CMP.
func outlineARMRepeatedStraightLine(code string, thumb1 bool) string {
	lines := strings.Split(code, "\n")
	allowed := map[string]bool{
		"mov": true, "movs": true, "movw": true, "movt": true, "mov.w": true,
		"add": true, "adds": true, "addw": true, "sub": true, "subs": true, "subw": true,
		"mul": true, "muls": true, "and": true, "ands": true, "and.w": true,
		"orr": true, "orrs": true, "orr.w": true, "eor": true, "eors": true, "eor.w": true,
		"lsl": true, "lsls": true, "lsr": true, "lsrs": true, "asr": true, "asrs": true,
		"mvn": true, "mvns": true, "cmp": true, "cmp.w": true, "cmn": true,
		"ldr": true, "ldrb": true, "ldrh": true, "ldrsb": true, "ldrsh": true,
		"str": true, "strb": true, "strh": true,
		"uxtb": true, "uxth": true, "ubfx": true, "sdiv": true, "udiv": true, "mls": true,
	}
	// Identify function ranges that save lr (push including lr). Only those
	// can safely call an outlined helper with BL.
	lrSafe := make([]bool, len(lines))
	for i := 0; i < len(lines); i++ {
		t := strings.TrimSpace(lines[i])
		if !strings.HasPrefix(t, ".type ") || !strings.Contains(t, ", %function") {
			continue
		}
		end := i + 1
		for end < len(lines) && !strings.HasPrefix(strings.TrimSpace(lines[end]), ".size ") {
			end++
		}
		safe := false
		for j := i; j < end && j < len(lines); j++ {
			tj := strings.TrimSpace(lines[j])
			if strings.HasPrefix(tj, "push ") && strings.Contains(tj, "lr") {
				safe = true
				break
			}
		}
		if safe {
			for j := i; j <= end && j < len(lines); j++ {
				lrSafe[j] = true
			}
		}
		i = end
	}
	eligible := make([]bool, len(lines))
	for i, line := range lines {
		if !lrSafe[i] || !strings.HasPrefix(line, "\t") {
			continue
		}
		s := strings.TrimSpace(line)
		if s == "" || strings.HasPrefix(s, ".") || strings.HasPrefix(s, "#") || strings.HasPrefix(s, "@") {
			continue
		}
		f := strings.Fields(s)
		op := f[0]
		if !allowed[op] {
			continue
		}
		if strings.Contains(s, "=") || strings.Contains(s, ".L") || strings.Contains(s, "lr") || strings.Contains(s, "pc") {
			continue
		}
		if len(f) >= 2 {
			dst := strings.TrimSuffix(f[1], ",")
			if dst == "sp" {
				continue
			}
		}
		// Skip IT-predicated conditional moves (we only emit the ite+movcc
		// pair for compare materialization).
		if strings.HasPrefix(op, "mov") && len(op) > 4 && op != "movs" && op != "movw" && op != "movt" && op != "mov.w" {
			continue
		}
		eligible[i] = true
	}
	type run struct{ idx []int }
	var runs []run
	for i := 0; i < len(lines); {
		if !eligible[i] {
			i++
			continue
		}
		var r run
		for i < len(lines) && eligible[i] {
			r.idx = append(r.idx, i)
			i++
		}
		runs = append(runs, r)
	}
	if len(runs) == 0 {
		return code
	}
	minL := 3
	if !thumb1 {
		minL = 2
	}
	const maxL = 24
	used := make([]bool, len(lines))
	type chosenRange struct {
		start, end int
		label      string
	}
	rangeOf := map[int]chosenRange{}
	type cand struct {
		key   string
		len   int
		bytes int
		locs  [][2]int
		score int
	}
	all := map[string]*cand{}
	for L := minL; L <= maxL; L++ {
		for ri, r := range runs {
			for off := 0; off+L <= len(r.idx); off++ {
				ok := true
				for k := 0; k < L; k++ {
					if used[r.idx[off+k]] {
						ok = false
						break
					}
				}
				if !ok {
					continue
				}
				pat := make([]string, L)
				for k := 0; k < L; k++ {
					pat[k] = strings.TrimSpace(lines[r.idx[off+k]])
				}
				key := strings.Join(pat, "\n")
				c := all[key]
				if c == nil {
					b := 0
					for k := 0; k < L; k++ {
						b += armOutlineLineBytes(pat[k], thumb1)
					}
					c = &cand{key: key, len: L, bytes: b}
					all[key] = c
				}
				c.locs = append(c.locs, [2]int{ri, off})
			}
		}
	}
	var cands []*cand
	for _, c := range all {
		if len(c.locs) < 2 {
			continue
		}
		save := (len(c.locs)-1)*c.bytes - 2 - 4*len(c.locs)
		if save >= 4 {
			c.score = save
			cands = append(cands, c)
		}
	}
	sort.Slice(cands, func(i, j int) bool {
		if cands[i].score != cands[j].score {
			return cands[i].score > cands[j].score
		}
		if cands[i].len != cands[j].len {
			return cands[i].len > cands[j].len
		}
		return cands[i].key < cands[j].key
	})
	var helpers strings.Builder
	seqNo := 0
	for _, c := range cands {
		var avail [][2]int
		for _, loc := range c.locs {
			r := runs[loc[0]]
			start := loc[1]
			ok := true
			for k := 0; k < c.len; k++ {
				if used[r.idx[start+k]] {
					ok = false
					break
				}
			}
			if ok {
				avail = append(avail, loc)
			}
		}
		if len(avail) < 2 {
			continue
		}
		save := (len(avail)-1)*c.bytes - 2 - 4*len(avail)
		if save < 4 {
			continue
		}
		label := fmt.Sprintf(".Loutarm%d", seqNo)
		seqNo++
		helpers.WriteString("\t.p2align 1\n\t.thumb_func\n")
		helpers.WriteString(label + ":\n")
		helpers.WriteString(c.key + "\n")
		helpers.WriteString("\tbx lr\n")
		for _, loc := range avail {
			r := runs[loc[0]]
			start := r.idx[loc[1]]
			end := r.idx[loc[1]+c.len-1]
			for k := 0; k < c.len; k++ {
				used[r.idx[loc[1]+k]] = true
			}
			rangeOf[start] = chosenRange{start: start, end: end, label: label}
		}
	}
	if len(rangeOf) == 0 {
		return code
	}
	var out strings.Builder
	for i := 0; i < len(lines); {
		if r, ok := rangeOf[i]; ok {
			out.WriteString("\tbl " + r.label + "\n")
			i = r.end + 1
			continue
		}
		out.WriteString(lines[i])
		out.WriteByte('\n')
		i++
	}
	res := strings.TrimSuffix(out.String(), "\n")
	if helpers.Len() > 0 {
		res += "\n" + helpers.String()
	}
	return res
}
