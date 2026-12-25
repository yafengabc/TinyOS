package native32

import "strings"

// rv32FoldNeg folds a zero materialisation followed by a subtraction from it:
//
//	li  a4, 0
//	sub a4, a4, a0
//
// into `sub a4, zero, a0`.  The pair appears when the emitter computes unary
// negation through the generic binary `sub` path after leaf-register
// promotion exposes the zero constant.  The transformation is local and only
// applies when the subtrahend is not the destination itself (which would
// read the value that `li` just overwrote in the original sequence).
func rv32FoldNeg(lines []string) []string {
	out := make([]string, 0, len(lines))
	for i := 0; i < len(lines); i++ {
		body, comment, ok := rv32Body(lines[i])
		if !ok || comment != "" {
			out = append(out, lines[i])
			continue
		}
		f := strings.Fields(strings.ReplaceAll(body, ",", " "))
		if len(f) == 3 && f[0] == "li" && f[2] == "0" && rv32Reg.MatchString(f[1]) {
			d := f[1]
			if i+1 < len(lines) {
				body2, comment2, ok2 := rv32Body(lines[i+1])
				if ok2 && comment2 == "" {
					f2 := strings.Fields(strings.ReplaceAll(body2, ",", " "))
					if len(f2) == 4 && f2[0] == "sub" && sameReg(f2[1], d) &&
						sameReg(f2[2], d) && !sameReg(f2[3], d) && !sameReg(f2[3], "zero") {
						out = append(out, "\tsub "+d+", zero, "+f2[3])
						i++
						continue
					}
				}
			}
		}
		out = append(out, lines[i])
	}
	return out
}
