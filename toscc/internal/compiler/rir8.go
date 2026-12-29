package compiler

import (
	"encoding/binary"
	"fmt"
)

// RIR8 wire opcodes (must match tinyos-script/src/rir8.h).
const (
	R_CONST = iota
	R_MOV
	R_ADD
	R_SUB
	R_MUL
	R_DIV
	R_LT
	R_GT
	R_EQ
	R_JZ
	R_JMP
	R_RET
	R_HALT
	R_LOADG
	R_STOREG
	R_LOADA
	R_STOREA
	R_PRINT
	R_ARG
	R_CALL
	R_LOADL
	R_STOREL
	R_INC
	R_DEC
	R_ADDI
	R_SUBI
	R_MULI
	R_JLT
	R_JGE
	R_JGT
	R_JLE
	R_JEQ
	R_JNE
	R_JLT_I
	R_JGE_I
	R_JGT_I
	R_JLE_I
	R_JEQ_I
	R_JNE_I
	R_STOREA_I
	R_NOP
	R_PRINTS
	R_PRINTN
	R_PRINTV
	R_NATIVE
	R_NATIVER
	R_LOADD
	R_STORED
	R_SHLI
	R_SHRI
	R_FMUL
	R_FDIV
	R_PRINTFIX
	R_PRINTFIXV
	R_BOUNDS
	R_PRINTFIXN
	R_MOD
	R_LOADB
	R_STOREB
	R_STRCPY
	R_STRCAT
	R_STRLEN
	R_STRCMP
	R_ATOI
	R_PRINTSTR
	R_NE
	R_LE
	R_GE
	R_NATIVEC
	// RIR8+ appended ALU completion (supported by rvm)
	R_AND
	R_OR
	R_XOR
	R_NOT
	R_SHL
	R_SHRU
	R_SHR
	R_LSRI
	R_LTU
	R_LEU
	R_GTU
	R_GEU
	R_DIVU
	R_MODU
	R_PUTC
	// RIR8 v2 byte-addressed C memory/call extension.
	R_LD8
	R_LD8U
	R_LD16
	R_LD16U
	R_LD32
	R_ST8
	R_ST16
	R_ST32
	R_ENTER
	R_LOCAL
	R_CALLR
	R_MEMCPY
	R_MEMSET0
	R_MEMSET
	R_LAST = R_MEMSET
)

var rirNames = []string{
	"CONST", "MOV", "ADD", "SUB", "MUL", "DIV", "LT", "GT", "EQ", "JZ", "JMP", "RET", "HALT",
	"LOADG", "STOREG", "LOADA", "STOREA", "PRINT", "ARG", "CALL", "LOADL", "STOREL", "INC",
	"DEC", "ADDI", "SUBI", "MULI", "JLT", "JGE", "JGT", "JLE", "JEQ", "JNE", "JLT_I", "JGE_I",
	"JGT_I", "JLE_I", "JEQ_I", "JNE_I", "STOREA_I", "NOP", "PRINTS", "PRINTN", "PRINTV",
	"NATIVE", "NATIVER", "LOADD", "STORED", "SHLI", "SHRI", "FMUL", "FDIV", "PRINTFIX",
	"PRINTFIXV", "BOUNDS", "PRINTFIXN", "MOD", "LOADB", "STOREB", "STRCPY", "STRCAT", "STRLEN",
	"STRCMP", "ATOI", "PRINTSTR", "NE", "LE", "GE", "NATIVEC", "AND", "OR", "XOR", "NOT", "SHL",
	"SHRU", "SHR", "LSRI", "LTU", "LEU", "GTU", "GEU", "DIVU", "MODU", "PUTC",
	"LD8", "LD8U", "LD16", "LD16U", "LD32", "ST8", "ST16", "ST32", "ENTER", "LOCAL",
	"CALLR", "MEMCPY", "MEMSET0", "MEMSET",
}

type rirWideLayout struct {
	widths [4]int
	sign   uint
}

func rirHasWide(op int) bool {
	switch op {
	case R_CONST, R_ADDI, R_SUBI, R_MULI,
		R_JLT_I, R_JGE_I, R_JGT_I, R_JLE_I, R_JEQ_I, R_JNE_I,
		R_LOADA, R_STOREA, R_STOREA_I, R_BOUNDS,
		R_LD8, R_LD8U, R_LD16, R_LD16U, R_LD32,
		R_ST8, R_ST16, R_ST32, R_ENTER, R_LOCAL, R_MEMCPY, R_MEMSET0, R_MEMSET:
		return true
	}
	return false
}

func rirWide(op int) rirWideLayout {
	switch op {
	case R_CONST:
		return rirWideLayout{[4]int{32, 0, 0, 5}, 1}
	case R_ADDI, R_SUBI, R_MULI:
		return rirWideLayout{[4]int{5, 32, 0, 5}, 2}
	case R_JLT_I, R_JGE_I, R_JGT_I, R_JLE_I, R_JEQ_I, R_JNE_I:
		return rirWideLayout{[4]int{5, 32, 12, 0}, 2 | 4}
	case R_LOADA:
		return rirWideLayout{[4]int{12, 5, 16, 5}, 0}
	case R_STOREA:
		return rirWideLayout{[4]int{12, 5, 5, 16}, 0}
	case R_STOREA_I:
		return rirWideLayout{[4]int{12, 5, 16, 16}, 4}
	case R_BOUNDS:
		return rirWideLayout{[4]int{5, 16, 0, 0}, 0}
	case R_LD8, R_LD8U, R_LD16, R_LD16U, R_LD32:
		return rirWideLayout{[4]int{5, 32, 0, 5}, 2}
	case R_ST8, R_ST16, R_ST32:
		return rirWideLayout{[4]int{5, 32, 5, 0}, 2}
	case R_ENTER:
		return rirWideLayout{[4]int{32, 0, 0, 0}, 1}
	case R_LOCAL:
		return rirWideLayout{[4]int{32, 0, 0, 5}, 1}
	case R_MEMCPY, R_MEMSET:
		return rirWideLayout{[4]int{5, 5, 32, 0}, 4}
	case R_MEMSET0:
		return rirWideLayout{[4]int{5, 32, 0, 0}, 2}
	}
	return rirWideLayout{}
}

func rirFits(v int64, w int, signed bool) bool {
	if signed {
		if w >= 32 {
			return int64(int32(v)) == v || true // 32-bit payloads are truncated to 32 bits
		}
		if w <= 0 {
			return v == 0
		}
		lim := int64(1) << (w - 1)
		return v >= -lim && v <= lim-1
	}
	if v < 0 {
		return false
	}
	if w >= 32 {
		return v <= 0xffffffff
	}
	if w <= 0 {
		return v == 0
	}
	return v <= (int64(1)<<w)-1
}

// packRIR mirrors rir8_pack(): normal layout if all four operands fit signed
// 12 bits, otherwise the per-opcode wide layout.
func packRIR(op int, a, b, c, d int64) (uint32, uint32, error) {
	if op < 0 || op > R_LAST {
		return 0, 0, fmt.Errorf("internal: bad RIR8 opcode %d", op)
	}
	fs := [4]int64{a, b, c, d}
	normal := true
	for _, v := range fs {
		if v < -2048 || v > 2047 {
			normal = false
			break
		}
	}
	if normal {
		var w0, w1 uint32
		w0 = uint32(op & 0x7f)
		put := func(pos int, w int, v int64) {
			m := (uint64(1) << uint(w)) - 1
			val := (uint64(v) & m) << uint(pos)
			w0 |= uint32(val)
			w1 |= uint32(val >> 32)
		}
		put(8, 12, a)
		put(20, 12, b)
		put(32, 12, c)
		put(44, 12, d)
		return w0, w1, nil
	}
	if !rirHasWide(op) {
		return 0, 0, fmt.Errorf("RIR8 %s operands out of range (%d,%d,%d,%d)", rirNames[op], a, b, c, d)
	}
	wl := rirWide(op)
	var w0, w1 uint32
	w0 = uint32((op & 0x7f) | 0x80)
	pos := 8
	for i, v := range fs {
		w := wl.widths[i]
		if w == 0 {
			continue
		}
		if !rirFits(v, w, (wl.sign>>uint(i))&1 != 0) {
			return 0, 0, fmt.Errorf("RIR8 %s operand %d=%d does not fit %d bits", rirNames[op], i, v, w)
		}
		if w < 32 {
			m := (uint64(1) << uint(w)) - 1
			val := (uint64(v) & m) << uint(pos)
			w0 |= uint32(val)
			w1 |= uint32(val >> 32)
		} else {
			// pos can be non-zero here; split the 32-bit payload across w0/w1
			lo := uint64(uint32(v)) << uint(pos)
			w0 |= uint32(lo)
			w1 |= uint32(lo >> 32)
		}
		pos += w
	}
	return w0, w1, nil
}

type rirInstr struct {
	op                 int
	a, b, c, d         int64
	pendingField       byte // 0 none, 'a' JMP, 'b' JZ, 'c' conditional branch
	pendingTargetBlock int
}

func (ri *rirInstr) applyRel(rel int64) {
	switch ri.pendingField {
	case 'a':
		ri.a = rel
	case 'b':
		ri.b = rel
	case 'c':
		ri.c = rel
	}
	ri.pendingField = 0
}

const (
	rirScratchA = 13
	rirScratchB = 14
	rirScratchC = 15
)

type rirFuncGen struct {
	fn       *Func
	m        *Module
	alloc    *RegAllocResult
	useCount map[int]int
	code     []rirInstr
	blockPC  map[int]int
	pending  []rirBranchPatch
	err      error
	data     *rirDataLayout // non-nil for RIR8 v2 full-C modules
	objOff   []int          // stack object offsets relative to frame base
}

type rirBranchPatch struct {
	pc    int // index in code
	field byte
	block int
}

type rirEmit struct {
	pendingCost int
	emitCalls   int
}

// RIR8Stats reports the generated container size and structure.
type RIR8Stats struct {
	ImageBytes int
	IRCount    int
	FuncCount  int
	Globals    int
	Spills     int
}

// GenerateRIR8 emits a complete RIR8 container for the lowered module.
// Legacy scalar modules produce a version-1 image byte-for-byte as before;
// full-C modules use version 2 with the byte-addressed memory extension.
// The module must already have had phis eliminated (CompileForBackend).
func GenerateRIR8(m *Module) ([]byte, RIR8Stats, error) {
	m = cloneModule(m)
	var out []byte
	var stats RIR8Stats
	var lay *rirDataLayout
	if m.FullC {
		var err error
		lay, err = layoutRIRData(m)
		if err != nil {
			return nil, stats, err
		}
	} else if m.GSize > 1024 {
		return nil, stats, fmt.Errorf("RIR8 rvm limit: %d global words exceeds 1024", m.GSize)
	}
	if len(m.Funcs) > 512 {
		return nil, stats, fmt.Errorf("RIR8 rvm limit: %d functions exceeds 512", len(m.Funcs))
	}
	var allWords []uint32
	funcEntry := make([]int, len(m.Funcs))
	for fid, fn := range m.Funcs {
		gen, err := genRIR8Func(m, fn, lay)
		if err != nil {
			return nil, stats, fmt.Errorf("function %s: %w", fn.Name, err)
		}
		stats.Spills += gen.spills
		funcEntry[fid] = len(allWords) / 2
		if gen.nodeCount > 0 {
			// nodeCount is the code length
		}
		// patch local branches
		for _, p := range gen.pending {
			tpc, ok := gen.blockPC[p.block]
			if !ok {
				return nil, stats, fmt.Errorf("function %s: branch to unknown block %d", fn.Name, p.block)
			}
			rel := int64(tpc - (p.pc + 1))
			if rel < -2048 || rel > 2047 {
				return nil, stats, fmt.Errorf("function %s: RIR8 branch offset %d out of range", fn.Name, rel)
			}
			gen.code[p.pc].applyRel(rel)
		}
		for _, ri := range gen.code {
			w0, w1, err := packRIR(ri.op, ri.a, ri.b, ri.c, ri.d)
			if err != nil {
				return nil, stats, fmt.Errorf("function %s: %w", fn.Name, err)
			}
			allWords = append(allWords, w0, w1)
		}
	}
	nir := len(allWords) / 2
	if nir > 65536 {
		return nil, stats, fmt.Errorf("RIR8 rvm limit: %d instructions exceeds 65536", nir)
	}
	entryPC := funcEntry[m.Entry]
	if entryPC > 65535 {
		return nil, stats, fmt.Errorf("RIR8 entry PC %d exceeds u16 function table", entryPC)
	}
	// Header
	hdr := make([]byte, 32)
	copy(hdr[0:4], "RIR8")
	binary.LittleEndian.PutUint32(hdr[4:], uint32(nir))
	if lay != nil {
		binary.LittleEndian.PutUint32(hdr[8:], uint32(lay.bssSize)) // v2: BSS bytes
		binary.LittleEndian.PutUint32(hdr[20:], 0)                  // v2: no separate string pool
		binary.LittleEndian.PutUint32(hdr[24:], uint32(len(lay.data)))
		hdr[28] = 2
	} else {
		binary.LittleEndian.PutUint32(hdr[8:], uint32(m.GSize))
		binary.LittleEndian.PutUint32(hdr[20:], 0) // strsize
		binary.LittleEndian.PutUint32(hdr[24:], 0) // dsize
		hdr[28] = 1                                // RIR8_VERSION
	}
	binary.LittleEndian.PutUint32(hdr[12:], uint32(entryPC))
	binary.LittleEndian.PutUint32(hdr[16:], uint32(len(m.Funcs)))
	out = append(out, hdr...)
	for _, w := range allWords {
		var b [4]byte
		binary.LittleEndian.PutUint32(b[:], w)
		out = append(out, b[:]...)
	}
	for _, pc := range funcEntry {
		if pc > 65535 {
			return nil, stats, fmt.Errorf("function entry PC %d exceeds u16", pc)
		}
		var b [2]byte
		binary.LittleEndian.PutUint16(b[:], uint16(pc))
		out = append(out, b[:]...)
	}
	if lay != nil && len(lay.data) > 0 {
		out = append(out, lay.data...)
	}
	stats.ImageBytes = len(out)
	stats.IRCount = nir
	stats.FuncCount = len(m.Funcs)
	stats.Globals = m.GSize
	return out, stats, nil
}

type rirFuncResult struct {
	code      []rirInstr
	blockPC   map[int]int
	pending   []rirBranchPatch
	spills    int
	nodeCount int
}

func genRIR8Func(m *Module, fn *Func, data *rirDataLayout) (*rirFuncResult, error) {
	g := &rirFuncGen{fn: fn, m: m, blockPC: map[int]int{}, data: data}
	// Reserve RIR 13..15 as scratch. Parameters are precolored to RIR 0..n-1
	// and those colors are reserved for the whole function.
	palette := make([]int, 0, 13)
	for r := 0; r <= 12; r++ {
		palette = append(palette, r)
	}
	fixed := map[int]int{}
	for i, p := range fn.Params {
		if i >= 13 {
			return nil, fmt.Errorf("too many parameters for RIR8 register precoloring")
		}
		fixed[p] = i
	}
	g.alloc = allocRegisters(fn, RegAllocConfig{
		Palette: palette, Fixed: fixed, ReserveFixed: true, CoalesceMoves: true,
	})
	if g.alloc.NumSpills > 32 {
		return nil, fmt.Errorf("RIR8 rvm limit: %d spill slots exceeds 32", g.alloc.NumSpills)
	}
	pruneNoopMoves(fn, g.alloc)
	simplifyCFGPostSSA(fn)
	g.useCount = map[int]int{}
	for _, blk := range fn.Blocks {
		for i := range blk.Instrs {
			blk.Instrs[i].eachUseRO(func(op Operand) {
				if op.Kind == OpndReg {
					g.useCount[op.Reg]++
				}
			})
		}
	}

	// Lay out stack objects in the frame using their natural alignment.
	frameSize := 0
	if data != nil && len(fn.Objects) > 0 {
		g.objOff = make([]int, len(fn.Objects))
		off := 0
		for i, obj := range fn.Objects {
			al := obj.Align
			if al < 1 {
				al = 1
			}
			sz := obj.Size
			if sz < 1 {
				sz = 1
			}
			off = alignUp(off, al)
			g.objOff[i] = off
			off += sz
		}
		frameSize = alignUp(off, 16)
		if frameSize > 1<<30 {
			return nil, fmt.Errorf("stack frame too large (%d bytes)", frameSize)
		}
	}
	if frameSize > 0 {
		g.add(R_ENTER, int64(frameSize), 0, 0, 0)
	}
	layout := layoutBlocks(fn)
	for bi, blk := range layout {
		g.blockPC[blk.ID] = len(g.code)
		nextBlk := -1
		if bi+1 < len(layout) {
			nextBlk = layout[bi+1].ID
		}
		if err := g.genBlock(blk, nextBlk); err != nil {
			return nil, err
		}
	}
	return &rirFuncResult{code: g.code, blockPC: g.blockPC, pending: g.pending, spills: g.alloc.NumSpills, nodeCount: len(g.code)}, nil
}

func (g *rirFuncGen) add(op int, a, b, c, d int64) int {
	g.code = append(g.code, rirInstr{op: op, a: a, b: b, c: c, d: d})
	return len(g.code) - 1
}

func (g *rirFuncGen) addBranch(op int, a, b, c, d int64, field byte, target int) int {
	idx := len(g.code)
	g.code = append(g.code, rirInstr{op: op, a: a, b: b, c: c, d: d, pendingField: field, pendingTargetBlock: target})
	g.pending = append(g.pending, rirBranchPatch{pc: idx, field: field, block: target})
	return idx
}

func (g *rirFuncGen) slotOf(v int) (int, bool) {
	s, ok := g.alloc.SpillSlot[v]
	return s, ok
}

func (g *rirFuncGen) colorOf(v int) (int, bool) {
	c, ok := g.alloc.Color[v]
	return c, ok
}

// loadReg materializes an operand into a physical RIR register, using scratch
// for immediates and spilled values. For registers already in a physical RIR
// register the assigned color is returned directly.
func (g *rirFuncGen) loadReg(op Operand, scratch int) (int, error) {
	if op.Kind == OpndImm {
		g.add(R_CONST, int64(op.Imm), 0, 0, int64(scratch))
		return scratch, nil
	}
	if c, ok := g.colorOf(op.Reg); ok {
		return c, nil
	}
	if s, ok := g.slotOf(op.Reg); ok {
		g.add(R_LOADL, int64(s), 0, 0, int64(scratch))
		return scratch, nil
	}
	return 0, fmt.Errorf("unallocated vreg %d", op.Reg)
}

func (g *rirFuncGen) storeResult(dst int, reg int) error {
	if c, ok := g.colorOf(dst); ok {
		if c != reg {
			g.add(R_MOV, int64(reg), 0, 0, int64(c))
		}
		return nil
	}
	if s, ok := g.slotOf(dst); ok {
		g.add(R_STOREL, int64(reg), int64(s), 0, 0)
		return nil
	}
	return fmt.Errorf("unallocated destination vreg %d", dst)
}

// emitBranchCond emits a layout-aware branch choosing between trueBlk (when
// cond != 0) and falseBlk (when cond == 0).
func (g *rirFuncGen) emitBranchCond(condReg int, trueBlk, falseBlk, nextBlk int) {
	if trueBlk == falseBlk {
		if trueBlk != nextBlk {
			g.addBranch(R_JMP, 0, 0, 0, 0, 'a', trueBlk)
		}
		return
	}
	if trueBlk == nextBlk {
		// fall through on true, branch to false on zero
		g.addBranch(R_JZ, int64(condReg), 0, 0, 0, 'b', falseBlk)
		return
	}
	if falseBlk == nextBlk {
		g.addBranch(R_JNE_I, int64(condReg), 0, 0, 0, 'c', trueBlk)
		return
	}
	g.addBranch(R_JZ, int64(condReg), 0, 0, 0, 'b', falseBlk)
	g.addBranch(R_JMP, 0, 0, 0, 0, 'a', trueBlk)
}

func rirCmpValueOp(cond CmpCond, unsigned bool) int {
	if !unsigned {
		switch cond {
		case CmpEq:
			return R_EQ
		case CmpNe:
			return R_NE
		case CmpLt:
			return R_LT
		case CmpLe:
			return R_LE
		case CmpGt:
			return R_GT
		case CmpGe:
			return R_GE
		}
	}
	switch cond {
	case CmpEq:
		return R_EQ
	case CmpNe:
		return R_NE
	case CmpLt:
		return R_LTU
	case CmpLe:
		return R_LEU
	case CmpGt:
		return R_GTU
	case CmpGe:
		return R_GEU
	}
	return R_EQ
}

// rirBranchOp returns the direct signed RIR8 branch opcode and normalized
// operands for a comparison. It returns ok=false for unsigned ordering
// comparisons which RIR8+ only exposes as value-producing ops.
func rirBranchOp(cond CmpCond, unsigned bool) (op int, ok bool) {
	if cond == CmpEq || cond == CmpNe {
		if cond == CmpEq {
			return R_JEQ, true
		}
		return R_JNE, true
	}
	if unsigned {
		return 0, false
	}
	switch cond {
	case CmpLt:
		return R_JLT, true
	case CmpLe:
		return R_JLE, true
	case CmpGt:
		return R_JGT, true
	case CmpGe:
		return R_JGE, true
	}
	return 0, false
}

func rirBranchImmOp(op int) int {
	switch op {
	case R_JEQ:
		return R_JEQ_I
	case R_JNE:
		return R_JNE_I
	case R_JLT:
		return R_JLT_I
	case R_JLE:
		return R_JLE_I
	case R_JGT:
		return R_JGT_I
	case R_JGE:
		return R_JGE_I
	}
	return -1
}

// emitDirectCond emits a single RIR8 conditional branch taken when cond holds.
// Both operands must be non-constant on the left (immediates are allowed on
// the right, where RIR8 has Jcc_I forms).
func (g *rirFuncGen) emitDirectCond(cond CmpCond, unsigned bool, x, y Operand, target int) error {
	base, ok := rirBranchOp(cond, unsigned)
	if !ok {
		return fmt.Errorf("internal: comparison has no direct branch form")
	}
	rx, err := g.loadReg(x, rirScratchA)
	if err != nil {
		return err
	}
	if y.Kind == OpndImm {
		opImm := rirBranchImmOp(base)
		if opImm < 0 {
			return fmt.Errorf("internal: no immediate branch form for condition")
		}
		g.addBranch(opImm, int64(rx), int64(y.Imm), 0, 0, 'c', target)
		return nil
	}
	ry, err := g.loadReg(y, rirScratchB)
	if err != nil {
		return err
	}
	g.addBranch(base, int64(rx), int64(ry), 0, 0, 'c', target)
	return nil
}

// emitFusedBranch emits a branch for OpCmp+OpBrCond without materializing the
// boolean result. cond is the compare condition; targets are the BrCond's.
func (g *rirFuncGen) emitFusedBranch(cond CmpCond, unsigned bool, x, y Operand, trueBlk, falseBlk, nextBlk int) error {
	if x.Kind == OpndImm && y.Kind == OpndImm {
		val := foldCmpIR(cond, x.Imm, y.Imm, unsigned)
		dst := falseBlk
		if val {
			dst = trueBlk
		}
		if dst != nextBlk {
			g.addBranch(R_JMP, 0, 0, 0, 0, 'a', dst)
		}
		return nil
	}
	_, direct := rirBranchOp(cond, unsigned)
	if !direct {
		// Unsigned ordering: evaluate the compare into scratch C and branch on
		// its zero/non-zero result.
		rx, err := g.loadReg(x, rirScratchA)
		if err != nil {
			return err
		}
		ry, err := g.loadReg(y, rirScratchB)
		if err != nil {
			return err
		}
		g.add(rirCmpValueOp(cond, true), int64(rx), int64(ry), 0, int64(rirScratchC))
		tmp := rirScratchC
		if trueBlk == falseBlk {
			if trueBlk != nextBlk {
				g.addBranch(R_JMP, 0, 0, 0, 0, 'a', trueBlk)
			}
			return nil
		}
		if trueBlk == nextBlk {
			g.addBranch(R_JZ, int64(tmp), 0, 0, 0, 'b', falseBlk)
			return nil
		}
		if falseBlk == nextBlk {
			g.addBranch(R_JNE_I, int64(tmp), 0, 0, 0, 'c', trueBlk)
			return nil
		}
		g.addBranch(R_JZ, int64(tmp), 0, 0, 0, 'b', falseBlk)
		g.addBranch(R_JMP, 0, 0, 0, 0, 'a', trueBlk)
		return nil
	}
	// Put an immediate on the right by swapping and flipping the condition.
	if x.Kind == OpndImm && y.Kind != OpndImm {
		x, y = y, x
		cond = flipCmp(cond)
	}
	if trueBlk == falseBlk {
		if trueBlk != nextBlk {
			g.addBranch(R_JMP, 0, 0, 0, 0, 'a', trueBlk)
		}
		return nil
	}
	if trueBlk == nextBlk {
		// Fall through when cond is true; branch to false on !cond.
		return g.emitDirectCond(negateCmp(cond), unsigned, x, y, falseBlk)
	}
	if falseBlk == nextBlk {
		return g.emitDirectCond(cond, unsigned, x, y, trueBlk)
	}
	if err := g.emitDirectCond(cond, unsigned, x, y, trueBlk); err != nil {
		return err
	}
	g.addBranch(R_JMP, 0, 0, 0, 0, 'a', falseBlk)
	return nil
}

func (g *rirFuncGen) genBlock(blk *Block, nextBlk int) error {
	instrs := blk.Instrs
	for i := 0; i < len(instrs); i++ {
		in := &instrs[i]
		// Peephole: fold single-use Cmp directly preceding BrCond.
		if in.Op == OpCmp && i+1 < len(instrs) {
			nxt := &instrs[i+1]
			if nxt.Op == OpBrCond && nxt.X.Kind == OpndReg && nxt.X.Reg == in.Dst && g.useCount[in.Dst] == 1 {
				if err := g.emitFusedBranch(in.Cond, in.Unsigned, in.X, in.Y, nxt.Then, nxt.Else, nextBlk); err != nil {
					return err
				}
				i++
				continue
			}
		}
		if err := g.genInstr(in, blk, nextBlk); err != nil {
			return fmt.Errorf("line %d: %w", in.Line, err)
		}
	}
	return nil
}

func (g *rirFuncGen) genInstr(in *Instr, blk *Block, nextBlk int) error {
	switch in.Op {
	case OpMov:
		if in.X.Kind == OpndImm {
			if c, ok := g.colorOf(in.Dst); ok {
				g.add(R_CONST, int64(in.X.Imm), 0, 0, int64(c))
			} else if s, ok := g.slotOf(in.Dst); ok {
				g.add(R_CONST, int64(in.X.Imm), 0, 0, int64(rirScratchC))
				g.add(R_STOREL, int64(rirScratchC), int64(s), 0, 0)
			}
			return nil
		}
		if in.X.Reg == in.Dst {
			return nil
		}
		dc, dok := g.colorOf(in.Dst)
		ds, sok := g.slotOf(in.Dst)
		sc, cok := g.colorOf(in.X.Reg)
		ss, rok := g.slotOf(in.X.Reg)
		switch {
		case dok && cok:
			if dc != sc {
				g.add(R_MOV, int64(sc), 0, 0, int64(dc))
			}
		case dok && rok:
			g.add(R_LOADL, int64(ss), 0, 0, int64(dc))
		case sok && cok:
			g.add(R_STOREL, int64(sc), int64(ds), 0, 0)
		case sok && rok:
			g.add(R_LOADL, int64(ss), 0, 0, int64(rirScratchA))
			g.add(R_STOREL, int64(rirScratchA), int64(ds), 0, 0)
		default:
			return fmt.Errorf("bad move operands")
		}
		return nil
	case OpAdd, OpSub, OpMul:
		if in.Y.Kind == OpndImm && in.X.Kind == OpndReg {
			rx, err := g.loadReg(in.X, rirScratchA)
			if err != nil {
				return err
			}
			immOp := R_ADDI
			if in.Op == OpSub {
				immOp = R_SUBI
			} else if in.Op == OpMul {
				immOp = R_MULI
			}
			return g.emitDstOp(immOp, int64(rx), int64(in.Y.Imm), 0, in.Dst)
		}
	case OpShl, OpShr, OpAshr:
		if in.Y.Kind == OpndImm && in.X.Kind == OpndReg {
			rx, err := g.loadReg(in.X, rirScratchA)
			if err != nil {
				return err
			}
			var op int
			if in.Op == OpShl {
				op = R_SHLI
			} else if in.Op == OpShr {
				op = R_LSRI
			} else {
				op = R_SHRI
			}
			return g.emitDstOp(op, int64(rx), int64(u32(in.Y.Imm)&31), 0, in.Dst)
		}
	}
	switch in.Op {
	case OpAdd, OpSub, OpMul, OpDiv, OpMod, OpAnd, OpOr, OpXor, OpShl, OpShr, OpAshr:
		rx, err := g.loadReg(in.X, rirScratchA)
		if err != nil {
			return err
		}
		ry, err := g.loadReg(in.Y, rirScratchB)
		if err != nil {
			return err
		}
		var op int
		switch in.Op {
		case OpAdd:
			op = R_ADD
		case OpSub:
			op = R_SUB
		case OpMul:
			op = R_MUL
		case OpDiv:
			if in.Unsigned {
				op = R_DIVU
			} else {
				op = R_DIV
			}
		case OpMod:
			if in.Unsigned {
				op = R_MODU
			} else {
				op = R_MOD
			}
		case OpAnd:
			op = R_AND
		case OpOr:
			op = R_OR
		case OpXor:
			op = R_XOR
		case OpShl:
			op = R_SHL
		case OpShr:
			op = R_SHRU
		case OpAshr:
			op = R_SHR
		}
		return g.emitDstOp(op, int64(rx), int64(ry), 0, in.Dst)
	case OpCmp:
		rx, err := g.loadReg(in.X, rirScratchA)
		if err != nil {
			return err
		}
		ry, err := g.loadReg(in.Y, rirScratchB)
		if err != nil {
			return err
		}
		op := rirCmpValueOp(in.Cond, in.Unsigned)
		return g.emitDstOp(op, int64(rx), int64(ry), 0, in.Dst)
	case OpLoadGlobal:
		return g.emitDstOp(R_LOADG, int64(in.Word), 0, 0, in.Dst)
	case OpStoreGlobal:
		rx, err := g.loadReg(in.X, rirScratchA)
		if err != nil {
			return err
		}
		g.add(R_STOREG, int64(in.Word), int64(rx), 0, 0)
		return nil
	case OpArrayLoad:
		rx, err := g.loadReg(in.X, rirScratchA)
		if err != nil {
			return err
		}
		return g.emitDstOp(R_LOADA, int64(in.Word), int64(rx), int64(in.Len), in.Dst)
	case OpArrayStore:
		rx, err := g.loadReg(in.X, rirScratchA)
		if err != nil {
			return err
		}
		ry, err := g.loadReg(in.Y, rirScratchB)
		if err != nil {
			return err
		}
		g.add(R_STOREA, int64(in.Word), int64(rx), int64(ry), int64(in.Len))
		return nil
	case OpCall:
		fid, ok := g.m.FuncIndex[in.FuncName]
		if !ok {
			return fmt.Errorf("call to unknown function %q", in.FuncName)
		}
		for i, a := range in.Args {
			r, err := g.loadReg(a, rirScratchA)
			if err != nil {
				return err
			}
			g.add(R_ARG, int64(i), int64(r), 0, 0)
		}
		dstReg := rirScratchC
		if in.Dst >= 0 {
			if c, ok := g.colorOf(in.Dst); ok {
				dstReg = c
			}
		}
		g.add(R_CALL, int64(fid), int64(dstReg), int64(len(in.Args)), 0)
		if in.Dst >= 0 {
			if _, ok := g.colorOf(in.Dst); !ok {
				return g.storeResult(in.Dst, dstReg)
			}
		}
		return nil
	case OpTailCall:
		fid, ok := g.m.FuncIndex[in.FuncName]
		if !ok {
			return fmt.Errorf("tail call to unknown function %q", in.FuncName)
		}
		for i, a := range in.Args {
			r, err := g.loadReg(a, rirScratchA)
			if err != nil {
				return err
			}
			g.add(R_ARG, int64(i), int64(r), 0, 0)
		}
		// RIR8 has no tail-call opcode; call into scratch C and immediately
		// return it from this frame.
		g.add(R_CALL, int64(fid), int64(rirScratchC), int64(len(in.Args)), 0)
		g.add(R_RET, int64(rirScratchC), 0, 0, 0)
		return nil
	case OpRet:
		reg := 0
		if in.HasVal {
			r, err := g.loadReg(in.X, rirScratchA)
			if err != nil {
				return err
			}
			reg = r
		}
		g.add(R_RET, int64(reg), 0, 0, 0)
		return nil
	case OpJmp:
		if in.Then != nextBlk {
			g.addBranch(R_JMP, 0, 0, 0, 0, 'a', in.Then)
		}
		return nil
	case OpBrCond:
		if in.X.Kind == OpndImm {
			dst := in.Else
			if in.X.Imm != 0 {
				dst = in.Then
			}
			if dst != nextBlk {
				g.addBranch(R_JMP, 0, 0, 0, 0, 'a', dst)
			}
			return nil
		}
		rc, err := g.loadReg(in.X, rirScratchA)
		if err != nil {
			return err
		}
		g.emitBranchCond(rc, in.Then, in.Else, nextBlk)
		return nil
	case OpAddrGlobal:
		if g.data == nil {
			return fmt.Errorf("OpAddrGlobal requires the RIR8 v2 memory model")
		}
		off, ok := g.data.symOff[in.SymName]
		if !ok {
			return fmt.Errorf("unknown global symbol %q", in.SymName)
		}
		return g.emitConstDst(int32(off), in.Dst)
	case OpAddrFunc:
		if g.data == nil {
			return fmt.Errorf("OpAddrFunc requires the RIR8 v2 memory model")
		}
		fid, ok := g.m.FuncIndex[in.SymName]
		if !ok {
			return fmt.Errorf("unknown function symbol %q", in.SymName)
		}
		// One-based function ids reserve 0 for a null function pointer.
		return g.emitConstDst(int32(fid+1), in.Dst)
	case OpCallIndirect:
		if g.data == nil {
			return fmt.Errorf("OpCallIndirect requires the RIR8 v2 memory model")
		}
		for i, a := range in.Args {
			r, err := g.loadReg(a, rirScratchA)
			if err != nil {
				return err
			}
			g.add(R_ARG, int64(i), int64(r), 0, 0)
		}
		target, err := g.loadReg(in.X, rirScratchA)
		if err != nil {
			return err
		}
		dstReg := rirScratchC
		if in.Dst >= 0 {
			if c, ok := g.colorOf(in.Dst); ok {
				dstReg = c
			}
		}
		g.add(R_CALLR, int64(target), int64(dstReg), int64(len(in.Args)), 0)
		if in.Dst >= 0 {
			if _, ok := g.colorOf(in.Dst); !ok {
				return g.storeResult(in.Dst, dstReg)
			}
		}
		return nil
	case OpAddrLocal:
		if g.data == nil {
			return fmt.Errorf("OpAddrLocal requires the RIR8 v2 memory model")
		}
		if in.Var < 0 || in.Var >= len(g.objOff) {
			return fmt.Errorf("OpAddrLocal: unknown stack object %d", in.Var)
		}
		off := int64(g.objOff[in.Var])
		if c, ok := g.colorOf(in.Dst); ok {
			g.add(R_LOCAL, off, 0, 0, int64(c))
			return nil
		}
		if s, ok := g.slotOf(in.Dst); ok {
			g.add(R_LOCAL, off, 0, 0, int64(rirScratchC))
			g.add(R_STOREL, int64(rirScratchC), int64(s), 0, 0)
			return nil
		}
		return fmt.Errorf("unallocated destination vreg %d", in.Dst)
	case OpLoad:
		if g.data == nil {
			return fmt.Errorf("OpLoad requires the RIR8 v2 memory model")
		}
		op := R_LD32
		switch in.Width {
		case 0, 4:
			op = R_LD32
		case 1:
			if in.Unsigned {
				op = R_LD8U
			} else {
				op = R_LD8
			}
		case 2:
			if in.Unsigned {
				op = R_LD16U
			} else {
				op = R_LD16
			}
		default:
			return fmt.Errorf("unsupported load width %d", in.Width)
		}
		rx, err := g.loadReg(in.X, rirScratchA)
		if err != nil {
			return err
		}
		if c, ok := g.colorOf(in.Dst); ok {
			g.add(op, int64(rx), int64(in.Offset), 0, int64(c))
			return nil
		}
		if s, ok := g.slotOf(in.Dst); ok {
			g.add(op, int64(rx), int64(in.Offset), 0, int64(rirScratchC))
			g.add(R_STOREL, int64(rirScratchC), int64(s), 0, 0)
			return nil
		}
		return fmt.Errorf("unallocated destination vreg %d", in.Dst)
	case OpStore:
		if g.data == nil {
			return fmt.Errorf("OpStore requires the RIR8 v2 memory model")
		}
		op := R_ST32
		switch in.Width {
		case 0, 4:
			op = R_ST32
		case 1:
			op = R_ST8
		case 2:
			op = R_ST16
		default:
			return fmt.Errorf("unsupported store width %d", in.Width)
		}
		rx, err := g.loadReg(in.X, rirScratchA)
		if err != nil {
			return err
		}
		ry, err := g.loadReg(in.Y, rirScratchB)
		if err != nil {
			return err
		}
		g.add(op, int64(rx), int64(in.Offset), int64(ry), 0)
		return nil
	case OpMemcpy:
		if g.data == nil {
			return fmt.Errorf("OpMemcpy requires the RIR8 v2 memory model")
		}
		dst, err := g.loadReg(in.X, rirScratchA)
		if err != nil {
			return err
		}
		src, err := g.loadReg(in.Y, rirScratchB)
		if err != nil {
			return err
		}
		g.add(R_MEMCPY, int64(dst), int64(src), int64(in.Len), 0)
		return nil
	case OpMemset:
		if g.data == nil {
			return fmt.Errorf("OpMemset requires the RIR8 v2 memory model")
		}
		dst, err := g.loadReg(in.X, rirScratchA)
		if err != nil {
			return err
		}
		if in.Y.Kind == OpndImm && in.Y.Imm == 0 {
			g.add(R_MEMSET0, int64(dst), int64(in.Len), 0, 0)
			return nil
		}
		fill, err := g.loadReg(in.Y, rirScratchB)
		if err != nil {
			return err
		}
		g.add(R_MEMSET, int64(dst), int64(fill), int64(in.Len), 0)
		return nil
	case OpFMul, OpFDiv:
		rx, err := g.loadReg(in.X, rirScratchA)
		if err != nil {
			return err
		}
		ry, err := g.loadReg(in.Y, rirScratchB)
		if err != nil {
			return err
		}
		op := R_FMUL
		if in.Op == OpFDiv {
			op = R_FDIV
		}
		return g.emitDstOp(op, int64(rx), int64(ry), 0, in.Dst)
	case OpPrintInt:
		rx, err := g.loadReg(in.X, rirScratchA)
		if err != nil {
			return err
		}
		if in.Aux != 0 {
			g.add(R_PRINT, int64(rx), 0, 0, 0)
		} else {
			g.add(R_PRINTV, int64(rx), 0, 0, 0)
		}
		return nil
	case OpPrintFix:
		rx, err := g.loadReg(in.X, rirScratchA)
		if err != nil {
			return err
		}
		if in.Aux >= 0 {
			g.add(R_PRINTFIXN, int64(rx), int64(in.Aux), 0, 0)
		} else if in.Aux == -1 {
			g.add(R_PRINTFIX, int64(rx), 0, 0, 0)
		} else {
			g.add(R_PRINTFIXV, int64(rx), 0, 0, 0)
		}
		return nil
	case OpPrintStr:
		rx, err := g.loadReg(in.X, rirScratchA)
		if err != nil {
			return err
		}
		g.add(R_PRINTSTR, int64(rx), 0, 0, 0)
		return nil
	case OpStrLen, OpAtoi:
		rx, err := g.loadReg(in.X, rirScratchA)
		if err != nil {
			return err
		}
		op := R_STRLEN
		if in.Op == OpAtoi {
			op = R_ATOI
		}
		return g.emitDstOp(op, int64(rx), 0, 0, in.Dst)
	case OpStrCmp:
		rx, err := g.loadReg(in.X, rirScratchA)
		if err != nil {
			return err
		}
		ry, err := g.loadReg(in.Y, rirScratchB)
		if err != nil {
			return err
		}
		return g.emitDstOp(R_STRCMP, int64(rx), int64(ry), 0, in.Dst)
	case OpStrCpy, OpStrCat:
		if len(in.Args) != 3 {
			return fmt.Errorf("string copy/cat expects 3 arguments")
		}
		r0, err := g.loadReg(in.Args[0], rirScratchA)
		if err != nil {
			return err
		}
		r1, err := g.loadReg(in.Args[1], rirScratchB)
		if err != nil {
			return err
		}
		r2, err := g.loadReg(in.Args[2], rirScratchC)
		if err != nil {
			return err
		}
		op := R_STRCPY
		if in.Op == OpStrCat {
			op = R_STRCAT
		}
		if in.Dst < 0 {
			g.add(op, int64(r0), int64(r1), int64(r2), int64(rirScratchC))
			return nil
		}
		return g.emitDstOp(op, int64(r0), int64(r1), int64(r2), in.Dst)
	case OpNative:
		desc, ok := cscNativeByID[in.Aux]
		if !ok {
			return fmt.Errorf("unknown native id %d", in.Aux)
		}
		if len(in.Args) != desc.nargs {
			return fmt.Errorf("native %s expects %d arguments", desc.name, desc.nargs)
		}
		argRegs := [3]int64{-1, -1, -1}
		argScratch := [3]int{rirScratchA, rirScratchB, rirScratchC}
		for i, a := range in.Args {
			r, err := g.loadReg(a, argScratch[i])
			if err != nil {
				return err
			}
			argRegs[i] = int64(r)
		}
		if desc.id >= NAT_OPEN {
			for i := 0; i < desc.nargs; i++ {
				g.add(R_ARG, int64(i), argRegs[i], 0, 0)
			}
			dstReg := int64(-1)
			if desc.hasret {
				if in.Dst >= 0 {
					if c, ok := g.colorOf(in.Dst); ok {
						dstReg = int64(c)
					} else {
						dstReg = int64(rirScratchC)
					}
				} else {
					dstReg = int64(rirScratchC)
				}
			}
			g.add(R_NATIVEC, int64(desc.id), dstReg, 0, 0)
			if desc.hasret && in.Dst >= 0 {
				if s, ok := g.slotOf(in.Dst); ok {
					g.add(R_STOREL, int64(rirScratchC), int64(s), 0, 0)
				}
			}
			return nil
		}
		if desc.hasret {
			dstReg := int64(rirScratchC)
			if in.Dst >= 0 {
				if c, ok := g.colorOf(in.Dst); ok {
					dstReg = int64(c)
				}
			}
			g.add(R_NATIVER, int64(desc.id), argRegs[0], argRegs[1], dstReg)
			if in.Dst >= 0 {
				if s, ok := g.slotOf(in.Dst); ok {
					g.add(R_STOREL, int64(dstReg), int64(s), 0, 0)
				}
			}
			return nil
		}
		g.add(R_NATIVE, int64(desc.id), argRegs[0], argRegs[1], argRegs[2])
		return nil
	case OpVarGet, OpVarSet, OpPhi:
		return fmt.Errorf("internal: frontend pseudo-op %s survived into backend", rirNames[0])
	}
	return fmt.Errorf("unsupported RIR8 instruction %d", in.Op)
}

// emitConstDst emits a 32-bit constant into dst, handling spilled vregs.
func (g *rirFuncGen) emitConstDst(v int32, dst int) error {
	if c, ok := g.colorOf(dst); ok {
		g.add(R_CONST, int64(v), 0, 0, int64(c))
		return nil
	}
	if s, ok := g.slotOf(dst); ok {
		g.add(R_CONST, int64(v), 0, 0, int64(rirScratchC))
		g.add(R_STOREL, int64(rirScratchC), int64(s), 0, 0)
		return nil
	}
	return fmt.Errorf("unallocated destination vreg %d", dst)
}

// emitDstOp emits an instruction whose destination is operand d (for the
// common RIR8 op shape r[d] = op(a, b, c)), handling a spilled destination via
// scratch C.
func (g *rirFuncGen) emitDstOp(op int, a, b, c int64, dst int) error {
	if d, ok := g.colorOf(dst); ok {
		g.add(op, a, b, c, int64(d))
		return nil
	}
	if s, ok := g.slotOf(dst); ok {
		if op == R_LOADG {
			g.add(op, a, b, c, int64(rirScratchC))
		} else {
			g.add(op, a, b, c, int64(rirScratchC))
		}
		g.add(R_STOREL, int64(rirScratchC), int64(s), 0, 0)
		return nil
	}
	return fmt.Errorf("unallocated destination vreg %d", dst)
}

// DisassembleRIR8 is a small helper used by tests and the -dump-rir8 flag.
func DisassembleRIR8(img []byte) (string, error) {
	if len(img) < 32 || string(img[:4]) != "RIR8" {
		return "", fmt.Errorf("not an RIR8 image")
	}
	nir := int(binary.LittleEndian.Uint32(img[4:]))
	nfunc := int(binary.LittleEndian.Uint32(img[16:]))
	if len(img) < 32+nir*8+nfunc*2 {
		return "", fmt.Errorf("truncated RIR8 image")
	}
	out := ""
	for pc := 0; pc < nir; pc++ {
		w0 := binary.LittleEndian.Uint32(img[32+pc*8:])
		w1 := binary.LittleEndian.Uint32(img[36+pc*8:])
		op, a, b, c, d := decodeRIR8(w0, w1)
		name := "?"
		if op >= 0 && op < len(rirNames) {
			name = rirNames[op]
		}
		out += fmt.Sprintf("%5d: %-8s a=%d b=%d c=%d d=%d\n", pc, name, a, b, c, d)
	}
	return out, nil
}

func decodeRIR8(w0, w1 uint32) (int, int, int, int, int) {
	raw := int(w0 & 0xff)
	op := raw & 0x7f
	if raw&0x80 == 0 {
		sx := func(v uint32) int {
			v &= 0xfff
			if v&0x800 != 0 {
				return int(int32(v | 0xfffff000))
			}
			return int(v)
		}
		a := sx(w0 >> 8)
		b := sx(w0 >> 20)
		c := sx(w1)
		d := sx(w1 >> 12)
		return op, a, b, c, d
	}
	wl := rirWide(op)
	var vals [4]int
	pos := 8
	bits := uint64(w0) | uint64(w1)<<32
	for i := 0; i < 4; i++ {
		w := wl.widths[i]
		if w == 0 {
			continue
		}
		var mask uint64 = (uint64(1) << uint(w)) - 1
		v := (bits >> uint(pos)) & mask
		if (wl.sign>>uint(i))&1 != 0 && w < 32 && (v&(uint64(1)<<uint(w-1))) != 0 {
			v |= ^mask
		}
		if w == 32 && (wl.sign&(1<<uint(i))) != 0 || w == 32 {
			vals[i] = int(int32(uint32(v)))
		} else {
			vals[i] = int(int64(v))
		}
		pos += w
	}
	return op, vals[0], vals[1], vals[2], vals[3]
}
