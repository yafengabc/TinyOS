package native32

import (
	"strconv"
	"strings"
)

// Frame slots that only ever hold an accumulator.
//
// The emitter gives a value that lives across a loop a frame slot and writes it
// back after every update, then reloads it for the next one, because the IR
// value is memory-resident:
//
//	sw  s1, 0(sp) # goc32pool      slli s1, a4, 16
//	lw  a4, 0(s3)                  srli s1, s1, 16
//	lh  a4, 0(a0)             ==>
//	lw  a4, 0(sp)                  (the store and the reload are both gone)
//	add a4, a4, a0
//
// The pool passes run before this one and own the loop-carried cases; whatever
// they leave inside a straight-line region is a store whose only reader is the
// reload right after it.  This pass forwards those reloads from the stored
// register and then deletes the store when nothing in the function reads the
// slot any more.
//
// A slot is left alone when the function materialises its address with
// `addi x, sp, K` (the address escapes into a call, which may read or write the
// slot without the pass seeing it) or when it is accessed with a narrower
// access than a word (the halves would need separate facts).

type rv32Slot struct {
	off, size int
}

func rv32ForwardSpillSlots(lines []string, size bool) []string {
	escaped := rv32EscapedFrame(lines, size)
	reads := map[rv32Slot]int{}
	narrow := map[int]bool{}
	var stores []int
	for i, line := range lines {
		body, comment, ok := rv32Body(line)
		if !ok {
			continue
		}
		if strings.Contains(comment, "goc32keep") {
			// The emitter pins these stores: a varargs save area or a frame the
			// callee is about to read through a pointer the pass cannot see.
			continue
		}
		op, _, base, off, okm := rv32SplitMem(body)
		if !okm || !sameReg(base, "sp") {
			continue
		}
		size := rv32MemSize(op)
		if size != 4 {
			// A narrower access to the same bytes needs its own facts; leave the
			// whole word alone.
			for k := off; k < off+4; k++ {
				narrow[k] = true
			}
			continue
		}
		if rv32MemIsStore(op) {
			stores = append(stores, i)
			continue
		}
		reads[rv32Slot{off, size}]++
	}
	if len(reads) == 0 {
		return lines
	}
	// Per-line replacement, same length as the input: "" means deleted.
	slotAt := make([]string, len(lines))
	for i, line := range lines {
		slotAt[i] = line
	}
	forwarded := map[rv32Slot]int{}
	for _, r := range rv32StraightRegions(lines, 0, len(lines)) {
		rv32SpillRegion(lines, r[0], r[1], slotAt, forwarded)
	}
	drop := make([]bool, len(lines))
	for _, i := range stores {
		body, _, _ := rv32Body(lines[i])
		_, _, _, off, _ := rv32SplitMem(body)
		key := rv32Slot{off, 4}
		if forwarded[key] == 0 || forwarded[key] != reads[key] {
			continue
		}
		if escaped(off, 4) {
			continue
		}
		if narrow[off] || narrow[off+1] || narrow[off+2] || narrow[off+3] {
			continue
		}
		drop[i] = true
	}
	out := make([]string, 0, len(lines))
	for i := range lines {
		if drop[i] || slotAt[i] == "" {
			continue
		}
		out = append(out, slotAt[i])
	}
	return out
}

// rv32SpillRegion forwards word reloads of a frame slot inside lines[a:b],
// writing the result into slotAt and counting the replacements per slot.
func rv32SpillRegion(lines []string, a, b int, slotAt []string, forwarded map[rv32Slot]int) {
	mem := map[string]string{}
	kill := func(reg string) {
		if reg == "" {
			return
		}
		for key, held := range mem {
			base, _, _ := strings.Cut(key, "/")
			if sameReg(held, reg) || sameReg(base, reg) {
				delete(mem, key)
			}
		}
	}
	for i := a; i < b; i++ {
		body, comment, ok := rv32Body(lines[i])
		if !ok {
			continue
		}
		if strings.Contains(comment, "goc32keep") {
			mem = map[string]string{}
			continue
		}
		op, val, base, off, okm := rv32SplitMem(body)
		key := canonReg(base) + "/" + strconv.Itoa(off)
		switch {
		case okm && rv32MemIsStore(op):
			kill(rv32Writes("\t" + body))
			if base != "" {
				mem = map[string]string{key: val}
			} else {
				mem = map[string]string{}
			}
		case okm && rv32MemIsLoad(op) && sameReg(base, "sp") && rv32MemSize(op) == 4:
			held, hit := mem[key]
			if !hit {
				kill(val)
				continue
			}
			kill(val)
			forwarded[rv32Slot{off, 4}]++
			if sameReg(held, val) {
				slotAt[i] = ""
				continue
			}
			slotAt[i] = "\tmv " + val + ", " + held
			mem[key] = val
		case okm && rv32MemIsLoad(op):
			kill(val)
		default:
			kill(rv32Writes("\t" + body))
		}
	}
}

func rv32MemSize(op string) int {
	switch op {
	case "sb", "lb", "lbu":
		return 1
	case "sh", "lh", "lhu":
		return 2
	}
	return 4
}

// rv32EscapedFrame reports whether a frame byte range may be reached through a
// pointer that left the function.
func rv32EscapedFrame(lines []string, size bool) func(off, size int) bool {
	type span struct{ lo, hi int }
	var spans []span
	for _, line := range lines {
		body, _, ok := rv32Body(line)
		if !ok {
			continue
		}
		op, ops := rv32Operands(body)
		if op != "addi" || len(ops) != 3 || !sameReg(ops[1], "sp") || (size && sameReg(ops[0], "sp")) {
			continue
		}
		k, err := strconv.ParseInt(ops[2], 0, 64)
		if err != nil {
			continue
		}
		// An interior pointer may be passed on, so widen the range: the object
		// it points into is reachable in full.
		spans = append(spans, span{int(k), int(k) + 64})
	}
	return func(off, size int) bool {
		for _, s := range spans {
			if off+size > s.lo && off < s.hi {
				return true
			}
		}
		return false
	}
}
