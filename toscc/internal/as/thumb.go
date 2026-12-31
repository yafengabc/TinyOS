package as

import (
	"fmt"
	"strconv"
	"strings"

	"toscc/internal/obj"
)

var thRegs = map[string]uint32{
	"sp": 13, "lr": 14, "pc": 15, "ip": 12, "sl": 10, "fp": 11,
}

func thReg(s string) (uint32, error) {
	s = strings.ToLower(strings.TrimSpace(s))
	if r, ok := thRegs[s]; ok {
		return r, nil
	}
	if strings.HasPrefix(s, "r") {
		n, err := strconv.Atoi(s[1:])
		if err == nil && n >= 0 && n < 16 {
			return uint32(n), nil
		}
	}
	return 0, fmt.Errorf("bad Thumb register %q", s)
}

func thImm(s string) (int64, error) {
	s = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(s), "#"))
	v, err := strconv.ParseInt(s, 0, 64)
	if err != nil {
		return 0, fmt.Errorf("bad immediate %q", s)
	}
	return v, nil
}

var condCodes = map[string]uint16{
	"eq": 0, "ne": 1, "cs": 2, "hs": 2, "cc": 3, "lo": 3,
	"mi": 4, "pl": 5, "vs": 6, "vc": 7, "hi": 8, "ls": 9,
	"ge": 10, "lt": 11, "gt": 12, "le": 13, "al": 14,
}

func t16(v uint16) []byte    { return u16(v) }
func t32(a, b uint16) []byte { return []byte{byte(a), byte(a >> 8), byte(b), byte(b >> 8)} }

func alignTo(n, a int) int {
	if a <= 1 {
		return n
	}
	return (n + a - 1) / a * a
}

// memThumb parses "[rn, #imm]" and "[rn]".
func memThumb(s string) (base uint32, off int64, err error) {
	s = strings.TrimSpace(s)
	if !strings.HasPrefix(s, "[") || !strings.HasSuffix(s, "]") {
		return 0, 0, fmt.Errorf("bad memory operand %q", s)
	}
	inner := s[1 : len(s)-1]
	if i := strings.IndexByte(inner, ','); i >= 0 {
		base, err = thReg(inner[:i])
		if err != nil {
			return 0, 0, err
		}
		off, err = thImm(inner[i+1:])
		return base, off, err
	}
	base, err = thReg(inner)
	return base, 0, err
}

// thumbCondBase strips an IT-block condition suffix from an instruction
// mnemonic.  Branch spellings are excluded (they are condition codes of B,
// not IT-predicated instructions).
func thumbCondBase(mn string) (string, bool) {
	if len(mn) < 4 {
		return "", false
	}
	cc := mn[len(mn)-2:]
	if _, ok := condCodes[cc]; !ok {
		return "", false
	}
	base := mn[:len(mn)-2]
	switch base {
	case "str", "strb", "strh", "ldr", "ldrb", "ldrh", "ldrsb", "ldrsh",
		"mov", "movs", "add", "adds", "sub", "subs", "mul", "mla", "mls",
		"movw", "movt", "lsl", "lsr", "asr", "lsls", "lsrs", "asrs",
		"cmp", "cmn", "tst", "teq", "eor", "eors", "and", "ands", "orr", "orrs",
		"bic", "bics", "mvn", "mvns", "uxtb", "uxth", "sxtb", "sxth":
		return base, true
	}
	return "", false
}

func low(r uint32) bool { return r < 8 }

// thumbInsn encodes one Thumb instruction.
func (a *asm) thumbInsn(text string, off int, sizeOnly bool) ([]byte, bool, error) {
	fields := strings.Fields(text)
	if len(fields) == 0 {
		return nil, false, nil
	}
	rawMn := fields[0]
	mn := rawMn
	if i := strings.IndexByte(mn, '.'); i > 0 {
		mn = mn[:i] // .w / .n width suffix; encoding handler picks the width
	}
	rest := strings.TrimSpace(strings.TrimPrefix(text, rawMn))
	ops := splitOps(rest)
	// Conditional suffixes are controlled by the preceding IT block; the
	// instruction encoding itself is unchanged.
	if base, ok := thumbCondBase(mn); ok {
		mn = base
	}

	get := func(i int) (string, error) {
		if i >= len(ops) {
			return "", a.errf("%s: missing operand", mn)
		}
		return ops[i], nil
	}
	reg := func(i int) (uint32, error) {
		s, err := get(i)
		if err != nil {
			return 0, err
		}
		return thReg(s)
	}
	imm := func(i int) (int64, error) {
		s, err := get(i)
		if err != nil {
			return 0, err
		}
		return thImm(s)
	}
	one := func(v uint16) ([]byte, bool, error) { return t16(v), false, nil }
	two := func(a, b uint16) ([]byte, bool, error) { return t32(a, b), false, nil }

	// Thumb LDMIA/STMIA.  The 16-bit form handles low registers with
	// writeback (pointerized loops use the single-register post-increment
	// form stmia r2!, {r0}); Thumb-2 adds a 32-bit form with any register
	// base/list and optional writeback, used for block copies.
	if mn == "stmia" || mn == "ldmia" {
		if len(ops) != 2 {
			return nil, false, a.errf("%s: want base[!] and register list", mn)
		}
		bs := strings.TrimSpace(ops[0])
		writeback := strings.HasSuffix(bs, "!")
		if writeback {
			bs = strings.TrimSuffix(bs, "!")
		}
		base, err := thReg(bs)
		if err != nil || base >= 13 {
			return nil, false, a.errf("%s: bad base register %q", mn, ops[0])
		}
		ls := strings.TrimSpace(ops[1])
		if len(ls) < 2 || ls[0] != '{' || ls[len(ls)-1] != '}' {
			return nil, false, a.errf("%s: bad register list %q", mn, ops[1])
		}
		var mask uint16
		allLow := true
		for _, part := range strings.Split(ls[1:len(ls)-1], ",") {
			part = strings.TrimSpace(part)
			if part == "" {
				return nil, false, a.errf("%s: empty register list", mn)
			}
			r, err := thReg(part)
			if err != nil || r >= 15 {
				return nil, false, a.errf("%s: bad register %q", mn, part)
			}
			if r == base {
				return nil, false, a.errf("%s: base register cannot be in list", mn)
			}
			if r > 7 {
				allLow = false
			}
			mask |= 1 << r
		}
		if mask == 0 {
			return nil, false, a.errf("%s: empty register list", mn)
		}
		if base <= 7 && allLow && writeback {
			w := uint16(0xC000)
			if mn == "ldmia" {
				w = 0xC800
			}
			return one(w | uint16(base)<<8 | mask)
		}
		if a.arch != Thumb2 {
			return nil, false, a.errf("%s: %s without low-register writeback requires Thumb-2", mn, ops[0])
		}
		first := uint16(0xE880) | uint16(base)
		if mn == "ldmia" {
			first |= 0x0010
		}
		if writeback {
			first |= 0x0020
		}
		return two(first, mask)
	}

	// Thumb-2 If-Then block.  Subsequent instructions are encoded normally;
	// the processor applies the condition from ITSTATE, so the internal
	// assembler only needs to emit the IT word itself.
	if strings.HasPrefix(mn, "it") {
		pat := mn[2:]
		ok := len(pat) <= 3
		for i := 0; ok && i < len(pat); i++ {
			if pat[i] != 't' && pat[i] != 'e' {
				ok = false
			}
		}
		if ok {
			if a.arch != Thumb2 {
				return nil, false, a.errf("IT block requires Thumb-2")
			}
			if len(ops) != 1 {
				return nil, false, a.errf("%s takes a condition", mn)
			}
			cond, ok := condCodes[ops[0]]
			if !ok || cond >= 14 {
				return nil, false, a.errf("%s: bad condition %q", mn, ops[0])
			}
			// Mask bits are the low condition bit for each subsequent
			// instruction: T keeps firstcond<0>, E inverts it; the first
			// zero bit terminates the IT block.  Verified against clang for
			// it eq/ne, itt eq/ne and ite eq/ne.
			bits := uint16(0)
			cbit := uint16(cond & 1)
			for i := 0; i < len(pat); i++ {
				bits <<= 1
				b := cbit
				if pat[i] == 'e' {
					b ^= 1
				}
				bits |= b
			}
			p := len(pat)
			mask := bits<<uint(4-p) | 1<<uint(3-p)
			return one(0xBF00 | cond<<4 | mask)
		}
	}

	// Unconditional and conditional branches, and BL.
	if mn == "b" {
		return a.thumbB(ops[0], off, sizeOnly)
	}
	if len(mn) > 1 && mn[0] == 'b' && mn != "bl" && mn != "blx" && mn != "bx" {
		cond, ok := condCodes[mn[1:]]
		if !ok {
			return nil, false, a.errf("unknown branch %q", mn)
		}
		name := ops[0]
		s, found := a.obj.Syms[name]
		if !found || s.Sec == nil {
			if sizeOnly {
				if a.widen[a.line] {
					return t32(0xF000, 0x8000), false, nil
				}
				return one(0xD000 | cond<<8)
			}
			return nil, false, a.errf("undefined symbol %q", name)
		}
		if s.Sec != a.cur {
			return nil, false, a.errf("conditional branch to another section (%s)", name)
		}
		if sizeOnly {
			if a.widen[a.line] {
				return t32(0xF000, 0x8000), false, nil
			}
			return one(0xD000 | cond<<8)
		}
		rel := s.Value - (off + 4)
		// Once relaxation marks a branch wide, the emit pass must keep that
		// width even if the settled layout would now fit the 16-bit form.
		// Otherwise symbols from the sizing pass no longer match emitted
		// offsets and every later branch target drifts.
		if a.widen[a.line] {
			if a.arch != Thumb2 {
				return nil, false, a.errf("conditional branch out of range on ARMv6-M")
			}
			h1, h2 := thumbCondWide(cond, rel)
			return t32(h1, h2), false, nil
		}
		if rel >= -256 && rel <= 254 && rel%2 == 0 {
			return one(0xD000 | cond<<8 | uint16(rel>>1)&0xff)
		}
		if a.arch != Thumb2 {
			return t16(0xD000 | cond<<8), true, nil
		}
		h1, h2 := thumbCondWide(cond, rel)
		return t32(h1, h2), true, nil
	}

	if mn == "cbz" || mn == "cbnz" {
		if len(ops) != 2 {
			return nil, false, a.errf("%s takes two operands", mn)
		}
		rt, err := reg(0)
		if err != nil {
			return nil, false, err
		}
		if rt > 7 {
			return nil, false, a.errf("%s needs a low register", mn)
		}
		base := uint16(0xB100)
		if mn == "cbnz" {
			base = 0xB900
		}
		if sizeOnly {
			return t16(base | uint16(rt)), false, nil
		}
		s, found := a.obj.Syms[ops[1]]
		if !found || s.Sec == nil {
			return nil, false, a.errf("undefined symbol %q", ops[1])
		}
		if s.Sec != a.cur {
			return nil, false, a.errf("%s to another section (%s)", mn, ops[1])
		}
		rel := int(s.Value - (off + 4))
		if rel < 0 || rel > 126 || rel&1 != 0 {
			return nil, false, a.errf("%s target out of range (%d)", mn, rel)
		}
		return t16(base | uint16(rel>>1)<<3 | uint16(rt)), false, nil
	}
	switch mn {
	case "nop":
		return one(0xBF00)
	case "bx":
		r, err := reg(0)
		if err != nil {
			return nil, false, err
		}
		return one(0x4700 | uint16(r&15)<<3)
	case "blx":
		r, err := reg(0)
		if err != nil {
			return nil, false, err
		}
		return one(0x4780 | uint16(r&15)<<3)
	case "bl":
		e, err := parseExpr(ops[0])
		if err != nil || !e.hasSym {
			return nil, false, a.errf("bl needs a symbol")
		}
		a.addReloc(obj.ARMBl, off, e.sym, e.add)
		return t32(0xF000, 0xF800), false, nil
	case "goc32jmp":
		// Tail branch to a symbol defined in another object/section (B.W T4).
		// A plain `b` to a symbol the assembler cannot see in the current
		// section is rejected, so the emitter uses this pseudo op instead.
		e, err := parseExpr(ops[0])
		if err != nil || !e.hasSym {
			return nil, false, a.errf("goc32jmp needs a symbol")
		}
		if a.arch != Thumb2 {
			return nil, false, a.errf("goc32jmp needs Thumb-2")
		}
		a.addReloc(obj.ARMB, off, e.sym, e.add)
		return t32(0xF000, 0x9000), false, nil
	case "push", "pop":
		list, err := thRegList(ops[0])
		if err != nil {
			return nil, false, err
		}
		// T1 encodes r0-r7 plus lr/pc in one 16-bit instruction.  T2 (the
		// wide form) reaches r8-r12 as well, which is what a Thumb-2
		// prologue needs once the allocator runs out of low registers: the
		// alternative is one STR/LDR per register.
		mask := uint16(0)
		wmask := uint16(0)
		wide := false
		for _, r := range list {
			switch {
			case r < 8:
				mask |= 1 << r
				wmask |= 1 << r
			case r <= 12:
				wide = true
				wmask |= 1 << r
			case r == 14 && mn == "push":
				mask |= 1 << 8
				wmask |= 1 << 14
			case r == 15 && mn == "pop":
				mask |= 1 << 8
				wmask |= 1 << 15
			default:
				return nil, false, a.errf("%s cannot move %s", mn, regName(r))
			}
		}
		if wide {
			if a.arch != Thumb2 {
				return nil, false, a.errf("%s of a high register needs ARMv7-M", mn)
			}
			if mn == "push" {
				return t32(0xE92D, wmask), false, nil
			}
			return t32(0xE8BD, wmask), false, nil
		}
		if mn == "push" {
			return one(0xB400 | mask)
		}
		return one(0xBC00 | mask)
	case "tbb", "tbh":
		if a.arch != Thumb2 {
			return nil, false, a.errf("%s needs Thumb-2", mn)
		}
		if len(ops) != 1 {
			return nil, false, a.errf("%s takes a bracketed operand", mn)
		}
		inner := strings.TrimSpace(ops[0])
		if len(inner) < 2 || inner[0] != '[' || inner[len(inner)-1] != ']' {
			return nil, false, a.errf("%s takes a bracketed operand", mn)
		}
		parts := strings.Split(inner[1:len(inner)-1], ",")
		if (mn == "tbb" && len(parts) != 2) || (mn == "tbh" && len(parts) != 3) {
			return nil, false, a.errf("%s: bad operand list", mn)
		}
		rn, err := thReg(strings.TrimSpace(parts[0]))
		if err != nil {
			return nil, false, err
		}
		rm, err := thReg(strings.TrimSpace(parts[1]))
		if err != nil {
			return nil, false, err
		}
		if mn == "tbh" && strings.ReplaceAll(strings.TrimSpace(parts[2]), " ", "") != "lsl#1" {
			return nil, false, a.errf("tbh requires lsl #1")
		}
		hw1 := uint16(0xE8D0) | uint16(rn&15)
		hw2 := uint16(0xF000) | uint16(rm&15)
		if mn == "tbh" {
			hw2 |= 0x10
		}
		return t32(hw1, hw2), false, nil
	case "svc":
		v, err := imm(0)
		if err != nil {
			return nil, false, err
		}
		return one(0xDF00 | uint16(v&0xff))
	case "udf":
		v, verr := imm(0)
		if verr != nil {
			return nil, false, verr
		}
		return one(0xDE00 | uint16(v&0xff))
	case "movw", "movt":
		rd, err := reg(0)
		if err != nil {
			return nil, false, err
		}
		v, err := imm(1)
		if err != nil {
			return nil, false, err
		}
		hw := uint16(0xF240)
		if mn == "movt" {
			hw = 0xF2C0
		}
		u := uint16(v)
		i := (u >> 11) & 1
		imm4 := (u >> 12) & 0xf
		imm3 := (u >> 8) & 7
		imm8 := u & 0xff
		return two(hw|i<<10|imm4, imm3<<12|uint16(rd)<<8|imm8)
	case "mov":
		rd, err := reg(0)
		if err != nil {
			return nil, false, err
		}
		if len(ops) > 1 && strings.HasPrefix(strings.TrimSpace(ops[1]), "#") {
			v, err := imm(1)
			if err != nil {
				return nil, false, err
			}
			if low(rd) && v >= 0 && v <= 255 {
				return one(0x2000 | uint16(rd)<<8 | uint16(v))
			}
			if a.arch == Thumb2 && v >= 0 && v <= 0xffffffff {
				if _, ok := thumbModImmInverse(uint32(v)); ok {
					return a.thumbImm12(0xF040, 0, 15, v, rd, 0)
				}
			}
			return nil, false, a.errf("mov #imm needs a low register and 0..255, or a Thumb-2 modified immediate")
		}
		rm, err := reg(1)
		if err != nil {
			return nil, false, err
		}
		return one(0x4600 | uint16((rd&8)<<4) | uint16(rm&15)<<3 | uint16(rd&7))
	case "mvn", "mvns":
		rd, err := reg(0)
		if err != nil {
			return nil, false, err
		}
		s := uint16(0)
		if mn == "mvns" {
			s = 0x10
		}
		if len(ops) > 1 && strings.HasPrefix(strings.TrimSpace(ops[1]), "#") {
			if a.arch != Thumb2 {
				return nil, false, a.errf("mvn immediate needs Thumb-2")
			}
			v, err := imm(1)
			if err != nil {
				return nil, false, err
			}
			return a.thumbImm12(0xF060, s, 15, v, rd, 0)
		}
		if a.arch != Thumb2 {
			return nil, false, a.errf("mvn needs Thumb-2")
		}
		rm, err := reg(1)
		if err != nil {
			return nil, false, err
		}
		return two(0xEA60|s|15, uint16(rd)<<8|uint16(rm))
	case "movs":
		rd, err := reg(0)
		if err != nil {
			return nil, false, err
		}
		if strings.HasPrefix(strings.TrimSpace(ops[1]), "#") {
			v, err := imm(1)
			if err != nil {
				return nil, false, err
			}
			if !low(rd) || v < 0 || v > 255 {
				return nil, false, a.errf("movs #imm needs a low register and 0..255")
			}
			return one(0x2000 | uint16(rd)<<8 | uint16(v))
		}
		rm, err := reg(1)
		if err != nil {
			return nil, false, err
		}
		if low(rd) && low(rm) {
			return one(uint16(rm)<<3 | uint16(rd))
		}
		if a.arch != Thumb2 {
			return nil, false, a.errf("movs with a high register needs Thumb-2")
		}
		return two(0xEA5F, uint16(rd)<<8|uint16(rm))
	case "mul":
		rd, err := reg(0)
		if err != nil {
			return nil, false, err
		}
		rn, err := reg(1)
		if err != nil {
			return nil, false, err
		}
		rm, err := reg(2)
		if err != nil {
			return nil, false, err
		}
		if a.arch != Thumb2 {
			return nil, false, a.errf("mul with three registers needs Thumb-2")
		}
		/* MUL T2: FB00|Rn, F000|RdRm.  Verified with
		   clang -mcpu=cortex-m33: mul r2,r4,r5 -> fb04 f205. */
		return t32(0xFB00|uint16(rn), 0xF000|uint16(rd)<<8|uint16(rm)), false, nil
	case "muls":
		if len(ops) != 2 {
			return nil, false, a.errf("muls takes two registers")
		}
		rd, err := reg(0)
		if err != nil {
			return nil, false, err
		}
		rm, err := reg(1)
		if err != nil {
			return nil, false, err
		}
		if !low(rd) || !low(rm) {
			return nil, false, a.errf("muls needs low registers")
		}
		return one(0x4340 | uint16(rm)<<3 | uint16(rd))
	case "cmp":
		rn, err := reg(0)
		if err != nil {
			return nil, false, err
		}
		if strings.HasPrefix(strings.TrimSpace(ops[1]), "#") {
			v, err := imm(1)
			if err != nil {
				return nil, false, err
			}
			if low(rn) && v >= 0 && v <= 255 {
				return one(0x2800 | uint16(rn)<<8 | uint16(v))
			}
			if a.arch != Thumb2 {
				return nil, false, a.errf("cmp with a high register or big immediate needs Thumb-2")
			}
			return a.thumbImm12(0xF1B0, 0, rn, v, 15, 0)
		}
		rm, err := reg(1)
		if err != nil {
			return nil, false, err
		}
		if low(rn) && low(rm) {
			return one(0x4280 | uint16(rm)<<3 | uint16(rn))
		}
		return one(0x4500 | uint16((rn&8)<<4) | uint16(rm&15)<<3 | uint16(rn&7))
	case "umull", "smull":
		if len(ops) != 4 {
			return nil, false, a.errf("%s takes four registers", mn)
		}
		if a.arch != Thumb2 {
			return nil, false, a.errf("%s needs Thumb-2", mn)
		}
		rdlo, err := reg(0)
		if err != nil {
			return nil, false, err
		}
		rdhi, err := reg(1)
		if err != nil {
			return nil, false, err
		}
		rn, err := reg(2)
		if err != nil {
			return nil, false, err
		}
		rm, err := reg(3)
		if err != nil {
			return nil, false, err
		}
		/* Verified against clang: umull r1,r2,r0,r1 = fba0 1201,
		   smull r1,r2,r0,r1 = fb80 1201. */
		hw1 := uint16(0xFBA0)
		if mn == "smull" {
			hw1 = 0xFB80
		}
		return t32(hw1|uint16(rn&15), uint16(rdlo&15)<<12|uint16(rdhi&15)<<8|uint16(rm&15)), false, nil
	case "mla", "mls":
		if len(ops) != 4 {
			return nil, false, a.errf("%s takes four registers", mn)
		}
		if a.arch != Thumb2 {
			return nil, false, a.errf("%s needs Thumb-2", mn)
		}
		rd, err := reg(0)
		if err != nil {
			return nil, false, err
		}
		rn, err := reg(1)
		if err != nil {
			return nil, false, err
		}
		rm, err := reg(2)
		if err != nil {
			return nil, false, err
		}
		ra, err := reg(3)
		if err != nil {
			return nil, false, err
		}
		/* mla r3,r1,r2,r0 = fb01 0302; mls = fb01 0312. */
		op := uint16(0)
		if mn == "mls" {
			op = 0x10
		}
		return t32(0xFB00|uint16(rn&15), uint16(ra&15)<<12|uint16(rd&15)<<8|op|uint16(rm&15)), false, nil
	case "smmul":
		if len(ops) != 3 {
			return nil, false, a.errf("%s takes three registers", mn)
		}
		if a.arch != Thumb2 {
			return nil, false, a.errf("%s needs Thumb-2", mn)
		}
		rd, err := reg(0)
		if err != nil {
			return nil, false, err
		}
		rn, err := reg(1)
		if err != nil {
			return nil, false, err
		}
		rm, err := reg(2)
		if err != nil {
			return nil, false, err
		}
		/* smmul r1,r0,r1 = fb50 f101. */
		return t32(0xFB50|uint16(rn&15), 0xF000|uint16(rd&15)<<8|uint16(rm&15)), false, nil
	case "smmla":
		if len(ops) != 4 {
			return nil, false, a.errf("%s takes four registers", mn)
		}
		if a.arch != Thumb2 {
			return nil, false, a.errf("%s needs Thumb-2", mn)
		}
		rd, err := reg(0)
		if err != nil {
			return nil, false, err
		}
		rn, err := reg(1)
		if err != nil {
			return nil, false, err
		}
		rm, err := reg(2)
		if err != nil {
			return nil, false, err
		}
		ra, err := reg(3)
		if err != nil {
			return nil, false, err
		}
		/* smmla r1,r1,r0,r0 = fb51 0100. */
		return t32(0xFB50|uint16(rn&15), uint16(ra&15)<<12|uint16(rd&15)<<8|uint16(rm&15)), false, nil
	case "rsb", "rsbs":
		// RSB rd, rn, rm[, lsl #k] -> rd = rm - rn.
		if len(ops) != 3 && len(ops) != 4 {
			return nil, false, a.errf("%s takes three or four operands", mn)
		}
		rd, err := reg(0)
		if err != nil {
			return nil, false, err
		}
		rn, err := reg(1)
		if err != nil {
			return nil, false, err
		}
		// RSB immediate: only #0 is emitted by the code generator (negation).
		// NEGS Rd,Rm = RSBS Rd,Rm,#0 (0x4240); Thumb-2 RSB.W matches clang:
		// rsb r4,r8,#0 -> f1c8 0400.
		if strings.HasPrefix(strings.TrimSpace(ops[2]), "#") {
			v, verr := thImm(ops[2])
			if verr != nil {
				return nil, false, verr
			}
			if v != 0 {
				return nil, false, a.errf("%s immediate only supports #0", mn)
			}
			if mn == "rsbs" && low(rd) && low(rn) {
				return t16(0x4240 | uint16(rn)<<3 | uint16(rd)), false, nil
			}
			if a.arch != Thumb2 {
				return nil, false, a.errf("%s immediate needs Thumb-2", mn)
			}
			sbit := uint16(0)
			if mn == "rsbs" {
				sbit = 0x10
			}
			return t32(0xF1C0|sbit|uint16(rn&15), uint16(rd&15)<<8), false, nil
		}
		if a.arch != Thumb2 {
			return nil, false, a.errf("%s needs Thumb-2", mn)
		}
		rm, err := reg(2)
		if err != nil {
			return nil, false, err
		}
		var typ, amt uint32
		if len(ops) == 4 {
			typ, amt, err = thShiftSpec(ops[3])
			if err != nil {
				return nil, false, err
			}
		}
		sbit := uint16(0)
		if mn == "rsbs" {
			sbit = 0x10
		}
		imm3 := (amt >> 2) & 7
		imm2 := amt & 3
		/* rsb r1,r1,r1,lsl #3 = ebc1 01c1. */
		hw1 := 0xEBC0 | sbit | uint16(rn&15)
		hw2 := uint16(imm3)<<12 | uint16(rd&15)<<8 | uint16(imm2)<<6 | uint16(typ)<<4 | uint16(rm&15)
		return t32(hw1, hw2), false, nil
	case "and", "ands", "orr", "orrs", "eor", "eors":
		rd, err := reg(0)
		if err != nil {
			return nil, false, err
		}
		base := uint16(0x4000)
		wide := uint16(0xEA00)
		immBase := uint16(0xF000)
		switch {
		case strings.HasPrefix(mn, "orr"):
			base, wide, immBase = 0x4300, 0xEA40, 0xF040
		case strings.HasPrefix(mn, "eor"):
			base, wide, immBase = 0x4040, 0xEA80, 0xF080
		}
		s := uint16(0x10)
		if mn[len(mn)-1] != 's' {
			s = 0
		}
		if len(ops) == 3 {
			if a.arch != Thumb2 {
				return nil, false, a.errf("%s with three operands needs Thumb-2", mn)
			}
			rn, err := reg(1)
			if err != nil {
				return nil, false, err
			}
			if strings.HasPrefix(strings.TrimSpace(ops[2]), "#") {
				v, err := imm(2)
				if err != nil {
					return nil, false, err
				}
				return a.thumbImm12(immBase, s, rn, v, rd, 0)
			}
			rm, err := reg(2)
			if err != nil {
				return nil, false, err
			}
			return t32(wide|s|uint16(rn&15), uint16(rd&15)<<8|uint16(rm&15)), false, nil
		}
		rm, err := reg(1)
		if err != nil {
			return nil, false, err
		}
		if low(rd) && low(rm) && mn[len(mn)-1] == 's' {
			return one(base | uint16(rm)<<3 | uint16(rd))
		}
		if a.arch != Thumb2 {
			return nil, false, a.errf("%s needs low registers on ARMv6-M", mn)
		}
		return two(wide|s|uint16(rd&15), uint16(rd&15)<<8|uint16(rm&15))
	case "adcs", "sbcs":
		if len(ops) != 3 {
			return nil, false, a.errf("%s takes three registers", mn)
		}
		rd, err := reg(0)
		if err != nil {
			return nil, false, err
		}
		rn, err := reg(1)
		if err != nil {
			return nil, false, err
		}
		rm, err := reg(2)
		if err != nil {
			return nil, false, err
		}
		if low(rd) && low(rn) && low(rm) && rd == rn {
			hw := uint16(0x4140)
			if mn == "sbcs" {
				hw = 0x4180
			}
			return one(hw | uint16(rm)<<3 | uint16(rd))
		}
		if a.arch != Thumb2 {
			return nil, false, a.errf("%s with three registers needs Thumb-2", mn)
		}
		hw := uint16(0xEB40)
		if mn == "sbcs" {
			hw = 0xEB60
		}
		return two(hw|0x10|uint16(rn&15), uint16(rd&15)<<8|uint16(rm&15))
	case "addw", "subw":
		if a.arch != Thumb2 {
			return nil, false, a.errf("%s needs Thumb-2", mn)
		}
		if len(ops) != 3 || !strings.HasPrefix(strings.TrimSpace(ops[2]), "#") {
			return nil, false, a.errf("%s takes Rd, Rn, #imm12", mn)
		}
		rd, err := thReg(ops[0])
		if err != nil {
			return nil, false, err
		}
		rn, err := thReg(ops[1])
		if err != nil {
			return nil, false, err
		}
		v, err := thImm(ops[2])
		if err != nil || v < 0 || v > 4095 {
			return nil, false, a.errf("%s immediate out of range", mn)
		}
		hw1 := uint16(0xF200) | uint16((v>>11)&1)<<10 | uint16(rn&15)
		if mn == "subw" {
			hw1 = uint16(0xF2A0) | uint16((v>>11)&1)<<10 | uint16(rn&15)
		}
		hw2 := uint16((v>>8)&7)<<12 | uint16(rd&15)<<8 | uint16(v&0xff)
		return t32(hw1, hw2), false, nil
	case "adds", "subs", "add", "sub":
		return a.thumbAddSub(mn, ops, off)
	case "lsls", "lsrs", "asrs", "lsl", "lsr", "asr":
		return a.thumbShift(mn, ops)
	case "ubfx", "sbfx":
		if len(ops) != 4 {
			return nil, false, a.errf("%s takes Rd, Rn, #lsb, #width", mn)
		}
		if a.arch != Thumb2 {
			return nil, false, a.errf("%s needs Thumb-2", mn)
		}
		rd, err := thReg(ops[0])
		if err != nil {
			return nil, false, err
		}
		rn, err := thReg(ops[1])
		if err != nil {
			return nil, false, err
		}
		lsb, err := thImm(ops[2])
		if err != nil {
			return nil, false, err
		}
		width, err := thImm(ops[3])
		if err != nil {
			return nil, false, err
		}
		if lsb < 0 || lsb > 31 || width < 1 || width > 32 || lsb+width > 32 {
			return nil, false, a.errf("%s: #%d/#%d out of range", mn, lsb, width)
		}
		/* Verified against clang: ubfx r0,r0,#2,#4 = f3c0 0083,
		   sbfx r0,r0,#0,#4 = f340 0003. */
		hw1 := uint16(0xF3C0)
		if mn == "sbfx" {
			hw1 = 0xF340
		}
		u := uint16(lsb)
		hw2 := (u>>2)<<12 | uint16(rd&15)<<8 | (u&3)<<6 | uint16(width-1)
		return t32(hw1|uint16(rn&15), hw2), false, nil
	case "sxtb", "sxth", "uxtb", "uxth":
		rd, err := reg(0)
		if err != nil {
			return nil, false, err
		}
		rm, err := reg(1)
		if err != nil {
			return nil, false, err
		}
		small := map[string]uint16{"sxtb": 0xB240, "sxth": 0xB200, "uxtb": 0xB2C0, "uxth": 0xB280}
		wide := map[string]uint16{"sxtb": 0xFA4F, "sxth": 0xFA0F, "uxtb": 0xFA5F, "uxth": 0xFA1F}
		if low(rd) && low(rm) {
			return one(small[mn] | uint16(rm)<<3 | uint16(rd))
		}
		if a.arch != Thumb2 {
			return nil, false, a.errf("%s needs low registers on ARMv6-M", mn)
		}
		return two(wide[mn], 0xF080|uint16(rd)<<8|uint16(rm))
	case "udiv", "sdiv":
		rd, err := reg(0)
		if err != nil {
			return nil, false, err
		}
		rn, err := reg(1)
		if err != nil {
			return nil, false, err
		}
		rm, err := reg(2)
		if err != nil {
			return nil, false, err
		}
		if a.arch != Thumb2 {
			return nil, false, a.errf("%s needs ARMv7-M/ARMv8-M (ARMv6-M has no hardware divide)", mn)
		}
		/* T2 encoding: UDIV = FBB0|FBB0 Rn, F0F0 Rd Rm;
		   SDIV = FB90 Rn, F0F0 Rd Rm.  Verified against
		   `clang -target arm-none-eabi -mcpu=cortex-m33`:
		   udiv r2,r4,r5 -> fbb4 f2f5, sdiv r3,r1,r6 -> fb91 f3f6. */
		hw1 := uint16(0xFBB0)
		if mn == "sdiv" {
			hw1 = 0xFB90
		}
		return t32(hw1|uint16(rn), 0xF0F0|uint16(rd)<<8|uint16(rm)), false, nil
	case "ldr", "str", "ldrb", "strb", "ldrh", "strh", "ldrsb", "ldrsh":
		return a.thumbLoadStore(mn, ops, off, sizeOnly)
	case "ldrpc":
		return a.thumbPcRelSym(ops, off)
	}
	return nil, false, a.errf("unsupported Thumb instruction %q", mn)
}

func regName(r uint32) string {
	switch r {
	case 13:
		return "sp"
	case 14:
		return "lr"
	case 15:
		return "pc"
	}
	return fmt.Sprintf("r%d", r)
}

func thRegList(s string) ([]uint32, error) {
	s = strings.TrimSpace(s)
	if !strings.HasPrefix(s, "{") || !strings.HasSuffix(s, "}") {
		return nil, fmt.Errorf("bad register list %q", s)
	}
	var out []uint32
	for _, part := range strings.Split(s[1:len(s)-1], ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		r, err := thReg(part)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, nil
}

// thumbCondWide encodes B<c>.W (T3), the +/-1 MiB form of a conditional
// branch.  The 16-bit form reaches only +/-256 bytes, and a good-sized
// function exceeds that easily.
func thumbCondWide(cond uint16, rel int) (uint16, uint16) {
	u := uint32(rel)
	s := (u >> 24) & 1
	h1 := uint16(0xF000) | uint16(s)<<10 | cond<<6 | uint16(u>>12&0x3f)
	h2 := uint16(0x8000) | uint16(u>>23&1)<<13 | uint16(u>>22&1)<<11 | uint16(u>>1&0x7ff)
	return h1, h2
}

func (a *asm) thumbB(name string, off int, sizeOnly bool) ([]byte, bool, error) {
	// The sizing pass runs before a forward label exists, so it must decide the
	// width from the relaxation set alone.
	if sizeOnly {
		if a.widen[a.line] {
			return t32(0xF000, 0x9000), false, nil
		}
		return t16(0xE000), false, nil
	}
	s, ok := a.obj.Syms[name]
	if !ok || s.Sec == nil {
		return nil, false, a.errf("undefined symbol %q", name)
	}
	if s.Sec != a.cur {
		return nil, false, a.errf("unconditional branch to another section (%s)", name)
	}
	rel := s.Value - (off + 4)
	wide := func() ([]byte, error) {
		if a.arch != Thumb2 {
			return nil, a.errf("branch out of range on ARMv6-M")
		}
		u := uint32(rel)
		hw1 := uint16(0xF000) | uint16(u>>24&1)<<10 | uint16(u>>12&0x3ff)
		i1 := (u >> 23) & 1
		i2 := (u >> 22) & 1
		sbit := (u >> 24) & 1
		j1 := (^(i1 ^ sbit)) & 1
		j2 := (^(i2 ^ sbit)) & 1
		hw2 := uint16(0x9000) | uint16(j1)<<13 | uint16(j2)<<11 | uint16(u>>1&0x7ff)
		return t32(hw1, hw2), nil
	}
	if a.widen[a.line] {
		b, err := wide()
		return b, false, err
	}
	if rel >= -2048 && rel <= 2046 && rel%2 == 0 {
		return t16(0xE000 | uint16(rel>>1)&0x7ff), false, nil
	}
	if a.arch != Thumb2 {
		return t16(0xE000), true, nil
	}
	b, err := wide()
	return b, true, err
}

// thumbModImmInverse returns the imm12 = i:imm3:imm8 whose ThumbExpandImm
// value is v, if v is a Thumb-2 modified immediate (ADD/SUB/CMP immediate).
// Values up to 0xff use the unrotated zero-extended form; the rest are an
// 8-bit pattern rotated right by 0..31.  The earlier encoder treated imm12 as
// a plain 12-bit number, which silently encoded 256 as 0.
func thumbModImmInverse(v uint32) (uint32, bool) {
	if v <= 0xff {
		return v, true
	}
	// Four byte-replication encodings (imm12 high nibble 0..3).
	b := v & 0xff
	if v == (b<<16)|b {
		return 0x100 | b, true
	}
	hi := (v >> 24) & 0xff
	if v == (hi<<24)|(hi<<8) {
		return 0x200 | hi, true
	}
	if v == (b<<24)|(b<<16)|(b<<8)|b {
		return 0x300 | b, true
	}
	// Rotated 8-bit constant.  Rotation values 0..7 belong to the
	// byte-replication forms above, so only 8..31 are encodable this way.
	for rot := uint32(8); rot < 32; rot++ {
		u := v<<rot | v>>(32-rot)
		if u >= 0x80 && u <= 0xff {
			return rot<<7 | (u & 0x7f), true
		}
	}
	return 0, false
}

// thumbImm12 encodes ADD/SUB/CMP (immediate) T3/T2: the immediate is a
// 12-bit Thumb-2 modified immediate split as i:imm3:imm8, with the opcode
// base in base.
func (a *asm) thumbImm12(base uint16, s uint16, rn uint32, v int64, rd uint32, extra uint16) ([]byte, bool, error) {
	if v < 0 || v > 0xffffffff {
		return nil, false, a.errf("immediate %d out of range", v)
	}
	enc, ok := thumbModImmInverse(uint32(v))
	if !ok {
		return nil, false, a.errf("immediate %d is not a Thumb-2 modified immediate", v)
	}
	i := (enc >> 11) & 1
	imm3 := (enc >> 8) & 7
	imm8 := enc & 0xff
	hw1 := base | uint16(i)<<10 | s | uint16(rn&15)
	hw2 := uint16(imm3)<<12 | uint16(rd&15)<<8 | uint16(imm8) | extra
	return t32(hw1, hw2), false, nil
}

func thShiftSpec(s string) (typ, amt uint32, err error) {
	fields := strings.Fields(strings.TrimSpace(s))
	if len(fields) != 2 || !strings.HasPrefix(fields[1], "#") {
		return 0, 0, fmt.Errorf("bad shifted operand %q", s)
	}
	switch fields[0] {
	case "lsl":
		typ = 0
	case "lsr":
		typ = 1
	case "asr":
		typ = 2
	case "ror":
		typ = 3
	default:
		return 0, 0, fmt.Errorf("bad shift %q", fields[0])
	}
	v, err := thImm(fields[1])
	if err != nil {
		return 0, 0, err
	}
	if v < 1 || v > 31 {
		return 0, 0, fmt.Errorf("shift %d out of range", v)
	}
	return typ, uint32(v), nil
}

func (a *asm) thumbAddSub(mn string, ops []string, off int) ([]byte, bool, error) {
	isSub := strings.HasPrefix(mn, "sub")
	withS := strings.HasSuffix(mn, "s")
	rd, err := thReg(ops[0])
	if err != nil {
		return nil, false, err
	}
	if len(ops) == 4 {
		// Thumb-2 shifted-register form: adds rd, rn, rm, lsl #k
		if a.arch != Thumb2 {
			return nil, false, a.errf("%s with a shifted register needs Thumb-2", mn)
		}
		rn, err := thReg(ops[1])
		if err != nil {
			return nil, false, err
		}
		rm, err := thReg(ops[2])
		if err != nil {
			return nil, false, err
		}
		typ, amt, err := thShiftSpec(ops[3])
		if err != nil {
			return nil, false, err
		}
		sbit := uint16(0)
		if withS {
			sbit = 0x10
		}
		hw := uint16(0xEB00)
		if isSub {
			hw = 0xEBA0
		}
		imm3 := (amt >> 2) & 7
		imm2 := amt & 3
		hw1 := hw | sbit | uint16(rn&15)
		hw2 := uint16(imm3)<<12 | uint16(rd&15)<<8 | uint16(imm2)<<6 | uint16(typ)<<4 | uint16(rm&15)
		return t32(hw1, hw2), false, nil
	}
	if len(ops) == 2 {
		// add rd, sp / add rd, rM is Thumb's high-register ADD (T1); the
		// backend uses it after loading a large frame offset into rd and then
		// adding sp (rcc/rvm with multi-KiB frames).  It does not set flags.
		if !isSub && !withS && !strings.HasPrefix(strings.TrimSpace(ops[1]), "#") {
			rm, rerr := thReg(ops[1])
			if rerr == nil {
				return t16(0x4400 | uint16((rd>>3)&1)<<7 | uint16(rm&15)<<3 | uint16(rd&7)), false, nil
			}
		}
		// adds rd, #imm / sub sp, #imm
		v, err := thImm(ops[1])
		if err != nil {
			return nil, false, err
		}
		if rd == 13 && !isSub && v >= 0 && v%4 == 0 && v <= 1020 {
			return t16(0xB000 | uint16(v/4)), false, nil
		}
		if rd == 13 && isSub && v >= 0 && v%4 == 0 && v <= 508 {
			return t16(0xB080 | uint16(v/4)), false, nil
		}
		if !withS {
			return nil, false, a.errf("%s needs two operands", mn)
		}
		if low(rd) && v >= 0 && v <= 255 {
			base := uint16(0x3000)
			if isSub {
				base = 0x3800
			}
			return t16(base | uint16(rd)<<8 | uint16(v)), false, nil
		}
		return a.thumbImm13(mn, rd, rd, v, withS)
	}
	rn, err := thReg(ops[1])
	if err != nil {
		return nil, false, err
	}
	if strings.HasPrefix(strings.TrimSpace(ops[2]), "#") {
		v, err := thImm(ops[2])
		if err != nil {
			return nil, false, err
		}
		if low(rd) && !isSub && rn == 13 && v >= 0 && v%4 == 0 && v <= 1020 {
			return t16(0xA800 | uint16(rd)<<8 | uint16(v/4)), false, nil
		}
		if rd == 13 && !isSub && v >= 0 && v%4 == 0 && v <= 508 {
			return t16(0xB000 | uint16(v/4)), false, nil
		}
		if rd == 13 && isSub && v >= 0 && v%4 == 0 && v <= 508 {
			return t16(0xB080 | uint16(v/4)), false, nil
		}
		if low(rd) && low(rn) && v >= 0 && v <= 7 {
			base := uint16(0x1C00)
			if isSub {
				base = 0x1E00
			}
			return t16(base | uint16(v)<<6 | uint16(rn)<<3 | uint16(rd)), false, nil
		}
		if withS && rd == rn && low(rd) && v >= 0 && v <= 255 {
			base := uint16(0x3000)
			if isSub {
				base = 0x3800
			}
			return t16(base | uint16(rd)<<8 | uint16(v)), false, nil
		}
		return a.thumbImm13(mn, rd, rn, v, withS)
	}
	rm, err := thReg(ops[2])
	if err != nil {
		return nil, false, err
	}
	if low(rd) && low(rn) && low(rm) && withS {
		base := uint16(0x1800)
		if isSub {
			base = 0x1A00
		}
		return t16(base | uint16(rm)<<6 | uint16(rn)<<3 | uint16(rd)), false, nil
	}
	if a.arch != Thumb2 {
		return nil, false, a.errf("%s with a high register needs Thumb-2", mn)
	}
	sbit := uint16(0)
	if withS {
		sbit = 0x10
	}
	hw := uint16(0xEB00)
	if isSub {
		hw = 0xEBA0
	}
	return t32(hw|sbit|uint16(rn&15), uint16(rd&15)<<8|uint16(rm&15)), false, nil
}

func (a *asm) thumbImm13(mn string, rd, rn uint32, v int64, withS bool) ([]byte, bool, error) {
	if a.arch != Thumb2 {
		return nil, false, a.errf("%s with this immediate needs Thumb-2", mn)
	}
	if !withS && v >= 0 && v <= 4095 {
		if _, ok := thumbModImmInverse(uint32(v)); !ok {
			// ADDW/SUBW take a plain 12-bit immediate and do not set flags.
			hw1 := uint16(0xF200) | uint16((v>>11)&1)<<10 | uint16(rn&15)
			if strings.HasPrefix(mn, "sub") {
				hw1 = uint16(0xF2A0) | uint16((v>>11)&1)<<10 | uint16(rn&15)
			}
			hw2 := uint16((v>>8)&7)<<12 | uint16(rd&15)<<8 | uint16(v&0xff)
			return t32(hw1, hw2), false, nil
		}
	}
	base := uint16(0xF100)
	if strings.HasPrefix(mn, "sub") {
		base = 0xF1A0
	}
	s := uint16(0)
	if withS {
		s = 0x10
	}
	return a.thumbImm12(base, s, rn, v, rd, 0)
}

func (a *asm) thumbShift(mn string, ops []string) ([]byte, bool, error) {
	kind := mn[:3]
	isSet := strings.HasSuffix(mn, "s")
	rd, err := thReg(ops[0])
	if err != nil {
		return nil, false, err
	}
	small := map[string]uint16{"lsl": 0x0000, "lsr": 0x0800, "asr": 0x1000}[kind]
	wbase := map[string]uint16{"lsl": 0xEA4F, "lsr": 0xEA4F, "asr": 0xEA4F}[kind]
	typ := map[string]uint16{"lsl": 0, "lsr": 1, "asr": 2}[kind]
	if len(ops) == 2 {
		rm, err := thReg(ops[1])
		if err != nil {
			return nil, false, err
		}
		if low(rd) && low(rm) && isSet {
			rb := map[string]uint16{"lsl": 0x4080, "lsr": 0x40C0, "asr": 0x4100}[kind]
			return t16(rb | uint16(rm)<<3 | uint16(rd)), false, nil
		}
		if a.arch != Thumb2 {
			return nil, false, a.errf("%s needs low registers on ARMv6-M", mn)
		}
		// Register form: LSL/LSR/ASR (register) T2.
		rb := map[string]uint16{"lsl": 0xFA00, "lsr": 0xFA20, "asr": 0xFA40}[kind]
		s := uint16(0)
		if isSet {
			s = 0x10
		}
		return t32(rb|s|uint16(rd&15), 0xF000|uint16(rd&15)<<8|uint16(rm&15)), false, nil
	}
	rn, err := thReg(ops[1])
	if err != nil {
		return nil, false, err
	}
	if strings.HasPrefix(strings.TrimSpace(ops[2]), "#") {
		v, err := thImm(ops[2])
		if err != nil {
			return nil, false, err
		}
		if low(rd) && low(rn) && v >= 0 && v <= 31 && isSet {
			return t16(small | uint16(v)<<6 | uint16(rn)<<3 | uint16(rd)), false, nil
		}
		if a.arch != Thumb2 {
			return nil, false, a.errf("%s needs low registers on ARMv6-M", mn)
		}
		if v < 0 || v > 31 {
			return nil, false, a.errf("shift %d out of range", v)
		}
		s := uint16(0)
		if isSet {
			s = 0x10
		}
		u := uint16(v)
		imm3 := (u >> 2) & 7
		imm2 := u & 3
		hw1 := wbase | s | 0xF
		hw2 := imm3<<12 | uint16(rd&15)<<8 | imm2<<6 | typ<<4 | uint16(rn&15)
		return t32(hw1, hw2), false, nil
	}
	rm, err := thReg(ops[2])
	if err != nil {
		return nil, false, err
	}
	if low(rd) && low(rn) && low(rm) && isSet && rd == rn {
		rb := map[string]uint16{"lsl": 0x4080, "lsr": 0x40C0, "asr": 0x4100}[kind]
		return t16(rb | uint16(rm)<<3 | uint16(rd)), false, nil
	}
	if a.arch != Thumb2 {
		return nil, false, a.errf("%s needs low registers on ARMv6-M", mn)
	}
	hb := map[string]uint16{"lsl": 0xFA00, "lsr": 0xFA20, "asr": 0xFA40}[kind]
	s := uint16(0)
	if isSet {
		s = 0x10
	}
	// Shift by register: LSL/LSR/ASR (register) T2, Rm in the low nibble.
	return t32(hb|s|uint16(rn&15), 0xF000|uint16(rd&15)<<8|uint16(rm&15)), false, nil
}

func (a *asm) thumbLoadStore(mn string, ops []string, off int, sizeOnly bool) ([]byte, bool, error) {
	rt, err := thReg(ops[0])
	if err != nil {
		return nil, false, err
	}
	operand := strings.TrimSpace(ops[1])
	if len(ops) == 3 && strings.HasPrefix(operand, "[") && strings.HasSuffix(operand, "]") {
		inner := strings.TrimSpace(operand[1 : len(operand)-1])
		if !strings.Contains(inner, ",") {
			// Post-indexed immediate: ldrsh r4, [r11], #2.  Thumb-2 only;
			// see the clang-verified encodings in TestThumb2PostIndexEncodings.
			if a.arch != Thumb2 {
				return nil, false, a.errf("%s post-index needs Thumb-2", mn)
			}
			base, err := thReg(inner)
			if err != nil {
				return nil, false, err
			}
			imm, err := thImm(ops[2])
			if err != nil {
				return nil, false, err
			}
			u := uint16(0x200)
			if imm < 0 {
				u = 0
				imm = -imm
			}
			if imm > 255 {
				return nil, false, a.errf("%s post-index offset %d out of range", mn, imm)
			}
			w := map[string]uint16{
				"ldr": 0xF850, "str": 0xF840,
				"ldrb": 0xF810, "strb": 0xF800,
				"ldrh": 0xF830, "strh": 0xF820,
				"ldrsb": 0xF910, "ldrsh": 0xF930,
			}[mn]
			hw2 := uint16(rt&15)<<12 | 0x900 | u | uint16(imm)
			return t32(w|uint16(base&15), hw2), false, nil
		}
	}
	if mn == "ldr" && strings.HasPrefix(operand, "=") {
		return a.thumbLitEq(rt, strings.TrimPrefix(operand, "="), off, sizeOnly)
	}
	if mn == "ldr" && !strings.HasPrefix(operand, "[") {
		// PC-relative literal load: ldr rX, .LlitN
		s, ok := a.obj.Syms[operand]
		if !ok || s.Sec == nil {
			if sizeOnly {
				return t16(0x4800 | uint16(rt)<<8), false, nil
			}
			return nil, false, a.errf("undefined symbol %q", operand)
		}
		if s.Sec != a.cur {
			return nil, false, a.errf("literal load from another section (%s)", operand)
		}
		if sizeOnly {
			if low(rt) {
				return t16(0x4800 | uint16(rt)<<8), false, nil
			}
			if a.arch != Thumb2 {
				return nil, false, a.errf("ldr literal to %s needs Thumb-2", ops[0])
			}
			return t32(0xF8DF, uint16(rt&15)<<12), false, nil
		}
		base := (off + 4) &^ 3
		if s.Value%4 != 0 {
			return nil, false, a.errf("literal %s is not word aligned", operand)
		}
		if low(rt) {
			imm := (s.Value - base) / 4
			if imm < 0 || imm > 255 {
				return nil, false, a.errf("literal %s is too far from its ldr (at %d, literal %d, imm %d)", operand, off, s.Value, imm)
			}
			return t16(0x4800 | uint16(rt)<<8 | uint16(imm)), false, nil
		}
		if a.arch != Thumb2 {
			return nil, false, a.errf("ldr literal to %s needs Thumb-2", ops[0])
		}
		imm := s.Value - base
		if imm < 0 || imm > 4095 {
			return nil, false, a.errf("literal %s is too far from its ldr", operand)
		}
		return t32(0xF8DF, uint16(rt&15)<<12|uint16(imm)), false, nil
	}
	if strings.HasPrefix(operand, "[") && strings.HasSuffix(operand, "]") {
		inner := operand[1 : len(operand)-1]
		parts := strings.Split(inner, ",")
		if len(parts) >= 2 && !strings.HasPrefix(strings.TrimSpace(parts[1]), "#") {
			return a.thumbLoadStoreReg(mn, rt, parts)
		}
	}
	base, v, err := memThumb(operand)
	if err != nil {
		return nil, false, err
	}
	// 16-bit forms first.
	switch mn {
	case "ldr", "str":
		if low(rt) {
			if base == 13 && v >= 0 && v%4 == 0 && v <= 1020 {
				w := uint16(0x9800)
				if mn == "str" {
					w = 0x9000
				}
				return t16(w | uint16(rt)<<8 | uint16(v/4)), false, nil
			}
			if low(base) && v >= 0 && v%4 == 0 && v <= 124 {
				w := uint16(0x6800)
				if mn == "str" {
					w = 0x6000
				}
				return t16(w | uint16(v/4)<<6 | uint16(base)<<3 | uint16(rt)), false, nil
			}
		}
	case "ldrb", "strb":
		if low(rt) && low(base) && v >= 0 && v <= 31 {
			w := uint16(0x7800)
			if mn == "strb" {
				w = 0x7000
			}
			return t16(w | uint16(v)<<6 | uint16(base)<<3 | uint16(rt)), false, nil
		}
	case "ldrh", "strh":
		if low(rt) && low(base) && v >= 0 && v%2 == 0 && v <= 62 {
			w := uint16(0x8800)
			if mn == "strh" {
				w = 0x8000
			}
			return t16(w | uint16(v/2)<<6 | uint16(base)<<3 | uint16(rt)), false, nil
		}
	}
	if a.arch != Thumb2 {
		return nil, false, a.errf("%s with these operands needs Thumb-2", mn)
	}
	if v < 0 || v > 4095 {
		return nil, false, a.errf("%s offset %d out of range", mn, v)
	}
	w := map[string]uint16{
		"ldr": 0xF8D0, "str": 0xF8C0,
		"ldrb": 0xF890, "strb": 0xF880,
		"ldrh": 0xF8B0, "strh": 0xF8A0,
		"ldrsb": 0xF990, "ldrsh": 0xF9B0,
	}[mn]
	return t32(w|uint16(base&15), uint16(rt&15)<<12|uint16(v)), false, nil
}

// thumbLoadStoreReg encodes the Thumb-2 register-offset form [Rn, Rm, lsl #k].
// The shift is encoded in imm2 (0-3) and only LDR/STR (word) allow a non-zero
// shift; byte and halfword forms carry imm2=0.  Encodings verified against
// clang: ldr r2,[r0,r5,lsl #2] = f850 2025, strb = f800 2025,
// ldrb = f810 2025, ldrh = f830 2015.
func (a *asm) thumbLoadStoreReg(mn string, rt uint32, parts []string) ([]byte, bool, error) {
	if a.arch != Thumb2 {
		return nil, false, a.errf("%s with a register offset needs Thumb-2", mn)
	}
	rn, err := thReg(parts[0])
	if err != nil {
		return nil, false, err
	}
	rm, err := thReg(parts[1])
	if err != nil {
		return nil, false, err
	}
	shift := uint32(0)
	if len(parts) >= 3 {
		typ, amt, err := thShiftSpec(strings.Join(parts[2:], ","))
		if err != nil {
			return nil, false, err
		}
		if typ != 0 || amt > 3 {
			return nil, false, a.errf("%s register offset supports only lsl #0-3", mn)
		}
		shift = amt
	}
	w := map[string]uint16{
		"ldr": 0xF850, "str": 0xF840,
		"ldrb": 0xF810, "strb": 0xF800,
		"ldrh": 0xF830, "strh": 0xF820,
		"ldrsb": 0xF910, "ldrsh": 0xF930,
	}[mn]
	return t32(w|uint16(rn&15), uint16(rt&15)<<12|uint16(shift)<<4|uint16(rm&15)), false, nil
}

// thumbPcRelSym expands `ldrpc rX, sym` into a PC-relative address load with
// no load-time relocation:
//
//	ldr.w rX, .LlitN   ; loads S+addend-(add's PC) from P+8
//	add   rX, pc       ; PC = P+8, so rX = S+addend
//	b     .LlitendN
//	.word S+addend-P
//
// The 32-bit LDR is 4-byte aligned by a leading Thumb NOP when necessary so
// the ADD instruction and its PC value are unambiguous.  The literal word sits
// exactly at the ADD's PC value, which lets the linker resolve the word with
// the generic S+addend-P formula and no dynamic relocation.
func (a *asm) thumbPcRelSym(ops []string, off int) ([]byte, bool, error) {
	if a.arch != Thumb2 {
		return nil, false, a.errf("ldrpc needs Thumb-2")
	}
	if len(ops) != 2 {
		return nil, false, a.errf("ldrpc takes a register and a symbol")
	}
	rt, err := thReg(ops[0])
	if err != nil {
		return nil, false, err
	}
	e, err := parseExpr(ops[1])
	if err != nil {
		return nil, false, err
	}
	if !e.hasSym {
		return nil, false, a.errf("ldrpc needs a symbol")
	}
	out := make([]byte, 0, 14)
	p := off
	if off%4 != 0 {
		out = append(out, t16(0xBF00)...)
		p = off + 2
	}
	// P is now 4-aligned.  LDR.W at P reads the word at P+8 (PC base P+4,
	// imm=4); ADD at P+4 uses PC = P+8; the word itself is at P+8.
	out = append(out, t32(0xF8DF, uint16(rt&15)<<12|4)...)
	out = append(out, t16(0x4400|uint16((rt>>3)&1)<<7|0x78|uint16(rt&7))...)
	// b .Llitend: branch at P+6 has PC P+10 and target P+12 -> +2.
	out = append(out, t16(0xE001)...)
	a.addReloc(obj.ARMPCRelWord, p+8, e.sym, e.add)
	out = append(out, u32(uint32(e.add))...)
	return out, false, nil
}

// thumbLitEq expands `ldr rX, =expr` into the same inline literal used on
// ARMv6-M: a short branch over an aligned word.  Doing it on every target
// removes the block-end literal pool from the picture entirely, which also
// removes its range problem.
func (a *asm) thumbLitEq(rt uint32, exprText string, off int, sizeOnly bool) ([]byte, bool, error) {
	if !low(rt) {
		if a.arch != Thumb2 {
			return nil, false, a.errf("ldr =%s to %s needs Thumb-2", exprText, regName(rt))
		}
		// 32-bit LDR literal T2, branch over the inline word, then align.
		wordOff := alignTo(off+6, 4)
		base := (off + 4) &^ 3
		imm := wordOff - base
		if imm < 0 || imm > 4095 {
			return nil, false, a.errf("ldr =%s: literal too far", exprText)
		}
		bOff := wordOff + 4 - (off + 8)
		var word []byte
		e, err := parseExpr(exprText)
		if err != nil {
			return nil, false, a.errf("ldr =%s: %v", exprText, err)
		}
		if e.hasSym {
			a.addReloc(obj.Abs32, wordOff, e.sym, e.add)
			word = u32(uint32(e.add))
		} else {
			word = u32(uint32(e.val))
		}
		out := make([]byte, 0, wordOff+4-off)
		out = append(out, t32(0xF8DF, uint16(rt&15)<<12|uint16(imm))...)
		out = append(out, t16(0xE000|uint16(bOff>>1)&0x7ff)...)
		out = append(out, make([]byte, wordOff-(off+6))...)
		out = append(out, word...)
		return out, false, nil
	}
	base := (off + 4) &^ 3
	wordOff := alignTo(off+4, 4)
	imm := (wordOff - base) / 4
	bOff := wordOff + 4 - (off + 6)
	b := uint16(0xE000) | uint16(bOff>>1)&0x7ff

	var word []byte
	e, err := parseExpr(exprText)
	if err != nil {
		return nil, false, a.errf("ldr =%s: %v", exprText, err)
	}
	if e.hasSym {
		a.addReloc(obj.Abs32, wordOff, e.sym, e.add)
		word = u32(uint32(e.add))
	} else {
		word = u32(uint32(e.val))
	}
	out := make([]byte, 0, 8+wordOff-(off+4))
	out = append(out, t16(0x4800|uint16(rt)<<8|uint16(imm))...)
	out = append(out, t16(b)...)
	out = append(out, make([]byte, wordOff-(off+4))...)
	out = append(out, word...)
	return out, false, nil
}
