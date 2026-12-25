package native32

import (
	"os"
	"regexp"
	"strconv"
	"strings"
)

// armPromoteLoopAccumulators keeps a memory-resident loop accumulator in a
// register across iterations.
//
// The emitter lowers `C[i][j] += a*b` by loading the C cell, doing the
// multiply-add and storing it back on every iteration:
//
//	.Lk:
//	  ldrsh r1, [r4], #2
//	  ldrsh r3, [r2]
//	  ldr   r12, [r9]        ; accumulator load
//	  mla   r0, r1, r3, r12
//	  str   r0, [r9]         ; accumulator write-back
//	  subs  r8, r8, #1
//	  bne   .Lk
//
// Nothing else in the loop writes memory, the address is loop invariant and
// the accumulator register is updated once from the loaded value.  The load
// moves above the header, the store moves after the back edge to the exit
// path, and the update reads the accumulator register directly:
//
//	      ldr   r0, [r9]
//	.Lk:
//	  ldrsh r1, [r4], #2
//	  ldrsh r3, [r2]
//	  mla   r0, r1, r3, r0
//	  subs  r8, r8, #1
//	  bne   .Lk
//	      str   r0, [r9]
//
// The loop must be a straight-line bottom-tested block: one label entered only
// by fallthrough and its own back edge, one conditional branch back, no calls,
// and no other stores.  The old accumulator load destination (a volatile
// scratch temporary) must be dead after the loop.  The accumulator register is
// written only by the update instruction and read only by the store; the
// update reads the loaded temporary and not the accumulator itself, so
// renaming the temporary uses is an exact substitution.
//
// Kill switch: TOSCC_NO_ARMLOOPACC.

type armLoopMem struct {
	op, reg, base string
	off           int
	writeback     bool
}

var armLoopMemRe = regexp.MustCompile(`^(ldr|ldrh|ldrb|ldrsh|ldrsb|str|strh|strb)(?:\.w)? (r(?:[0-9]|1[0-2])), \[([^]]+)\]([!]?)(.*)$`)

func armLoopParseMem(body string) (armLoopMem, bool, bool) {
	f := strings.Fields(body)
	if len(f) == 0 {
		return armLoopMem{}, false, false
	}
	mn := f[0]
	m := armLoopMemRe.FindStringSubmatch(body)
	if m == nil {
		// Recognize non-word/multi-register memory forms so callers reject them.
		if strings.HasPrefix(mn, "ldm") || strings.HasPrefix(mn, "stm") ||
			strings.HasPrefix(mn, "ldr") || strings.HasPrefix(mn, "str") ||
			mn == "push" || mn == "pop" {
			return armLoopMem{}, true, false
		}
		return armLoopMem{}, false, false
	}
	inner := strings.TrimSpace(m[3])
	base := inner
	off := 0
	if i := strings.IndexByte(inner, ','); i >= 0 {
		base = strings.TrimSpace(inner[:i])
		rest := strings.TrimSpace(inner[i+1:])
		if !strings.HasPrefix(rest, "#") {
			return armLoopMem{}, true, false
		}
		v, err := strconv.Atoi(strings.TrimPrefix(rest, "#"))
		if err != nil {
			return armLoopMem{}, true, false
		}
		off = v
	}
	if !armRegRe.MatchString(base) {
		return armLoopMem{}, true, false
	}
	wb := m[4] == "!" || strings.HasPrefix(strings.TrimSpace(m[5]), ",")
	return armLoopMem{op: m[1], reg: m[2], base: base, off: off, writeback: wb}, true, true
}

func armLoopIsStore(op string) bool {
	return strings.HasPrefix(op, "str")
}

func armAccWritesReg(body, reg string) bool {
	if armWrites(body) == reg {
		return true
	}
	if m, isMem, ok := armLoopParseMem(body); ok && isMem && m.writeback && m.base == reg {
		return true
	}
	return false
}

// armLoopReadsAfterDest reports whether any operand after the destination names
// reg.  This excludes the destination of a two-address ALU op and handles
// `mla rd, rn, rm, ra` because the accumulator sits only in ra.
func armLoopReadsAfterDest(body, reg string) bool {
	i := strings.IndexByte(body, ',')
	if i < 0 {
		return false
	}
	return armHasReg(body[i+1:], reg)
}

func armLoopLabelRefs(lines []string, label string) int {
	n := 0
	for _, line := range lines {
		if strings.TrimSpace(line) == ".word "+label {
			n++
			continue
		}
		if lab, _, ok := armTbhTarget(line); ok {
			if lab == label {
				n++
			}
			continue
		}
		ib, ok := armInsnText(line)
		if !ok {
			continue
		}
		ib = armStripComment(ib)
		f := strings.Fields(ib)
		if len(f) < 2 {
			continue
		}
		mn := f[0]
		if mn != "b" && !armCondMnemonics[mn] && mn != "cbz" && mn != "cbnz" {
			continue
		}
		if f[len(f)-1] == label {
			n++
		}
	}
	return n
}

func armLoopTempDeadAfter(lines []string, from int, reg string) bool {
	for j := from; j < len(lines); j++ {
		if _, ok := armIsLabelName(lines[j]); ok {
			return true // volatile temporaries die at labels
		}
		ib, ok := armInsnText(lines[j])
		if !ok {
			if strings.TrimSpace(lines[j]) == "" {
				continue
			}
			return true
		}
		ib = armStripComment(ib)
		if ib == "" {
			continue
		}
		if armAccWritesReg(ib, reg) {
			return true
		}
		if armHasReg(ib, reg) {
			return false
		}
	}
	return true
}

func armPromoteLoopAccumulators(src string, wide bool) string {
	if !wide || os.Getenv("TOSCC_NO_ARMLOOPACC") != "" {
		return src
	}
	lines := strings.Split(src, "\n")
	for pass := 0; pass < 8; pass++ {
		next, ok := armPromoteOneLoopAccumulator(lines)
		if !ok {
			break
		}
		lines = next
	}
	return strings.Join(lines, "\n")
}

func armPromoteOneLoopAccumulator(lines []string) ([]string, bool) {
	labelAt := map[string]int{}
	for i, line := range lines {
		if name, ok := armIsLabelName(line); ok && strings.HasPrefix(name, ".L") {
			labelAt[name] = i
		}
	}
	for h, line := range lines {
		name, ok := armIsLabelName(line)
		if !ok || !strings.HasPrefix(name, ".L") {
			continue
		}
		for b := h + 1; b < len(lines); b++ {
			ib, iok := armInsnText(lines[b])
			if !iok {
				continue
			}
			ib = armStripComment(ib)
			f := strings.Fields(ib)
			if len(f) != 2 || f[0] == "b" || !armCondMnemonics[f[0]] || f[1] != name {
				continue
			}
			if armLoopLabelRefs(lines, name) != 1 {
				break
			}
			if out, ok := armPromoteLoopBody(lines, h, b, name); ok {
				return out, true
			}
			if exit, ok := armLoopNextLabel(lines, b); ok {
				if out, ok := armPromoteUnrolledLoopBody(lines, h, b, name, exit); ok {
					return out, true
				}
			}
			break
		}
	}
	return nil, false
}

func armPromoteLoopBody(lines []string, h, b int, label string) ([]string, bool) {
	// Straight-line body: no labels, directives, branches, calls or IT blocks.
	var ins []struct {
		idx  int
		text string
	}
	for i := h + 1; i < b; i++ {
		if strings.TrimSpace(lines[i]) == "" {
			continue
		}
		if _, ok := armIsLabelName(lines[i]); ok {
			return nil, false
		}
		ib, ok := armInsnText(lines[i])
		if !ok {
			return nil, false
		}
		ib = armStripComment(ib)
		if ib == "" {
			continue
		}
		f := strings.Fields(ib)
		if len(f) == 0 {
			return nil, false
		}
		mn := f[0]
		if mn == "bl" || mn == "blx" || mn == "b" || mn == "bx" ||
			mn == "cbz" || mn == "cbnz" || mn == "goc32jmp" ||
			armCondMnemonics[mn] || strings.HasPrefix(mn, "it") ||
			mn == "push" || mn == "pop" || mn == "svc" || mn == "udf" {
			return nil, false
		}
		ins = append(ins, struct {
			idx  int
			text string
		}{i, ib})
	}
	if len(ins) < 4 {
		return nil, false
	}
	// Parse memory operations and find the unique candidate load/store pair.
	type loopMemAt struct {
		k int
		m armLoopMem
	}
	var mems []loopMemAt
	for k, in := range ins {
		m, isMem, ok := armLoopParseMem(in.text)
		if !isMem {
			continue
		}
		if !ok || m.base == "sp" || m.off < 0 || m.off > 4095 {
			return nil, false
		}
		if armLoopIsStore(m.op) && m.writeback {
			return nil, false
		}
		mems = append(mems, loopMemAt{k, m})
	}
	storeAt := -1
	for i, mm := range mems {
		if armLoopIsStore(mm.m.op) {
			if storeAt >= 0 || mm.m.op != "str" {
				return nil, false
			}
			storeAt = i
		}
	}
	if storeAt < 0 {
		return nil, false
	}
	storePos, storeMem := mems[storeAt].k, mems[storeAt].m
	loadAt := -1
	for i, mm := range mems {
		if i == storeAt || armLoopIsStore(mm.m.op) {
			continue
		}
		if mm.m.base == storeMem.base && mm.m.off == storeMem.off {
			if loadAt >= 0 || mm.m.op != "ldr" || mm.m.writeback {
				return nil, false
			}
			loadAt = i
		}
	}
	if loadAt < 0 {
		return nil, false
	}
	loadPos, loadMem := mems[loadAt].k, mems[loadAt].m
	base := loadMem.base
	acc := storeMem.reg
	tmp := loadMem.reg
	if base == "sp" || acc == base || tmp == base || acc == tmp {
		return nil, false
	}
	if !armVolatile(tmp) {
		return nil, false
	}
	// The candidate base has to be loop invariant.
	for _, in := range ins {
		if armAccWritesReg(in.text, base) {
			return nil, false
		}
	}
	// Find the accumulator update and verify the exact def/use shape.
	updatePos := -1
	for k, in := range ins {
		if k == storePos {
			continue
		}
		if armAccWritesReg(in.text, acc) {
			if updatePos >= 0 {
				return nil, false
			}
			updatePos = k
		}
	}
	if updatePos < 0 || updatePos <= loadPos || updatePos >= storePos {
		return nil, false
	}
	// acc may appear only in the update instruction (as destination) and the
	// store instruction (as source).
	for k, in := range ins {
		if !armHasReg(in.text, acc) {
			continue
		}
		if k != updatePos && k != storePos {
			return nil, false
		}
	}
	update := ins[updatePos].text
	if !armLoopReadsAfterDest(update, tmp) || armLoopReadsAfterDest(update, acc) {
		return nil, false
	}
	// tmp is only defined by the load and is not read after the update.
	for k, in := range ins {
		if k == loadPos {
			continue
		}
		if armAccWritesReg(in.text, tmp) {
			return nil, false
		}
		if k > updatePos && armHasReg(in.text, tmp) {
			return nil, false
		}
	}
	if !armLoopTempDeadAfter(lines, b+1, tmp) {
		return nil, false
	}
	// The accumulator must not be used between the loop head and the load;
	// acc's pre-loop value would otherwise be clobbered by the hoisted load.
	// The temporary is only loaded here, so it must not be read before the
	// load either.
	for k := 0; k < loadPos; k++ {
		if armHasReg(ins[k].text, acc) || armHasReg(ins[k].text, tmp) {
			return nil, false
		}
	}
	// If the straight-line preheader already stores acc to this address and
	// nothing between that store and the header can change acc, base or memory,
	// the loop's final store supersedes it: drop both the preheader store and
	// the hoisted reload.  The loop is bottom-tested and has no external entry,
	// so every path that reaches the header executes at least one update.
	initStoreIdx := -1
	skipInitLoad := false
	for j := h - 1; j >= 0; j-- {
		if strings.TrimSpace(lines[j]) == "" {
			continue
		}
		if _, ok := armIsLabelName(lines[j]); ok {
			break
		}
		ib, ok := armInsnText(lines[j])
		if !ok {
			break
		}
		ib = armStripComment(ib)
		if ib == "" {
			continue
		}
		f := strings.Fields(ib)
		if len(f) == 0 {
			break
		}
		if f[0] == "b" || armCondMnemonics[f[0]] || f[0] == "cbz" || f[0] == "cbnz" ||
			f[0] == "bl" || f[0] == "blx" || f[0] == "bx" || f[0] == "goc32jmp" {
			break
		}
		if armHasReg(ib, acc) || armHasReg(ib, base) {
			if m, isMem, ok := armLoopParseMem(ib); ok && isMem && m.op == "str" &&
				m.reg == acc && !m.writeback && m.base == base && m.off == loadMem.off {
				initStoreIdx = j
				break
			}
			break
		}
		if _, isMem, _ := armLoopParseMem(ib); isMem {
			break
		}
	}
	if initStoreIdx >= 0 {
		skipInitLoad = true
	}

	// Rewrite.  The initial reload goes before the loop label so the back edge
	// jumps back to the label and does not reload on every iteration.
	memOp := func(op, reg string) string {
		if loadMem.off == 0 {
			return "\t" + op + " " + reg + ", [" + base + "]"
		}
		return "\t" + op + " " + reg + ", [" + base + ", #" + strconv.Itoa(loadMem.off) + "]"
	}
	loadIdx := ins[loadPos].idx
	storeIdx := ins[storePos].idx
	updateIdx := ins[updatePos].idx
	out := make([]string, 0, len(lines)+2)
	for i, line := range lines {
		if i == h {
			if !skipInitLoad {
				out = append(out, memOp("ldr", acc))
			}
			out = append(out, line)
			continue
		}
		if i == loadIdx || i == storeIdx || (skipInitLoad && i == initStoreIdx) {
			continue
		}
		if i > loadIdx && i < b && i != updateIdx {
			if ib, ok := armInsnText(line); ok {
				ib = armStripComment(ib)
				if armHasReg(ib, tmp) {
					line = armRenameReg(line, tmp, acc)
				}
			}
		}
		if i == updateIdx {
			line = armRenameReg(line, tmp, acc)
		}
		out = append(out, line)
		if i == b {
			out = append(out, memOp("str", acc))
		}
	}
	return out, true
}

// armLoopNextLabel returns the first label after line b, ignoring blanks.
func armLoopNextLabel(lines []string, b int) (string, bool) {
	for j := b + 1; j < len(lines); j++ {
		if strings.TrimSpace(lines[j]) == "" {
			continue
		}
		return armIsLabelName(lines[j])
	}
	return "", false
}
