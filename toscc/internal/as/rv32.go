package as

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"toscc/internal/obj"
)

var rvRegs = map[string]uint32{
	"zero": 0, "ra": 1, "sp": 2, "gp": 3, "tp": 4,
	"t0": 5, "t1": 6, "t2": 7,
	"s0": 8, "fp": 8, "s1": 9,
	"a0": 10, "a1": 11, "a2": 12, "a3": 13, "a4": 14, "a5": 15, "a6": 16, "a7": 17,
	"s2": 18, "s3": 19, "s4": 20, "s5": 21, "s6": 22, "s7": 23,
	"s8": 24, "s9": 25, "s10": 26, "s11": 27,
	"t3": 28, "t4": 29, "t5": 30, "t6": 31,
}

var memRVRe = regexp.MustCompile(`^\s*(-?(?:0[xX][0-9a-fA-F]+|\d+))?\s*\((\w+)\)\s*$`)

func rvReg(s string) (uint32, error) {
	s = strings.TrimSpace(s)
	if r, ok := rvRegs[s]; ok {
		return r, nil
	}
	if strings.HasPrefix(s, "x") {
		n, err := strconv.Atoi(s[1:])
		if err == nil && n >= 0 && n < 32 {
			return uint32(n), nil
		}
	}
	return 0, fmt.Errorf("bad RV32 register %q", s)
}

func rvImm(s string) (int64, error) {
	s = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(s), "#"))
	v, err := strconv.ParseInt(s, 0, 64)
	if err != nil {
		return 0, fmt.Errorf("bad immediate %q", s)
	}
	return v, nil
}

func rvMem(s string) (off int64, base uint32, err error) {
	m := memRVRe.FindStringSubmatch(s)
	if m == nil {
		return 0, 0, fmt.Errorf("bad memory operand %q", s)
	}
	if m[1] != "" {
		off, err = strconv.ParseInt(m[1], 0, 64)
		if err != nil {
			return 0, 0, err
		}
	}
	base, err = rvReg(m[2])
	return off, base, err
}

func encR(funct7, rs2, rs1, funct3, rd, opcode uint32) uint32 {
	return funct7<<25 | rs2<<20 | rs1<<15 | funct3<<12 | rd<<7 | opcode
}

func encI(imm int64, rs1, funct3, rd, opcode uint32) uint32 {
	return uint32(imm&0xfff)<<20 | rs1<<15 | funct3<<12 | rd<<7 | opcode
}

func encS(imm int64, rs2, rs1, funct3 uint32) uint32 {
	u := uint32(imm) & 0xfff
	return (u>>5)<<25 | rs2<<20 | rs1<<15 | funct3<<12 | (u&0x1f)<<7 | 0x23
}

func encB(off int64, rs2, rs1, funct3 uint32) uint32 {
	u := uint32(off)
	return (u>>12&1)<<31 | (u>>5&0x3f)<<25 | rs2<<20 | rs1<<15 | funct3<<12 |
		(u>>1&0xf)<<8 | (u>>11&1)<<7 | 0x63
}

func encJ(off int64, rd uint32) uint32 {
	u := uint32(off)
	return (u>>20&1)<<31 | (u>>1&0x3ff)<<21 | (u>>11&1)<<20 | (u>>12&0xff)<<12 |
		rd<<7 | 0x6f
}

var rvBranchF3 = map[string]uint32{
	"beq": 0, "bne": 1, "blt": 4, "bge": 5, "bltu": 6, "bgeu": 7,
}

var rvRType = map[string][2]uint32{
	"add": {0, 0}, "sub": {0x20, 0}, "sll": {0, 1}, "slt": {0, 2},
	"sltu": {0, 3}, "xor": {0, 4}, "srl": {0, 5}, "sra": {0x20, 5},
	"or": {0, 6}, "and": {0, 7},
	"mul": {1, 0}, "mulh": {1, 1}, "mulhsu": {1, 2}, "mulhu": {1, 3},
	"div": {1, 4}, "divu": {1, 5}, "rem": {1, 6}, "remu": {1, 7},
	// Zba
	"sh1add": {0x10, 2}, "sh2add": {0x10, 4}, "sh3add": {0x10, 6},
	// Zbb
	"andn": {0x20, 7}, "orn": {0x20, 6}, "xnor": {0x20, 4},
	"min": {0x05, 4}, "minu": {0x05, 5}, "max": {0x05, 6}, "maxu": {0x05, 7},
	"ror": {0x30, 5},
	// Zbs
	"bset": {0x14, 1}, "bclr": {0x24, 1}, "binv": {0x34, 1}, "bext": {0x24, 5},
}

var rvIType = map[string]uint32{
	"addi": 0, "slti": 2, "sltiu": 3, "xori": 4, "ori": 6, "andi": 7,
}

var rvLoadF3 = map[string]uint32{"lb": 0, "lh": 1, "lw": 2, "lbu": 4, "lhu": 5}
var rvStoreF3 = map[string]uint32{"sb": 0, "sh": 1, "sw": 2}

// rv32Insn encodes one RV32 instruction.  sizeOnly is the sizing pass: it runs
// the same encoder with placeholder targets so the instruction length can
// never disagree between passes.
var pcrelMemRe = regexp.MustCompile(`^\s*%pcrel_lo\(([^)]+)\)\s*\(\s*(\w+)\s*\)\s*$`)

func pcrelLoOperand(s string) (string, bool) {
	s = strings.TrimSpace(s)
	if !strings.HasPrefix(s, "%pcrel_lo(") || !strings.HasSuffix(s, ")") {
		return "", false
	}
	inner := strings.TrimSpace(s[len("%pcrel_lo(") : len(s)-1])
	if inner == "" || strings.ContainsAny(inner, "()") {
		return "", false
	}
	return inner, true
}

func pcrelHiOperand(s string) (string, bool) {
	s = strings.TrimSpace(s)
	if !strings.HasPrefix(s, "%pcrel_hi(") || !strings.HasSuffix(s, ")") {
		return "", false
	}
	inner := strings.TrimSpace(s[len("%pcrel_hi(") : len(s)-1])
	if inner == "" || strings.ContainsAny(inner, "()") {
		return "", false
	}
	return inner, true
}

func parsePCRelMem(s string) (label string, base uint32, ok bool, err error) {
	m := pcrelMemRe.FindStringSubmatch(s)
	if m == nil {
		return "", 0, false, nil
	}
	b, berr := rvReg(m[2])
	if berr != nil {
		return "", 0, true, berr
	}
	return m[1], b, true, nil
}

func parseZcmpRegList(s string) (int, error) {
	s = strings.TrimSpace(s)
	if !strings.HasPrefix(s, "{") || !strings.HasSuffix(s, "}") {
		return 0, fmt.Errorf("bad Zcmp register list %q", s)
	}
	items := strings.Split(strings.TrimSpace(s[1:len(s)-1]), ",")
	nreg := 0
	for _, it := range items {
		it = strings.TrimSpace(it)
		if it == "" {
			continue
		}
		if it == "ra" {
			if nreg != 0 {
				return 0, fmt.Errorf("Zcmp register list must start with ra: %q", s)
			}
			nreg = 1
			continue
		}
		if lo, hiStr, ok := strings.Cut(it, "-"); ok {
			a, aok := zcmpSNumber(lo)
			b, bok := zcmpSNumber(hiStr)
			if !aok || !bok || b < a {
				return 0, fmt.Errorf("bad Zcmp register range %q", it)
			}
			if a != nreg-1 {
				return 0, fmt.Errorf("Zcmp register list must be a contiguous prefix of s0..: %q", s)
			}
			nreg += b - a + 1
			continue
		}
		n, ok := zcmpSNumber(it)
		if !ok {
			return 0, fmt.Errorf("bad Zcmp register %q", it)
		}
		if n != nreg-1 {
			return 0, fmt.Errorf("Zcmp register list must be a contiguous prefix of s0..: %q", s)
		}
		nreg++
	}
	if nreg < 1 || nreg > 13 || nreg == 12 {
		return 0, fmt.Errorf("Zcmp register list has unsupported length %d: %q", nreg, s)
	}
	return nreg, nil
}

func zcmpSNumber(s string) (int, bool) {
	s = strings.TrimSpace(s)
	if len(s) < 2 || s[0] != 's' {
		return 0, false
	}
	n, err := strconv.Atoi(s[1:])
	if err != nil || n < 0 || n > 11 {
		return 0, false
	}
	return n, true
}

func zcmpSIndex(s string) (uint32, bool) {
	n, ok := zcmpSNumber(s)
	if !ok || n > 7 {
		return 0, false
	}
	return uint32(n), true
}

func encodeZcmpStack(top uint32, nreg, adj int) (uint16, error) {
	rlist := nreg + 3
	if nreg == 13 {
		rlist = 15
	}
	base := 64
	switch {
	case rlist <= 7:
		base = 16
	case rlist <= 11:
		base = 32
	case rlist <= 14:
		base = 48
	}
	if adj < base || adj > base+48 || (adj-base)%16 != 0 {
		return 0, fmt.Errorf("Zcmp stack adjustment %d does not fit register list (base %d, max %d)", adj, base, base+48)
	}
	spimm := (adj - base) / 16
	return uint16(top) | uint16(rlist)<<4 | uint16(spimm)<<2 | 2, nil
}

func (a *asm) rv32Insn(text string, off int, sizeOnly bool) ([]byte, bool, error) {
	fields := strings.Fields(text)
	if len(fields) == 0 {
		return nil, false, nil
	}
	mn := fields[0]
	rest := strings.TrimSpace(strings.TrimPrefix(text, mn))
	ops := splitOps(rest)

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
		return rvReg(s)
	}
	imm := func(i int) (int64, error) {
		s, err := get(i)
		if err != nil {
			return 0, err
		}
		return rvImm(s)
	}
	out := func(insns ...uint32) ([]byte, bool, error) {
		var b []byte
		for _, v := range insns {
			b = append(b, u32(v)...)
		}
		return b, false, nil
	}
	out16 := func(v uint16) ([]byte, bool, error) {
		return []byte{byte(v), byte(v >> 8)}, false, nil
	}
	lowReg := func(r uint32) bool { return r >= 8 && r <= 15 }

	switch {
	case mn == "ret":
		if a.rvc {
			return out16(0x8082) // c.jr ra
		}
		return out(encI(0, 1, 0, 0, 0x67))
	case mn == "ecall":
		return out(0x00000073)
	case mn == "ebreak":
		if a.rvc {
			return out16(0x9002) // c.ebreak
		}
		return out(0x00100073)
	case mn == "nop":
		if a.rvc {
			return out16(0x0001) // c.nop
		}
		return out(encI(0, 0, 0, 0, 0x13))
	case mn == "jr":
		rs, err := reg(0)
		if err != nil {
			return nil, false, err
		}
		if a.rvc && rs != 0 {
			return out16(0x8002 | uint16(rs)<<7) // c.jr
		}
		return out(encI(0, rs, 0, 0, 0x67))
	case mn == "auipc":
		rd, err := reg(0)
		if err != nil {
			return nil, false, err
		}
		op, err := get(1)
		if err != nil {
			return nil, false, err
		}
		if inner, ok := pcrelHiOperand(op); ok {
			e, perr := parseExpr(inner)
			if perr != nil || !e.hasSym {
				return nil, false, a.errf("auipc %%pcrel_hi needs a symbol with optional addend: %q", op)
			}
			a.addPCRelHi(off, e.sym, e.add)
			return out(rd<<7 | 0x17)
		}
		v, verr := rvImm(op)
		if verr != nil {
			return nil, false, verr
		}
		return out((uint32(v)&0xfffff)<<12 | rd<<7 | 0x17)
	case mn == "lui":
		rd, err := reg(0)
		if err != nil {
			return nil, false, err
		}
		v, err := imm(1)
		if err != nil {
			return nil, false, err
		}
		return out((uint32(v)&0xfffff)<<12 | rd<<7 | 0x37)
	case mn == "cm.mvsa01" || mn == "cm.mva01s":
		if !a.rvc || !a.zcmp {
			return nil, false, a.errf("%s requires RVC and Zcmp", mn)
		}
		s1, err := get(0)
		if err != nil {
			return nil, false, err
		}
		s2, err := get(1)
		if err != nil {
			return nil, false, err
		}
		i1, ok1 := zcmpSIndex(s1)
		i2, ok2 := zcmpSIndex(s2)
		if !ok1 || !ok2 {
			return nil, false, a.errf("%s operands must be distinct s0-s7 registers", mn)
		}
		if i1 == i2 {
			return nil, false, a.errf("%s needs two distinct s registers", mn)
		}
		variant := uint32(1)
		if mn == "cm.mva01s" {
			variant = 3
		}
		return out16(uint16(0xac02 | variant<<5 | i1<<7 | i2<<2))
	case mn == "cm.push" || mn == "cm.pop" || mn == "cm.popret" || mn == "cm.popretz":
		if !a.rvc || !a.zcmp {
			return nil, false, a.errf("%s requires RVC and Zcmp", mn)
		}
		if len(ops) != 2 {
			return nil, false, a.errf("%s expects a register list and stack adjustment", mn)
		}
		nreg, err := parseZcmpRegList(ops[0])
		if err != nil {
			return nil, false, a.errf("%v", err)
		}
		adj, err := rvImm(ops[1])
		if err != nil {
			return nil, false, err
		}
		if adj < 0 {
			adj = -adj
		}
		top := uint32(0xb800)
		switch mn {
		case "cm.pop":
			top = 0xba00
		case "cm.popretz":
			top = 0xbc00
		case "cm.popret":
			top = 0xbe00
		}
		enc, err := encodeZcmpStack(top, nreg, int(adj))
		if err != nil {
			return nil, false, a.errf("%v", err)
		}
		return out16(enc)
	case mn == "not":
		rd, err := reg(0)
		if err != nil {
			return nil, false, err
		}
		rs, err := reg(1)
		if err != nil {
			return nil, false, err
		}
		if a.rvc && a.zcb && rd == rs && lowReg(rd) {
			return out16(0x9c61 | uint16(rd-8)<<7 | 5<<2) // c.not
		}
		return out(encI(-1, rs, 4, rd, 0x13))
	case mn == "zext.b":
		rd, err := reg(0)
		if err != nil {
			return nil, false, err
		}
		rs, err := reg(1)
		if err != nil {
			return nil, false, err
		}
		if a.rvc && a.zcb && rd == rs && lowReg(rd) {
			return out16(0x9c61 | uint16(rd-8)<<7 | 0<<2) // c.zext.b
		}
		return out(encI(0xff, rs, 7, rd, 0x13))
	case mn == "sext.b" || mn == "sext.h" || mn == "clz" || mn == "ctz" || mn == "cpop" || mn == "orc.b" || mn == "rev8":
		rd, err := reg(0)
		if err != nil {
			return nil, false, err
		}
		rs, err := reg(1)
		if err != nil {
			return nil, false, err
		}
		f3 := uint32(1)
		imm12 := int64(0x604)
		switch mn {
		case "sext.h":
			if a.rvc && a.zcb && rd == rs && lowReg(rd) {
				return out16(0x9c61 | uint16(rd-8)<<7 | 3<<2) // c.sext.h
			}
			imm12 = 0x605
		case "sext.b":
			if a.rvc && a.zcb && rd == rs && lowReg(rd) {
				return out16(0x9c61 | uint16(rd-8)<<7 | 1<<2) // c.sext.b
			}
			imm12 = 0x604
		case "clz":
			imm12 = 0x600
		case "ctz":
			imm12 = 0x601
		case "cpop":
			imm12 = 0x602
		case "orc.b":
			f3, imm12 = 5, 0x287
		case "rev8":
			f3, imm12 = 5, 0x698
		}
		return out(encI(imm12, rs, f3, rd, 0x13))
	case mn == "zext.h":
		rd, err := reg(0)
		if err != nil {
			return nil, false, err
		}
		rs, err := reg(1)
		if err != nil {
			return nil, false, err
		}
		if a.rvc && a.zcb && rd == rs && lowReg(rd) {
			return out16(0x9c61 | uint16(rd-8)<<7 | 2<<2) // c.zext.h
		}
		return out(encR(0x04, 0, rs, 4, rd, 0x33))
	case mn == "rori":
		rd, err := reg(0)
		if err != nil {
			return nil, false, err
		}
		rs, err := reg(1)
		if err != nil {
			return nil, false, err
		}
		v, err := imm(2)
		if err != nil {
			return nil, false, err
		}
		if v < 0 || v > 31 {
			return nil, false, a.errf("rori shamt %d out of range", v)
		}
		return out(encI((0x30<<5)|v, rs, 5, rd, 0x13))
	case mn == "bseti" || mn == "bclri" || mn == "binvi" || mn == "bexti":
		rd, err := reg(0)
		if err != nil {
			return nil, false, err
		}
		rs, err := reg(1)
		if err != nil {
			return nil, false, err
		}
		v, err := imm(2)
		if err != nil {
			return nil, false, err
		}
		if v < 0 || v > 31 {
			return nil, false, a.errf("%s bit index %d out of range", mn, v)
		}
		f3 := uint32(1)
		f7 := int64(0)
		switch mn {
		case "bseti":
			f7 = 0x14
		case "bclri":
			f7 = 0x24
		case "binvi":
			f7 = 0x34
		case "bexti":
			f3, f7 = 5, 0x24
		}
		return out(encI(f7<<5|v, rs, f3, rd, 0x13))
	case mn == "mv":
		rd, err := reg(0)
		if err != nil {
			return nil, false, err
		}
		rs, err := reg(1)
		if err != nil {
			return nil, false, err
		}
		if a.rvc && rd != 0 && rs != 0 {
			return out16(0x8002 | uint16(rd)<<7 | uint16(rs)<<2) // c.mv
		}
		if a.rvc && rd != 0 && rs == 0 {
			return out16(0x4001 | uint16(rd)<<7) // c.li rd, 0
		}
		return out(encI(0, rs, 0, rd, 0x13))
	case mn == "seqz" || mn == "snez":
		rd, err := reg(0)
		if err != nil {
			return nil, false, err
		}
		rs, err := reg(1)
		if err != nil {
			return nil, false, err
		}
		if mn == "seqz" {
			return out(encI(1, rs, 3, rd, 0x13))
		}
		return out(encR(0, rs, 0, 3, rd, 0x33))
	case mn == "li":
		rd, err := reg(0)
		if err != nil {
			return nil, false, err
		}
		v, err := imm(1)
		if err != nil {
			return nil, false, err
		}
		sv := int32(v)
		if a.rvc && rd != 0 && sv >= -32 && sv <= 31 {
			u := uint16(sv) & 0x3f
			return out16(0x4001 | uint16(rd)<<7 | (u>>5&1)<<12 | (u&0x1f)<<2) // c.li
		}
		if sv >= -2048 && sv <= 2047 {
			return out(encI(int64(sv), 0, 0, rd, 0x13))
		}
		hi := (sv + 0x800) >> 12
		lo := sv - hi<<12
		if a.rvc && rd != 0 && rd != 2 && hi >= -32 && hi <= 31 && hi != 0 {
			u := uint16(hi) & 0x3f
			enc := uint16(0x6001) | uint16(rd)<<7 | (u>>5&1)<<12 | (u&0x1f)<<2 // c.lui
			if lo == 0 {
				return out16(enc)
			}
			b := u16(enc)
			if rd != 0 && lo >= -32 && lo <= 31 && lo != 0 {
				u2 := uint16(lo) & 0x3f
				b = append(b, u16(0x0001|uint16(rd)<<7|(u2>>5&1)<<12|(u2&0x1f)<<2)...) // c.addi
			} else {
				b = append(b, u32(encI(int64(lo), rd, 0, rd, 0x13))...)
			}
			return b, false, nil
		}
		if lo == 0 {
			return out(uint32(hi&0xfffff)<<12 | rd<<7 | 0x37)
		}
		return out(uint32(hi&0xfffff)<<12|rd<<7|0x37, encI(int64(lo), rd, 0, rd, 0x13))
	case mn == "la":
		rd, err := reg(0)
		if err != nil {
			return nil, false, err
		}
		e, err := parseExpr(ops[1])
		if err != nil || !e.hasSym {
			return nil, false, a.errf("la needs a symbol")
		}
		a.addReloc(obj.RVPCRel, off, e.sym, e.add)
		return out(uint32(rd)<<7|0x17, encI(0, rd, 0, rd, 0x13))
	case mn == "call":
		e, err := parseExpr(ops[0])
		if err != nil || !e.hasSym {
			return nil, false, a.errf("call needs a symbol")
		}
		// A call to a symbol already defined in the current section (notably
		// self-recursive calls) fits in one JAL instruction; cross-section
		// calls keep the auipc+jalr pair and RVCall relocation.
		if e.add == 0 {
			if s, ok := a.obj.Syms[e.sym]; ok && s.Sec == a.cur && s.Value <= off {
				return a.rvJump(e.sym, 1, off, sizeOnly)
			}
		}
		a.addReloc(obj.RVCall, off, e.sym, e.add)
		return out(1<<7|0x17, encI(0, 1, 0, 1, 0x67))
	case mn == "j":
		if len(ops) == 2 {
			// old-style `j rd, label`
			rd, err := reg(0)
			if err != nil {
				return nil, false, err
			}
			target := ops[1]
			return a.rvJump(target, rd, off, sizeOnly)
		}
		return a.rvJump(ops[0], 0, off, sizeOnly)
	case mn == "jal":
		rd, err := reg(0)
		if err != nil {
			return nil, false, err
		}
		return a.rvJump(ops[1], rd, off, sizeOnly)
	case mn == "jalr":
		rd, err := reg(0)
		if err != nil {
			return nil, false, err
		}
		rs, err := reg(1)
		v := int64(0)
		if len(ops) == 2 {
			if off, base, merr := rvMem(ops[1]); merr == nil {
				rs, v = base, off
				err = nil
			} else {
				err = merr
			}
		} else if len(ops) > 2 {
			v, err = rvImm(ops[2])
		}
		if err != nil {
			return nil, false, err
		}
		if a.rvc && v == 0 && rs != 0 {
			if rd == 0 {
				return out16(0x8002 | uint16(rs)<<7) // c.jr
			}
			if rd == 1 {
				return out16(0x9002 | uint16(rs)<<7) // c.jalr
			}
		}
		return out(encI(v, rs, 0, rd, 0x67))
	case rvBranchF3[mn] != 0 || mn == "beq":
		f3 := rvBranchF3[mn]
		rs1, err := reg(0)
		if err != nil {
			return nil, false, err
		}
		rs2, err := reg(1)
		if err != nil {
			return nil, false, err
		}
		return a.rvBranch(ops[2], rs1, rs2, f3, off, sizeOnly)
	case mn == "beqz" || mn == "bnez":
		rs1, err := reg(0)
		if err != nil {
			return nil, false, err
		}
		f3 := uint32(0)
		if mn == "bnez" {
			f3 = 1
		}
		return a.rvBranch(ops[1], rs1, 0, f3, off, sizeOnly)
	}

	if spec, ok := rvRType[mn]; ok {
		rd, err := reg(0)
		if err != nil {
			return nil, false, err
		}
		rs1, err := reg(1)
		if err != nil {
			return nil, false, err
		}
		rs2, err := reg(2)
		if err != nil {
			return nil, false, err
		}
		if a.rvc && mn == "add" && rd == rs1 && rd != 0 && rs2 != 0 {
			return out16(0x9002 | uint16(rd)<<7 | uint16(rs2)<<2) // c.add
		}
		if a.rvc && mn == "add" && rd != 0 && (rs1 == 0 || rs2 == 0) {
			other := rs1
			if rs1 == 0 {
				other = rs2
			}
			if other == 0 {
				return out16(0x4001 | uint16(rd)<<7) // c.li rd, 0
			}
			return out16(0x8002 | uint16(rd)<<7 | uint16(other)<<2) // c.mv
		}
		if a.rvc && rd == rs1 && lowReg(rd) && lowReg(rs2) {
			switch mn {
			case "sub", "xor", "or", "and":
				f2 := map[string]uint16{"sub": 0, "xor": 1, "or": 2, "and": 3}[mn]
				return out16(0x8c01 | uint16(rd-8)<<7 | f2<<5 | uint16(rs2-8)<<2) // CA ALU
			}
			if mn == "mul" && a.zcb {
				return out16(0x9c41 | uint16(rd-8)<<7 | uint16(rs2-8)<<2) // c.mul
			}
		}
		return out(encR(spec[0], rs2, rs1, spec[1], rd, 0x33))
	}
	if f3, ok := rvIType[mn]; ok {
		rd, err := reg(0)
		if err != nil {
			return nil, false, err
		}
		rs1, err := reg(1)
		if err != nil {
			return nil, false, err
		}
		s2, err := get(2)
		if err != nil {
			return nil, false, err
		}
		var v int64
		loLabel, hasLo := pcrelLoOperand(s2)
		if hasLo {
			v = 0
		} else if v, err = rvImm(s2); err != nil {
			return nil, false, err
		}
		if a.rvc && mn == "addi" && !hasLo {
			if rd == rs1 && rd != 0 && v >= -32 && v <= 31 && v != 0 {
				u := uint16(v) & 0x3f
				return out16(0x0001 | uint16(rd)<<7 | (u>>5&1)<<12 | (u&0x1f)<<2) // c.addi
			}
			if rd == 2 && rs1 == 2 && v != 0 && v >= -512 && v <= 496 && v%16 == 0 {
				u := uint32(v) & 0x3ff
				enc := uint16(0x6101) | uint16(u>>9&1)<<12 | uint16(u>>4&1)<<6 |
					uint16(u>>6&1)<<5 | uint16(u>>8&1)<<4 | uint16(u>>7&1)<<3 | uint16(u>>5&1)<<2
				return out16(enc) // c.addi16sp
			}
			if rs1 == 2 && lowReg(rd) && v >= 4 && v <= 1020 && v%4 == 0 {
				u := uint32(v)
				// nzuimm bits are not in numeric order: imm[5:4] -> [12:11],
				// imm[9:6] -> [10:7], imm[2] -> [6], imm[3] -> [5].
				enc := uint16(rd-8)<<2 | uint16(u>>4&3)<<11 | uint16(u>>6&0xf)<<7 |
					uint16(u>>2&1)<<6 | uint16(u>>3&1)<<5
				return out16(enc) // c.addi4spn
			}
		}
		if a.rvc && mn == "andi" && rd == rs1 && lowReg(rd) && v >= -32 && v <= 31 {
			u := uint16(v) & 0x3f
			return out16(0x8801 | uint16(rd-8)<<7 | (u>>5&1)<<12 | (u&0x1f)<<2) // c.andi
		}
		if hasLo {
			if err := a.attachPCRelLo(loLabel, off); err != nil {
				return nil, false, err
			}
		}
		return out(encI(v, rs1, f3, rd, 0x13))
	}
	switch mn {
	case "slli", "srli", "srai":
		rd, err := reg(0)
		if err != nil {
			return nil, false, err
		}
		rs1, err := reg(1)
		if err != nil {
			return nil, false, err
		}
		v, err := imm(2)
		if err != nil {
			return nil, false, err
		}
		f3 := uint32(1)
		f7 := uint32(0)
		if mn == "srli" {
			f3 = 5
		} else if mn == "srai" {
			f3, f7 = 5, 0x20
		}
		if a.rvc && rd == rs1 && v >= 1 && v <= 31 {
			if mn == "slli" && rd != 0 {
				return out16(0x0002 | uint16(rd)<<7 | uint16(v)<<2) // c.slli
			}
			if (mn == "srli" || mn == "srai") && lowReg(rd) {
				base := uint16(0x8001)
				if mn == "srai" {
					base = 0x8401
				}
				return out16(base | uint16(rd-8)<<7 | uint16(v)<<2) // c.srli/c.srai
			}
		}
		return out(f7<<25 | uint32(v&0x1f)<<20 | rs1<<15 | f3<<12 | rd<<7 | 0x13)
	}
	if f3, ok := rvLoadF3[mn]; ok {
		rd, err := reg(0)
		if err != nil {
			return nil, false, err
		}
		loLabel, base, hasLo, lerr := parsePCRelMem(ops[1])
		var moff int64
		if lerr != nil {
			return nil, false, a.errf("%v", lerr)
		}
		if !hasLo {
			moff, base, err = rvMem(ops[1])
			if err != nil {
				return nil, false, a.errf("%v", err)
			}
		}
		if hasLo {
			if err := a.attachPCRelLo(loLabel, off); err != nil {
				return nil, false, err
			}
			return out(encI(0, base, f3, rd, 0x03))
		}
		if a.rvc && mn == "lw" && base == 2 && rd != 0 && moff >= 0 && moff <= 252 && moff%4 == 0 {
			return out16(0x4002 | uint16(rd)<<7 | uint16((moff>>5)&1)<<12 | uint16((moff>>2)&7)<<4 | uint16((moff>>6)&3)<<2) // c.lwsp
		}
		if a.rvc && mn == "lw" && lowReg(rd) && lowReg(base) && moff >= 0 && moff <= 124 && moff%4 == 0 {
			u := uint16(moff)
			return out16(0x4000 | (u>>3&7)<<10 | uint16(base-8)<<7 | (u>>2&1)<<6 | (u>>6&1)<<5 | uint16(rd-8)<<2) // c.lw
		}
		if a.rvc && a.zcb && lowReg(rd) && lowReg(base) && moff >= 0 && moff <= 3 {
			switch mn {
			case "lbu":
				return out16(0x8000 | uint16(base-8)<<7 | uint16(rd-8)<<2 | uint16(moff&1)<<6 | uint16((moff>>1)&1)<<5)
			case "lhu":
				if moff%2 == 0 {
					return out16(0x8400 | uint16(base-8)<<7 | uint16(rd-8)<<2 | uint16((moff>>1)&1)<<5)
				}
			case "lh":
				if moff%2 == 0 {
					return out16(0x8440 | uint16(base-8)<<7 | uint16(rd-8)<<2 | uint16((moff>>1)&1)<<5)
				}
			}
		}
		return out(encI(moff, base, f3, rd, 0x03))
	}
	if f3, ok := rvStoreF3[mn]; ok {
		rs2, err := reg(0)
		if err != nil {
			return nil, false, err
		}
		loLabel, base, hasLo, lerr := parsePCRelMem(ops[1])
		var moff int64
		if lerr != nil {
			return nil, false, a.errf("%v", lerr)
		}
		if !hasLo {
			moff, base, err = rvMem(ops[1])
			if err != nil {
				return nil, false, a.errf("%v", err)
			}
		}
		if hasLo {
			if err := a.attachPCRelLo(loLabel, off); err != nil {
				return nil, false, err
			}
			return out(encS(0, rs2, base, f3))
		}
		if a.rvc && mn == "sw" && base == 2 && moff >= 0 && moff <= 252 && moff%4 == 0 {
			return out16(0xC002 | uint16(rs2)<<2 | uint16((moff>>2)&0xf)<<9 | uint16((moff>>6)&3)<<7) // c.swsp
		}
		if a.rvc && mn == "sw" && lowReg(rs2) && lowReg(base) && moff >= 0 && moff <= 124 && moff%4 == 0 {
			u := uint16(moff)
			return out16(0xC000 | (u>>3&7)<<10 | uint16(base-8)<<7 | (u>>2&1)<<6 | (u>>6&1)<<5 | uint16(rs2-8)<<2) // c.sw
		}
		if a.rvc && a.zcb && lowReg(rs2) && lowReg(base) && moff >= 0 && moff <= 3 {
			switch mn {
			case "sb":
				return out16(0x8800 | uint16(base-8)<<7 | uint16(rs2-8)<<2 | uint16(moff&1)<<6 | uint16((moff>>1)&1)<<5)
			case "sh":
				if moff%2 == 0 {
					return out16(0x8C00 | uint16(base-8)<<7 | uint16(rs2-8)<<2 | uint16((moff>>1)&1)<<5)
				}
			}
		}
		return out(encS(moff, rs2, base, f3))
	}
	return nil, false, a.errf("unsupported RV32 instruction %q", mn)
}

func rvLowReg(r uint32) bool { return r >= 8 && r <= 15 }

func rvCJf(off int64, f3 uint16) uint16 {
	u := uint32(off) & 0xfff
	bits := (u>>11&1)<<12 | (u>>4&1)<<11 | (u>>8&3)<<9 |
		(u>>10&1)<<8 | (u>>6&1)<<7 | (u>>7&1)<<6 | (u>>1&7)<<3 | (u>>5&1)<<2 | 1
	return f3<<13 | uint16(bits)
}

func rvCJ(off int64) uint16 { return rvCJf(off, 5) }

func rvCJF3(rd uint32) (uint16, bool) {
	switch rd {
	case 0:
		return 5, true // c.j
	case 1:
		return 1, true // c.jal (RV32C)
	}
	return 0, false
}

func rvCB(off int64, rs1, f3 uint32) uint16 {
	u := uint32(off) & 0x1ff
	ne := uint32(0)
	if f3 == 1 {
		ne = 1
	}
	return uint16((6+ne)<<13 | (u>>8&1)<<12 | (u>>3&3)<<10 |
		((rs1-8)&7)<<7 | (u>>6&3)<<5 | (u>>1&3)<<3 | (u>>5&1)<<2 | 1)
}

func (a *asm) rvJump(name string, rd uint32, off int, sizeOnly bool) ([]byte, bool, error) {
	s, ok := a.obj.Syms[name]
	if !ok || s.Sec == nil {
		if a.short[a.line] {
			if sizeOnly {
				if f3, ok := rvCJF3(rd); ok {
					return u16(rvCJf(0, f3)), false, nil
				}
			}
			return nil, false, a.errf("RVC jump target %s undefined", name)
		}
		if sizeOnly {
			return u32(encJ(0, rd)), false, nil
		}
		// External target (e.g. a tail call to another translation unit):
		// leave a JAL relocation for the linker.
		a.addReloc(obj.RVJal, off, name, 0)
		return u32(encJ(0, rd)), false, nil
	}
	if s.Sec != a.cur {
		if a.short[a.line] {
			return nil, false, a.errf("RVC jump target %s is in another section", name)
		}
		if sizeOnly {
			return u32(0), false, nil
		}
		a.addReloc(obj.RVJal, off, name, 0)
		return u32(encJ(0, rd)), false, nil
	}
	rel := int64(s.Value - off)
	if f3, ok := rvCJF3(rd); a.rvc && ok && rel >= -2048 && rel <= 2046 && rel%2 == 0 {
		if s.Value > off && !a.short[a.line] && !sizeOnly {
			a.requestShort()
			a.addReloc(obj.RVJal, off, name, 0)
			return u32(encJ(rel, rd)), false, nil
		}
		a.addReloc(obj.RVCJ, off, name, 0)
		return u16(rvCJf(rel, f3)), false, nil
	}
	if a.short[a.line] {
		a.requestUnshort()
		return nil, false, errRelaxRetry
	}
	if !sizeOnly && (rel < -(1<<20) || rel >= 1<<20 || rel%2 != 0) {
		return nil, false, a.errf("jump to %s out of range", name)
	}
	a.addReloc(obj.RVJal, off, name, 0)
	return u32(encJ(rel, rd)), false, nil
}

func (a *asm) rvBranch(name string, rs1, rs2, f3 uint32, off int, sizeOnly bool) ([]byte, bool, error) {
	// A branch marked wide by an earlier relaxation round keeps its 8-byte
	// form in the sizing pass even though the forward label is not defined
	// yet.  The form is an inverted short branch over a JAL to the real
	// target: B-type reaches +/-4 KiB (too small for a large function's
	// switch or outer loop), while JAL reaches +/-1 MiB.
	if a.widen[a.line] && sizeOnly {
		out := append(u32(encB(8, rs2, rs1, f3^1)), u32(encJ(0, 0))...)
		return out, false, nil
	}
	s, ok := a.obj.Syms[name]
	if !ok || s.Sec == nil {
		if a.short[a.line] {
			if sizeOnly {
				return u16(rvCB(0, rs1, f3)), false, nil
			}
			return nil, false, a.errf("RVC branch target %s undefined", name)
		}
		if sizeOnly {
			return u32(encB(0, rs2, rs1, f3)), false, nil
		}
		return nil, false, a.errf("undefined symbol %q", name)
	}
	if s.Sec != a.cur {
		if a.short[a.line] {
			return nil, false, a.errf("RVC branch target %s is in another section", name)
		}
		if sizeOnly {
			return u32(0), false, nil
		}
		if a.widen[a.line] {
			out, err := a.rvWideBranch(name, rs1, rs2, f3, off, s, false)
			return out, false, err
		}
		a.addReloc(obj.RVBranch, off, name, 0)
		return u32(encB(0, rs2, rs1, f3)), false, nil
	}
	rel := int64(s.Value - off)
	if a.widen[a.line] {
		out, err := a.rvWideBranch(name, rs1, rs2, f3, off, s, false)
		return out, false, err
	}
	if a.rvc && rs2 == 0 && (f3 == 0 || f3 == 1) && rvLowReg(rs1) &&
		rel >= -256 && rel <= 254 && rel%2 == 0 {
		if s.Value > off && !a.short[a.line] && !sizeOnly {
			a.requestShort()
			a.addReloc(obj.RVBranch, off, name, 0)
			return u32(encB(rel, rs2, rs1, f3)), false, nil
		}
		a.addReloc(obj.RVCB, off, name, 0)
		return u16(rvCB(rel, rs1, f3)), false, nil
	}
	if a.short[a.line] {
		a.requestUnshort()
		return nil, false, errRelaxRetry
	}
	if !sizeOnly && (rel < -4096 || rel > 4094 || rel%2 != 0) {
		// Grow to the wide form and ask the outer relaxation loop to rerun;
		// the bytes already have their final 8-byte width so following code
		// in this pass remains parseable.
		out, err := a.rvWideBranch(name, rs1, rs2, f3, off, s, false)
		return out, true, err
	}
	a.addReloc(obj.RVBranch, off, name, 0)
	return u32(encB(rel, rs2, rs1, f3)), false, nil
}

// rvWideBranch encodes a conditional branch outside B-type range as an
// inverted short branch over a JAL to the target.  The first branch skips the
// fixed 4-byte JAL (offset +8) and needs no relocation; the JAL carries the
// target relocation the linker patches after section relaxation.
func (a *asm) rvWideBranch(name string, rs1, rs2, f3 uint32, off int, s *obj.Sym, external bool) ([]byte, error) {
	out := append(u32(encB(8, rs2, rs1, f3^1)), u32(encJ(0, 0))...)
	if external || s == nil || s.Sec != a.cur {
		a.addReloc(obj.RVJal, off+4, name, 0)
		return out, nil
	}
	rel := int64(s.Value - (off + 4))
	if rel < -(1<<20) || rel >= 1<<20 || rel%2 != 0 {
		return nil, a.errf("branch to %s out of range", name)
	}
	a.addReloc(obj.RVJal, off+4, name, 0)
	copy(out[4:], u32(encJ(rel, 0)))
	return out, nil
}
