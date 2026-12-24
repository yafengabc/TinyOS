package native32

import (
	"os"
	"regexp"
	"strings"
)

// The inlined core_state_transition cases for CORE_INT (4) and CORE_FLOAT (5)
// test the rare '.' / 'E'/'e' transitions before checking for a digit, so every
// common digit char takes extra taken branches and then branches to the shared
// loop latch:
//
//	cmp r6,#46; bne nodot
//	<dot handler>; b latch
//	nodot: subs r0,r6,#48; cmp r0,#9; bls latch
//	<invalid handler>; b latch
//
// Rewrite the case to test the digit range first and fall through to a
// duplicated two-instruction latch (`adds r8,#1; b loop_top`) on the common
// path.  The rare handlers stay in the same block and keep their labels and
// transition-count updates.
//
// NOTE: only the inlined shape is matched (the single-file build emits calls
// to ee_isdigit instead); a non-matching build is left untouched.
//
// Kill switch: TOSCC_NO_ARMSTATECASES.

var (
	armStateCaseBneRe = regexp.MustCompile(`^bne (\.L\S+)$`)
	armStateCaseBeqRe = regexp.MustCompile(`^beq (\.L\S+)$`)
	armStateCaseBlsRe = regexp.MustCompile(`^bls (\.L\S+)$`)
	armStateCaseBRe   = regexp.MustCompile(`^b (\.L\S+)$`)
	armStateCaseAdds  = regexp.MustCompile(`^adds (r(?:[0-9]|1[0-2])), (r(?:[0-9]|1[0-2])), #1$`)
)

func armOptimizeStateCases(src string, wide bool) string {
	if !wide || os.Getenv("TOSCC_NO_ARMSTATECASES") != "" {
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
		out = append(out, armOptimizeStateCasesFunc(lines[start:end])...)
		i = end
	}
	return strings.Join(out, "\n")
}

func armStateCaseLatch(body []string, common string) (string, bool) {
	for j := 0; j < len(body); j++ {
		if lbl, ok := armIsLabelName(body[j]); ok && lbl == common {
			if j+2 >= len(body) {
				return "", false
			}
			t1, ok1 := armInsnText(body[j+1])
			t2, ok2 := armInsnText(body[j+2])
			if !ok1 || !ok2 {
				return "", false
			}
			m1 := armStateCaseAdds.FindStringSubmatch(armStripComment(t1))
			m2 := armStateCaseBRe.FindStringSubmatch(armStripComment(t2))
			if m1 == nil || m2 == nil || m1[1] != m1[2] {
				return "", false
			}
			return m2[1], true
		}
	}
	return "", false
}

func armOptimizeStateCasesFunc(body []string) []string {
	for i := 0; i < len(body); i++ {
		entry, ok := armIsLabelName(body[i])
		if !ok {
			continue
		}
		// Try the inlined CORE_INT block (19 lines).
		if i+19 <= len(body) {
			if rep, ok := armRewriteStateInt(body, i, entry); ok {
				out := make([]string, 0, len(body))
				out = append(out, body[:i]...)
				out = append(out, rep...)
				out = append(out, body[i+19:]...)
				body = out
				i += len(rep) - 1
				continue
			}
		}
		// Try the inlined CORE_FLOAT block (22 lines).
		if i+22 <= len(body) {
			if rep, ok := armRewriteStateFloat(body, i, entry); ok {
				out := make([]string, 0, len(body))
				out = append(out, body[:i]...)
				out = append(out, rep...)
				out = append(out, body[i+22:]...)
				body = out
				i += len(rep) - 1
				continue
			}
		}
	}
	return body
}

func armStateCaseCheckBody(body []string, i, n int, expect []string, labels []int) bool {
	for off, want := range expect {
		if want == "" {
			continue
		}
		line := body[i+off]
		t, ok := armInsnText(line)
		if !ok || armStripComment(t) != want {
			return false
		}
	}
	for _, off := range labels {
		if _, ok := armIsLabelName(body[i+off]); !ok {
			return false
		}
	}
	return true
}

func armStateCaseNoExternalRefs(body []string, i, n int, entry string, labels map[string]bool) bool {
	for j, line := range body {
		t, ok := armInsnText(line)
		if !ok {
			continue
		}
		f := strings.Fields(armStripComment(t))
		if len(f) < 2 {
			continue
		}
		if f[0] != "b" && !armCondMnemonics[f[0]] && f[0] != "cbz" && f[0] != "cbnz" {
			continue
		}
		target := f[len(f)-1]
		if !labels[target] {
			continue
		}
		if j < i || j >= i+n {
			if target != entry {
				return false
			}
		}
	}
	return true
}

func armRewriteStateInt(body []string, i int, entry string) ([]string, bool) {
	expect := []string{
		"", "", "", "", "movs r5, #5", "ldr r0, [r7, #16]",
		"adds r0, r0, #1", "str r0, [r7, #16]", "", "",
		"subs r0, r6, #48", "cmp r0, #9", "", "",
		"movs r5, #1", "ldr r0, [r7, #16]", "adds r0, r0, #1",
		"str r0, [r7, #16]", "",
	}
	if !armStateCaseCheckBody(body, i, 19, expect, []int{0, 3, 9, 13}) {
		return nil, false
	}
	lDot, _ := armIsLabelName(body[i+3])
	lNoDot, _ := armIsLabelName(body[i+9])
	lInvalid, _ := armIsLabelName(body[i+13])
	t2, ok2 := armInsnText(body[i+2])
	t8, ok8 := armInsnText(body[i+8])
	t12, ok12 := armInsnText(body[i+12])
	t18, ok18 := armInsnText(body[i+18])
	if !ok2 || !ok8 || !ok12 || !ok18 {
		return nil, false
	}
	m2 := armStateCaseBneRe.FindStringSubmatch(armStripComment(t2))
	m8 := armStateCaseBRe.FindStringSubmatch(armStripComment(t8))
	m12 := armStateCaseBlsRe.FindStringSubmatch(armStripComment(t12))
	m18 := armStateCaseBRe.FindStringSubmatch(armStripComment(t18))
	if m2 == nil || m8 == nil || m12 == nil || m18 == nil ||
		m2[1] != lNoDot || m8[1] != m12[1] || m8[1] != m18[1] {
		return nil, false
	}
	lCommon := m8[1]
	lLoop, ok := armStateCaseLatch(body, lCommon)
	if !ok {
		return nil, false
	}
	labels := map[string]bool{entry: true, lDot: true, lNoDot: true, lInvalid: true}
	if !armStateCaseNoExternalRefs(body, i, 19, entry, labels) {
		return nil, false
	}
	rep := []string{
		entry + ":",
		"\tsubs r0, r6, #48",
		"\tcmp r0, #9",
		"\tbhi " + lNoDot,
		"\tadds r8, r8, #1",
		"\tb " + lLoop,
		lNoDot + ":",
		"\tcmp r6, #46",
		"\tbeq " + lDot,
		lInvalid + ":",
		"\tmovs r5, #1",
		"\tldr r0, [r7, #16]",
		"\tadds r0, r0, #1",
		"\tstr r0, [r7, #16]",
		"\tadds r8, r8, #1",
		"\tb " + lLoop,
		lDot + ":",
		"\tmovs r5, #5",
		"\tldr r0, [r7, #16]",
		"\tadds r0, r0, #1",
		"\tstr r0, [r7, #16]",
		"\tadds r8, r8, #1",
		"\tb " + lLoop,
	}
	return rep, true
}

func armRewriteStateFloat(body []string, i int, entry string) ([]string, bool) {
	expect := []string{
		"", "", "", "", "cmp r6, #101", "", "",
		"movs r5, #3", "ldr r0, [r7, #20]", "adds r0, r0, #1",
		"str r0, [r7, #20]", "", "",
		"subs r0, r6, #48", "cmp r0, #9", "", "",
		"movs r5, #1", "ldr r0, [r7, #20]", "adds r0, r0, #1",
		"str r0, [r7, #20]", "",
	}
	if !armStateCaseCheckBody(body, i, 22, expect, []int{0, 3, 6, 12, 16}) {
		return nil, false
	}
	lMid, _ := armIsLabelName(body[i+3])
	lExp, _ := armIsLabelName(body[i+6])
	lNoDigit, _ := armIsLabelName(body[i+12])
	lInvalid, _ := armIsLabelName(body[i+16])
	t1, ok1 := armInsnText(body[i+1])
	t2, ok2 := armInsnText(body[i+2])
	t5, ok5 := armInsnText(body[i+5])
	t11, ok11 := armInsnText(body[i+11])
	t15, ok15 := armInsnText(body[i+15])
	t21, ok21 := armInsnText(body[i+21])
	if !ok1 || !ok2 || !ok5 || !ok11 || !ok15 || !ok21 {
		return nil, false
	}
	if armStripComment(t1) != "cmp r6, #69" {
		return nil, false
	}
	m2 := armStateCaseBeqRe.FindStringSubmatch(armStripComment(t2))
	m5 := armStateCaseBneRe.FindStringSubmatch(armStripComment(t5))
	m11 := armStateCaseBRe.FindStringSubmatch(armStripComment(t11))
	m15 := armStateCaseBlsRe.FindStringSubmatch(armStripComment(t15))
	m21 := armStateCaseBRe.FindStringSubmatch(armStripComment(t21))
	if m2 == nil || m5 == nil || m11 == nil || m15 == nil || m21 == nil ||
		m2[1] != lExp || m5[1] != lNoDigit ||
		m11[1] != m15[1] || m11[1] != m21[1] {
		return nil, false
	}
	lCommon := m11[1]
	lLoop, ok := armStateCaseLatch(body, lCommon)
	if !ok {
		return nil, false
	}
	labels := map[string]bool{entry: true, lMid: true, lExp: true, lNoDigit: true, lInvalid: true}
	if !armStateCaseNoExternalRefs(body, i, 22, entry, labels) {
		return nil, false
	}
	rep := []string{
		entry + ":",
		"\tsubs r0, r6, #48",
		"\tcmp r0, #9",
		"\tbhi " + lNoDigit,
		"\tadds r8, r8, #1",
		"\tb " + lLoop,
		lNoDigit + ":",
		"\tcmp r6, #69",
		"\tbeq " + lExp,
		"\tcmp r6, #101",
		"\tbne " + lInvalid,
		lExp + ":",
		"\tmovs r5, #3",
		"\tldr r0, [r7, #20]",
		"\tadds r0, r0, #1",
		"\tstr r0, [r7, #20]",
		"\tadds r8, r8, #1",
		"\tb " + lLoop,
		lInvalid + ":",
		"\tmovs r5, #1",
		"\tldr r0, [r7, #20]",
		"\tadds r0, r0, #1",
		"\tstr r0, [r7, #20]",
		"\tadds r8, r8, #1",
		"\tb " + lLoop,
	}
	return rep, true
}
