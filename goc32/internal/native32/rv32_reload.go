package native32

import (
	"os"
	"strings"
)

// The list benchmark walks a node and then tests its link:
//
//	lw   a4, 0(s2)
//	beqz a4, .L6
// .L10:
//	lw   s0, 0(s2)      <- the same word, loaded again
//
// The branch only tests the word that is still in the register, the address
// has not changed and the label has a single predecessor (this branch), so the
// second load is a copy.  core_bench_list runs this over the whole list, so it
// is one load per node per call.

func rv32FoldReloadAfterBranch(lines []string) []string {
	if os.Getenv("TOSCC_NO_RELOAD") != "" {
		return lines
	}
	preds := rv32LabelPreds(lines)
	for i := 1; i+2 < len(lines); i++ {
		pre, c, ok := rv32Body(lines[i-1])
		if !ok || c != "" {
			continue
		}
		ldop, ldval, ldbase, ldoff, ok := rv32SplitMem(pre)
		if !ok || ldop != "lw" {
			continue
		}
		br, c, ok := rv32Body(lines[i])
		if !ok || c != "" {
			continue
		}
		bop, bo := rv32Operands(br)
		if bop != "beqz" && bop != "bnez" {
			continue
		}
		if len(bo) != 2 || !sameReg(bo[0], ldval) {
			continue
		}
		label, ok := rv32AsmLabel(lines[i+1])
		// The label has to sit on the fallthrough side, with no branch of its
		// own naming it: the branch above is the only way in.
		if !ok || label == bo[1] || preds[label] != 0 {
			continue
		}
		cur, c, ok := rv32Body(lines[i+2])
		if !ok || c != "" {
			continue
		}
		op, dval, dbase, doff, ok := rv32SplitMem(cur)
		if !ok || op != ldop || doff != ldoff || !sameReg(dbase, ldbase) {
			continue
		}
		var rep []string
		if !sameReg(dval, ldval) {
			rep = []string{"\tmv " + dval + ", " + ldval}
		}
		head := append([]string{}, lines[:i+2]...)
		head = append(head, rep...)
		lines = append(head, lines[i+3:]...)
	}
	return lines
}

// rv32LabelPreds counts how many branches in the body name each label; the
// fallthrough edge from the previous block is not counted, so a count of one
// means the only way into the label is that single branch.
func rv32LabelPreds(lines []string) map[string]int {
	preds := map[string]int{}
	for _, ln := range lines {
		b, _, ok := rv32Body(ln)
		if !ok {
			continue
		}
		op, o := rv32Operands(b)
		switch op {
		case "j", "beq", "bne", "beqz", "bnez", "blt", "bge", "bltu", "bgeu",
			"blez", "bgez", "bltz", "bgtz", "ble", "bgt", "bleu", "bgtu":
			if len(o) > 0 {
				preds[o[len(o)-1]]++
			}
		}
	}
	return preds
}

// rv32AsmLabel reports the name of a whole-line label such as `.Lfoo_L10:`.
func rv32AsmLabel(line string) (string, bool) {
	t := strings.TrimSpace(line)
	if len(t) < 3 || t[0] != '.' || !strings.HasSuffix(t, ":") {
		return "", false
	}
	if strings.ContainsAny(t, " \t") {
		return "", false
	}
	return t[:len(t)-1], true
}
