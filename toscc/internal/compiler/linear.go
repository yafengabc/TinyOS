package compiler

import "sort"

// Algebraic linearization over i32/u32 bits: expressions built from add, sub,
// multiply-by-constant and shift-left-by-constant are normalized into
//     const + sum(coeff_i * atom_i)   (mod 2^32)
// where atoms are parameters, loads, calls, phis, or non-linear values.
// Single-use linear definitions are eliminated and each externally needed
// value is rebuilt in canonical form. This turns long expressions such as
// ((n+1)*3 + (n+2)*5 + ... ) into a single multiply and add.

const linMaxTerms = 48

type linForm struct {
	coef map[int]int32
	imm  int32
}

func newLinForm() linForm { return linForm{coef: map[int]int32{}} }

func (f linForm) clone() linForm {
	c := make(map[int]int32, len(f.coef))
	for k, v := range f.coef {
		c[k] = v
	}
	return linForm{coef: c, imm: f.imm}
}

func linAdd(a, b linForm, sign int32) (linForm, bool) {
	out := a.clone()
	out.imm = int32(uint32(out.imm) + uint32(sign)*uint32(b.imm))
	for r, c := range b.coef {
		nc := int32(uint32(out.coef[r]) + uint32(sign)*uint32(c))
		if nc == 0 {
			delete(out.coef, r)
		} else {
			out.coef[r] = nc
		}
	}
	if len(out.coef) > linMaxTerms {
		return linForm{}, false
	}
	return out, true
}

func linScale(a linForm, s int32) (linForm, bool) {
	out := linForm{coef: make(map[int]int32, len(a.coef)), imm: int32(uint32(a.imm) * uint32(s))}
	if s == 0 {
		return out, true
	}
	for r, c := range a.coef {
		nc := int32(uint32(c) * uint32(s))
		if nc != 0 {
			out.coef[r] = nc
		}
	}
	if len(out.coef) > linMaxTerms {
		return linForm{}, false
	}
	return out, true
}

func (f linForm) isConst() bool { return len(f.coef) == 0 }

// operandLinForm returns the linear form of an operand in the current block.
func (f *linFormState) operandForm(op Operand) linForm {
	if op.Kind == OpndImm {
		fm := newLinForm()
		fm.imm = op.Imm
		return fm
	}
	// Expand a child only when it is a linear definition in this block with a
	// single use; otherwise treat it as an atom to avoid code duplication.
	if f.useCount[op.Reg] == 1 && f.localElim[op.Reg] {
		if child, ok := f.localForms[op.Reg]; ok {
			return child.clone()
		}
	}
	fm := newLinForm()
	fm.coef[op.Reg] = 1
	return fm
}

type linFormState struct {
	useCount   map[int]int
	localElim  map[int]bool
	localForms map[int]linForm
}

func computeUseCounts(fn *Func) map[int]int {
	uc := map[int]int{}
	for _, blk := range fn.Blocks {
		for i := range blk.Instrs {
			blk.Instrs[i].eachUseRO(func(op Operand) {
				if op.Kind == OpndReg {
					uc[op.Reg]++
				}
			})
		}
	}
	return uc
}

// linearizeFunc returns true if it rewrote any instructions. It must run on
// SSA (single-definition) IR before out-of-SSA lowering.
func linearizeFunc(fn *Func) bool {
	useCount := computeUseCounts(fn)
	elim := map[int]bool{}
	forms := map[int]linForm{}

	// Pass 1: discover linear definitions block by block. Expansion across
	// blocks is deliberately not attempted; a value from another block is an
	// atom (and may itself be linearized in its own block).
	for _, blk := range fn.Blocks {
		st := &linFormState{useCount: useCount, localElim: map[int]bool{}, localForms: map[int]linForm{}}
		for i := range blk.Instrs {
			in := &blk.Instrs[i]
			if in.Dst < 0 {
				continue
			}
			var form linForm
			ok := false
			switch in.Op {
			case OpAdd:
				fx := st.operandForm(in.X)
				fy := st.operandForm(in.Y)
				form, ok = linAdd(fx, fy, 1)
			case OpSub:
				fx := st.operandForm(in.X)
				fy := st.operandForm(in.Y)
				form, ok = linAdd(fx, fy, -1)
			case OpMul:
				fx := st.operandForm(in.X)
				fy := st.operandForm(in.Y)
				if fx.isConst() {
					form, ok = linScale(fy, fx.imm)
				} else if fy.isConst() {
					form, ok = linScale(fx, fy.imm)
				}
			case OpShl:
				if in.Y.Kind == OpndImm {
					k := u32(in.Y.Imm) & 31
					fx := st.operandForm(in.X)
					form, ok = linScale(fx, int32(uint32(1)<<k))
				}
			}
			if !ok {
				continue
			}
			st.localElim[in.Dst] = true
			st.localForms[in.Dst] = form
			elim[in.Dst] = true
			forms[in.Dst] = form
		}
	}
	if len(elim) == 0 {
		return false
	}

	// Pass 2: find values that must survive as materialized results. First
	// every non-eliminated instruction's uses, then fixpoint over atoms of
	// required forms (an unexpanded linear child is an atom of its parent).
	needed := map[int]bool{}
	var work []int
	markNeeded := func(r int) {
		if !needed[r] {
			needed[r] = true
			work = append(work, r)
		}
	}
	for _, blk := range fn.Blocks {
		for i := range blk.Instrs {
			in := &blk.Instrs[i]
			if d, has := in.writesVReg(); has && elim[d] {
				continue // this defining instruction will be rewritten/dropped
			}
			in.eachUseRO(func(op Operand) {
				if op.Kind == OpndReg && elim[op.Reg] {
					markNeeded(op.Reg)
				}
			})
		}
	}
	for len(work) > 0 {
		r := work[len(work)-1]
		work = work[:len(work)-1]
		for atom := range forms[r].coef {
			if elim[atom] {
				markNeeded(atom)
			}
		}
	}

	// Pass 3: rebuild blocks with canonical affine sequences.
	changed := false
	for _, blk := range fn.Blocks {
		out := make([]Instr, 0, len(blk.Instrs))
		for i := range blk.Instrs {
			in := blk.Instrs[i]
			d, has := in.writesVReg()
			if has && elim[d] {
				changed = true
				if needed[d] {
					out = append(out, buildLinearForm(fn, d, forms[d], fn.VTypes[d], in.Line)...)
				}
				continue
			}
			out = append(out, in)
		}
		blk.Instrs = out
	}
	return changed
}

// buildLinearForm materializes form into dst using the minimum number of
// simple multiply/add/sub operations. Fresh temporaries are SSA vregs and are
// cleaned up by the normal optimizer (copy propagation/DCE).
func buildLinearForm(fn *Func, dst int, form linForm, typ Type, line int) []Instr {
	var ins []Instr
	newTemp := func() int {
		return fn.newVReg(typ)
	}
	var atoms []int
	for r := range form.coef {
		atoms = append(atoms, r)
	}
	sort.Ints(atoms)

	// a - b directly, instead of negating b and adding it to a.
	if len(atoms) == 2 && form.imm == 0 {
		c0, c1 := form.coef[atoms[0]], form.coef[atoms[1]]
		if c0 == 1 && c1 == -1 {
			ins = append(ins, Instr{Op: OpSub, Dst: dst, X: regOp(atoms[0]), Y: regOp(atoms[1]), Line: line})
			return ins
		}
		if c0 == -1 && c1 == 1 {
			ins = append(ins, Instr{Op: OpSub, Dst: dst, X: regOp(atoms[1]), Y: regOp(atoms[0]), Line: line})
			return ins
		}
	}

	// If the additive constant needs more than an addi immediate (lui+addi
	// materialization), try shifting part of it into one term:
	//   c*x + K  ==  c*(x + a) + (K - c*a)
	// choosing a so that the new constant b fits a 12-bit immediate. For
	// example 566*n + 7231 becomes 566*(n+12) + 439, which saves the large
	// constant materialization at the cost of one small addi.
	shiftAtom := -1
	var shiftAmt, adjImm int32
	if len(atoms) > 0 && !fits12(int64(form.imm)) {
		origCost := 10 // li (lui+addi) + add
		bestCost := origCost
		bestA := int32(0)
		bestB := form.imm
		for _, atom := range atoms {
			c := form.coef[atom]
			if c == 0 {
				continue
			}
			q0 := int64(form.imm) / int64(c)
			for dq := int64(-1); dq <= 1; dq++ {
				q := q0 + dq
				if q < -2048 || q > 2047 || q == 0 {
					continue
				}
				b64 := int64(form.imm) - int64(c)*q
				if b64 < -2048 || b64 > 2047 {
					continue
				}
				b := int32(b64)
				a := int32(q)
				cost := 4 // addi atom,a (new intermediate)
				if b != 0 {
					cost += 4 // addi acc,b (fits 12 bits)
				}
				if cost < bestCost {
					bestCost = cost
					bestA = a
					bestB = b
					shiftAtom = atom
				}
			}
		}
		if shiftAtom >= 0 {
			shiftAmt = bestA
			adjImm = bestB
			form.imm = adjImm
		}
	}

	termOp := func(base Operand, c int32) Operand {
		if c == 1 {
			return base
		}
		t := newTemp()
		if c == -1 {
			ins = append(ins, Instr{Op: OpSub, Dst: t, X: immOp(0), Y: base, Line: line})
		} else {
			ins = append(ins, Instr{Op: OpMul, Dst: t, X: base, Y: immOp(c), Line: line})
		}
		return regOp(t)
	}

	if len(atoms) == 0 {
		ins = append(ins, Instr{Op: OpMov, Dst: dst, X: immOp(form.imm), Line: line})
		return ins
	}

	baseOf := func(atom int) Operand {
		if atom == shiftAtom {
			t := newTemp()
			ins = append(ins, Instr{Op: OpAdd, Dst: t, X: regOp(atom), Y: immOp(shiftAmt), Line: line})
			return regOp(t)
		}
		return regOp(atom)
	}

	acc := termOp(baseOf(atoms[0]), form.coef[atoms[0]])
	for _, atom := range atoms[1:] {
		term := termOp(baseOf(atom), form.coef[atom])
		t := newTemp()
		ins = append(ins, Instr{Op: OpAdd, Dst: t, X: acc, Y: term, Line: line})
		acc = regOp(t)
	}
	if form.imm != 0 {
		ins = append(ins, Instr{Op: OpAdd, Dst: dst, X: acc, Y: immOp(form.imm), Line: line})
	} else {
		ins = append(ins, Instr{Op: OpMov, Dst: dst, X: acc, Line: line})
	}
	return ins
}
