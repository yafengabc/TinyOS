package native32

import (
	"os"
	"regexp"
	"strings"
)

// A conditional branch to the very next label after an unconditional jump:
//
//	b<cc> Lskip
//	b     Ltarget
//	Lskip:
//
// is a branch-over-branch.  Invert the condition and target Ltarget directly:
//
//	b<!cc> Ltarget
//	Lskip:
//
// Both paths preserve the flags and the Lskip label remains available to any
// other reference.  cbz/cbnz are left alone: they have no wide encoding, so
// inverting one over a far jump would move a 16-bit branch out of range.
//
// Kill switch: TOSCC_NO_ARMBRFOLD.

var (
	armBrFoldCondRe = regexp.MustCompile(`^(b[a-z]{2}) (\.L\S+)$`)
	armBrFoldBRe    = regexp.MustCompile(`^b (\.L\S+)$`)
)

var armBrInvert = map[string]string{
	"beq": "bne", "bne": "beq",
	"bcs": "bcc", "bhs": "blo", "bcc": "bcs", "blo": "bhs",
	"bmi": "bpl", "bpl": "bmi",
	"bvs": "bvc", "bvc": "bvs",
	"bhi": "bls", "bls": "bhi",
	"bge": "blt", "blt": "bge",
	"bgt": "ble", "ble": "bgt",
}

func armFoldBranchPairs(src string, wide bool) string {
	if !wide || os.Getenv("TOSCC_NO_ARMBRFOLD") != "" {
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
		out = append(out, armFoldBranchPairsFunc(lines[start:end])...)
		i = end
	}
	return strings.Join(out, "\n")
}

func armFoldBranchPairsFunc(body []string) []string {
	for pass := 0; pass < 16; pass++ {
		changed := false
		out := make([]string, 0, len(body))
		for i := 0; i < len(body); {
			if i+2 < len(body) {
				t0, ok0 := armInsnText(body[i])
				t1, ok1 := armInsnText(body[i+1])
				lbl, okL := armIsLabelName(body[i+2])
				if ok0 && ok1 && okL {
					s0 := armStripComment(t0)
					s1 := armStripComment(t1)
					m1 := armBrFoldBRe.FindStringSubmatch(s1)
					if m1 != nil {
						if m := armBrFoldCondRe.FindStringSubmatch(s0); m != nil {
							inv, ok := armBrInvert[m[1]]
							if ok && m[2] == lbl {
								out = append(out, "\t"+inv+" "+m1[1])
								out = append(out, body[i+2])
								i += 3
								changed = true
								continue
							}
						}
					}
				}
			}
			out = append(out, body[i])
			i++
		}
		body = out
		if !changed {
			break
		}
	}
	return body
}
