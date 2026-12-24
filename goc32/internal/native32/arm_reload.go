package native32

import (
	"os"
	"regexp"
	"strings"
)

// A loop often loads the next byte once for the loop test and again for the
// switch body, with only a compare/branch between:
//
//	.L1:
//		ldrb r0, [r8]
//		cbnz r0, .L5
//		b .L4
//	.L5:
//		cmp r5, #1
//		bne .L2
//		b .L4
//	.L2:
//		ldrb r6, [r8]
//
// The single predecessor of .L2 and .L5 is the test just above, and r0 is a
// volatile scratch whose value dies at those labels.  Load straight into r6 at
// the top, test r6, and delete the second load: one fewer load per character
// in CoreMark's state machine without changing the control-flow layout.
//
// Kill switch: TOSCC_NO_ARMRELOAD.

var armRedundantLoadRe = regexp.MustCompile(`^(ldrb|ldrh|ldr|ldrsb|ldrsh) (r(?:[0-9]|1[0-2])), \[(r(?:[0-9]|1[0-2]))\]$`)
var armCbnzRe = regexp.MustCompile(`^cbnz (r(?:[0-9]|1[0-2])), (\.L\S+)$`)
var armBccAnyRe = regexp.MustCompile(`^(beq|bne|bhs|blo|bgt|ble|bge|blt|bhi|bls) (\.L\S+)$`)

func armEliminateRedundantLoad(src string) string {
	if os.Getenv("TOSCC_NO_ARMRELOAD") != "" {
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
		out = append(out, armRedundantLoadFunc(lines[start:end])...)
		i = end
	}
	return strings.Join(out, "\n")
}

func armRedundantLoadFunc(body []string) []string {
	for pass := 0; pass < 16; pass++ {
		labels := map[string]int{}
		refs := map[string]int{}
		for i, line := range body {
			if name, ok := armIsLabelName(line); ok {
				labels[name] = i
			}
		}
		for _, line := range body {
			t, ok := armInsnText(line)
			if !ok {
				continue
			}
			f := strings.Fields(armStripComment(t))
			if len(f) == 0 {
				continue
			}
			switch {
			case f[0] == "b" || f[0] == "cbz" || f[0] == "cbnz" || armCondMnemonics[f[0]]:
				refs[f[len(f)-1]]++
			}
		}
		changed := false
		for i := 0; i+4 < len(body); i++ {
			t0, ok0 := armInsnText(body[i])
			if !ok0 {
				continue
			}
			m0 := armRedundantLoadRe.FindStringSubmatch(armStripComment(t0))
			if m0 == nil {
				continue
			}
			op, ra, rb := m0[1], m0[2], m0[3]
			if !armVolatile(ra) {
				continue
			}
			t1, ok1 := armInsnText(body[i+1])
			if !ok1 {
				continue
			}
			cn := armCbnzRe.FindStringSubmatch(armStripComment(t1))
			if cn == nil || cn[1] != ra {
				continue
			}
			l1 := cn[2]
			t2, ok2 := armInsnText(body[i+2])
			if !ok2 {
				continue
			}
			b2 := strings.Fields(armStripComment(t2))
			if len(b2) != 2 || b2[0] != "b" || !strings.HasPrefix(b2[1], ".L") {
				continue
			}
			exit1 := b2[1]
			if i+3 >= len(body) || strings.TrimSpace(body[i+3]) != l1+":" {
				continue
			}
			if refs[l1] != 1 {
				continue
			}
			// Between L1 and the conditional branch to L2: straight-line
			// flag ALU only, no memory access, call, or register rB write.
			good := true
			j := i + 4
			var condTarget string
			for ; j < len(body); j++ {
				tj, ok := armInsnText(body[j])
				if !ok {
					good = false
					break
				}
				bj := armStripComment(tj)
				if m := armBccAnyRe.FindStringSubmatch(bj); m != nil {
					condTarget = m[2]
					break
				}
				f := strings.Fields(bj)
				if len(f) == 0 {
					good = false
					break
				}
				if armHoistBranchLike(f[0]) || f[0] == "bl" || strings.Contains(bj, "[") ||
					armWrites(bj) == rb || armHasReg(bj, rb) {
					good = false
					break
				}
			}
			if !good || condTarget == "" || j+2 >= len(body) {
				continue
			}
			// After the conditional branch must be the exit branch, then L2.
			tb, okb := armInsnText(body[j+1])
			if !okb {
				continue
			}
			bb := strings.Fields(armStripComment(tb))
			if len(bb) != 2 || bb[0] != "b" || bb[1] == condTarget {
				continue
			}
			exit2 := bb[1]
			if strings.TrimSpace(body[j+2]) != condTarget+":" {
				continue
			}
			if refs[condTarget] != 1 {
				continue
			}
			k := j + 3
			if k >= len(body) {
				continue
			}
			tk, okk := armInsnText(body[k])
			if !okk {
				continue
			}
			mk := armRedundantLoadRe.FindStringSubmatch(armStripComment(tk))
			if mk == nil || mk[1] != op || mk[3] != rb {
				continue
			}
			rd := mk[2]
			if rd == ra {
				continue
			}
			// The new destination may not be touched before the old load
			// point.  The old volatile test register may be overwritten on
			// the way, but must not be read: its load disappears.
			raLive := true
			for p := i + 2; p < k; p++ {
				tp, okp := armInsnText(body[p])
				if !okp {
					continue
				}
				bp := armStripComment(tp)
				if armHasReg(bp, rd) {
					good = false
					break
				}
				if raLive {
					if armReadsReg(bp, ra) {
						good = false
						break
					}
					if armWrites(bp) == ra {
						raLive = false
					}
				}
			}
			if !good {
				continue
			}
			// The exit path must reach a return without reading the old
			// value of rA or the newly-loaded rD.  Anything other than a
			// straight line into a return is rejected.
			checkExit := func(lbl string) bool {
				pos, found := labels[lbl]
				if !found {
					return false
				}
				for p := pos + 1; p < len(body); p++ {
					tp, ok := armInsnText(body[p])
					if !ok {
						if strings.TrimSpace(body[p]) == "" {
							continue
						}
						if _, isLab := armIsLabelName(body[p]); isLab {
							continue
						}
						return false
					}
					bp := armStripComment(tp)
					f := strings.Fields(bp)
					if len(f) == 0 {
						continue
					}
					switch f[0] {
					case "pop":
						if strings.Contains(bp, "pc") {
							return true
						}
						continue
					case "bx":
						if len(f) == 2 && f[1] == "lr" {
							return true
						}
						return false
					}
					if armHoistBranchLike(f[0]) || f[0] == "bl" || f[0] == "blx" {
						return false
					}
					if armHasReg(bp, rd) || armReadsReg(bp, ra) {
						return false
					}
				}
				return false
			}
			if !checkExit(exit1) || !checkExit(exit2) {
				continue
			}
			newLoad := "\t" + op + " " + rd + ", [" + rb + "]"
			newTest := "\tcbnz " + rd + ", " + l1
			out := make([]string, 0, len(body))
			out = append(out, body[:i]...)
			out = append(out, newLoad, newTest)
			out = append(out, body[i+2:k]...)
			out = append(out, body[k+1:]...)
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
