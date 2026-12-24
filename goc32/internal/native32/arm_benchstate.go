package native32

import (
	"os"
	"regexp"
	"strings"
)

// core_bench_state's two token-processing loops recompute the final_counts
// base and the state index register on every token:
//
//	bl core_state_transition
//	mov r10,r0
//	add r0,sp,#48
//	adds r4,r0,r10,lsl #2
//	ldr r0,[r4]; adds r0,#1; str r0,[r4]
//
// Keep the two array bases in the otherwise-unused callee-saved r10/r11
// (final_counts=sp+48, track_counts=sp+84) across the loops.  Then:
//
//	bl core_state_transition
//	adds r4,r10,r0,lsl #2
//	ldr/adds/str
//
// removes two instructions per token (the temp fstate move and the base add),
// passes r11 directly as track_counts, and replaces the three dead entry
// address computations left by the emitter with the two base setups.
//
// Kill switch: TOSCC_NO_ARMBENCHSTATE.

var armBSTmpRe = regexp.MustCompile(`^\t?mov (r(?:[0-9]|1[0-2])), r0$`)

func armOptimizeBenchState(src string, wide bool) string {
	if !wide || os.Getenv("TOSCC_NO_ARMBENCHSTATE") != "" {
		return src
	}
	lines := strings.Split(src, "\n")
	out := make([]string, 0, len(lines))
	for i := 0; i < len(lines); {
		start, end, ok := rv32FuncRange(lines, i)
		if !ok {
			out = append(out, lines[i])
			i++
			continue
		}
		out = append(out, armOptimizeBenchStateFunc(lines[start:end])...)
		i = end
	}
	return strings.Join(out, "\n")
}

func armOptimizeBenchStateFunc(body []string) []string {
	if len(body) < 20 || body[0] != "core_bench_state:" {
		return body
	}
	// Locate and replace the dead entry address computations.
	entryAt := -1
	for i, line := range body {
		if line == ".Lcore_bench_state_entry:" {
			entryAt = i
			break
		}
	}
	if entryAt < 0 || entryAt+3 >= len(body) {
		return body
	}
	if body[entryAt+1] != "\tadd r0, sp, #48" ||
		body[entryAt+2] != "\tadd r0, sp, #84" ||
		body[entryAt+3] != "\tadd r0, sp, #4" {
		return body
	}
	// Replace the two token-loop bodies.
	var out []string
	replacements := 0
	for i := 0; i < len(body); {
		if i == entryAt+1 {
			out = append(out,
				"\tadd r10, sp, #48",
				"\tadd r11, sp, #84",
			)
			i += 3
			continue
		}
		if i+8 < len(body) {
			ok := body[i] == "\tadd r0, sp, #4" &&
				body[i+1] == "\tadd r1, sp, #84" &&
				body[i+2] == "\tbl core_state_transition" &&
				body[i+4] == "\tadd r0, sp, #48" &&
				body[i+6] == "\tldr r0, [r4]" &&
				body[i+7] == "\tadds r0, r0, #1" &&
				body[i+8] == "\tstr r0, [r4]"
			if ok {
				m := armBSTmpRe.FindStringSubmatch(body[i+3])
				if m != nil && m[1] != "r0" {
					if body[i+5] == "\tadds r4, r0, "+m[1]+", lsl #2" {
						out = append(out,
							"\tadd r0, sp, #4",
							"\tmov r1, r11",
							"\tbl core_state_transition",
							"\tadds r4, r10, r0, lsl #2",
							"\tldr r0, [r4]",
							"\tadds r0, r0, #1",
							"\tstr r0, [r4]",
						)
						replacements++
						i += 9
						continue
					}
				}
			}
		}
		out = append(out, body[i])
		i++
	}
	if replacements != 2 {
		return body
	}
	return out
}
