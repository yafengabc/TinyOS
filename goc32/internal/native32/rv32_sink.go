package native32

import (
	"os"
	"strconv"
	"strings"
)

// rv32SinkColdArms moves a rare arm out of the hot path of a two-way branch.
//
// core_list_mergesort appends every merged node like this:
//
//	beqz s5, .L36        # out list still empty
//	sw   s4, 0(s5)
//	j    .L35            # jump over the rare arm
//
// .L36:
//
//	mv   s9, s4
//
// .L35:
//
//	<join>
//
// The rare arm sits between the store and the join, so every merged element pays
// a taken jump to step over it.  Sinking the arm to the end of the function turns
// that into one not-taken branch on the hot path:
//
//	beqz s5, .Lcold
//	sw   s4, 0(s5)
//
// .L35:
//
//	<join>
//	...
//
// .Lcold:
//
//	mv   s9, s4
//	j    .L35
//
// Only single-predecessor targets, straight-line arms and arms of at most four
// instructions are moved, and the cold block is only placed where the code above
// it cannot fall through into it.
func rv32SinkColdArms(lines []string) []string {
	if os.Getenv("TOSCC_NO_SINK") != "" {
		return lines
	}
	labels := map[string]int{}
	preds := map[string]int{}
	fnEnd := 0
	for i, ln := range lines {
		if name, ok := rv32AsmLabel(strings.TrimSpace(ln)); ok {
			labels[name] = i
		}
		if strings.HasPrefix(strings.TrimSpace(ln), ".size ") {
			fnEnd = i
		}
		body, c, ok := rv32Body(ln)
		if !ok || c != "" {
			continue
		}
		op, o := rv32Operands(body)
		if (op == "j" || rv32IsBranch(op)) && len(o) > 0 {
			preds[o[len(o)-1]]++
		}
	}
	if fnEnd == 0 {
		return lines
	}
	// The sink point must not be reachable by fallthrough.
	last := ""
	for k := fnEnd - 1; k >= 0; k-- {
		t := strings.TrimSpace(lines[k])
		if t == "" || strings.HasPrefix(t, ".balign") || strings.HasPrefix(t, "#") {
			continue
		}
		if _, isLab := rv32AsmLabel(t); isLab {
			continue
		}
		if b, c, ok := rv32Body(lines[k]); ok && c == "" {
			last = b
		}
		break
	}
	if last != "ret" && !strings.HasPrefix(last, "j ") {
		return lines
	}

	drop := make([]bool, len(lines))
	var sink []string
	seq := 0
	fn := ""
	for _, ln := range lines {
		t := strings.TrimSpace(ln)
		if t == "" || ln[0] == '\t' || !strings.HasSuffix(t, ":") || strings.HasPrefix(t, ".L") {
			continue
		}
		fn = strings.TrimSuffix(t, ":")
		break
	}
	for i := 0; i < len(lines); i++ {
		if drop[i] {
			continue
		}
		ln := lines[i]
		body, c, ok := rv32Body(ln)
		if !ok || c != "" {
			continue
		}
		op, o := rv32Operands(body)
		if !rv32IsBranch(op) || len(o) != 2 {
			continue
		}
		tat, ok := labels[o[1]]
		if !ok || tat <= i+1 || preds[o[1]] != 1 {
			continue
		}
		// The arm between the branch and its target must be straight line and
		// must end by jumping to the join.
		var armEnd int = -1
		okArm := true
		n := 0
		for k := i + 1; k < tat && okArm; k++ {
			t := strings.TrimSpace(lines[k])
			if t == "" || strings.HasPrefix(t, "#") || strings.HasPrefix(t, ".balign") {
				continue
			}
			if _, isLab := rv32AsmLabel(t); isLab {
				continue
			}
			b, cc, kok := rv32Body(lines[k])
			if !kok || cc != "" {
				okArm = false
				break
			}
			aop, ao := rv32Operands(b)
			if isLastBodyLine(lines, k, tat) {
				if aop != "j" || len(ao) != 1 {
					okArm = false
					break
				}
				armEnd = k
				continue
			}
			if aop == "j" || rv32IsBranch(aop) {
				okArm = false
				break
			}
			n++
			if n > 4 {
				okArm = false
			}
		}
		if !okArm || armEnd < 0 {
			continue
		}
		join := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(mustBody(lines[armEnd])), "j "))
		jat, ok := labels[join]
		if !ok || jat <= tat {
			continue
		}
		// The sinkable block: its label plus a straight-line body.
		cold := []string{}
		okCold := true
		for k := tat; k < jat; k++ {
			t := strings.TrimSpace(lines[k])
			if t == "" || strings.HasPrefix(t, "#") || strings.HasPrefix(t, ".balign") {
				continue
			}
			if _, isLab := rv32AsmLabel(t); isLab {
				if k == tat {
					cold = append(cold, lines[k])
					continue
				}
				okCold = false
				break
			}
			b, cc, kok := rv32Body(lines[k])
			if !kok || cc != "" {
				okCold = false
				break
			}
			aop, _ := rv32Operands(b)
			if aop == "j" || rv32IsBranch(aop) {
				okCold = false
				break
			}
			cold = append(cold, lines[k])
			if len(cold) > 6 {
				okCold = false
				break
			}
		}
		if !okCold || len(cold) < 2 {
			continue
		}
		fresh := ".L" + fn + `_sink` + strconv.Itoa(seq)
		seq++
		// The arm no longer jumps: it falls into the join.
		drop[armEnd] = true
		for k := tat; k < jat; k++ {
			drop[k] = true
		}
		// Point the branch at the sunk copy.
		lines[i] = "\t" + op + " " + strings.Join(o[:len(o)-1], ", ") + ", " + fresh
		sink = append(sink, fresh+":")
		sink = append(sink, cold[1:]...)
		sink = append(sink, "\tj "+join)
	}
	if len(sink) == 0 {
		return lines
	}
	out := make([]string, 0, len(lines)+len(sink))
	for i, ln := range lines {
		if drop[i] {
			continue
		}
		if i == fnEnd {
			out = append(out, sink...)
		}
		out = append(out, ln)
	}
	return out
}

// isLastBodyLine reports whether k is the last real instruction before tat.
func isLastBodyLine(lines []string, k, tat int) bool {
	for j := k + 1; j < tat; j++ {
		t := strings.TrimSpace(lines[j])
		if t == "" || strings.HasPrefix(t, "#") || strings.HasPrefix(t, ".balign") {
			continue
		}
		if _, isLab := rv32AsmLabel(t); isLab {
			continue
		}
		return false
	}
	return true
}
func rv32IsBranch(op string) bool {
	switch op {
	case "bnez", "beqz", "bgtz", "blez", "blt", "bge", "bltu", "bgeu", "beq", "bne":
		return true
	}
	return false
}
