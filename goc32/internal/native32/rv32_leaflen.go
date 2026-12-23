package native32

import (
	"os"
	"strings"
)

// rv32InlineLeafRet replaces the jump a function body takes to reach a bare
// `ret` epilogue with the `ret` itself:
//
//	andi a0, s3, 127
//	j    .Lret_core_list_find      ->      andi a0, s3, 127
//	...                                    ...
//	.Lret_core_list_find:                  ret
//	ret
//
// The emitter gives every function one shared epilogue so that a return is a
// `j` to `.Lret_<fn>`.  When that epilogue is nothing but `ret` (no frame and no
// saved registers) the jump buys nothing: it costs one taken branch and one
// instruction per call, and every return of the function reaches the same `ret`
// address.  Copying the bare `ret` to the jump site removes both, and the
// epilogue is dropped once nothing branches to it any more.
//
// Only the exact `ret` epilogue is handled.  A frame teardown would have to be
// duplicated at the return site, which trades one jump for several restores.
func rv32InlineLeafRet(lines []string) []string {
	if os.Getenv("TOSCC_NO_LEAFRET") != "" {
		return lines
	}
	type epilogue struct {
		label      string
		start, end int // label line .. the `ret`
	}
	var eps []epilogue
	byLabel := map[string]int{}
	for i := 0; i < len(lines); i++ {
		name, ok := rv32AsmLabel(strings.TrimSpace(lines[i]))
		if !ok || !strings.HasPrefix(name, ".Lret_") {
			continue
		}
		j := i + 1
		for j < len(lines) && strings.HasPrefix(strings.TrimSpace(lines[j]), ".balign") {
			j++
		}
		if j >= len(lines) {
			continue
		}
		body, _, ok := rv32Body(lines[j])
		if !ok || strings.TrimSpace(body) != "ret" {
			continue
		}
		byLabel[name] = len(eps)
		eps = append(eps, epilogue{label: name, start: i, end: j})
	}
	if len(eps) == 0 {
		return lines
	}

	// Pass 1: rewrite `j .Lret_<fn>` into that epilogue's own `ret`.
	type kept struct {
		line string
		src  int
	}
	out := make([]kept, 0, len(lines))
	for i := 0; i < len(lines); i++ {
		body, c, ok := rv32Body(lines[i])
		if !ok {
			out = append(out, kept{lines[i], i})
			continue
		}
		f := rv32AsmFields(body)
		if len(f) == 2 && (f[0] == "j" || f[0] == "tail") {
			if k, found := byLabel[f[1]]; found {
				// A jump that falls straight into the epilogue goes away.
				next := i + 1
				for next < len(lines) && strings.HasPrefix(strings.TrimSpace(lines[next]), ".balign") {
					next++
				}
				if next != eps[k].start {
					line := "\tret"
					if c != "" {
						line += "\t\t# " + c
					}
					out = append(out, kept{line, i})
				}
				continue
			}
		}
		out = append(out, kept{lines[i], i})
	}

	// Pass 2: an epilogue is dead once no remaining instruction names it, and
	// only if control cannot fall into it: the last instruction left before it
	// must be an unconditional jump or a return.  This has to be judged on the
	// rewritten stream, because a dropped fall-through jump is exactly what
	// leaves the block before the epilogue open.
	fallIn := func(e int) bool {
		for i := len(out) - 1; i >= 0; i-- {
			if out[i].src >= eps[e].start {
				continue
			}
			s := strings.TrimSpace(out[i].line)
			if s == "" || strings.HasPrefix(s, ".") || !strings.HasPrefix(out[i].line, "\t") {
				continue
			}
			body, _, ok := rv32Body(out[i].line)
			if !ok {
				continue
			}
			f := rv32AsmFields(body)
			if len(f) == 0 {
				return true
			}
			switch f[0] {
			case "j", "ret", "tail":
				return false
			}
			return true
		}
		return true
	}
	used := make([]bool, len(eps))
	for e := range eps {
		used[e] = fallIn(e)
	}
	for _, k := range out {
		if !strings.HasPrefix(k.line, "\t") {
			continue
		}
		body, _, ok := rv32Body(k.line)
		if !ok {
			continue
		}
		for _, tok := range rv32AsmFields(body) {
			if e, found := byLabel[tok]; found {
				used[e] = true
			}
		}
	}
	res := make([]string, 0, len(out))
	for _, k := range out {
		dead := false
		for e := range eps {
			if used[e] {
				continue
			}
			start := eps[e].start
			// The alignment padding in front of a label that is going away is
			// no longer needed either.
			for start > 0 && strings.HasPrefix(strings.TrimSpace(lines[start-1]), ".balign") {
				start--
			}
			if k.src >= start && k.src <= eps[e].end {
				dead = true
				break
			}
		}
		if !dead {
			res = append(res, k.line)
		}
	}
	return res
}
