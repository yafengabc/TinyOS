package native32

import (
	"os"
	"strings"
)

// rv32CoalesceCopies pushes a copy into the instruction that produced its
// source, when the source dies there and nothing in between touches either
// register:
//
//	srli a2, s1, 1
//	xor  s4, a4, a0
//	mv   s1, a2      ->      srli s1, s1, 1
//	                         xor  s4, a4, a0
//
// The allocator produces this shape whenever a value is computed into a
// temporary and then moved into the register it has to live in, with a couple
// of independent instructions scheduled in between.
func rv32CoalesceCopies(lines []string) []string {
	if os.Getenv("TOSCC_NO_COALESCE") != "" {
		return lines
	}
	// A fold skips over the lines it keeps, so several producer/copy pairs with
	// their producers interleaved -- exactly the shape of a call's argument setup
	// -- need one pass per nesting level.
	for pass := 0; pass < 8; pass++ {
		out, changed := rv32CoalesceOnce(lines)
		if !changed {
			return out
		}
		lines = out
	}
	return lines
}

func rv32CoalesceOnce(lines []string) ([]string, bool) {
	out := make([]string, 0, len(lines))
	changed := false
	for i := 0; i < len(lines); i++ {
		if j, d1, c1, ok := rv32FindCopyOfSource(lines, i); ok {
			b1, _, _ := rv32Body(lines[i])
			f1 := rv32AsmFields(b1)
			line := "\t" + strings.Replace(b1, f1[1], d1, 1)
			if c1 != "" {
				line += "\t\t# " + c1
			}
			// The producer keeps its position and only takes the copy's register;
			// everything in between is emitted unchanged and the copy is dropped.
			out = append(out, line)
			out = append(out, lines[i+1:j]...)
			i = j
			changed = true
			continue
		}
		out = append(out, lines[i])
	}
	return out, changed
}

// rv32FindCopyOfSource reports a `mv d1, d2` up to three instructions after the
// producer at i that writes d2, when nothing in between reads or writes d1 or
// d2 and d2 is dead once the copy is gone.
func rv32FindCopyOfSource(lines []string, i int) (int, string, string, bool) {
	b1, c1, ok := rv32Body(lines[i])
	if !ok {
		return 0, "", "", false
	}
	f1 := rv32AsmFields(b1)
	if len(f1) < 3 || !rv32CoalesceOps[f1[0]] {
		return 0, "", "", false
	}
	d2 := canonReg(f1[1])
	// Only a plain register destination can take the copy's register; a frame or
	// pool tag would be lost if the operands changed shape.
	if !rv32IsReg(d2) {
		return 0, "", "", false
	}
	// The producer is a pure ALU/immediate instruction -- it reads no memory and
	// cannot trap -- so moving it above the instructions in between is safe for
	// any distance a call-argument setup needs.  Twelve covers the six argument
	// copies of a full call.
	for j := i + 1; j < len(lines) && j <= i+12; j++ {
		bj, _, ok := rv32Body(lines[j])
		if !ok {
			return 0, "", "", false
		}
		fj := rv32AsmFields(bj)
		// A call or a control transfer ends the window: the copy may be reading
		// a return value rather than the producer's result.
		if len(fj) < 2 || fj[0] == "call" || fj[0] == "jal" || fj[0] == "jr" ||
			fj[0] == "ret" || fj[0] == "tail" || fj[0] == "ecall" || fj[0] == "ebreak" ||
			rv32CondBranch(bj) {
			return 0, "", "", false
		}
		if len(fj) == 3 && fj[0] == "mv" && canonReg(fj[2]) == d2 {
			d1 := canonReg(fj[1])
			if d1 == d2 || !rv32IsReg(d1) || rv32RegLiveAfter(lines, j+1, d2) {
				return 0, "", "", false
			}
			for k := i + 1; k < j; k++ {
				bk, _, _ := rv32Body(lines[k])
				fk := rv32AsmFields(bk)
				if len(fk) < 2 {
					return 0, "", "", false
				}
				ops := strings.Join(fk[1:], " ")
				if canonReg(fk[1]) == d1 || canonReg(fk[1]) == d2 ||
					rv32HasReg(ops, d1) || rv32HasReg(ops, d2) {
					return 0, "", "", false
				}
			}
			return j, d1, c1, true
		}
	}
	return 0, "", "", false
}

// rv32AsmFields splits an instruction body into mnemonic and operands.
func rv32AsmFields(body string) []string {
	return strings.Fields(strings.ReplaceAll(body, ",", " "))
}

// rv32CoalesceOps are the instructions whose first operand is a plain register
// destination and whose other operands are read before it is written.  Loads are
// included: the producer is not moved, only renamed, so reading memory earlier is
// not involved -- the load stays exactly where it was and just writes the copy's
// register directly.
var rv32CoalesceOps = map[string]bool{
	"add": true, "sub": true, "and": true, "or": true, "xor": true,
	"sll": true, "srl": true, "sra": true, "slt": true, "sltu": true,
	"addi": true, "andi": true, "ori": true, "xori": true, "slti": true,
	"slli": true, "srli": true, "srai": true, "mul": true, "lui": true,
	"li": true, "not": true, "neg": true, "seqz": true, "snez": true,
	"lw": true, "lh": true, "lhu": true, "lb": true, "lbu": true,
}

// rv32FoldBitXor folds the two single-bit masks around an xor:
//
//	andi a4, s1, 1
//	andi a0, s0, 1
//	xor  s4, a4, a0   ->      xor  s4, s1, s0
//	                          andi s4, s4, 1
//
// (x & 1) ^ (y & 1) is (x ^ y) & 1, and the wider value is needed anyway for
// the xor.  The xor may sit up to two instructions after the masks.
func rv32FoldBitXor(lines []string) []string {
	if os.Getenv("TOSCC_NO_BITXOR") != "" {
		return lines
	}
	out := make([]string, 0, len(lines))
	for i := 0; i < len(lines); i++ {
		if last, ok := rv32TryFoldBitXor(lines, i, &out); ok {
			i = last
			continue
		}
		out = append(out, lines[i])
	}
	return out
}

func rv32TryFoldBitXor(lines []string, i int, out *[]string) (int, bool) {
	if i+2 >= len(lines) {
		return 0, false
	}
	a, ax, am, ok1 := rv32ParseAndi(lines[i])
	if !ok1 || am != 1 {
		return 0, false
	}
	b, by, bm, ok2 := rv32ParseAndi(lines[i+1])
	if !ok2 || bm != 1 {
		return 0, false
	}
	for last := i + 2; last <= i+3 && last < len(lines); last++ {
		body, _, ok := rv32Body(lines[last])
		if !ok {
			return 0, false
		}
		f := rv32AsmFields(body)
		if len(f) == 4 && f[0] == "xor" {
			sa, sb := canonReg(f[2]), canonReg(f[3])
			if !((sa == canonReg(a) && sb == canonReg(b)) || (sa == canonReg(b) && sb == canonReg(a))) {
				return 0, false
			}
			c := f[1]
			cc := canonReg(c)
			// The xor may write back into one of the masked registers: the pair is
			// replaced by a wider read anyway, so only the *other* masked value has
			// to be dead, and a source must not be the other mask's result (that
			// would be the masked value, not the original).
			if canonReg(a) == canonReg(b) {
				return 0, false
			}
			if canonReg(ax) == canonReg(b) || canonReg(by) == canonReg(a) {
				return 0, false
			}
			if cc != canonReg(a) && rv32RegLiveAfter(lines, last+1, a) {
				return 0, false
			}
			if cc != canonReg(b) && rv32RegLiveAfter(lines, last+1, b) {
				return 0, false
			}
			// A tag on either mask line marks a region some later pass relies on.
			if _, c0, okc := rv32Body(lines[i]); okc && c0 != "" {
				return 0, false
			}
			if _, c1, okc := rv32Body(lines[i+1]); okc && c1 != "" {
				return 0, false
			}
			*out = append(*out, lines[i+2:last]...)
			*out = append(*out, "\txor "+c+", "+ax+", "+by)
			*out = append(*out, "\tandi "+c+", "+c+", 1")
			return last, true
		}
		// An instruction between the masks and the xor may appear only while it
		// leaves both masked registers alone.
		if len(f) < 3 {
			return 0, false
		}
		ops := strings.Join(f[1:], " ")
		if canonReg(f[1]) == canonReg(a) || canonReg(f[1]) == canonReg(b) ||
			rv32HasReg(ops, a) || rv32HasReg(ops, b) {
			return 0, false
		}
	}
	return 0, false
}
