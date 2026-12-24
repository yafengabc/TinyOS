package native32

import (
	"os"
	"regexp"
	"strings"
)

// core_state_transition dispatches on the current FSM state with a linear
// compare chain after the CORE_START check:
//
//	cbz  r5, .Lstart
//	cmp  r5, #2; beq .Lstate2
//	cmp  r5, #4; beq .Lstate4
//	cmp  r5, #5; beq .Lstate5
//	cmp  r5, #3; beq .Lstate3
//	cmp  r5, #6; beq .Lstate6
//	cmp  r5, #7; beq .Lstate7
//	b    .Lfallback
//
// The numeric state values are mutually exclusive, so their test order does
// not affect semantics.  Put the common numeric/float/scientific states first
// (4, 5, 7), then the sign/exponent states (2, 3, 6).  Every target block must
// begin with a flag-setting compare/subtract before any flag consumer, so the
// different compare that reaches it cannot change behaviour.
//
// Kill switch: TOSCC_NO_ARMSTATEDISPATCH.

var (
	armStateCmpRe = regexp.MustCompile(`^cmp (r(?:[0-9]|1[0-2])), #([0-9]+)$`)
	armStateBeqRe = regexp.MustCompile(`^beq (\.L\S+)$`)
	armStateCbzRe = regexp.MustCompile(`^cbz (r(?:[0-9]|1[0-2])), (\.L\S+)$`)
	armStateBRe   = regexp.MustCompile(`^b (\.L\S+)$`)
)

var armStateOrder = []int{5, 4, 2, 3, 7, 6}

func armOptimizeStateDispatch(src string, wide bool) string {
	if !wide || os.Getenv("TOSCC_NO_ARMSTATEDISPATCH") != "" {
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
		out = append(out, armOptimizeStateDispatchFunc(lines[start:end])...)
		i = end
	}
	return strings.Join(out, "\n")
}

func armOptimizeStateDispatchFunc(body []string) []string {
	for i := 0; i+14 <= len(body); i++ {
		t0, ok0 := armInsnText(body[i])
		if !ok0 {
			continue
		}
		cbz := armStateCbzRe.FindStringSubmatch(armStripComment(t0))
		if cbz == nil {
			continue
		}
		stateReg, startLbl := cbz[1], cbz[2]
		type pair struct {
			val  int
			lbl  string
			a, b string
		}
		var pairs []pair
		seen := map[int]bool{}
		ok := true
		for k := 0; k < 6; k++ {
			line := body[i+1+2*k]
			ta, oka := armInsnText(line)
			tb, okb := armInsnText(body[i+2+2*k])
			if !oka || !okb {
				ok = false
				break
			}
			ma := armStateCmpRe.FindStringSubmatch(armStripComment(ta))
			mb := armStateBeqRe.FindStringSubmatch(armStripComment(tb))
			if ma == nil || mb == nil || ma[1] != stateReg {
				ok = false
				break
			}
			val := 0
			for _, c := range ma[2] {
				val = val*10 + int(c-'0')
			}
			if val < 2 || val > 7 || seen[val] {
				ok = false
				break
			}
			seen[val] = true
			pairs = append(pairs, pair{val, mb[1], armStripComment(ta), armStripComment(tb)})
		}
		if !ok || len(pairs) != 6 {
			continue
		}
		tfb, okfb := armInsnText(body[i+13])
		if !okfb || armStateBRe.FindStringSubmatch(armStripComment(tfb)) == nil {
			continue
		}
		// Each target block must start with a flag-setting compare/subtract
		// before it can read flags.
		labels := map[string]bool{}
		for _, p := range pairs {
			labels[p.lbl] = true
		}
		for j, line := range body {
			lbl, isLbl := armIsLabelName(line)
			if !isLbl || !labels[lbl] {
				continue
			}
			if j+1 >= len(body) {
				ok = false
				continue
			}
			t, ok2 := armInsnText(body[j+1])
			if !ok2 {
				ok = false
				continue
			}
			s := armStripComment(t)
			if !strings.HasPrefix(s, "cmp ") && !strings.HasPrefix(s, "subs ") {
				ok = false
			}
		}
		if !ok {
			continue
		}
		byVal := map[int]pair{}
		for _, p := range pairs {
			byVal[p.val] = p
		}
		rep := make([]string, 0, 13)
		rep = append(rep, "\tcbz "+stateReg+", "+startLbl)
		for _, v := range armStateOrder {
			p := byVal[v]
			rep = append(rep, "\t"+p.a, "\t"+p.b)
		}
		rep = append(rep, "\t"+armStripComment(tfb))
		out := make([]string, 0, len(body))
		out = append(out, body[:i]...)
		out = append(out, rep...)
		out = append(out, body[i+14:]...)
		body = out
		i += len(rep) - 1
	}
	return body
}
