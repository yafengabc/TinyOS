package native32

import (
	"os"
	"strconv"
	"strings"
)

// Two folds for the shapes the allocator leaves in the hottest loops.
//
// rv32FoldBranchCopies: a value ends up copied into a scratch register only to
// be tested by the next branch (`andi s4, a4, 255; mv a4, s4; bne a4, t1, .L`).
// The branch can read the source register directly, and the copy goes.  The
// copy's destination has to be a register that is dead at block boundaries,
// elsewhere the branch target could still read it.
//
// rv32FoldAndiChains: two masks in a row on the same value (`andi a4, s0, 255;
// andi a0, a4, 1`).  One and of the intersection does the same work.
func rv32FoldBranchCopies(lines []string) []string {
	if os.Getenv("TOSCC_NO_BRNCOPY") != "" {
		return lines
	}
	live := rv32LiveAfter(lines)
	out := make([]string, 0, len(lines))
	for i := 0; i < len(lines); i++ {
		d, s, ok := rv32Move(lines[i])
		if !ok || sameReg(d, s) || !rv32VolatileReg(d) {
			out = append(out, lines[i])
			continue
		}
		if _, comment, ok := rv32Body(lines[i]); !ok || comment != "" {
			out = append(out, lines[i])
			continue
		}
		// The branch has to be the very next instruction: anything in between
		// could write s and change what the test sees.
		j := i + 1
		for j < len(lines) {
			if _, _, ok := rv32Body(lines[j]); ok {
				break
			}
			if _, ok := armIsLabelName(lines[j]); ok {
				break
			}
			j++
		}
		if j >= len(lines) || j != i+1 {
			out = append(out, lines[i])
			continue
		}
		body, _, ok := rv32Body(lines[j])
		if !ok {
			out = append(out, lines[i])
			continue
		}
		if !rv32CondBranch(body) || rv32CountReg(body, d) != 1 || rv32CountReg(body, s) != 0 {
			out = append(out, lines[i])
			continue
		}
		if !rv32RegDeadAt(live, j, d) {
			out = append(out, lines[i])
			continue
		}
		nb, ok := rv32SubRegRead(lines[j], d, s)
		if !ok {
			out = append(out, lines[i])
			continue
		}
		out = append(out, nb)
		i = j
	}
	return out
}

// rv32CondBranch reports whether body is a conditional branch on a register
// pair, the only shape whose operands rv32SubRegRead can rewrite safely.
func rv32CondBranch(body string) bool {
	fields := strings.Fields(body)
	if len(fields) == 0 {
		return false
	}
	switch fields[0] {
	case "beq", "bne", "blt", "bge", "bltu", "bgeu", "bgt", "ble",
		"bgtu", "bleu", "beqz", "bnez", "bgtz", "blez":
		return true
	}
	return false
}

func rv32FoldAndiChains(lines []string) []string {
	if os.Getenv("TOSCC_NO_ANDICHAIN") != "" {
		return lines
	}
	live := rv32LiveAfter(lines)
	out := make([]string, 0, len(lines))
	for i := 0; i < len(lines); i++ {
		t, x, m1, ok := rv32ParseAndi(lines[i])
		if !ok || !rv32VolatileReg(t) {
			out = append(out, lines[i])
			continue
		}
		if i+1 >= len(lines) {
			out = append(out, lines[i])
			continue
		}
		d, src, m2, ok := rv32ParseAndi(lines[i+1])
		if !ok || !sameReg(src, t) {
			out = append(out, lines[i])
			continue
		}
		if _, _, ok := rv32Body(lines[i+1]); !ok {
			out = append(out, lines[i])
			continue
		}
		m := m1 & m2
		if m < 0 || m > 2047 {
			out = append(out, lines[i])
			continue
		}
		// t may only be read by the second and; a later read would see the
		// unmasked value once the first one is gone.
		if !rv32RegDeadAt(live, i+1, t) {
			out = append(out, lines[i])
			continue
		}
		out = append(out, "\tandi "+d+", "+x+", "+strconv.FormatInt(m, 10))
		i++
	}
	return out
}

// rv32RematSpillLoads replaces a store/reload pair around a cheap computation
// with the computation itself.  A value that is stored to the frame, overwritten
// in its register by the next expression and then reloaded costs a store, a
// load and the store-forwarding stall in between; recomputing it costs one
// instruction and touches no memory.
func rv32RematSpillLoads(lines []string) []string {
	if os.Getenv("TOSCC_NO_REMAT") != "" {
		return lines
	}
	out := make([]string, 0, len(lines))
	for i := 0; i < len(lines); i++ {
		op, d, off, ok := rv32ParseSpAccess(lines[i])
		if !ok || op != "sw" {
			out = append(out, lines[i])
			continue
		}
		defIdx := -1
		var defBody string
		for k := i - 1; k >= 0; k-- {
			if _, ok := armIsLabelName(lines[k]); ok {
				break
			}
			b, _, ok := rv32Body(lines[k])
			if !ok {
				continue
			}
			if sameReg(rv32Writes(lines[k]), d) {
				defIdx, defBody = k, b
				break
			}
		}
		if defIdx < 0 || !rv32RematBody(defBody, d) {
			out = append(out, lines[i])
			continue
		}
		src := rv32RematSrc(defBody)
		use := -1
		bad := false
		clobbered := false
		for k := i + 1; k < len(lines); k++ {
			if _, ok := armIsLabelName(lines[k]); ok {
				bad = true
				break
			}
			b, _, ok := rv32Body(lines[k])
			if !ok {
				continue
			}
			switch {
			case strings.HasPrefix(b, "call ") || strings.HasPrefix(b, "tail "):
				bad = true
			case rv32BranchOrCall(b):
				bad = true
			}
			if bad {
				break
			}
			if sameReg(rv32Writes(lines[k]), src) {
				bad = true
				break
			}
			if o2, r2, off2, ok := rv32ParseSpAccess(lines[k]); ok && off2 == off {
				if o2 == "lw" && sameReg(r2, d) {
					use = k
					break
				}
				// Anything else on the slot before the reload means the store is
				// not a pure save.
				bad = true
				break
			}
			if rv32WritesSpAddr(b) {
				bad = true
				break
			}
			if sameReg(rv32Writes(lines[k]), d) {
				// d is overwritten before the reload; only the reload matters.
				clobbered = true
				continue
			}
		}
		if bad || use < 0 {
			out = append(out, lines[i])
			continue
		}
		// Emit the range with the store dropped.  When nothing overwrote d, the
		// value is still there and the reload goes too; otherwise the reload
		// recomputes the same expression.
		for k := i + 1; k < use; k++ {
			out = append(out, lines[k])
		}
		if !clobbered {
			i = use
			continue
		}
		out = append(out, "\t"+defBody)
		i = use
	}
	return out
}

// rv32RematBody reports whether body is cheap enough to recompute in place of a
// memory round trip, and that its destination is reg.
func rv32RematBody(body, reg string) bool {
	fields := strings.SplitN(body, " ", 2)
	if len(fields) != 2 {
		return false
	}
	ops := strings.Split(fields[1], ",")
	if len(ops) != 2 && len(ops) != 3 {
		return false
	}
	if !sameReg(strings.TrimSpace(ops[0]), reg) {
		return false
	}
	switch fields[0] {
	case "andi", "addi", "ori", "li", "xori":
		return true
	case "slli", "srli", "srai":
		return true
	}
	return false
}

// rv32RematSrc is the register operand a recomputed body reads.
func rv32RematSrc(body string) string {
	fields := strings.SplitN(body, " ", 2)
	if len(fields) != 2 {
		return ""
	}
	ops := strings.Split(fields[1], ",")
	if len(ops) < 2 {
		return ""
	}
	return strings.TrimSpace(ops[1])
}

// rv32WritesSpAddr reports whether body forms a pointer into the current frame,
// which would let an access reach the slot the store wrote.
func rv32WritesSpAddr(body string) bool {
	if !strings.HasPrefix(body, "addi ") {
		return false
	}
	ops := strings.Split(strings.TrimPrefix(body, "addi "), ",")
	if len(ops) != 3 {
		return false
	}
	return strings.TrimSpace(ops[1]) == "sp"
}

func rv32ParseSpAccess(line string) (op, reg string, off int64, ok bool) {
	body, _, ok := rv32Body(line)
	if !ok {
		return "", "", 0, false
	}
	fields := strings.SplitN(body, " ", 2)
	if len(fields) != 2 {
		return "", "", 0, false
	}
	switch fields[0] {
	case "lw", "sw", "lh", "lhu", "sh", "lb", "lbu", "sb":
	default:
		return "", "", 0, false
	}
	ops := strings.Split(fields[1], ",")
	if len(ops) != 2 {
		return "", "", 0, false
	}
	mem := strings.TrimSpace(ops[1])
	if !strings.HasSuffix(mem, "(sp)") {
		return "", "", 0, false
	}
	v, err := strconv.ParseInt(strings.TrimSuffix(mem, "(sp)"), 10, 64)
	if err != nil {
		return "", "", 0, false
	}
	return fields[0], strings.TrimSpace(ops[0]), v, true
}

// rv32FoldSatisfiedAndis drops a mask the value already fits, on the final
// form.  The early extension pass runs before the pool/spill rewrites move the
// operands around, so the shape it established there is gone by now; here the
// state is rebuilt from what actually sits in the block.
//
// A redundant `andi d, x, M` becomes `mv d, x`, which the copy folds then push
// into the next use - usually the branch that tests the value.
// rv32RegWidths is the function-wide answer to "how wide is this register at
// any program point".  It is the join over every definition: a register is
// bounded only when all of its definitions are bounded, and then the widest of
// them holds everywhere.  A `slli x, s, 16` / `srli x, x, 16` pair counts as one
// 16-bit definition, which is what makes a zero-extended value survive the
// merge at a loop head.
type rv32WState struct {
	w [32]uint8
	c [32]int
}

func rv32WTop() rv32WState {
	var st rv32WState
	for i := range st.w {
		st.w[i] = 32
		st.c[i] = -1
	}
	if idx, ok := rv32RegIndex["zero"]; ok {
		st.w[idx] = 1
		st.c[idx] = 0
	}
	return st
}

func rv32WJoin(a, b rv32WState) rv32WState {
	var out rv32WState
	for i := 0; i < 32; i++ {
		w := a.w[i]
		if b.w[i] > w {
			w = b.w[i]
		}
		out.w[i] = w
		if a.c[i] >= 0 && a.c[i] == b.c[i] {
			out.c[i] = a.c[i]
		} else {
			out.c[i] = -1
		}
	}
	return out
}

func rv32WGet(st rv32WState, reg string) (uint8, int) {
	idx, ok := rv32RegIndex[canonReg(strings.TrimSpace(reg))]
	if !ok {
		return 32, -1
	}
	return st.w[idx], st.c[idx]
}

func rv32WSet(st *rv32WState, reg string, w uint8, c int) {
	idx, ok := rv32RegIndex[canonReg(strings.TrimSpace(reg))]
	if !ok || idx == 0 {
		return
	}
	if w == 0 || w > 32 {
		w = 32
	}
	if w >= 32 {
		w = 32
		c = -1
	}
	st.w[idx] = w
	st.c[idx] = c
}

// rv32WApply transfers the width/constant state across one instruction.  A
// width of 32 means unknown/full word; 1..31 means the value is non-negative and
// fits in that many low bits.  Constants are kept only when their value is
// known to be non-negative.
func rv32WApply(in rv32WState, line string, i int, pairStart map[int]string, pairEnd map[int]bool) rv32WState {
	if pairEnd[i] {
		return in
	}
	out := in
	if z, ok := rv32RegIndex["zero"]; ok {
		out.w[z] = 1
		out.c[z] = 0
	}
	body, _, ok := rv32Body(line)
	if !ok {
		return out
	}
	f := strings.Fields(strings.ReplaceAll(body, ",", " "))
	if len(f) == 0 {
		return out
	}
	_, defs := rv32LineUseDef(line)
	for r := 1; r < 32; r++ {
		if defs&(1<<uint(r)) != 0 {
			out.w[r] = 32
			out.c[r] = -1
		}
	}
	if src, ok := pairStart[i]; ok {
		d, _, _, _ := rv32ShiftImm(body)
		_, cs := rv32WGet(in, src)
		if cs >= 0 {
			c := cs & 0xffff
			rv32WSet(&out, d, uint8(rv32ConstWidth(c)), c)
		} else {
			rv32WSet(&out, d, 16, -1)
		}
		return out
	}
	switch f[0] {
	case "li":
		if len(f) >= 3 {
			if v, err := strconv.Atoi(f[2]); err == nil && v >= 0 {
				rv32WSet(&out, f[1], uint8(rv32ConstWidth(v)), v)
			}
		}
	case "mv":
		if len(f) >= 3 {
			w, c := rv32WGet(in, f[2])
			rv32WSet(&out, f[1], w, c)
		}
	case "lbu":
		if len(f) >= 2 {
			rv32WSet(&out, f[1], 8, -1)
		}
	case "lhu":
		if len(f) >= 2 {
			rv32WSet(&out, f[1], 16, -1)
		}
	case "andi":
		if len(f) >= 4 {
			if m, err := strconv.Atoi(f[3]); err == nil {
				ws, cs := rv32WGet(in, f[2])
				if m >= 0 {
					w := uint8(rv32ConstWidth(m))
					if ws < w {
						w = ws
					}
					c := -1
					if cs >= 0 {
						c = cs & m
						if c >= 0 {
							if cw := uint8(rv32ConstWidth(c)); cw < w {
								w = cw
							}
						}
					}
					rv32WSet(&out, f[1], w, c)
				} else {
					rv32WSet(&out, f[1], ws, -1)
				}
			}
		}
	case "and":
		if len(f) >= 4 {
			wa, ca := rv32WGet(in, f[2])
			wb, cb := rv32WGet(in, f[3])
			w := wa
			if wb < w {
				w = wb
			}
			c := -1
			if ca >= 0 && cb >= 0 {
				c = ca & cb
				if cw := uint8(rv32ConstWidth(c)); cw < w {
					w = cw
				}
			} else if ca >= 0 {
				if cw := uint8(rv32ConstWidth(ca)); cw < w {
					w = cw
				}
			} else if cb >= 0 {
				if cw := uint8(rv32ConstWidth(cb)); cw < w {
					w = cw
				}
			}
			rv32WSet(&out, f[1], w, c)
		}
	case "or", "xor":
		if len(f) >= 4 {
			wa, ca := rv32WGet(in, f[2])
			wb, cb := rv32WGet(in, f[3])
			w := wa
			if wb > w {
				w = wb
			}
			c := -1
			if ca >= 0 && cb >= 0 {
				if f[0] == "or" {
					c = ca | cb
				} else {
					c = ca ^ cb
				}
				if cw := uint8(rv32ConstWidth(c)); cw < w {
					w = cw
				}
			}
			rv32WSet(&out, f[1], w, c)
		}
	case "slli":
		if len(f) >= 4 {
			if k, err := strconv.Atoi(f[3]); err == nil && k >= 0 && k < 32 {
				ws, cs := rv32WGet(in, f[2])
				if k == 0 {
					rv32WSet(&out, f[1], ws, cs)
				} else if ws < 32 {
					w := uint8(32)
					if int(ws)+k < 32 {
						w = uint8(int(ws) + k)
					}
					c := -1
					if cs >= 0 {
						v := int64(cs) << uint(k)
						if v >= 0 && v < (1<<31) {
							c = int(v)
							if cw := uint8(rv32ConstWidth(c)); cw < w {
								w = cw
							}
						}
					}
					rv32WSet(&out, f[1], w, c)
				}
			}
		}
	case "srli":
		if len(f) >= 4 {
			if k, err := strconv.Atoi(f[3]); err == nil && k >= 0 && k < 32 {
				ws, cs := rv32WGet(in, f[2])
				if k == 0 {
					rv32WSet(&out, f[1], ws, cs)
				} else {
					var w uint8
					if ws >= 32 {
						w = uint8(32 - k)
					} else if int(ws) > k {
						w = uint8(int(ws) - k)
					} else {
						w = 1
					}
					c := -1
					if cs >= 0 {
						c = cs >> uint(k)
						if cw := uint8(rv32ConstWidth(c)); cw < w {
							w = cw
						}
					}
					rv32WSet(&out, f[1], w, c)
				}
			}
		}
	case "srai":
		if len(f) >= 4 {
			if k, err := strconv.Atoi(f[3]); err == nil && k >= 0 && k < 32 {
				ws, cs := rv32WGet(in, f[2])
				if ws < 32 {
					var w uint8
					if k == 0 {
						w = ws
					} else if int(ws) > k {
						w = uint8(int(ws) - k)
					} else {
						w = 1
					}
					c := -1
					if cs >= 0 {
						c = cs >> uint(k)
						if cw := uint8(rv32ConstWidth(c)); cw < w {
							w = cw
						}
					}
					rv32WSet(&out, f[1], w, c)
				} else if cs >= 0 {
					c := cs >> uint(k)
					rv32WSet(&out, f[1], uint8(rv32ConstWidth(c)), c)
				}
			}
		}
	}
	return out
}

// rv32WidthFlow runs a forward dataflow over the function's CFG and returns the
// width/constant state before and after every line.
func rv32WidthFlow(lines []string) ([]rv32WState, []rv32WState) {
	n := len(lines)
	before := make([]rv32WState, n)
	after := make([]rv32WState, n)
	if n == 0 {
		return before, after
	}
	pairStart := map[int]string{}
	pairEnd := map[int]bool{}
	for i := 0; i+1 < n; i++ {
		b1, _, ok1 := rv32Body(lines[i])
		if !ok1 {
			continue
		}
		if op1, _ := rv32Operands(b1); op1 != "slli" {
			continue
		}
		d, s, k, ok := rv32ShiftImm(b1)
		if !ok || k != 16 || d == "" {
			continue
		}
		b2, _, ok2 := rv32Body(lines[i+1])
		if !ok2 {
			continue
		}
		nd, ns, nk, op2, okp := rv32ShiftPair(b2)
		if !okp || op2 != "srli" || nk != 16 || !sameReg(nd, d) || !sameReg(ns, d) {
			continue
		}
		pairStart[i] = s
		pairEnd[i+1] = true
	}
	labelAt := map[string]int{}
	for i, line := range lines {
		if name, ok := armIsLabelName(line); ok {
			labelAt[name] = i
		}
	}
	succ := make([][]int, n)
	preds := make([][]int, n)
	for i := 0; i < n; i++ {
		succ[i] = rv32FlowSuccessors(lines, labelAt, i)
		for _, s := range succ[i] {
			preds[s] = append(preds[s], i)
		}
	}
	top := rv32WTop()
	for i := 0; i < n; i++ {
		before[i] = top
		after[i] = rv32WApply(top, lines[i], i, pairStart, pairEnd)
	}
	queue := make([]int, n)
	inQueue := make([]bool, n)
	for i := 0; i < n; i++ {
		queue[i] = i
		inQueue[i] = true
	}
	for head := 0; head < len(queue); head++ {
		i := queue[head]
		inQueue[i] = false
		for _, s := range succ[i] {
			if len(preds[s]) == 0 {
				continue
			}
			st := after[preds[s][0]]
			for _, p := range preds[s][1:] {
				st = rv32WJoin(st, after[p])
			}
			if st == before[s] {
				continue
			}
			before[s] = st
			nout := rv32WApply(st, lines[s], s, pairStart, pairEnd)
			if nout != after[s] {
				after[s] = nout
				if !inQueue[s] {
					inQueue[s] = true
					queue = append(queue, s)
				}
			}
		}
	}
	return before, after
}

// rv32RegWidths returns the width bound of every register at the function's
// exits.  Registers whose bound is unknown (or full word) are omitted.
func rv32RegWidths(lines []string, consts map[string]int) map[string]int {
	_ = consts
	before, _ := rv32WidthFlow(lines)
	out := map[string]int{}
	for i := range lines {
		op, _, ok := rv32Instr(lines, i)
		if !ok || (op != "ret" && op != "tail" && op != "jr") {
			continue
		}
		for name, idx := range rv32RegIndex {
			if idx == 0 {
				continue
			}
			w := int(before[i].w[idx])
			if w == 0 {
				w = 32
			}
			if old, ok := out[name]; !ok || w > old {
				out[name] = w
			}
		}
	}
	res := map[string]int{}
	for name, w := range out {
		if w > 0 && w < 32 {
			res[name] = w
		}
	}
	return res
}

// rv32ConstWidth is the bit width of a non-negative constant.  Zero is given
// width one because zero is held in the zero-extended register state too.
func rv32ConstWidth(v int) int {
	w := rv32BitLen(v)
	if w == 0 {
		return 1
	}
	return w
}

// rv32MaskCovers reports whether every value of width bits is unchanged by
// AND with mask.  It is not enough for the mask to have a high bit: the low w
// bits must all be set.
func rv32MaskCovers(mask uint32, w int) bool {
	if w <= 0 || w >= 32 {
		return false
	}
	low := uint32(1)<<uint(w) - 1
	return mask&low == low
}

func mustBody(line string) string {
	b, _, _ := rv32Body(line)
	return b
}

func rv32FoldSatisfiedAndis(lines []string) []string {
	if os.Getenv("TOSCC_NO_MASK2") != "" {
		return lines
	}
	before, _ := rv32WidthFlow(lines)
	out := make([]string, 0, len(lines))
	for i := 0; i < len(lines); i++ {
		line := lines[i]
		body, _, ok := rv32Body(line)
		if !ok {
			out = append(out, line)
			continue
		}
		f := strings.Fields(strings.ReplaceAll(body, ",", " "))
		if len(f) < 2 {
			out = append(out, line)
			continue
		}
		switch f[0] {
		case "andi":
			if len(f) == 4 {
				if m, err := strconv.Atoi(f[3]); err == nil && m >= 0 {
					ws, _ := rv32WGet(before[i], f[2])
					if ws > 0 && ws < 32 && rv32MaskCovers(uint32(m), int(ws)) {
						out = append(out, "\tmv "+f[1]+", "+f[2])
						continue
					}
				}
			}
		case "and":
			if len(f) == 4 {
				d, a, b := f[1], f[2], f[3]
				wa, ca := rv32WGet(before[i], a)
				wb, cb := rv32WGet(before[i], b)
				folded := false
				if cb >= 0 && wa > 0 && wa < 32 && rv32MaskCovers(uint32(cb), int(wa)) {
					if !sameReg(d, a) {
						out = append(out, "\tmv "+d+", "+a)
					}
					folded = true
				} else if ca >= 0 && wb > 0 && wb < 32 && rv32MaskCovers(uint32(ca), int(wb)) {
					if !sameReg(d, b) {
						out = append(out, "\tmv "+d+", "+b)
					}
					folded = true
				}
				if folded {
					continue
				}
			}
		case "srai":
			if len(f) == 4 {
				ws, _ := rv32WGet(before[i], f[2])
				if ws > 0 && ws < 32 {
					if n, err := strconv.Atoi(f[3]); err == nil && n >= 0 && n < 32 {
						out = append(out, "\tsrli "+f[1]+", "+f[2]+", "+f[3])
						continue
					}
				}
			}
		}
		out = append(out, line)
	}
	return out
}

// rv32BitLen counts the bits a non-negative constant needs.
func rv32BitLen(v int) int {
	n := 0
	for ; v > 0; v >>= 1 {
		n++
	}
	return n
}

func rv32ParseAndi(line string) (dst, src string, imm int64, ok bool) {
	body, _, ok := rv32Body(line)
	if !ok {
		return "", "", 0, false
	}
	fields := strings.SplitN(body, " ", 2)
	if len(fields) != 2 || fields[0] != "andi" {
		return "", "", 0, false
	}
	ops := strings.Split(fields[1], ",")
	if len(ops) != 3 {
		return "", "", 0, false
	}
	v, err := strconv.ParseInt(strings.TrimSpace(ops[2]), 10, 64)
	if err != nil {
		return "", "", 0, false
	}
	return strings.TrimSpace(ops[0]), strings.TrimSpace(ops[1]), v, true
}
