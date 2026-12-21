package native32

import (
	"strconv"
	"strings"
)

// Redundant zero-extension masks.
//
// A C expression like `(ee_u8)(a ^ b)` reaches the RISC-V backend as
// `andi d, t, 255` even when both operands are already byte values, and a
// byte value is what `lbu` leaves in its destination in the first place:
//
//	lbu  a4, 0(a0)                 lbu  a4, 0(a0)
//	xor  a4, a4, s6          ==>   xor  a4, a4, s6
//	andi a4, a4, 255               sb   a4, 0(a0)
//	sb   a4, 0(a0)
//
// The pass tracks, block by block, which registers hold a value already
// zero-extended to 8 or 16 bits, and drops (or turns into a copy) the mask
// that repeats it.  The fact is a property of the register's contents, so it
// survives a label; what it does not survive is a second definition, which is
// why the per-block states are merged by intersection and iterated to a fixed
// point.

const (
	rv32BitsUnknown = iota
	rv32BitsByte
	rv32BitsHalf
)

type rv32BitsState map[string]int

func rv32BitsEqual(a, b rv32BitsState) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if b[k] != v {
			return false
		}
	}
	return true
}

func rv32BitsMeet(a, b rv32BitsState) rv32BitsState {
	out := rv32BitsState{}
	for k, v := range a {
		if b[k] == v {
			out[k] = v
		}
	}
	return out
}

func rv32BitsTransfer(in rv32BitsState, body string) rv32BitsState {
	out := rv32BitsState{}
	for k, v := range in {
		out[k] = v
	}
	if rv32IsCallBody(body) {
		// The caller-saved registers are gone; the callee-saved ones keep
		// their value, but re-deriving a mask fact is cheaper than reasoning
		// about the ABI here.
		return rv32BitsState{}
	}
	rv32TrackBits(body, out)
	return out
}

func rv32DropRedundantByteMasks(lines []string) []string {
	// Split into blocks: a block starts at a label and ends at a control
	// transfer (or at the next label).
	type block struct {
		start, end int // lines[start:end)
	}
	var blocks []block
	labelAt := map[string]int{}
	start := 0
	flush := func(end int) {
		if end > start {
			blocks = append(blocks, block{start, end})
		}
	}
	for i, line := range lines {
		body, _, ok := rv32Body(line)
		if !ok {
			// Label or directive: close the block before it.
			if i > start {
				flush(i)
				start = i
			}
			continue
		}
		if name, ok := rv32BlockName(line); ok {
			labelAt[name] = i
		}
		if rv32BranchOrCall(body) {
			flush(i + 1)
			start = i + 1
		}
	}
	flush(len(lines))
	if len(blocks) == 0 {
		return lines
	}
	// Predecessors by target label and by fall-through.
	blockOf := make([]int, len(lines))
	for b, blk := range blocks {
		for i := blk.start; i < blk.end; i++ {
			blockOf[i] = b
		}
	}
	preds := make([][]int, len(blocks))
	for b, blk := range blocks {
		last := blk.end - 1
		body, _, ok := rv32Body(lines[last])
		if !ok {
			continue
		}
		targets := []string{}
		if _, _, t, okp := rv32ParseBranch(body); okp {
			targets = append(targets, t)
		} else if f := strings.Fields(body); len(f) == 2 && f[0] == "j" {
			targets = append(targets, f[1])
		} else if rv32IsCallBody(body) {
			// Falls through.
		}
		for _, t := range targets {
			if at, ok := labelAt[t]; ok {
				preds[blockOf[at]] = append(preds[blockOf[at]], b)
			}
		}
		// Fall-through, unless the block ends in an unconditional transfer.
		if !rv32UnconditionalEnd(body) && b+1 < len(blocks) {
			preds[b+1] = append(preds[b+1], b)
		}
	}
	// Fixed point over the in-states.
	in := make([]rv32BitsState, len(blocks))
	for b := range in {
		in[b] = rv32BitsState{}
	}
	initialised := make([]bool, len(blocks))
	for iter := 0; iter < 8; iter++ {
		changed := false
		for b, blk := range blocks {
			state := rv32BitsState{}
			first := true
			for _, p := range preds[b] {
				out := in[p]
				for i := blocks[p].start; i < blocks[p].end-1; i++ {
					body, _, ok := rv32Body(lines[i])
					if ok {
						out = rv32BitsTransfer(out, body)
					}
				}
				body, _, ok := rv32Body(lines[blocks[p].end-1])
				if ok && rv32IsCallBody(body) {
					out = rv32BitsTransfer(out, body)
				}
				if first {
					state = out
					first = false
				} else {
					state = rv32BitsMeet(state, out)
				}
			}
			if first || (initialised[b] && rv32BitsEqual(state, in[b])) {
				continue
			}
			if !initialised[b] || !rv32BitsEqual(state, in[b]) {
				in[b] = state
				initialised[b] = true
				changed = true
			}
			_ = blk
		}
		if !changed {
			break
		}
	}
	// Rewrite.
	drop := make([]bool, len(lines))
	rewrite := map[int]string{}
	for b, blk := range blocks {
		state := rv32BitsState{}
		for k, v := range in[b] {
			state[k] = v
		}
		for i := blk.start; i < blk.end; i++ {
			body, comment, ok := rv32Body(lines[i])
			if !ok {
				continue
			}
			if renamed, gone := rv32RewriteMask(body, state); gone {
				drop[i] = true
				continue
			} else if renamed != "" {
				if comment != "" {
					rewrite[i] = "\t" + renamed + " # " + comment
				} else {
					rewrite[i] = "\t" + renamed
				}
				body = renamed
			}
			if rv32IsCallBody(body) {
				state = rv32BitsState{}
				continue
			}
			rv32TrackBits(body, state)
		}
	}
	out := make([]string, 0, len(lines))
	for i, line := range lines {
		if drop[i] {
			continue
		}
		if nu, ok := rewrite[i]; ok {
			out = append(out, nu)
			continue
		}
		out = append(out, line)
	}
	return out
}

func rv32UnconditionalEnd(body string) bool {
	if rv32IsCallBody(body) {
		return false
	}
	if f := strings.Fields(body); len(f) == 2 && f[0] == "j" {
		return true
	}
	if f := strings.Fields(body); len(f) == 1 && f[0] == "ret" {
		return true
	}
	return false
}

// rv32RewriteMask folds an `andi` that re-masks a value already known to fit.
// It returns the rewritten body (empty when unchanged) and whether the line
// should disappear.
func rv32RewriteMask(body string, bits rv32BitsState) (string, bool) {
	f := strings.Fields(body)
	if len(f) != 4 || f[0] != "andi" || !strings.HasSuffix(f[1], ",") || !strings.HasSuffix(f[2], ",") {
		return "", false
	}
	dst := strings.TrimSuffix(f[1], ",")
	src := strings.TrimSuffix(f[2], ",")
	mask, err := strconv.ParseInt(f[3], 0, 64)
	if err != nil {
		return "", false
	}
	known := bits[src]
	if known == rv32BitsUnknown {
		return "", false
	}
	if mask == 255 && known == rv32BitsByte {
		if sameReg(dst, src) {
			return "", true
		}
		return "mv " + dst + ", " + src, false
	}
	if mask == 65535 && (known == rv32BitsByte || known == rv32BitsHalf) {
		if sameReg(dst, src) {
			return "", true
		}
		return "mv " + dst + ", " + src, false
	}
	return "", false
}

// rv32TrackBits updates the known-width facts for one instruction.
func rv32TrackBits(body string, bits rv32BitsState) {
	op, ops := rv32Operands(body)
	if len(ops) == 0 {
		return
	}
	dst := ops[0]
	result := rv32BitsUnknown
	switch op {
	case "lbu":
		result = rv32BitsByte
	case "lhu":
		result = rv32BitsHalf
	case "andi":
		if len(ops) == 3 {
			if mask, err := strconv.ParseInt(ops[2], 0, 64); err == nil {
				switch mask {
				case 255:
					result = rv32BitsByte
				case 65535:
					result = rv32BitsHalf
				}
			}
		}
	case "xor", "or", "and":
		if len(ops) == 3 {
			a, b := bits[ops[1]], bits[ops[2]]
			switch {
			case a == rv32BitsByte && b == rv32BitsByte:
				result = rv32BitsByte
			case (a == rv32BitsByte || a == rv32BitsHalf) &&
				(b == rv32BitsByte || b == rv32BitsHalf):
				result = rv32BitsHalf
			}
		}
	case "srli":
		if len(ops) == 3 {
			if sh, err := strconv.ParseInt(ops[2], 0, 64); err == nil && bits[ops[1]] != rv32BitsUnknown {
				if sh >= 8 {
					result = rv32BitsByte
				} else if sh > 0 {
					result = rv32BitsHalf
				}
			}
		}
	case "mv":
		if len(ops) == 2 {
			result = bits[ops[1]]
		}
	}
	if sameReg(dst, "zero") || sameReg(dst, "sp") || sameReg(dst, "gp") ||
		sameReg(dst, "tp") || sameReg(dst, "ra") {
		return
	}
	bits[dst] = result
}
