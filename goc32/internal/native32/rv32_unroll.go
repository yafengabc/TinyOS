package native32

import (
	"fmt"
	"strconv"
	"strings"
)

// rv32UnrollLoops unrolls simple rotated counted loops after RV32 rotation,
// pointerization and constant hoisting.  A fast grouped loop runs `factor`
// bodies per guard check with a scalar tail loop for the remainder:
//
//	H: bge i, bound, exit
//	F: body
//	L: addi i, i, 1
//	   blt i, bound, F
//	exit:
//
// becomes a guarded group of factor copies, an unconditional edge back to the
// guard, and a scalar tail.  Both single-branch headers and the
// `slti/slt tmp, i, bound; beqz tmp, exit` header shape are recognized.
// Anything with control flow inside the body, a call, or an externally
// referenced latch is left alone.

func rv32UnrollLoops(lines []string) []string {
	return rv32UnrollLoopsLimit(lines, 16)
}

// rv32UnrollLoopsLimit is rv32UnrollLoops with a maximum group factor; zero
// leaves every loop rolled for size-oriented builds.
func rv32UnrollLoopsLimit(lines []string, maxFactor int) []string {
	if maxFactor <= 0 {
		return lines
	}
	labels := map[string]bool{}
	for _, l := range lines {
		if name, ok := armIsLabelName(l); ok {
			labels[name] = true
		}
	}
	out := make([]string, 0, len(lines)+32)
	for i := 0; i < len(lines); i++ {
		H, ok := armIsLabelName(lines[i])
		if !ok || H == "" {
			out = append(out, lines[i])
			continue
		}
		// Find the block label F and the instructions between H and F.
		hEnd := -1
		for j := i + 1; j < len(lines); j++ {
			if _, ok := armIsLabelName(lines[j]); ok {
				hEnd = j
				break
			}
		}
		if hEnd < 0 {
			out = append(out, lines[i])
			continue
		}
		var hIns []string
		good := true
		for j := i + 1; j < hEnd; j++ {
			ib, _, ok := rv32Body(lines[j])
			if !ok {
				if strings.TrimSpace(lines[j]) == "" {
					continue
				}
				good = false
				break
			}
			hIns = append(hIns, ib)
		}
		F, okF := armIsLabelName(lines[hEnd])
		if !good || !okF || F == "" || len(hIns) == 0 || len(hIns) > 2 {
			out = append(out, lines[i])
			continue
		}
		if rep, consumed, ok := rv32TryUnroll(lines, hEnd, F, hIns, labels, maxFactor); ok {
			out = append(out, lines[i:hEnd+1]...)
			out = append(out, rep...)
			i = consumed
			continue
		}
		out = append(out, lines[i])
	}
	return out
}

type rv32UnrollCond struct {
	direct   bool
	cc       string // direct: exit branch mnemonic
	args     string // direct: "i, bound"
	lhs, rhs string
	// setup shape
	setupLine string
	setupOp   string
	setupDst  string
	boundImm  string // nonempty when slti immediate
	boundReg  string
	idxReg    string
}

func rv32TryUnroll(lines []string, hEnd int, F string, hIns []string, labels map[string]bool, maxFactor int) ([]string, int, bool) {
	if rv32BranchTargets(lines, F) != 1 {
		return nil, 0, false
	}
	var cond rv32UnrollCond
	if len(hIns) == 1 {
		cc, args, _, ok := rv32SplitCondBranch(hIns[0])
		if !ok {
			return nil, 0, false
		}
		parts := splitArgs2(args)
		if len(parts) != 2 || !rv32IsReg(parts[0]) || !rv32IsReg(parts[1]) {
			return nil, 0, false
		}
		cond = rv32UnrollCond{direct: true, cc: cc, args: args, lhs: parts[0], rhs: parts[1], idxReg: parts[0], boundReg: parts[1]}
	} else {
		setup := hIns[0]
		bop, bargs, exitT, ok := rv32SplitCondBranch(hIns[1])
		if !ok || (bop != "beqz" && bop != "bnez") {
			return nil, 0, false
		}
		_ = exitT
		if bop != "beqz" {
			return nil, 0, false
		}
		op, dst, a, b, ok := rv32ParseSlt(setup)
		if !ok || strings.TrimSpace(bargs) != dst {
			return nil, 0, false
		}
		cond = rv32UnrollCond{
			direct: false, setupLine: setup, setupOp: op, setupDst: dst,
			lhs: a, rhs: b, idxReg: a,
		}
		if rv32IsReg(b) {
			cond.boundReg = b
		} else {
			cond.boundImm = b
		}
	}
	// Recover the header exit target (the last instruction is the branch).
	_, _, exitT, ok := rv32SplitCondBranch(hIns[len(hIns)-1])
	if !ok || exitT == "" {
		return nil, 0, false
	}
	// Locate the latch label after the straight-line body.
	lPos := -1
	for j := hEnd + 1; j < len(lines); j++ {
		if _, ok := armIsLabelName(lines[j]); ok {
			lPos = j
			break
		}
	}
	if lPos < 0 {
		return nil, 0, false
	}
	var body []string
	var bodyCmt []string
	for j := hEnd + 1; j < lPos; j++ {
		ib, cmt, ok := rv32Body(lines[j])
		if !ok {
			if strings.TrimSpace(lines[j]) == "" {
				continue
			}
			return nil, 0, false
		}
		mn := strings.Fields(ib)[0]
		if rv32BlockEndsFlow(mn) || mn == "ecall" || mn == "ebreak" || mn == "fence" {
			return nil, 0, false
		}
		body = append(body, ib)
		// The comment carries the pool tag ("# goc32pool"), which the register
		// promotion needs to recognise a frame-pool value after unrolling.
		bodyCmt = append(bodyCmt, cmt)
	}
	if len(body) == 0 || len(body) > 24 {
		return nil, 0, false
	}
	latchLabel, ok := armIsLabelName(lines[lPos])
	if !ok || rv32BranchTargets(lines, latchLabel) != 0 {
		return nil, 0, false
	}
	// Collect latch instructions through the back branch to F.
	var lIns []string
	backLine := -1
	for j := lPos + 1; j < len(lines); j++ {
		ib, _, ok := rv32Body(lines[j])
		if !ok {
			if strings.TrimSpace(lines[j]) == "" {
				continue
			}
			return nil, 0, false
		}
		lIns = append(lIns, ib)
		if _, _, t, ok := rv32SplitCondBranch(ib); ok {
			if t != F {
				return nil, 0, false
			}
			backLine = j
			break
		}
		if rv32BlockEndsFlow(strings.Fields(ib)[0]) {
			return nil, 0, false
		}
		if len(lIns) > 4 {
			return nil, 0, false
		}
	}
	if backLine < 0 {
		return nil, 0, false
	}
	// Exit target must be the label immediately after the latch.
	nextLabel := ""
	for j := backLine + 1; j < len(lines); j++ {
		if strings.TrimSpace(lines[j]) == "" {
			continue
		}
		if name, ok := armIsLabelName(lines[j]); ok {
			nextLabel = name
		}
		break
	}
	if nextLabel != exitT {
		return nil, 0, false
	}
	// Validate the latch: increment by one, then the same condition back to F.
	var incLine, backLineText string
	if cond.direct {
		if len(lIns) != 2 {
			return nil, 0, false
		}
		incLine = lIns[0]
		backLineText = lIns[1]
		bcc, bargs, bt, ok := rv32SplitCondBranch(backLineText)
		if !ok || bt != F || bcc != rv32BranchInv[cond.cc] || bargs != cond.args {
			return nil, 0, false
		}
	} else {
		if len(lIns) != 3 {
			return nil, 0, false
		}
		incLine = lIns[0]
		if lIns[1] != cond.setupLine {
			return nil, 0, false
		}
		backLineText = lIns[2]
		bcc, bargs, bt, ok := rv32SplitCondBranch(backLineText)
		if !ok || bt != F || bcc != "bnez" || strings.TrimSpace(bargs) != cond.setupDst {
			return nil, 0, false
		}
	}
	if !rv32IncByOne(incLine, cond.idxReg) {
		return nil, 0, false
	}
	// Tiny bodies amortize the guard best: 16x for <=4 instructions, 8x for
	// <=8, and 4x for <=12.  Larger bodies are left alone rather than paying
	// more guard overhead than the saved loop branch.
	factor := 0
	if len(body) <= 4 {
		factor = 16
	} else if len(body) <= 8 {
		factor = 8
	} else if len(body) <= 12 {
		factor = 4
	}
	if factor == 0 {
		return nil, 0, false
	}
	if maxFactor > 0 && factor > maxFactor {
		factor = maxFactor
	}
	pf := rv32UnrollPtrFoldBody(body, cond)
	if pf != nil {
		for _, ib := range append(append([]string{}, hIns...), lIns...) {
			if rv32HasReg(ib, pf.ptr) {
				pf = nil
				break
			}
		}
	}
	if pf != nil {
		if sameReg(pf.ptr, cond.idxReg) ||
			(cond.boundReg != "" && sameReg(pf.ptr, cond.boundReg)) ||
			(cond.setupDst != "" && sameReg(pf.ptr, cond.setupDst)) {
			pf = nil
		}
	}
	if pf != nil {
		total := int64(factor) * int64(pf.step)
		if total < -2048 || total > 2047 {
			pf = nil
		}
	}
	if pf != nil {
		for _, off := range pf.memOff {
			if off < -2048 || off > 2047 {
				pf = nil
				break
			}
			hi := int64(off) + int64(factor-1)*int64(pf.step)
			if hi < -2048 || hi > 2047 {
				pf = nil
				break
			}
		}
	}
	mkLabel := func(base string) string {
		for n := 0; ; n++ {
			name := base
			if n > 0 {
				name = fmt.Sprintf("%s%d", base, n)
			}
			if !labels[name] {
				labels[name] = true
				return name
			}
		}
	}
	tail := mkLabel(F + "_ut")
	tailBody := mkLabel(F + "_ub")

	rep := make([]string, 0, len(body)*factor+factor+16)
	// Fast-loop guard: run a full group only when at least `factor` iterations
	// remain, otherwise drop into the scalar tail.  `bound < i + factor` is the
	// same test as `bound - i < factor` and needs one instruction less.
	if cond.direct || cond.boundReg != "" {
		rep = append(rep,
			fmt.Sprintf("\taddi q0, %s, %d", cond.idxReg, factor),
			fmt.Sprintf("\tblt %s, q0, %s", cond.boundReg, tail),
		)
	} else if cond.boundImm != "" {
		if lim, ok := rv32UnrollImmGuard(cond.boundImm, factor); ok {
			rep = append(rep,
				fmt.Sprintf("\tslti q0, %s, %d", cond.idxReg, lim),
				"\tbeqz q0, "+tail,
			)
		} else {
			rep = append(rep,
				fmt.Sprintf("\taddi q0, %s, %d", cond.idxReg, factor-1),
				fmt.Sprintf("\tslti q0, q0, %s", cond.boundImm),
				"\tbeqz q0, "+tail,
			)
		}
	} else {
		rep = append(rep,
			fmt.Sprintf("\tsub q0, %s, %s", cond.boundReg, cond.idxReg),
			fmt.Sprintf("\tslti q0, q0, %d", factor),
			"\tbnez q0, "+tail,
		)
	}
	for k := 0; k < factor; k++ {
		for bi, ib := range body {
			if pf != nil {
				if bi == pf.incIdx {
					continue
				}
				if off, ok := pf.memOff[bi]; ok {
					op, val, base, _, _ := rv32SplitMem(ib)
					noff := int64(off) + int64(k)*int64(pf.step)
					rep = append(rep, fmt.Sprintf("\t%s %s, %d(%s)", op, val, noff, base))
					continue
				}
			}
			rep = append(rep, "\t"+ib+bodyCmt[bi])
		}
		rep = append(rep, "\t"+incLine)
	}
	if pf != nil {
		rep = append(rep, fmt.Sprintf("\taddi %s, %s, %d", pf.ptr, pf.ptr, factor*pf.step))
	}
	rep = append(rep, "\tj "+F)
	// Scalar tail.
	rep = append(rep, tail+":")
	if cond.direct {
		rep = append(rep, "\t"+hIns[0])
	} else {
		rep = append(rep, "\t"+cond.setupLine, "\t"+hIns[1])
	}
	rep = append(rep, tailBody+":")
	for bi, ib := range body {
		rep = append(rep, "\t"+ib+bodyCmt[bi])
	}
	rep = append(rep, "\t"+incLine)
	if cond.direct {
		rep = append(rep, fmt.Sprintf("\t%s %s, %s", rv32BranchInv[cond.cc], cond.args, tailBody))
	} else {
		rep = append(rep, "\t"+cond.setupLine, fmt.Sprintf("\tbnez %s, %s", cond.setupDst, tailBody))
	}
	return rep, backLine, true
}

type rv32UnrollPtrFold struct {
	ptr    string
	step   int
	incIdx int
	memOff map[int]int
}

func rv32ParseAddiImm(insn string) (rd, rs string, imm int, ok bool) {
	f := strings.Fields(strings.ReplaceAll(insn, ",", " "))
	if len(f) != 4 || f[0] != "addi" {
		return "", "", 0, false
	}
	v, err := strconv.Atoi(f[3])
	if err != nil {
		return "", "", 0, false
	}
	return f[1], f[2], v, true
}

func rv32UnrollPtrFoldBody(body []string, cond rv32UnrollCond) *rv32UnrollPtrFold {
	pf := &rv32UnrollPtrFold{incIdx: -1, memOff: map[int]int{}}
	for i, ib := range body {
		rd, rs, imm, ok := rv32ParseAddiImm(ib)
		if ok && sameReg(rd, rs) && imm != 0 {
			if pf.ptr != "" {
				return nil
			}
			pf.ptr, pf.step, pf.incIdx = rd, imm, i
		}
	}
	if pf.ptr == "" {
		return nil
	}
	for i, ib := range body {
		if i == pf.incIdx {
			continue
		}
		if _, val, base, off, okm := rv32SplitMem(ib); okm && sameReg(base, pf.ptr) {
			if sameReg(val, pf.ptr) || i > pf.incIdx {
				return nil
			}
			if _, dup := pf.memOff[i]; dup {
				return nil
			}
			pf.memOff[i] = off
			continue
		}
		if rv32HasReg(ib, pf.ptr) {
			return nil
		}
	}
	if len(pf.memOff) == 0 {
		return nil
	}
	_ = cond
	return pf
}

// rv32UnrollImmGuard folds `idx + (factor-1) < bound` into
// `idx < bound-(factor-1)` when both fit signed 12-bit immediates.
func rv32UnrollImmGuard(bound string, factor int) (int64, bool) {
	b, err := strconv.ParseInt(bound, 0, 64)
	if err != nil {
		return 0, false
	}
	lim := b - int64(factor-1)
	if lim < -2048 || lim > 2047 {
		return 0, false
	}
	return lim, true
}

func splitArgs2(s string) []string {
	parts := strings.Split(s, ",")
	if len(parts) != 2 {
		return nil
	}
	return []string{strings.TrimSpace(parts[0]), strings.TrimSpace(parts[1])}
}

func rv32IsReg(s string) bool {
	if s == "" || strings.HasPrefix(s, "-") || strings.HasPrefix(s, "0x") {
		return false
	}
	c := s[0]
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c == 'x'
}

func rv32ParseSlt(insn string) (op, dst, a, b string, ok bool) {
	f := strings.Fields(insn)
	if len(f) != 4 {
		return "", "", "", "", false
	}
	switch f[0] {
	case "slt", "slti":
	default:
		return "", "", "", "", false
	}
	dst = strings.TrimSuffix(f[1], ",")
	a = strings.TrimSuffix(f[2], ",")
	b = f[3]
	if !rv32IsReg(dst) || !rv32IsReg(a) || strings.Contains(b, ",") {
		return "", "", "", "", false
	}
	return f[0], dst, a, b, true
}

func rv32IncByOne(insn, idx string) bool {
	f := strings.Fields(insn)
	if len(f) != 4 || f[0] != "addi" || f[3] != "1" {
		return false
	}
	rd := strings.TrimSuffix(f[1], ",")
	rs := strings.TrimSuffix(f[2], ",")
	return rd == idx && rs == idx
}
