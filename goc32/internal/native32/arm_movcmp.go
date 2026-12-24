package native32

import (
	"os"
	"regexp"
	"strings"
)

// mov rD,rS; cmp rD,#0; b<eq/ne> L  ->  movs rD,rS; b<eq/ne> L.
//
// MOVS sets N/Z from the moved value, exactly the flags the following
// equality branch needs.  It does not set C/V like CMP, so require both the
// fallthrough and branch-target paths to reach a flag writer, call, branch or
// return before any flag consumer.
//
// Kill switch: TOSCC_NO_ARMMOVCMP.

var (
	armMCMovRe = regexp.MustCompile(`^mov (r[0-7]), (r[0-7])$`)
	armMCCmpRe = regexp.MustCompile(`^cmp (r[0-7]), #0$`)
	armMCBrRe  = regexp.MustCompile(`^(beq|bne) (\.L\S+)$`)
)

func armFlagsDeadFrom(lines []string, start int) bool {
	for j := start; j < len(lines); j++ {
		t, ok := armInsnText(lines[j])
		if !ok {
			continue
		}
		f := strings.Fields(armStripComment(t))
		if len(f) == 0 {
			continue
		}
		mn := f[0]
		if strings.HasPrefix(mn, "it") {
			return false
		}
		if armCondMnemonics[mn] || mn == "cbz" || mn == "cbnz" {
			return false
		}
		if mn == "b" || mn == "bx" || mn == "bl" || mn == "blx" {
			return true
		}
		if len(f) >= 2 && strings.Contains(f[1], "pc") {
			return true
		}
		if mn == "adcs" || mn == "sbcs" || mn == "rscs" {
			return false
		}
		switch mn {
		case "cmp", "cmn", "tst", "teq",
			"adds", "subs", "ands", "orrs", "eors", "bics", "mvns",
			"lsls", "lsrs", "asrs", "movs", "muls", "negs", "rsbs":
			return true
		}
		if len(mn) >= 5 {
			if _, ok := armBrInvert["b"+mn[len(mn)-2:]]; ok {
				return false
			}
		}
	}
	return true
}

func armFoldMovCmpBranches(src string, wide bool) string {
	if !wide || os.Getenv("TOSCC_NO_ARMMOVCMP") != "" {
		return src
	}
	lines := strings.Split(src, "\n")
	labelPos := map[string]int{}
	for i, line := range lines {
		if n, ok := armIsLabelName(line); ok {
			labelPos[n] = i
		}
	}
	out := make([]string, 0, len(lines))
	for i := 0; i < len(lines); i++ {
		if i+2 < len(lines) {
			t0, ok0 := armInsnText(lines[i])
			t1, ok1 := armInsnText(lines[i+1])
			t2, ok2 := armInsnText(lines[i+2])
			if ok0 && ok1 && ok2 {
				m0 := armMCMovRe.FindStringSubmatch(armStripComment(t0))
				m1 := armMCCmpRe.FindStringSubmatch(armStripComment(t1))
				m2 := armMCBrRe.FindStringSubmatch(armStripComment(t2))
				if m0 != nil && m1 != nil && m2 != nil && m0[1] == m1[1] {
					if pos, found := labelPos[m2[2]]; found &&
						armFlagsDeadFrom(lines, i+3) &&
						armFlagsDeadFrom(lines, pos+1) {
						// Avoid an IT block: a MOV inside IT cannot be
						// rewritten to a flag-setting MOVS.
						prevIT := false
						if i > 0 {
							if pt, ok := armInsnText(lines[i-1]); ok {
								pf := strings.Fields(armStripComment(pt))
								prevIT = len(pf) > 0 && strings.HasPrefix(pf[0], "it")
							}
						}
						if !prevIT {
							out = append(out, "\tmovs "+m0[1]+", "+m0[2])
							i++ // drop cmp; keep branch at i+1
							continue
						}
					}
				}
			}
		}
		out = append(out, lines[i])
	}
	return strings.Join(out, "\n")
}
