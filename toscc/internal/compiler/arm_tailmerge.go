package compiler

import (
	"sort"
	"strings"
)

func armTailLineBytes(line string, thumb1 bool) int {
	s := strings.TrimSpace(line)
	f := strings.Fields(s)
	if len(f) == 0 {
		return 0
	}
	op := f[0]
	if (op == "ldr" || op == "ldr.w") && strings.Contains(s, "=") {
		if len(f) >= 2 {
			if r := strings.TrimSuffix(f[1], ","); isLowReg(r) {
				return 2
			}
		}
		return 4
	}
	switch op {
	case "bl", "blx":
		return 4
	case "bx":
		return 2
	case "pop":
		for _, r := range []string{"r8", "r9", "r10", "r11", "r12"} {
			if strings.Contains(s, r) {
				return 4
			}
		}
		return 2
	}
	if op == "b" {
		return 2
	}
	if len(op) == 3 && strings.HasPrefix(op, "b") {
		return 2
	}
	return armOutlineLineBytes(line, thumb1)
}

func armIsPlainTailInst(line string) bool {
	if !strings.HasPrefix(line, "\t") {
		return false
	}
	s := strings.TrimSpace(line)
	if s == "" || strings.HasPrefix(s, ".") || strings.HasPrefix(s, "#") || strings.HasPrefix(s, "@") {
		return false
	}
	f := strings.Fields(s)
	op := f[0]
	if strings.HasPrefix(op, "it") {
		return false
	}
	if op == "push" || op == "pop" {
		return false
	}
	if op == "bl" || op == "blx" {
		return true
	}
	if strings.HasPrefix(op, "b") {
		return false
	}
	// Conditional moves emitted inside IT blocks are not safe standalone.
	if len(op) > 4 && strings.HasPrefix(op, "mov") && op != "movs" && op != "movw" && op != "movt" && op != "mov.w" {
		return false
	}
	return true
}

func armIsTailTerminator(line string, thumb1 bool) bool {
	if !strings.HasPrefix(line, "\t") {
		return false
	}
	s := strings.TrimSpace(line)
	f := strings.Fields(s)
	if len(f) == 0 {
		return false
	}
	op := f[0]
	if op == "b" && len(f) >= 2 {
		return true
	}
	if op == "bx" && len(f) >= 2 {
		return true
	}
	if op == "pop" && strings.Contains(s, "pc") {
		return true
	}
	if thumb1 && op == "bl" && len(f) >= 2 && strings.HasPrefix(f[1], ".L") &&
		!strings.HasPrefix(f[1], ".Loutarm") {
		return true
	}
	return false
}

func mergeARMTails(code string, thumb1 bool) string {
	lines := strings.Split(code, "\n")
	var out []string
	labelSeq := 0
	i := 0
	for i < len(lines) {
		t := strings.TrimSpace(lines[i])
		if strings.HasPrefix(t, ".type ") && strings.Contains(t, ", %function") {
			j := i + 1
			for j < len(lines) && !strings.HasPrefix(strings.TrimSpace(lines[j]), ".size ") {
				j++
			}
			if j < len(lines) {
				chunk := lines[i : j+1]
				merged, usedSeq := mergeARMTailChunk(chunk, thumb1, labelSeq)
				labelSeq = usedSeq
				out = append(out, merged...)
				i = j + 1
				continue
			}
		}
		out = append(out, lines[i])
		i++
	}
	return strings.Join(out, "\n")
}

type armTailOcc struct {
	start, end int
}

func mergeARMTailChunk(lines []string, thumb1 bool, labelSeq int) ([]string, int) {
	const maxK = 6
	type cand struct {
		key   string
		lines []string
		bytes int
		locs  []armTailOcc
		score int
	}
	all := map[string]*cand{}
	for e := 0; e < len(lines); e++ {
		if !armIsTailTerminator(lines[e], thumb1) {
			continue
		}
		var rev []string
		rev = append(rev, strings.TrimSpace(lines[e]))
		var starts []int
		starts = append(starts, e)
		// Extend backwards over plain straight-line instructions.
		for k := 1; k < maxK && e-k >= 0; k++ {
			if !armIsPlainTailInst(lines[e-k]) {
				break
			}
			rev = append(rev, strings.TrimSpace(lines[e-k]))
			starts = append(starts, e-k)
		}
		for L := 2; L <= len(rev); L++ {
			seq := make([]string, L)
			for k := 0; k < L; k++ {
				seq[k] = rev[L-1-k]
			}
			key := strings.Join(seq, "\n")
			c := all[key]
			if c == nil {
				b := 0
				for _, ln := range seq {
					b += armTailLineBytes(ln, thumb1)
				}
				c = &cand{key: key, lines: seq, bytes: b}
				all[key] = c
			}
			c.locs = append(c.locs, armTailOcc{start: starts[L-1], end: e})
		}
	}
	branchCost := 2
	if thumb1 {
		branchCost = 4
	}
	var cands []*cand
	for _, c := range all {
		if len(c.locs) < 2 {
			continue
		}
		if c.bytes <= branchCost {
			continue
		}
		save := (len(c.locs) - 1) * (c.bytes - branchCost)
		if save >= 2 {
			c.score = save
			cands = append(cands, c)
		}
	}
	if len(cands) == 0 {
		return lines, labelSeq
	}
	sort.Slice(cands, func(i, j int) bool {
		if cands[i].score != cands[j].score {
			return cands[i].score > cands[j].score
		}
		if len(cands[i].lines) != len(cands[j].lines) {
			return len(cands[i].lines) > len(cands[j].lines)
		}
		return cands[i].key < cands[j].key
	})
	used := map[int]bool{}
	repl := map[int]struct {
		end   int
		label string
	}{}
	labelsAt := map[int][]string{}
	for _, c := range cands {
		var avail []armTailOcc
		for _, loc := range c.locs {
			ok := true
			for p := loc.start; p <= loc.end; p++ {
				if used[p] {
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
		save := (len(avail) - 1) * (c.bytes - branchCost)
		if save < 2 {
			continue
		}
		label := ".Ltailm" + itoaSmall(labelSeq)
		labelSeq++
		keep := avail[0]
		labelsAt[keep.start] = append(labelsAt[keep.start], label)
		for p := keep.start; p <= keep.end; p++ {
			used[p] = true
		}
		for _, loc := range avail[1:] {
			for p := loc.start; p <= loc.end; p++ {
				used[p] = true
			}
			repl[loc.start] = struct {
				end   int
				label string
			}{end: loc.end, label: label}
		}
	}
	if len(repl) == 0 {
		return lines, labelSeq
	}
	var out []string
	for i := 0; i < len(lines); {
		if labels, ok := labelsAt[i]; ok {
			for _, l := range labels {
				out = append(out, l+":")
			}
		}
		if r, ok := repl[i]; ok {
			if thumb1 {
				out = append(out, "\tbl "+r.label)
			} else {
				out = append(out, "\tb "+r.label)
			}
			i = r.end + 1
			continue
		}
		out = append(out, lines[i])
		i++
	}
	return out, labelSeq
}

func itoaSmall(v int) string {
	if v == 0 {
		return "0"
	}
	var buf [20]byte
	p := len(buf)
	for v > 0 {
		p--
		buf[p] = byte('0' + v%10)
		v /= 10
	}
	return string(buf[p:])
}
