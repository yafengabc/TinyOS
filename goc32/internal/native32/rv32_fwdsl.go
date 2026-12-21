package native32

import (
	"strconv"
	"strings"
)

// rv32ForwardStoreLoads removes a reload that reads back a value the same
// straight-line region has just written to the same address.
//
// The emitter writes an accumulator back to memory after every element and
// reloads it at the next one, because the address is only known through a
// pointer and the value cannot stay in a register variable:
//
//	sw  a6, 0(s6)
//	lh  a7, 0(t0)
//	lh  a0, 0(t1)
//	mul a1, a7, a0
//	lw  a6, 0(s6)     ; the store above is the only writer of 0(s6)
//	add a6, a6, a1
//
// The reload is redundant: no other instruction in the run writes memory, so
// 0(s6) still holds what was stored, and no aliasing pointer can have changed
// it either.  The load becomes a copy, or disappears when it targets the same
// register, and after unrolling the accumulator is written back once instead
// of once per element.
//
// A store through any base register invalidates every entry: two pointers may
// alias, and the pass must not assume the program is free of aliasing.  Frame
// slots are left alone; the pool passes own them.

func rv32ForwardStoreLoads(lines []string) []string {
	out := make([]string, 0, len(lines))
	prev := 0
	for _, reg := range rv32StraightRegions(lines, 0, len(lines)) {
		out = append(out, lines[prev:reg[0]]...)
		out = append(out, rv32ForwardRegion(lines[reg[0]:reg[1]])...)
		prev = reg[1]
	}
	out = append(out, lines[prev:]...)
	return out
}

func rv32MemIsLoad(op string) bool {
	switch op {
	case "lb", "lbu", "lh", "lhu", "lw", "lwu":
		return true
	}
	return false
}

func rv32MemIsStore(op string) bool {
	switch op {
	case "sb", "sh", "sw":
		return true
	}
	return false
}

func rv32ForwardRegion(lines []string) []string {
	mem := map[string]string{} // canonical base/offset -> register holding it
	out := make([]string, 0, len(lines))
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
	for _, line := range lines {
		body, _, ok := rv32Body(line)
		if !ok {
			out = append(out, line)
			continue
		}
		op, val, base, off, okm := rv32SplitMem(body)
		if okm && base == "sp" {
			out = append(out, line)
			continue
		}
		key := canonReg(base) + "/" + strconv.Itoa(off)
		switch {
		case okm && rv32MemIsStore(op):
			kill(rv32Writes("\t" + body))
			if base != "" {
				mem = map[string]string{key: val}
			} else {
				mem = map[string]string{}
			}
			out = append(out, line)
			continue
		case okm && rv32MemIsLoad(op):
			held, hit := mem[key]
			if !hit || base == "" {
				kill(val)
				out = append(out, line)
				continue
			}
			kill(val)
			if sameReg(held, val) {
				continue
			}
			out = append(out, "\tmv "+val+", "+held)
			mem[key] = val
			continue
		}
		out = append(out, line)
		kill(rv32Writes("\t" + body))
	}
	return out
}
