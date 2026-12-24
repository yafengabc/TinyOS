package native32

import (
	"os"
	"regexp"
	"strings"
)

// Optimise the inlined core_state_transition loop after the case bodies have
// been reordered:
//
//   - the per-character `cmp state,#1` exit check is redundant once every
//     transition that sets CORE_INVALID exits directly after advancing str;
//   - the NUL check no longer needs a taken branch over an unconditional b;
//   - the comma handler moves out of the fallthrough path.
//
// The header becomes:
//
//	ldrb char,[str]
//	cmp  char,#0; beq exit
//	cmp  char,#44; beq comma
//	cbz  state,start
//	<dispatch chain>
//	comma: adds str,str,#1; b exit
//
// Every invalid-transition block then advances str and jumps straight to exit
// (using a duplicated two-instruction latch for the shared case), and the
// shared CORE_START count path gets the same latched return.
//
// Kill switch: TOSCC_NO_ARMSTATEHEADER.

var (
	armSHLdrbRe   = regexp.MustCompile(`^ldrb (r(?:[0-9]|1[0-2])), \[(r(?:[0-9]|1[0-2]))\]$`)
	armSHCbnzRe   = regexp.MustCompile(`^cbnz (r(?:[0-9]|1[0-2])), (\.L\S+)$`)
	armSHBRe      = regexp.MustCompile(`^b (\.L\S+)$`)
	armSHCmpImmRe = regexp.MustCompile(`^cmp (r(?:[0-9]|1[0-2])), #([0-9]+)$`)
	armSHBeqRe    = regexp.MustCompile(`^beq (\.L\S+)$`)
	armSHBneRe    = regexp.MustCompile(`^bne (\.L\S+)$`)
	armSHCbzRe    = regexp.MustCompile(`^cbz (r(?:[0-9]|1[0-2])), (\.L\S+)$`)
	armSHAdds1Re  = regexp.MustCompile(`^adds (r(?:[0-9]|1[0-2])), (r(?:[0-9]|1[0-2])), #1$`)
	armSHLdrOff   = regexp.MustCompile(`^ldr (r(?:[0-9]|1[0-2])), \[(r(?:[0-9]|1[0-2])), #([0-9]+)\]$`)
	armSHLdrReg   = regexp.MustCompile(`^ldr (r(?:[0-9]|1[0-2])), \[(r(?:[0-9]|1[0-2]))\]$`)
	armSHAddsImm  = regexp.MustCompile(`^adds (r(?:[0-9]|1[0-2])), (r(?:[0-9]|1[0-2])), #([0-9]+)$`)
	armSHStrOff   = regexp.MustCompile(`^str (r(?:[0-9]|1[0-2])), \[(r(?:[0-9]|1[0-2])), #([0-9]+)\]$`)
	armSHStrReg   = regexp.MustCompile(`^str (r(?:[0-9]|1[0-2])), \[(r(?:[0-9]|1[0-2]))\]$`)
	armSHMovsImm  = regexp.MustCompile(`^movs (r(?:[0-9]|1[0-2])), #([0-9]+)$`)
)

func armOptimizeStateHeader(src string, wide bool) string {
	if !wide || os.Getenv("TOSCC_NO_ARMSTATEHEADER") != "" {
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
		out = append(out, armOptimizeStateHeaderFunc(lines[start:end])...)
		i = end
	}
	return strings.Join(out, "\n")
}

func armSHInsn(body []string, off int) (string, bool) {
	if off < 0 || off >= len(body) {
		return "", false
	}
	t, ok := armInsnText(body[off])
	if !ok {
		return "", false
	}
	return armStripComment(t), true
}

func armSHLabel(body []string, off int) (string, bool) {
	if off < 0 || off >= len(body) {
		return "", false
	}
	return armIsLabelName(body[off])
}

func armOptimizeStateHeaderFunc(body []string) []string {
	for i := 0; i+28 <= len(body); i++ {
		rep, lExit, lLoop, lCommon, rStr, rState, ok := armRewriteStateHeaderAt(body, i)
		if !ok {
			continue
		}
		out := make([]string, 0, len(body))
		out = append(out, body[:i]...)
		out = append(out, rep...)
		out = append(out, body[i+28:]...)
		if fixed, ok := armStateDirectExits(out, lExit, lLoop, lCommon, rStr, rState); ok {
			return fixed
		}
		return body
	}
	return body
}

func armRewriteStateHeaderAt(body []string, i int) ([]string, string, string, string, string, string, bool) {
	lLoop, ok := armSHLabel(body, i)
	if !ok {
		return nil, "", "", "", "", "", false
	}
	// 1 ldrb char,[str]
	t1, ok := armSHInsn(body, i+1)
	if !ok {
		return nil, "", "", "", "", "", false
	}
	m1 := armSHLdrbRe.FindStringSubmatch(t1)
	if m1 == nil {
		return nil, "", "", "", "", "", false
	}
	rChar, rStr := m1[1], m1[2]
	// 2 cbnz char, lEnd; 3 b lExit
	t2, ok2 := armSHInsn(body, i+2)
	t3, ok3 := armSHInsn(body, i+3)
	m2 := armSHCbnzRe.FindStringSubmatch(t2)
	m3 := armSHBRe.FindStringSubmatch(t3)
	if !ok2 || !ok3 || m2 == nil || m3 == nil || m2[1] != rChar {
		return nil, "", "", "", "", "", false
	}
	lEnd, lExit := m2[2], m3[1]
	if _, ok := armSHLabel(body, i+4); !ok {
		return nil, "", "", "", "", "", false
	}
	if lbl, _ := armSHLabel(body, i+4); lbl != lEnd {
		return nil, "", "", "", "", "", false
	}
	// 5 cmp state,#1; 6 beq lExit
	t5, ok5 := armSHInsn(body, i+5)
	t6, ok6 := armSHInsn(body, i+6)
	m5 := armSHCmpImmRe.FindStringSubmatch(t5)
	m6 := armSHBeqRe.FindStringSubmatch(t6)
	if !ok5 || !ok6 || m5 == nil || m6 == nil || m5[2] != "1" || m6[1] != lExit {
		return nil, "", "", "", "", "", false
	}
	rState := m5[1]
	// 7 lMid; 8 cmp char,#44; 9 bne lDispatch
	if _, ok := armSHLabel(body, i+7); !ok {
		return nil, "", "", "", "", "", false
	}
	lMid, _ := armSHLabel(body, i+7)
	t8, ok8 := armSHInsn(body, i+8)
	t9, ok9 := armSHInsn(body, i+9)
	m8 := armSHCmpImmRe.FindStringSubmatch(t8)
	m9 := armSHBneRe.FindStringSubmatch(t9)
	if !ok8 || !ok9 || m8 == nil || m9 == nil || m8[1] != rChar || m8[2] != "44" {
		return nil, "", "", "", "", "", false
	}
	lDispatch := m9[1]
	// 10 lComma; 11 adds str,str,#1; 12 b lExit
	lComma, ok := armSHLabel(body, i+10)
	if !ok {
		return nil, "", "", "", "", "", false
	}
	t11, ok11 := armSHInsn(body, i+11)
	t12, ok12 := armSHInsn(body, i+12)
	m11 := armSHAdds1Re.FindStringSubmatch(t11)
	m12 := armSHBRe.FindStringSubmatch(t12)
	if !ok11 || !ok12 || m11 == nil || m11[1] != rStr || m12 == nil || m12[1] != lExit {
		return nil, "", "", "", "", "", false
	}
	// 13 lDispatch; 14 cbz state,lStart
	if lbl, ok := armSHLabel(body, i+13); !ok || lbl != lDispatch {
		return nil, "", "", "", "", "", false
	}
	t14, ok := armSHInsn(body, i+14)
	if !ok {
		return nil, "", "", "", "", "", false
	}
	if armSHCbzRe.FindStringSubmatch(t14) == nil {
		return nil, "", "", "", "", "", false
	}
	// 15..26 six cmp/beq pairs, 27 b lCommon.
	pairs := make([]string, 0, 12)
	seen := map[string]bool{}
	cbz := armSHCbzRe.FindStringSubmatch(t14)
	if cbz[1] != rState {
		return nil, "", "", "", "", "", false
	}
	lStart := cbz[2]
	for k := 0; k < 6; k++ {
		tc, okc := armSHInsn(body, i+15+2*k)
		tb, okb := armSHInsn(body, i+16+2*k)
		mc := armSHCmpImmRe.FindStringSubmatch(tc)
		mb := armSHBeqRe.FindStringSubmatch(tb)
		if !okc || !okb || mc == nil || mb == nil || mc[1] != rState || mc[2] == "0" || mc[2] == "1" || seen[mc[2]] {
			return nil, "", "", "", "", "", false
		}
		seen[mc[2]] = true
		pairs = append(pairs, "\t"+tc, "\t"+tb)
	}
	t27, ok27 := armSHInsn(body, i+27)
	m27 := armSHBRe.FindStringSubmatch(t27)
	if !ok27 || m27 == nil {
		return nil, "", "", "", "", "", false
	}
	lCommon := m27[1]
	// All referenced labels must exist; removed labels must not be targeted
	// from outside the header slice.
	present := map[string]bool{}
	for _, line := range body {
		if n, ok := armIsLabelName(line); ok {
			present[n] = true
		}
	}
	for _, lbl := range []string{lExit, lCommon, lStart} {
		if !present[lbl] {
			return nil, "", "", "", "", "", false
		}
	}
	removed := map[string]bool{lEnd: true, lMid: true, lDispatch: true}
	labels := map[string]bool{lLoop: true, lComma: true, lEnd: true, lMid: true, lDispatch: true, lExit: true, lCommon: true}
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
		if j < i || j >= i+28 {
			if removed[target] {
				return nil, "", "", "", "", "", false
			}
		}
	}
	lNear := lLoop + "_near"
	for present[lNear] {
		lNear += "x"
	}
	rep := []string{
		lLoop + ":",
		"\tldrb " + rChar + ", [" + rStr + "]",
		"\tcbz " + rChar + ", " + lNear,
		"\tcmp " + rChar + ", #44",
		"\tbeq " + lComma,
		"\t" + t14,
	}
	rep = append(rep, pairs...)
	rep = append(rep,
		"\tb "+lCommon,
		lComma+":",
		"\tadds "+rStr+", "+rStr+", #1",
		"\tb "+lExit,
		lNear+":",
		"\tb "+lExit,
	)
	return rep, lExit, lLoop, lCommon, rStr, rState, true
}

func armStateDirectExits(body []string, lExit, lLoop, lCommon, rStr, rState string) ([]string, bool) {
	// First handle the CORE_START invalid path, which falls into the shared
	// START count-update block.
	for k := 0; k < len(body); k++ {
		t, ok := armSHInsn(body, k)
		if !ok {
			continue
		}
		m, ok := armSHMovsParse(t)
		if !ok || m[1] != rState || m[2] != "1" {
			continue
		}
		// movs state,#1; count[INVALID]++; lStartCount: count[START]++;
		// b lCommon
		if k+8 >= len(body) {
			continue
		}
		l1, ok1 := armSHInsn(body, k+1)
		l2, ok2 := armSHInsn(body, k+2)
		l3, ok3 := armSHInsn(body, k+3)
		_, okL := armSHLabel(body, k+4)
		l5, ok5 := armSHInsn(body, k+5)
		l6, ok6 := armSHInsn(body, k+6)
		l7, ok7 := armSHInsn(body, k+7)
		l8, ok8 := armSHInsn(body, k+8)
		m1 := armSHLdrOff.FindStringSubmatch(l1)
		m2 := armSHAddsImm.FindStringSubmatch(l2)
		m3 := armSHStrOff.FindStringSubmatch(l3)
		m5 := armSHLdrReg.FindStringSubmatch(l5)
		m6 := armSHAddsImm.FindStringSubmatch(l6)
		m7 := armSHStrReg.FindStringSubmatch(l7)
		off0 := ""
		if m7 != nil {
			off0 = m7[2]
		} else {
			m7 = armSHStrOff.FindStringSubmatch(l7)
			if m7 != nil && m7[3] == "0" {
				off0 = m7[2]
			} else {
				m7 = nil
			}
		}
		m8 := armSHBRe.FindStringSubmatch(l8)
		if !(ok1 && ok2 && ok3 && okL && ok5 && ok6 && ok7 && ok8) ||
			m1 == nil || m2 == nil || m3 == nil || m5 == nil || m6 == nil || m7 == nil || m8 == nil ||
			m1[3] != "4" || m1[1] != m2[1] || m2[1] != m2[2] || m2[3] != "1" ||
			m3[1] != m1[1] || m3[2] != m1[2] || m3[3] != "4" ||
			m5[2] != m1[2] || m5[1] != m6[1] || m6[1] != m6[2] || m6[3] != "1" ||
			m7[1] != m5[1] || off0 != m5[2] || m8[1] != lCommon {
			continue
		}
		lStartCount, _ := armSHLabel(body, k+4)
		rTmp, rCount := m1[1], m1[2]
		out := make([]string, 0, len(body)+4)
		out = append(out, body[:k]...)
		out = append(out,
			"\tmovs "+rState+", #1",
			"\tldr "+rTmp+", ["+rCount+", #4]",
			"\tadds "+rTmp+", "+rTmp+", #1",
			"\tstr "+rTmp+", ["+rCount+", #4]",
			"\tldr "+rTmp+", ["+rCount+"]",
			"\tadds "+rTmp+", "+rTmp+", #1",
			"\tstr "+rTmp+", ["+rCount+"]",
			"\tadds "+rStr+", "+rStr+", #1",
			"\tb "+lExit,
			lStartCount+":",
			"\tldr "+rTmp+", ["+rCount+"]",
			"\tadds "+rTmp+", "+rTmp+", #1",
			"\tstr "+rTmp+", ["+rCount+"]",
			"\tadds "+rStr+", "+rStr+", #1",
			"\tb "+lLoop,
		)
		out = append(out, body[k+9:]...)
		body = out
		break
	}
	// Remaining invalid blocks end either in the duplicated latch
	// (adds str; b loop) or in b common.
	for k := 0; k < len(body); k++ {
		t, ok := armSHInsn(body, k)
		if !ok {
			continue
		}
		m, ok := armSHMovsParse(t)
		if !ok || m[1] != rState || m[2] != "1" {
			continue
		}
		// Find the end of this straight-line count-update block.
		j := k + 1
		for j < len(body) {
			tj, ok := armSHInsn(body, j)
			if !ok {
				break
			}
			f := strings.Fields(armStripComment(tj))
			if len(f) > 0 && (f[0] == "b" || armCondMnemonics[f[0]]) {
				break
			}
			j++
		}
		if j >= len(body) {
			return nil, false
		}
		tj, _ := armSHInsn(body, j)
		fj := strings.Fields(armStripComment(tj))
		if len(fj) != 2 || fj[0] != "b" {
			return nil, false
		}
		if fj[1] == lExit {
			continue
		}
		if fj[1] == lCommon {
			// Insert adds str / b exit before this block's branch.
			out := make([]string, 0, len(body)+1)
			out = append(out, body[:j]...)
			out = append(out, "\tadds "+rStr+", "+rStr+", #1", "\tb "+lExit)
			out = append(out, body[j+1:]...)
			body = out
			k = j + 1
			continue
		}
		if fj[1] == lLoop && j >= k+2 {
			prev, okPrev := armSHInsn(body, j-1)
			mp := armSHAdds1Re.FindStringSubmatch(prev)
			if okPrev && mp != nil && mp[1] == rStr && mp[2] == rStr {
				body[j] = "\tb " + lExit
				continue
			}
		}
		return nil, false
	}
	return body, true
}

func armSHMovsParse(t string) ([]string, bool) {
	m := armSHMovsImm.FindStringSubmatch(t)
	if m == nil {
		return nil, false
	}
	return m, true
}
