package native32

import (
	"fmt"
	"os"
	"strconv"
	"strings"
)

// Redundant extension removal for RV32.
//
// A 16-bit struct or array field costs three instructions per read in the
// naive translation: `lhu` (or `lh`), then `slli x, x, 16`, then `srai x, x,
// 16` to bring the value back to an i32 -- and the same pair again at every
// later use of the value.  `calc_func` in CoreMark repeated one extension it
// had already done four times in a row.
//
// The pass tracks, per register, how many low bits the value is known to fit
// in and whether the upper bits are zero or a copy of the top bit -- the state
// a narrow load or an `andi` establishes.  A zero/sign extension is dropped
// when the source already has the property, and an `andi` is dropped when the
// value already fits its mask.  The `li r, 65535` / `and d, d, r` idiom the
// emitter uses for a 16-bit mask folds into the same state, taking the `li`
// with it when the constant register has no other reader.
//
// The state is dropped at every label, branch and call, because another path
// can enter there with registers in a different shape.

const (
	extNone = iota
	extZero // bits above width are zero
	extSign // bits above width repeat bit width-1
)

type extState struct {
	kind     int
	width    int
	constVal int
	isConst  bool
}

// extDropMark stands in for an instruction the pass removes, so the total
// number of removed slots is known when TOSCC_EXT_MODE asks for padding.
const extDropMark = "\x00extdrop"

func rv32DropRedundantExtensions(lines []string) []string {
	state := map[string]extState{}
	globals := rv32ConstantRegs(lines)
	clearAll := func() {
		state = map[string]extState{}
		for r, v := range globals {
			state[r] = extState{constVal: v, isConst: true}
		}
	}
	clearAll()

	// Count readers per register so a mask constant can be dropped when the
	// `and` was its only consumer.
	readers := map[string]int{}
	for _, line := range lines {
		if body, _, ok := rv32Body(line); ok {
			for _, r := range rv32SourceRegs(body) {
				readers[canonReg(r)]++
			}
		}
	}

	out := make([]string, 0, len(lines))
	liAt := map[string]int{} // register -> out position of its li
	drop := map[int]bool{}   // out positions to drop

	for i := 0; i < len(lines); i++ {
		line := lines[i]
		if !strings.HasPrefix(line, "\t") {
			clearAll()
			out = append(out, line)
			continue
		}
		body, _, ok := rv32Body(line)
		if !ok {
			out = append(out, line)
			continue
		}
		fields := strings.Fields(strings.ReplaceAll(body, ",", " "))
		if len(fields) == 0 {
			out = append(out, line)
			continue
		}
		switch fields[0] {
		case "call", "jal", "jalr", "ret", "tail", "j", "jr":
			clearAll()
			out = append(out, line)
			continue
		}
		if _, _, _, isBr := rv32SplitCondBranch(body); isBr {
			out = append(out, line)
			clearAll()
			continue
		}

		// `slli d, s, 16` followed by `srli|srai d, d, 16` is one extension.
		if fields[0] == "slli" && i+1 < len(lines) {
			if d, s, sh, okk := rv32ShiftImm(body); okk && sh == 16 {
				if nb, _, nok := rv32Body(lines[i+1]); nok {
					if nd, ns, nsh, nop, nokk := rv32ShiftPair(nb); nokk && nsh == 16 &&
						sameReg(nd, d) && sameReg(ns, d) {
						target := extState{kind: extZero, width: 16}
						if nop == "srai" {
							target = extState{kind: extSign, width: 16}
						}
						// Read the source state before recording the result: in
						// the common `slli d, d, 16` form the source and the
						// destination are the same register.
						// The pair writes d, so it can only disappear when d is
						// also the source: then the value is already in the
						// shape the pair would produce.  With `slli s2, a4, 16`
						// the pair is the only definition of s2, and deleting
						// it leaves every later read of s2 undefined.
						prev := state[canonReg(s)]
						state[canonReg(d)] = target
						i++
						if extImplies(prev, target) {
							if sameReg(d, s) {
								out = append(out, extDropMark+line)
								continue
							}
							// Different destination: the pair still has to put the
							// value somewhere else, but one `mv` does that now.
							// The copy folds can push it into the reader.
							out = append(out, "\tmv "+d+", "+s)
							continue
						}
						out = append(out, line, lines[i])
						continue
					}
				}
			}
		}
		// `li r, imm` remembers the constant for the mask folding below.
		if fields[0] == "li" && len(fields) == 3 {
			if imm, err := strconv.Atoi(fields[2]); err == nil {
				cr := canonReg(fields[1])
				liAt[cr] = len(out)
				out = append(out, line)
				state[cr] = extState{constVal: imm, isConst: true}
				continue
			}
		}
		// `and d, d, r` where r holds a mask the value already fits.
		if fields[0] == "and" && len(fields) == 4 {
			if m, okc := state[canonReg(fields[3])]; okc && m.isConst {
				if sameReg(fields[1], fields[2]) && extCovered(state[canonReg(fields[1])], m.constVal) {
					if cr := canonReg(fields[3]); readers[cr] <= 1 {
						if p, okp := liAt[cr]; okp {
							drop[p] = true
						}
					}
					out = append(out, extDropMark+line)
					continue
				}
				// Masking always yields a value that fits the mask, whatever the
				// source held, so the destination's shape is known from here on.
				out = append(out, line)
				state[canonReg(fields[1])] = extForMask(m.constVal)
				continue
			}
		}
		// `andi d, s, mask` narrows the value, and disappears entirely when
		// the value already fits the mask.
		if fields[0] == "andi" && len(fields) == 4 {
			if imm, err := strconv.Atoi(fields[3]); err == nil && imm >= 0 {
				d := rv32Writes(line)
				if d == "" {
					out = append(out, line)
					continue
				}
				if sameReg(fields[1], fields[2]) && extCovered(state[canonReg(d)], imm) {
					out = append(out, extDropMark+line)
					continue
				}
				// A mask the source already satisfies is only a copy; leaving a
				// `mv` lets the copy folds move the value straight into the next
				// use, which is usually a branch.
				src := canonReg(fields[2])
				if extCovered(state[src], imm) {
					out = append(out, "\tmv "+d+", "+fields[2])
					state[canonReg(d)] = state[src]
					continue
				}
				out = append(out, line)
				state[canonReg(d)] = extForMask(imm)
				continue
			}
		}
		if d := rv32Writes(line); d != "" {
			st := extFromLoad(fields[0])
			switch fields[0] {
			case "mv":
				if len(fields) == 3 {
					st = state[canonReg(fields[2])]
				}
			case "xor", "or":
				// Both operands zero above their own width, so the result is
				// zero above the wider of the two.  crcu8's `xori`-style bit
				// juggling relies on this: the `andi` after the xor of two 0/1
				// values is a mask the value already satisfies.
				if len(fields) == 4 {
					a, b := state[canonReg(fields[2])], state[canonReg(fields[3])]
					if a.kind == extZero && b.kind == extZero {
						w := a.width
						if b.width > w {
							w = b.width
						}
						st = extState{kind: extZero, width: w}
					}
				}
			case "and":
				// The result fits the narrower operand, and its shape follows
				// whichever side is known.
				if len(fields) == 4 {
					a, b := state[canonReg(fields[2])], state[canonReg(fields[3])]
					switch {
					case a.kind == extZero && b.kind == extZero:
						w := a.width
						if b.width < w {
							w = b.width
						}
						st = extState{kind: extZero, width: w}
					case a.kind == extZero:
						st = a
					case b.kind == extZero:
						st = b
					}
				}
			}
			out = append(out, line)
			state[canonReg(d)] = st
			continue
		}
		out = append(out, line)
	}

	// TOSCC_EXT_MODE exists to separate "the removal changes behaviour" from
	// "the changed code size changes behaviour" when a real-board run
	// misbehaves: `nop` keeps every dropped instruction as a nop, and `pad`
	// removes them but puts the same number of nops at the end of the
	// function, so both variants have exactly the original code size.
	mode := os.Getenv("TOSCC_EXT_MODE")
	logDrops := os.Getenv("TOSCC_EXT_LOG") != ""
	if logDrops {
		name := "?"
		if len(lines) > 0 {
			name = strings.TrimSuffix(lines[0], ":")
		}
		for p, line := range out {
			if drop[p] || strings.HasPrefix(line, extDropMark) {
				_ = p
				fmt.Fprintf(os.Stderr, "extdrop %s: %s\n", name, strings.TrimPrefix(line, extDropMark))
			}
		}
	}
	res := make([]string, 0, len(out))
	dropped := 0
	for p, line := range out {
		if drop[p] || strings.HasPrefix(line, extDropMark) {
			dropped++
			if mode == "nop" {
				res = append(res, "\tnop")
			}
			continue
		}
		res = append(res, line)
	}
	if mode == "pad" && dropped > 0 {
		pad := make([]string, 0, dropped)
		for i := 0; i < dropped; i++ {
			pad = append(pad, "\tnop")
		}
		at := len(res)
		for i := len(res) - 1; i >= 0; i-- {
			if strings.HasPrefix(res[i], "\t.size") {
				at = i
				break
			}
		}
		res = append(res[:at], append(pad, res[at:]...)...)
	}
	return res
}

// rv32ConstantRegs finds the registers a function loads with `li` in its
// prologue and never writes again.  Loop-invariant constants (`li t0, 65535`
// for a 16-bit mask) are hoisted above the first branch target, so the per-block
// state cannot see them; knowing them everywhere lets a later `and` establish
// the value's shape and makes the extension pair around it removable.
func rv32ConstantRegs(lines []string) map[string]int {
	targets := map[string]bool{}
	writes := map[string]int{}
	for _, line := range lines {
		body, _, ok := rv32Body(line)
		if !ok {
			continue
		}
		for _, t := range rv32JumpTargets(body) {
			targets[t] = true
		}
		if r := rv32Writes(line); r != "" {
			writes[canonReg(r)]++
		}
	}
	out := map[string]int{}
	for i, line := range lines {
		if name, ok := armIsLabelName(line); ok {
			if targets[name] {
				break
			}
			continue
		}
		body, _, ok := rv32Body(line)
		if !ok {
			continue
		}
		f := strings.Fields(strings.ReplaceAll(body, ",", " "))
		if len(f) != 3 || f[0] != "li" {
			continue
		}
		v, err := strconv.Atoi(f[2])
		if err != nil || v < 0 {
			continue
		}
		cr := canonReg(f[1])
		if writes[cr] != 1 {
			continue
		}
		// The constant has to be established unconditionally before any use:
		// a branch or call before it can skip it, and a read before it sees
		// the incoming register value instead.
		ok = true
		for j := 0; j < i; j++ {
			bj, _, okb := rv32Body(lines[j])
			if !okb {
				continue
			}
			fj := strings.Fields(strings.ReplaceAll(bj, ",", " "))
			if len(fj) == 0 {
				continue
			}
			switch fj[0] {
			case "beq", "bne", "blt", "bge", "bltu", "bgeu", "bgt", "ble", "bgtu", "bleu",
				"beqz", "bnez", "bgtz", "blez", "j", "jr", "call", "tail", "jal", "jalr", "ret":
				ok = false
			}
			if !ok {
				break
			}
			if use, _ := rv32LineUseDef(lines[j]); use&rv32RegBit(cr) != 0 {
				ok = false
				break
			}
		}
		if ok {
			out[cr] = v
		}
	}
	return out
}

// rv32JumpTargets lists the labels a body may jump to.
func rv32JumpTargets(body string) []string {
	f := strings.Fields(strings.ReplaceAll(body, ",", " "))
	if len(f) < 2 {
		return nil
	}
	switch f[0] {
	case "j", "jal":
		return f[1:2]
	case "beq", "bne", "blt", "bge", "bltu", "bgeu", "bgt", "ble", "bgtu", "bleu":
		return f[len(f)-1:]
	case "beqz", "bnez", "bgtz", "blez":
		return f[len(f)-1:]
	}
	return nil
}

// extImplies reports whether a value in state k already satisfies target.
//
// The width is how many low bits the value needs, so a *narrower* known value
// satisfies a wider zero extension: `andi d, s, 15` leaves d below 16, which is
// what `slli d, d, 16` / `srli d, d, 16` would have produced anyway.  The
// reverse (a wider value) does not: 20 bits do not survive a 16-bit truncation.
// A sign-extended value keeps the property through any re-extension, because
// bits at or above its width all copy the top bit, so the shift pair is
// defined by bit width-1 -- and that bit is inside every wider field too.
func extImplies(k, target extState) bool {
	if target.kind == extNone || k.kind == extNone {
		return false
	}
	switch {
	case k.kind == extZero && target.kind == extZero:
		return k.width <= target.width
	case k.kind == extZero && target.kind == extSign:
		// Sign-extending a value below 2^(width-1) is the identity.
		return k.width < target.width
	case k.kind == extSign && target.kind == extSign:
		// Re-extending to a field at least as wide keeps every high bit equal to
		// bit width-1, which is inside the new field.  Truncating first does not:
		// with a two-bit value, bit 0 is free, so `sext1` is not the same value.
		return k.width <= target.width
	}
	return false
}

// extCovered reports whether masking with m leaves a value in state k
// unchanged.
func extCovered(k extState, m int) bool {
	if m < 0 || k.kind == extNone || k.width <= 0 || k.width > 31 {
		return false
	}
	if k.kind == extSign {
		// A sign-extended value has ones above its width; any mask narrower
		// than 32 bits clears them, so only an all-ones mask is a no-op.
		return false
	}
	low := (1 << uint(k.width)) - 1
	return m&low == low
}

// rv32ShiftImm decodes `slli d, s, imm`.
func rv32ShiftImm(body string) (d, s string, imm int, ok bool) {
	f := strings.Fields(strings.ReplaceAll(body, ",", " "))
	if len(f) != 4 || (f[0] != "slli" && f[0] != "srli" && f[0] != "srai") {
		return "", "", 0, false
	}
	n, err := strconv.Atoi(f[3])
	if err != nil {
		return "", "", 0, false
	}
	return f[1], f[2], n, true
}

// rv32ShiftPair decodes `srli d, s, imm` / `srai d, s, imm`.
func rv32ShiftPair(body string) (d, s string, imm int, op string, ok bool) {
	f := strings.Fields(strings.ReplaceAll(body, ",", " "))
	if len(f) != 4 || (f[0] != "srli" && f[0] != "srai") {
		return "", "", 0, "", false
	}
	n, err := strconv.Atoi(f[3])
	if err != nil {
		return "", "", 0, "", false
	}
	return f[1], f[2], n, f[0], true
}

// rv32SourceRegs lists the registers a body reads: every operand after the
// destination that names a register.
func rv32SourceRegs(body string) []string {
	f := strings.Fields(strings.ReplaceAll(body, ",", " "))
	if len(f) < 3 {
		return nil
	}
	var out []string
	for i := 2; i < len(f); i++ {
		tok := strings.Trim(f[i], "()")
		if rv32Reg.MatchString(tok) {
			out = append(out, tok)
		}
	}
	return out
}

// extFromLoad maps a narrow load (which already extends) to its state.
func extFromLoad(op string) extState {
	switch op {
	case "lbu":
		return extState{kind: extZero, width: 8}
	case "lhu":
		return extState{kind: extZero, width: 16}
	case "lb":
		return extState{kind: extSign, width: 8}
	case "lh":
		return extState{kind: extSign, width: 16}
	}
	return extState{kind: extNone}
}

// extForMask maps a non-negative mask to the extension the value gains.
func extForMask(m int) extState {
	bits := 0
	for v := m; v > 0; v >>= 1 {
		bits++
	}
	if bits == 0 || bits > 31 {
		return extState{kind: extNone}
	}
	return extState{kind: extZero, width: bits}
}
