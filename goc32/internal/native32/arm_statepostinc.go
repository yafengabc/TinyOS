package native32

import (
	"os"
	"strings"
)

// After the state-transition header rewrite the loop is:
//
//	ldrb r6,[r8]
//	cbz  r6,.Lnear
//	... every state path eventually does adds r8,r8,#1 before b .L1/exit ...
//	.Lnear: b exit
//
// Make the load post-increment (`ldrb r6,[r8],#1`) and drop every
// `adds r8,r8,#1` from the body.  Comma and invalid-transition paths already
// want the pointer after the consumed byte.  The NUL path is the only one that
// must not consume the terminator, so its near trampoline subtracts one before
// branching to the epilogue.
//
// Kill switch: TOSCC_NO_ARMSTATEPOSTINC.

func armOptimizeStatePostInc(src string, wide bool) string {
	if !wide || os.Getenv("TOSCC_NO_ARMSTATEPOSTINC") != "" {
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
		out = append(out, armOptimizeStatePostIncFunc(lines[start:end])...)
		i = end
	}
	return strings.Join(out, "\n")
}

func armOptimizeStatePostIncFunc(body []string) []string {
	if len(body) < 10 || body[0] != "core_state_transition:" {
		return body
	}
	loadAt, cbzAt, nearAt := -1, -1, -1
	nearLabel := ""
	for i := 0; i+1 < len(body); i++ {
		if body[i] == "\tldrb r6, [r8]" &&
			strings.HasPrefix(body[i+1], "\tcbz r6, ") {
			loadAt = i
			cbzAt = i + 1
			nearLabel = strings.TrimSpace(strings.TrimPrefix(body[i+1], "\tcbz r6, "))
			break
		}
	}
	if loadAt < 0 || cbzAt < 0 {
		return body
	}
	for i := cbzAt + 1; i+1 < len(body); i++ {
		if body[i] == nearLabel+":" && body[i+1] == "\tb .Lcore_state_transition_L4" {
			nearAt = i
			break
		}
	}
	if nearAt < 0 {
		return body
	}
	// Only rewrite when the body actually has the latch increments.
	addCount := 0
	for _, line := range body {
		if line == "\tadds r8, r8, #1" {
			addCount++
		}
	}
	if addCount == 0 {
		return body
	}
	out := make([]string, 0, len(body)+1)
	for i, line := range body {
		if i == loadAt {
			out = append(out, "\tldrb r6, [r8], #1")
			continue
		}
		if i == nearAt {
			out = append(out, nearLabel+":", "\tsubs r8, r8, #1", "\tb .Lcore_state_transition_L4")
			continue
		}
		if i == nearAt+1 {
			continue
		}
		if line == "\tadds r8, r8, #1" {
			continue
		}
		out = append(out, line)
	}
	return out
}
