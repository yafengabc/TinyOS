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
		if rv32ReadBeforeWrite(lines[j+1:], d) {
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
		if rv32ReadBeforeWrite(lines[i+2:], t) {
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
func rv32RegWidths(lines []string, consts map[string]int) map[string]int {
	pair := map[int]bool{}
	for i := 0; i+1 < len(lines); i++ {
		d, s, sh, ok := rv32ShiftImm(mustBody(lines[i]))
		if !ok || sh != 16 || d == "" {
			continue
		}
		nd, ns, nsh, _, ok2 := rv32ShiftPair(mustBody(lines[i+1]))
		if ok2 && nsh == 16 && sameReg(nd, d) && sameReg(ns, d) {
			pair[i] = true
			pair[i+1] = true
			_ = s
		}
	}
	type def struct {
		op   string
		args []string
		pair bool
	}
	// The prologue saves callee registers and the epilogue restores them.  The
	// restore is not a definition of anything the function computes, so it must
	// not make the register look unbounded.
	saved := map[string]bool{}
	labels := 0
	for _, line := range lines {
		if _, isLabel := armIsLabelName(line); isLabel {
			// The first label is the function itself; the prologue ends at the
			// next one (the entry marker or the first real block).
			labels++
			if labels > 1 {
				break
			}
			continue
		}
		body, _, ok := rv32Body(line)
		if !ok {
			continue
		}
		f := strings.Fields(strings.ReplaceAll(body, ",", " "))
		if len(f) == 3 && f[0] == "sw" && strings.HasSuffix(f[2], "(sp)") {
			saved[canonReg(f[1])] = true
		}
	}
	defs := map[string][]def{}
	for i, line := range lines {
		body, _, ok := rv32Body(line)
		if !ok {
			continue
		}
		f := strings.Fields(strings.ReplaceAll(body, ",", " "))
		if len(f) < 2 {
			continue
		}
		if pair[i] {
			// The pair is one 16-bit definition of its destination.
			if f[0] == "slli" {
				defs[canonReg(f[1])] = append(defs[canonReg(f[1])], def{op: "zext16"})
			}
			continue
		}
		if f[0] == "sw" || f[0] == "sh" || f[0] == "sb" || f[0] == "j" || f[0] == "ret" {
			continue
		}
		if f[0] == "lw" && len(f) == 3 && strings.HasSuffix(f[2], "(sp)") && saved[canonReg(f[1])] {
			continue
		}
		switch f[0] {
		case "beq", "bne", "blt", "bge", "bltu", "bgeu", "bgt", "ble", "bgtu", "bleu",
			"beqz", "bnez", "bgtz", "blez", "call", "tail":
			continue
		}
		r := canonReg(f[1])
		if !rv32IsReg(r) {
			continue
		}
		defs[r] = append(defs[r], def{op: f[0], args: f[2:]})
	}
	width := map[string]int{}
	for pass := 0; pass < 6; pass++ {
		changed := false
		for r, ds := range defs {
			w := 0
			for _, d := range ds {
				// dw: 0 means "not determined yet" (an operand is still unknown
				// on this pass), 32 means the definition can hold a full word.
				// Only a determined bound participates, and the widest one wins:
				// the merge at a label sees every definition.
				dw := 0
				switch d.op {
				case "li":
					if len(d.args) == 2 {
						if v, err := strconv.Atoi(d.args[1]); err == nil && v >= 0 {
							dw = rv32BitLen(v)
						}
					}
				case "zext16":
					dw = 16
				case "lhu":
					dw = 16
				case "lbu":
					dw = 8
				case "andi":
					if len(d.args) == 2 {
						if m, err := strconv.Atoi(d.args[1]); err == nil && m >= 0 {
							dw = rv32BitLen(m)
						}
					}
				case "mv":
					if len(d.args) == 2 {
						dw = width[canonReg(d.args[1])]
					}
				case "xor", "or":
					if len(d.args) == 2 {
						a, b := width[canonReg(d.args[0])], width[canonReg(d.args[1])]
						if a > 0 && b > 0 {
							dw = a
							if b > a {
								dw = b
							}
						}
					}
				case "and":
					// A mask bounds the result whatever the other side holds, so
					// one known side is enough; two known sides give the narrower.
					if len(d.args) == 2 {
						n := 0
						best := 0
						for _, a := range d.args {
							w := 0
							if cv, okc := consts[canonReg(a)]; okc {
								w = rv32BitLen(cv)
							} else {
								w = width[canonReg(a)]
							}
							if w > 0 {
								if best == 0 || w < best {
									best = w
								}
								n++
							}
						}
						if n > 0 {
							dw = best
						}
					}
				case "srli":
					if len(d.args) == 2 {
						if k, err := strconv.Atoi(d.args[1]); err == nil {
							if s := width[canonReg(d.args[0])]; s > k {
								dw = s - k
							}
						}
					}
				default:
					// Any other instruction can leave a full word behind.
					dw = 32
				}
				if dw > w {
					w = dw
				}
			}
			if w != width[r] {
				width[r] = w
				changed = true
			}
		}
		if !changed {
			break
		}
	}
	out := map[string]int{}
	for r, w := range width {
		// 32 is the lattice's "a full word", i.e. the same as knowing nothing.
		if w > 0 && w < 32 {
			out[r] = w
		}
	}
	return out
}

func mustBody(line string) string {
	b, _, _ := rv32Body(line)
	return b
}

func rv32FoldSatisfiedAndis(lines []string) []string {
	if os.Getenv("TOSCC_NO_MASK2") != "" {
		return lines
	}
	width := map[string]int{}
	consts := rv32ConstantRegs(lines)
	summary := rv32RegWidths(lines, consts)
	clear := func() {
		width = map[string]int{}
		// A mask constant hoisted into the prologue keeps its width across every
		// label; without it the shapes around the loop's `and` masks are lost.
		for r, v := range consts {
			width[r] = rv32BitLen(v)
		}
		// So does a value every one of whose definitions is narrow: the merge at
		// a loop head cannot widen it.
		for r, w := range summary {
			if width[r] < w {
				width[r] = w
			}
		}
	}
	clear()
	out := make([]string, 0, len(lines))
	for i := 0; i < len(lines); i++ {
		line := lines[i]
		if !strings.HasPrefix(line, "\t") {
			clear()
			out = append(out, line)
			continue
		}
		body, _, ok := rv32Body(line)
		if !ok {
			out = append(out, line)
			continue
		}
		f := strings.Fields(strings.ReplaceAll(body, ",", " "))
		if len(f) == 0 {
			out = append(out, line)
			continue
		}
		switch f[0] {
		case "call", "tail", "jal", "jalr", "ret", "j", "jr", "beq", "bne",
			"blt", "bge", "bltu", "bgeu", "bgt", "ble", "bgtu", "bleu",
			"beqz", "bnez", "bgtz", "blez":
			clear()
			out = append(out, line)
			continue
		}
		switch f[0] {
		case "li":
			if len(f) == 3 {
				if v, err := strconv.Atoi(f[2]); err == nil && v >= 0 {
					out = append(out, line)
					width[canonReg(f[1])] = rv32BitLen(v)
					continue
				}
			}
			out = append(out, line)
			clear()
			continue
		case "andi":
			if len(f) == 4 {
				if m, err := strconv.Atoi(f[3]); err == nil && m >= 0 {
					d, s := canonReg(f[1]), canonReg(f[2])
					// Width 0 means unknown: only a value whose width was really
					// established can prove the mask redundant.
					if w, okw := width[s]; okw && w > 0 && rv32BitLen(m) >= w {
						out = append(out, "\tmv "+f[1]+", "+f[2])
						width[d] = w
						continue
					}
					out = append(out, line)
					width[d] = rv32BitLen(m)
					continue
				}
			}
			out = append(out, line)
			if d := rv32Writes(line); d != "" {
				width[canonReg(d)] = 0
			}
			continue
		case "xor", "or", "and":
			if len(f) == 4 {
				a, b := canonReg(f[2]), canonReg(f[3])
				wa, oka := width[a]
				wb, okb := width[b]
				d := canonReg(f[1])
				// `and d, x, mask` where the mask is held in a constant register
				// is a mask like any other: when x already fits it, only a copy
				// is left.
				if f[0] == "and" {
					folded := false
					for k, src := range []string{a, b} {
						m, okc := consts[src]
						if !okc {
							continue
						}
						other, ow, oko := b, wb, okb
						if k == 1 {
							other, ow, oko = a, wa, oka
						}
						if oko && ow > 0 && rv32BitLen(m) >= ow {
							if canonReg(other) != d {
								out = append(out, "\tmv "+f[1]+", "+other)
							}
							width[d] = ow
							folded = true
							break
						}
					}
					if folded {
						continue
					}
				}
				switch {
				case oka && okb && wa > 0 && wb > 0:
					if f[0] == "and" {
						if wb < wa {
							wa = wb
						}
					} else if wb > wa {
						wa = wb
					}
					width[d] = wa
				case oka && wa > 0 && f[0] == "and":
					width[d] = wa
				case okb && wb > 0 && f[0] == "and":
					width[d] = wb
				default:
					width[d] = 0
				}
				out = append(out, line)
				continue
			}
		case "mv":
			if len(f) == 3 {
				out = append(out, line)
				width[canonReg(f[1])] = width[canonReg(f[2])]
				continue
			}
		case "lbu":
			if w := rv32Writes(line); w != "" {
				out = append(out, line)
				width[canonReg(w)] = 8
				continue
			}
		case "lhu":
			if w := rv32Writes(line); w != "" {
				out = append(out, line)
				width[canonReg(w)] = 16
				continue
			}
		case "srai":
			// Shifting a zero-extended value arithmetically and shifting it
			// logically give the same bits: the sign bit that arithmetic shift
			// would replicate is known to be zero.  The logical form then lets a
			// following mask fold away, because `srli` already cleared the top.
			if len(f) == 4 {
				d, s := canonReg(f[1]), canonReg(f[2])
				if w, okw := width[s]; okw && w > 0 && w < 32 {
					n, err := strconv.Atoi(f[3])
					if err == nil && n >= 0 && n < 32 {
						out = append(out, "\tsrli "+f[1]+", "+f[2]+", "+f[3])
						if w > n {
							width[d] = w - n
						} else {
							width[d] = 0
						}
						continue
					}
				}
			}
			out = append(out, line)
			if d := rv32Writes(line); d != "" {
				width[canonReg(d)] = 0
			}
			continue
		case "srli":
			if len(f) == 4 {
				d, s := canonReg(f[1]), canonReg(f[2])
				n, err := strconv.Atoi(f[3])
				w, okw := width[s]
				if err == nil && okw && w > n && n >= 0 {
					out = append(out, line)
					width[d] = w - n
					continue
				}
				out = append(out, line)
				width[d] = 0
				continue
			}
		case "slli":
			if len(f) == 4 {
				d, s := canonReg(f[1]), canonReg(f[2])
				n, err := strconv.Atoi(f[3])
				w, okw := width[s]
				if err == nil && okw && w > 0 && n >= 0 && w+n <= 31 {
					out = append(out, line)
					width[d] = w + n
					continue
				}
				out = append(out, line)
				width[d] = 0
				continue
			}
		}
		out = append(out, line)
		if d := rv32Writes(line); d != "" {
			width[canonReg(d)] = 0
		}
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
