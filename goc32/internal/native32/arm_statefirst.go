package native32

import (
	"os"
	"strings"
)

// core_state_transition is called once per token with state initialized to
// CORE_START (0).  Only the first character can be in CORE_START; all later
// loop iterations dispatch on a non-zero state (invalid transitions exit
// directly).  The general loop header still executes `cbz r5,Lstart` on every
// character.
//
// Split the first character into its own entry block:
//
//	movs r5,#0
//	.Lfirst:
//	  ldrb r6,[r8],#1
//	  cbz  r6,Lnear
//	  cmp  r6,#44; beq Lcomma
//	  b    Lstart
//	L1:
//	  ldrb r6,[r8],#1
//	  cbz  r6,Lnear
//	  cmp  r6,#44; beq Lcomma
//	  cmp  r5,#5 ...
//
// and remove the now-dead `cbz r5,Lstart` from the main loop header.
//
// Kill switch: TOSCC_NO_ARMSTATEFIRST.

func armOptimizeStateFirstChar(src string, wide bool) string {
	if !wide || os.Getenv("TOSCC_NO_ARMSTATEFIRST") != "" {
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
		out = append(out, armOptimizeStateFirstFunc(lines[start:end])...)
		i = end
	}
	return strings.Join(out, "\n")
}

func armOptimizeStateFirstFunc(body []string) []string {
	if len(body) < 12 || body[0] != "core_state_transition:" {
		return body
	}
	at := -1
	for i := 0; i+6 < len(body); i++ {
		if body[i] == "\tmovs r5, #0" &&
			body[i+2] == "\tldrb r6, [r8], #1" &&
			strings.HasPrefix(body[i+3], "\tcbz r6, ") &&
			body[i+4] == "\tcmp r6, #44" &&
			strings.HasPrefix(body[i+5], "\tbeq ") &&
			strings.HasPrefix(body[i+6], "\tcbz r5, ") {
			at = i
			break
		}
	}
	if at < 0 {
		return body
	}
	lLoop, ok := armIsLabelName(body[at+1])
	if !ok {
		return body
	}
	lNear := strings.TrimSpace(strings.TrimPrefix(body[at+3], "\tcbz r6, "))
	lComma := strings.TrimSpace(strings.TrimPrefix(body[at+5], "\tbeq "))
	lStart := strings.TrimSpace(strings.TrimPrefix(body[at+6], "\tcbz r5, "))
	// The main-loop dispatch must still have the compressed compare chain.
	if at+7 >= len(body) || body[at+7] != "\tcmp r5, #5" ||
		body[at+8] != "\tbeq .Lcore_state_transition_L14" {
		return body
	}
	used := map[string]bool{}
	for _, line := range body {
		if n, ok := armIsLabelName(line); ok {
			used[n] = true
		}
	}
	first := lLoop + "_first"
	for used[first] {
		first += "x"
	}
	out := make([]string, 0, len(body)+5)
	for i := 0; i < len(body); i++ {
		if i == at+1 {
			out = append(out,
				first+":",
				"\tldrb r6, [r8], #1",
				"\tcbz r6, "+lNear,
				"\tcmp r6, #44",
				"\tbeq "+lComma,
				"\tb "+lStart,
			)
		}
		if i == at+6 {
			continue
		}
		out = append(out, body[i])
	}
	return out
}
