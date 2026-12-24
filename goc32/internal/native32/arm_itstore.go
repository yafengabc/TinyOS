package native32

import (
	"os"
	"regexp"
	"strings"
)

// A merge loop's append step selects between linking the node onto the tail
// and recording the first node of the output list:
//
//	cmp  r10, #0
//	beq  .L36
//	.L34:
//	str  r9, [r10]
//	b    .L35
//	.L36:
//	str  r9, [sp, #4]
//	.L35:
//
// With IT, the same choice is two predicated stores and no branches:
//
//	cmp  r10, #0
//	ite  eq
//	streq r9, [sp, #4]
//	strne r9, [r10]
//	.L35:
//
// The sequence is only rewritten when the hot/cold arm labels are otherwise
// unreferenced (cold label exactly by this beq, hot label by nothing), the
// stores write the same register, and the compare is against #0.
//
// Kill switch: TOSCC_NO_ARMITSEL.

var (
	armItCmpZeroRe = regexp.MustCompile(`^cmp (r(?:[0-9]|1[0-2])), #0$`)
	armItBeqRe     = regexp.MustCompile(`^beq (\.L\S+)$`)
	armItBRe       = regexp.MustCompile(`^b (\.L\S+)$`)
	armItStrRegRe  = regexp.MustCompile(`^str (r(?:[0-9]|1[0-2])), \[(r(?:[0-9]|1[0-2]))\]$`)
)

func armIfThenStores(src string, wide bool) string {
	if !wide || os.Getenv("TOSCC_NO_ARMITSEL") != "" {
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
		out = append(out, armIfThenFunc(lines[start:end])...)
		i = end
	}
	return strings.Join(out, "\n")
}

func armIfThenFunc(body []string) []string {
	for pass := 0; pass < 8; pass++ {
		changed := false
		refs := map[string]int{}
		for _, line := range body {
			t, ok := armInsnText(line)
			if !ok {
				continue
			}
			f := strings.Fields(armStripComment(t))
			if len(f) < 2 {
				continue
			}
			switch {
			case f[0] == "b" || f[0] == "cbz" || f[0] == "cbnz" || armCondMnemonics[f[0]]:
				refs[f[len(f)-1]]++
			}
		}
		for i := 0; i+7 < len(body); i++ {
			ti, oki := armInsnText(body[i])
			if !oki {
				continue
			}
			cmp := armItCmpZeroRe.FindStringSubmatch(armStripComment(ti))
			if cmp == nil {
				continue
			}
			rC := cmp[1]
			t1, ok1 := armInsnText(body[i+1])
			if !ok1 {
				continue
			}
			beq := armItBeqRe.FindStringSubmatch(armStripComment(t1))
			if beq == nil {
				continue
			}
			cold := beq[1]
			hot, okH := armIsLabelName(body[i+2])
			if !okH || !strings.HasPrefix(hot, ".L") {
				continue
			}
			t3, ok3 := armInsnText(body[i+3])
			if !ok3 {
				continue
			}
			st := armItStrRegRe.FindStringSubmatch(armStripComment(t3))
			if st == nil || st[2] != rC {
				continue
			}
			rV := st[1]
			t4, ok4 := armInsnText(body[i+4])
			if !ok4 {
				continue
			}
			bm := armItBRe.FindStringSubmatch(armStripComment(t4))
			if bm == nil {
				continue
			}
			join := bm[1]
			coldLbl, okC := armIsLabelName(body[i+5])
			if !okC || coldLbl != cold {
				continue
			}
			t6, ok6 := armInsnText(body[i+6])
			if !ok6 {
				continue
			}
			sm := armWordSp.FindStringSubmatch(armStripComment(t6))
			if sm == nil || sm[1] != "str" || sm[2] != rV {
				continue
			}
			joinLbl, okJ := armIsLabelName(body[i+7])
			if !okJ || joinLbl != join {
				continue
			}
			if refs[hot] != 0 || refs[cold] != 1 {
				continue
			}
			off := sm[3]
			spAddr := "[sp]"
			if off != "" {
				spAddr = "[sp, #" + off + "]"
			}
			rep := []string{
				"\tcmp " + rC + ", #0",
				"\tite eq",
				"\tstreq " + rV + ", " + spAddr,
				"\tstrne " + rV + ", [" + rC + "]",
			}
			out := make([]string, 0, len(body)-3)
			out = append(out, body[:i]...)
			out = append(out, rep...)
			out = append(out, body[i+7:]...)
			body = out
			changed = true
			break
		}
		if !changed {
			break
		}
	}
	return body
}
