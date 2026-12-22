package native32

import (
	"os"
	"strings"
)

// rv32DropUnusedSaves removes a prologue save and its epilogue restore for a
// callee-saved register the body no longer touches.
//
// The register allocator decides the callee-saved set before the late passes run;
// once a copy is folded into a call's argument register, the value that forced
// an s-register can end up with no use at all, and the function keeps paying two
// memory accesses per call for it.  A register that appears exactly twice in the
// function -- the `sw` into the frame and the `lw` back out -- is provably unused.
func rv32DropUnusedSaves(lines []string) []string {
	if os.Getenv("TOSCC_NO_DROPSAVE") != "" {
		return lines
	}
	count := map[string]int{}
	slot := map[string][2]string{} // register -> {store line, load line}
	for _, line := range lines {
		body, _, ok := rv32Body(line)
		if !ok {
			continue
		}
		f := rv32AsmFields(body)
		if len(f) < 3 {
			continue
		}
		for _, tok := range f[1:] {
			r := canonReg(tok)
			if !rv32IsReg(r) || !isCalleeSavedReg(r) || !strings.HasPrefix(r, "s") {
				continue
			}
			count[r]++
			if (f[0] == "sw" || f[0] == "lw") && canonReg(f[1]) == r && strings.HasSuffix(f[2], "(sp)") {
				cur := slot[r]
				if f[0] == "sw" {
					cur[0] = body
				} else {
					cur[1] = body
				}
				slot[r] = cur
			}
		}
	}
	drop := map[string]bool{}
	for r, n := range count {
		if n == 2 && slot[r][0] != "" && slot[r][1] != "" {
			drop[r] = true
		}
	}
	if len(drop) == 0 {
		return lines
	}
	out := make([]string, 0, len(lines))
	for _, line := range lines {
		body, _, ok := rv32Body(line)
		if ok {
			f := rv32AsmFields(body)
			if len(f) >= 3 && (f[0] == "sw" || f[0] == "lw") &&
				drop[canonReg(f[1])] && strings.HasSuffix(f[2], "(sp)") {
				continue
			}
		}
		out = append(out, line)
	}
	return out
}
