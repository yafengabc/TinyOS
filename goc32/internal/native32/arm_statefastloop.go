package native32

import (
	"os"
	"strings"
)

// After post-increment loads, the digit handling of CORE_INT, CORE_FLOAT and
// CORE_SCIENTIFIC is:
//
//	Lstate:
//	  subs r0,r6,#48
//	  cmp  r0,#9
//	  bhi  Linvalid
//	  b    Lloop
//
// For consecutive digits this returns to the general loop header (NUL check,
// comma check and the full state dispatch chain) on every character.  Replace
// the return with a tight same-state digit loop:
//
//	Lfast:
//	  ldrb r6,[r8],#1
//	  cbz  r6,Lnear
//	  cmp  r6,#44; beq Lcomma
//	  subs r0,r6,#48; cmp r0,#9; bhi Linvalid
//	  b    Lfast
//
// The first digit still enters through the normal state block.  Terminators
// (NUL/comma) and non-digits leave through the same handlers as before.
//
// Kill switch: TOSCC_NO_ARMSTATEFAST.

func armOptimizeStateFastLoops(src string, wide bool) string {
	if !wide || os.Getenv("TOSCC_NO_ARMSTATEFAST") != "" {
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
		out = append(out, armOptimizeStateFastFunc(lines[start:end])...)
		i = end
	}
	return strings.Join(out, "\n")
}

func armOptimizeStateFastFunc(body []string) []string {
	if len(body) < 20 || body[0] != "core_state_transition:" {
		return body
	}
	lNear, lComma := "", ""
	for i := 0; i+3 < len(body); i++ {
		if body[i] == "\tldrb r6, [r8], #1" &&
			strings.HasPrefix(body[i+1], "\tcbz r6, ") &&
			body[i+2] == "\tcmp r6, #44" &&
			strings.HasPrefix(body[i+3], "\tbeq ") {
			lNear = strings.TrimSpace(strings.TrimPrefix(body[i+1], "\tcbz r6, "))
			lComma = strings.TrimSpace(strings.TrimPrefix(body[i+3], "\tbeq "))
			break
		}
	}
	if lNear == "" || lComma == "" {
		return body
	}
	lExit := ""
	for i := 0; i+2 < len(body); i++ {
		if body[i] == lNear+":" && body[i+1] == "\tsubs r8, r8, #1" &&
			strings.HasPrefix(body[i+2], "\tb ") {
			lExit = strings.TrimSpace(strings.TrimPrefix(body[i+2], "\tb "))
			break
		}
	}
	if lExit == "" {
		return body
	}
	used := map[string]bool{}
	for _, line := range body {
		if n, ok := armIsLabelName(line); ok {
			used[n] = true
		}
	}
	count := 0
	out := make([]string, 0, len(body)+30)
	for i := 0; i < len(body); {
		if label, ok := armIsLabelName(body[i]); ok && i+3 < len(body) &&
			body[i+1] == "\tsubs r0, r6, #48" &&
			body[i+2] == "\tcmp r0, #9" &&
			strings.HasPrefix(body[i+3], "\tbhi ") {
			inv := strings.TrimSpace(strings.TrimPrefix(body[i+3], "\tbhi "))
			fast := label + "_fast"
			for used[fast] {
				fast += "x"
			}
			used[fast] = true
			near := fast + "_near"
			for used[near] {
				near += "x"
			}
			used[near] = true
			fastLines := []string{
				fast + ":",
				"\tldrb r6, [r8], #1",
				"\tcbz r6, " + near,
				"\tcmp r6, #44",
				"\tbeq " + lComma,
				"\tsubs r0, r6, #48",
				"\tcmp r0, #9",
				"\tbhi " + inv,
				"\tb " + fast,
				near + ":",
				"\tsubs r8, r8, #1",
				"\tb " + lExit,
			}
			// INT/FLOAT: b Lloop directly follows.
			if i+4 < len(body) && body[i+4] == "\tb .Lcore_state_transition_L1" {
				out = append(out, body[i:i+4]...)
				out = append(out, fastLines...)
				i += 5
				count++
				continue
			}
			// SCI: the digit path falls through a shared label to b Lloop.
			if i+6 < len(body) &&
				body[i+5] == "\tb .Lcore_state_transition_L1" {
				if _, isLbl := armIsLabelName(body[i+4]); isLbl {
					out = append(out, body[i:i+4]...)
					out = append(out, fastLines...)
					out = append(out, body[i+4])
					// body[i+5] is the shared b Lloop; keep it for other users.
					out = append(out, body[i+5])
					i += 6
					count++
					continue
				}
			}
			// Other states also test the digit range but transition to a
			// different state; leave them untouched.
			out = append(out, body[i])
			i++
			continue
		}
		out = append(out, body[i])
		i++
	}
	if count != 3 {
		return body
	}
	return out
}
