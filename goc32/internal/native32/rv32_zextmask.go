package native32

import (
	"strconv"
	"strings"
)

// A 16-bit truncation arrives at the backend twice, once from the front end as
// a mask and once from the emitter as the shift pair that folds a narrow value
// back into a register:
//
//	li  a5, 65535                 li  a5, 65535
//	...                           ...
//	and s6, a4, a5                slli s6, a4, 16
//	slli s6, s6, 16          ==>  srli s6, s6, 16
//	srli s6, s6, 16
//
// `slli d,s,N; srli d,d,N` already zero-extends the low 32-N bits of s, so a
// mask that only keeps bits inside that field is dead.  The constant is often
// loaded once at the head of the block and reused, so the `li` is tracked per
// straight-line region rather than as the adjacent instruction.

type rv32ZLine struct {
	body, comment string
	drop          bool
}

func rv32FoldMaskBeforeZext(lines []string) []string {
	// Reads of a register anywhere in the function, so the `li` that supplied a
	// folded mask can be deleted only when this mask was its last reader.
	uses := map[string]int{}
	for _, line := range lines {
		body, _, ok := rv32Body(line)
		if !ok {
			continue
		}
		_, ops := rv32Operands(body)
		if len(ops) < 2 {
			continue
		}
		for _, o := range ops[1:] {
			uses[o]++
		}
	}
	out := make([]string, 0, len(lines))
	prev := 0
	for _, reg := range rv32StraightRegions(lines, 0, len(lines)) {
		out = append(out, lines[prev:reg[0]]...)
		out = append(out, rv32ZextRegion(lines[reg[0]:reg[1]], uses)...)
		prev = reg[1]
	}
	out = append(out, lines[prev:]...)
	return out
}

// rv32ZextRegion folds both patterns inside one straight-line region, tracking
// which registers hold a small constant.
func rv32ZextRegion(lines []string, uses map[string]int) []string {
	ins := make([]rv32ZLine, len(lines))
	for i, line := range lines {
		if body, comment, ok := rv32Body(line); ok {
			ins[i] = rv32ZLine{body: body, comment: comment}
		} else {
			ins[i] = rv32ZLine{comment: line}
		}
	}
	consts := map[string]int64{}
	for i := 0; i < len(ins); i++ {
		body := ins[i].body
		if body == "" {
			continue
		}
		// A shift pair that only feeds a narrower mask is a no-op for the mask:
		// andi keeps the low bits, and every extension shifts them back
		// unchanged.  Retarget the mask at the pre-shift source and drop the
		// pair when nothing else reads it.
		if i+2 < len(ins) {
			if d, s, n, ok := rv32ZextPair(ins[i].body, ins[i+1].body); ok && !sameReg(d, s) {
				if dst, src, _, okm := rv32MaskField(ins[i+2].body, consts); okm && sameReg(src, d) {
					if m := rv32MaskValue(ins[i+2].body, consts); m >= 0 && m < int64(1)<<uint(32-n) {
						op, ops := rv32Operands(ins[i+2].body)
						ins[i+2].body = op + " " + dst + ", " + s + ", " + ops[2]
						if uses[d] == 1 || rv32DeadAfter(ins, i+3, d) {
							ins[i].drop = true
							ins[i+1].drop = true
						}
						continue
					}
				}
			}
		}
		// mask + shift pair: the mask is dead.
		if i+2 < len(ins) {
			if dst, src, maskReg, ok := rv32MaskField(ins[i].body, consts); ok {
				if x, xs, ok2 := rv32ShiftOf(ins[i+1].body, "slli", 0); ok2 && sameReg(x, dst) && sameReg(xs, dst) {
					if x2, xs2, ok3 := rv32ShiftOf(ins[i+2].body, "srli", 0); ok3 && sameReg(x2, dst) && sameReg(xs2, dst) {
						n := rv32ShiftAmount(ins[i+1].body)
						if n > 0 && n < 32 && rv32MaskValue(ins[i].body, consts) == int64(1)<<uint(32-n)-1 {
							ins[i+1].body = "slli " + dst + ", " + src + ", " + strconv.Itoa(n)
							ins[i].drop = true
							if maskReg != "" && uses[maskReg] == 1 {
								for j := i - 1; j >= 0; j-- {
									if ins[j].body == "" || ins[j].drop {
										continue
									}
									if c, okc := rv32LoadImm(ins[j].body); okc && sameReg(c.dst, maskReg) {
										ins[j].drop = true
										break
									}
									if d, okd := rv32Written(ins[j].body); okd && sameReg(d, maskReg) {
										break
									}
								}
							}
							continue
						}
					}
				}
			}
		}
		// Track constants, and forget anything the instruction defines.
		if c, ok := rv32LoadImm(body); ok {
			consts[c.dst] = c.val
			continue
		}
		if d, ok := rv32Written(body); ok {
			delete(consts, d)
		}
	}
	out := make([]string, 0, len(lines))
	for i := range ins {
		if ins[i].drop {
			continue
		}
		if ins[i].body == "" {
			out = append(out, ins[i].comment)
			continue
		}
		line := "\t" + ins[i].body
		if ins[i].comment != "" {
			if strings.HasPrefix(ins[i].comment, "#") {
				line += " " + ins[i].comment
			} else {
				line += " # " + ins[i].comment
			}
		}
		out = append(out, line)
	}
	return out
}

// rv32ShiftOf matches `slli d, s, N`; N is checked when n > 0.
func rv32ShiftOf(body, want string, n int) (string, string, bool) {
	op, ops := rv32Operands(body)
	if op != want || len(ops) != 3 {
		return "", "", false
	}
	if n > 0 {
		got, err := strconv.ParseInt(ops[2], 0, 64)
		if err != nil || int(got) != n {
			return "", "", false
		}
	}
	return ops[0], ops[1], true
}

func rv32ShiftAmount(body string) int {
	_, ops := rv32Operands(body)
	if len(ops) != 3 {
		return 0
	}
	n, err := strconv.ParseInt(ops[2], 0, 64)
	if err != nil {
		return 0
	}
	return int(n)
}

// rv32ShiftSelf matches `srli d, d, N` on a named register.
func rv32ShiftSelf(body, want string, n int, reg string) (string, bool) {
	d, s, ok := rv32ShiftOf(body, want, n)
	if !ok || !sameReg(d, s) || !sameReg(d, reg) {
		return "", false
	}
	return d, true
}

// rv32MaskField recognises `andi d,s,M` and `and d,s,c` where c holds a known
// constant. The third result is the mask register for the register form.
func rv32MaskField(body string, consts map[string]int64) (string, string, string, bool) {
	op, ops := rv32Operands(body)
	if len(ops) != 3 {
		return "", "", "", false
	}
	switch op {
	case "andi":
		if _, err := strconv.ParseInt(ops[2], 0, 64); err != nil {
			return "", "", "", false
		}
		return ops[0], ops[1], "", true
	case "and":
		if _, ok := consts[ops[2]]; !ok {
			return "", "", "", false
		}
		return ops[0], ops[1], ops[2], true
	}
	return "", "", "", false
}

func rv32MaskValue(body string, consts map[string]int64) int64 {
	op, ops := rv32Operands(body)
	if len(ops) != 3 {
		return -1
	}
	switch op {
	case "andi":
		v, err := strconv.ParseInt(ops[2], 0, 64)
		if err != nil {
			return -1
		}
		return v
	case "and":
		return consts[ops[2]]
	}
	return -1
}

// rv32Written reports the destination register of an instruction, if any.
func rv32Written(body string) (string, bool) {
	op, ops := rv32Operands(body)
	if len(ops) == 0 {
		return "", false
	}
	switch op {
	case "sb", "sh", "sw", "beq", "bne", "blt", "bge", "bltu", "bgeu", "j", "ret",
		"beqz", "bnez", "blez", "bgez", "bltz", "bgtz", "jal", "jalr", "call":
		return "", false
	}
	return ops[0], true
}

type rv32Imm struct {
	dst string
	val int64
}

func rv32LoadImm(body string) (rv32Imm, bool) {
	op, ops := rv32Operands(body)
	if op != "li" || len(ops) != 2 {
		return rv32Imm{}, false
	}
	v, err := strconv.ParseInt(ops[1], 0, 64)
	if err != nil {
		return rv32Imm{}, false
	}
	return rv32Imm{dst: ops[0], val: v}, true
}

// rv32CountRegUse counts instructions that read reg.
var _ = strings.TrimSpace

// rv32ZextPair matches the two-instruction extension the emitter emits for a
// narrow value: `slli d,s,N` followed by `srli|srai d,d,N`.  The result is the
// narrow value zero- or sign-extended, so its low 32-N bits are still s's.
func rv32ZextPair(first, second string) (string, string, int, bool) {
	d, s, ok := rv32ShiftOf(first, "slli", 0)
	if !ok || sameReg(d, s) {
		return "", "", 0, false
	}
	n := rv32ShiftAmount(first)
	if n <= 0 || n >= 32 {
		return "", "", 0, false
	}
	for _, op := range []string{"srli", "srai"} {
		if x, xs, ok2 := rv32ShiftOf(second, op, n); ok2 && sameReg(x, d) && sameReg(xs, d) {
			return d, s, n, true
		}
	}
	return "", "", 0, false
}

// rv32DeadAfter reports whether reg is overwritten before it is read again from
// position from onwards.  A call clobbers every caller-saved register, so it
// counts as an overwrite too.
func rv32DeadAfter(ins []rv32ZLine, from int, reg string) bool {
	for j := from; j < len(ins); j++ {
		if ins[j].body == "" || ins[j].drop {
			continue
		}
		if strings.HasPrefix(ins[j].body, "call ") {
			switch {
			case strings.HasPrefix(reg, "a"), strings.HasPrefix(reg, "t"):
				return true
			}
		}
		d, ok := rv32Written(ins[j].body)
		if ok && sameReg(d, reg) {
			return true
		}
		_, ops := rv32Operands(ins[j].body)
		if len(ops) < 2 {
			continue
		}
		for _, o := range ops[1:] {
			if sameReg(o, reg) {
				return false
			}
			// A load or store reads its base register: "off(reg)".
			if k := strings.IndexByte(o, '('); k >= 0 && strings.HasSuffix(o, ")") {
				if sameReg(o[k+1:len(o)-1], reg) {
					return false
				}
			}
		}
	}
	return false
}
