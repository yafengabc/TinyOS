package native32

// rv32.go emits RV32IM assembly (GNU syntax, assembler = clang/llvm-mc) from
// the parsed IR. It is deliberately a stack machine: every SSA value gets a
// frame slot, expressions are computed through q0/q1, and no register
// allocation is attempted. That is slow but easy to verify, and it is the
// first milestone before an internal assembler/linker exists.

import (
	"fmt"
	"os"
	"sort"
	"strings"
)

// leafRegPool is the caller-saved register set a leaf function may keep its
// variables in.  t4/t5 are deliberately absent: the constant-hoisting and
// multiply-by-constant passes pick their scratch from t0-t6 whenever the
// register is not mentioned in the window they are looking at, which would
// clobber a function-wide variable.
var leafRegPool = func() []string {
	if v := os.Getenv("TOSCC_LEAFP"); v != "" {
		if v == "none" {
			return nil
		}
		var out []string
		for _, r := range strings.Split(v, ",") {
			out = append(out, r)
		}
		return out
	}
	return []string{"a2", "a3", "a6", "a7"}
}()

type rv32 struct {
	m        *Module
	b        strings.Builder
	fn       *Func
	frame    int
	outBytes int
	slots    map[string]int
	slotTy   map[string]*Type
	allocas  map[string]int
	direct   map[string]bool
	regVar   map[string]string
	paramReg map[string]string
	sRegs    []string
	sRegOff  map[string]int
	regAlias map[string]string
	aliasVar map[string]string
	alloc    map[string]string
	paramTgt map[string]string
	skipInst map[*Inst]bool
	cross    map[string]bool
	lastUse  map[string]int
	instIdx  int
	phiTmp   map[string]int
	// poolLo/poolHi bound the per-block temporary pool.  A store into that
	// range is dead at the block boundary, so it is tagged for the peephole,
	// which may then delete it when the block has no later load of the slot.
	poolLo    int
	poolHi    int
	saveOff   int
	raOff     int
	sretOff   int
	leaf      bool
	epilogue  string
	nFixed    int
	cur       string
	curInsts  []*Inst
	loops     []loopCtx
	inLoop    map[string]bool
	divQ      map[*Inst]Value
	sizeLevel int
	symSlot   map[string]int
	symOrder  []string
}

type loopCtx struct{ brk, cont string }

const (
	// RV32 has twelve callee-saved integer registers (s0-s11), all of which
	// the trap frame / ABI preserves across calls and blocks.
	rv32RegVarCount  = 12
	rv32RegVarMinUse = 4
)

// EmitOptions selects optional RV32 back-end tradeoffs.
type EmitOptions struct {
	// SizeLevel is 0 for the default speed-oriented pipeline, 1 for -Os
	// (loop unrolling capped at 4x) and 2 for -Oz (no loop unrolling).
	SizeLevel int
}

func EmitRV32(m *Module) (string, error) {
	return EmitRV32Opt(m, EmitOptions{})
}

func EmitRV32Opt(m *Module, opt EmitOptions) (string, error) {
	foldNoopGEPs(m, true)
	if err := lowerOps(m); err != nil {
		return "", err
	}
	rv32TailCallModule(m)
	// The hottest allocas stay in s0-s11; forwarding must not take their
	// loads away.
	forwardDirectLoads(m, rv32RegVarCount, rv32RegVarMinUse)
	foldSextLoadsRV32(m)
	if opt.SizeLevel > 0 {
		foldGEPOffsets(m, -2048, 2047)
	}
	e := &rv32{m: m, divQ: rv32PairConstDivRem(m), sizeLevel: opt.SizeLevel}
	e.b.WriteString("\t.text\n")
	for _, g := range m.Globals {
		e.emitGlobal(g)
	}
	for _, f := range m.Funcs {
		if err := e.emitFunc(f); err != nil {
			return "", fmt.Errorf("%s: %w", f.Name, err)
		}
	}
	e.b.WriteString("\t.section .note.GNU-stack,\"\",@progbits\n")
	out := rv32RenameScratch(peepholeRV32Opt(e.b.String(), opt))
	out = rv32ZeroRegsAfterRename(out, opt.SizeLevel)
	return out, nil
}

func (e *rv32) line(f string, a ...interface{}) {
	fmt.Fprintf(&e.b, "\t"+f+"\n", a...)
}

func (e *rv32) label(l string) { fmt.Fprintf(&e.b, "%s:\n", l) }

func (e *rv32) emitGlobal(g *Global) {
	if g.Ty == nil {
		return
	}
	if g.Name == "_fltused" || strings.HasPrefix(g.Name, "__goc_") {
		return
	}
	size := g.Ty.Size()
	zero := g.Init.Kind == VZero
	sec := ".data." + sanitize(g.Name)
	if g.Name == "G_tos_stack_note" || g.Name == "G_tos_heap_note" {
		// TOS_STACK/TOS_HEAP carry a section attribute the front end does
		// not model. The kernel reads these two notes out of PT_NOTE before
		// sizing the task window, so put them where user.ld expects them.
		sec = ".note.tos"
		e.b.WriteString("\t.section " + sec + ",\"a\",@note\n")
	} else if zero {
		sec = ".bss." + sanitize(g.Name)
		e.b.WriteString("\t.section " + sec + ",\"aw\",@nobits\n")
	} else if g.Const {
		sec = ".rodata." + sanitize(g.Name)
		e.b.WriteString("\t.section " + sec + ",\"a\",@progbits\n")
	} else {
		e.b.WriteString("\t.section " + sec + ",\"aw\",@progbits\n")
	}
	local := g.Private ||
		strings.HasPrefix(g.Name, ".const.") ||
		strings.HasPrefix(g.Name, ".str.") ||
		strings.HasPrefix(g.Name, "G_st_") ||
		strings.HasPrefix(g.Name, ".L")
	if !local {
		e.b.WriteString("\t.globl " + g.Name + "\n")
	}
	al := g.Align
	if al < g.Ty.Align() {
		al = g.Ty.Align()
	}
	e.b.WriteString(fmt.Sprintf("\t.balign %d\n%s:\n", al, g.Name))
	if zero {
		e.b.WriteString(fmt.Sprintf("\t.zero %d\n", size))
		return
	}
	e.emitInit(g.Ty, g.Init)
	if n := size - g.Init.Size(g.Ty); n > 0 {
		e.b.WriteString(fmt.Sprintf("\t.zero %d\n", n))
	}
}

func (v Value) Size(t *Type) int {
	switch v.Kind {
	case VZero, VUndef, VNull:
		return t.Size()
	case VBytes:
		return len(v.B)
	case VInt, VBool:
		return t.Size()
	case VGlobal, VGlobalOff:
		return t.Size()
	case VAgg:
		n := 0
		switch t.Kind {
		case KArray:
			for _, el := range v.Elems {
				n += el.Size(t.Elem)
			}
			if n < t.Size() {
				n = t.Size()
			}
		case KStruct:
			for i, el := range v.Elems {
				if i < len(t.Fields) {
					n = align(n, t.Fields[i].Align()) + el.Size(t.Fields[i])
				}
			}
			if n < t.Size() {
				n = t.Size()
			}
		default:
			n = t.Size()
		}
		return n
	}
	return t.Size()
}

func (e *rv32) emitInit(t *Type, v Value) {
	if t == nil {
		return
	}
	switch v.Kind {
	case VZero, VUndef, VNull:
		e.b.WriteString(fmt.Sprintf("\t.zero %d\n", t.Size()))
	case VBytes:
		for _, c := range v.B {
			e.b.WriteString(fmt.Sprintf("\t.byte %d\n", c))
		}
	case VInt:
		u := v.U
		if t != nil && t.Kind == KFloat {
			u = uint64(float32FromDoubleHex(v.U))
		}
		switch t.Size() {
		case 1:
			e.b.WriteString(fmt.Sprintf("\t.byte %d\n", byte(u)))
		case 2:
			e.b.WriteString(fmt.Sprintf("\t.hword %d\n", uint16(u)))
		case 4:
			e.b.WriteString(fmt.Sprintf("\t.word %d\n", uint32(u)))
		case 8:
			e.b.WriteString(fmt.Sprintf("\t.word %d\n", uint32(u)))
			e.b.WriteString(fmt.Sprintf("\t.word %d\n", uint32(u>>32)))
		default:
			e.b.WriteString(fmt.Sprintf("\t.zero %d\n", t.Size()))
		}
	case VBool:
		e.b.WriteString(fmt.Sprintf("\t.byte %d\n", byte(v.U&1)))
	case VGlobal:
		e.b.WriteString(fmt.Sprintf("\t.word %s\n", v.Name))
	case VGlobalOff:
		if v.I == 0 {
			e.b.WriteString(fmt.Sprintf("\t.word %s\n", v.Name))
		} else if v.I > 0 {
			e.b.WriteString(fmt.Sprintf("\t.word %s+%d\n", v.Name, v.I))
		} else {
			e.b.WriteString(fmt.Sprintf("\t.word %s-%d\n", v.Name, -v.I))
		}
	case VAgg:
		e.emitAgg(t, v)
	default:
		e.b.WriteString(fmt.Sprintf("\t.zero %d\n", t.Size()))
	}
}

func (e *rv32) emitAgg(t *Type, v Value) {
	switch t.Kind {
	case KArray:
		for _, el := range v.Elems {
			e.emitInit(t.Elem, el)
		}
		if n := len(v.Elems); n < t.N {
			e.b.WriteString(fmt.Sprintf("\t.zero %d\n", (t.N-n)*t.Elem.Size()))
		}
	case KStruct:
		off := 0
		for i, f := range t.Fields {
			aligned := align(off, f.Align())
			if aligned > off {
				e.b.WriteString(fmt.Sprintf("\t.zero %d\n", aligned-off))
			}
			if i < len(v.Elems) {
				e.emitInit(f, v.Elems[i])
			} else {
				e.b.WriteString(fmt.Sprintf("\t.zero %d\n", f.Size()))
			}
			off = aligned + f.Size()
		}
		if n := t.Size() - off; n > 0 {
			e.b.WriteString(fmt.Sprintf("\t.zero %d\n", n))
		}
	default:
		e.emitInit(t, v)
	}
}

// ---- frame layout -------------------------------------------------------

func (e *rv32) emitFunc(f *Func) error {
	e.fn = f
	e.slots = map[string]int{}
	e.slotTy = map[string]*Type{}
	e.allocas = map[string]int{}
	e.phiTmp = map[string]int{}
	e.nFixed = len(f.Params)
	e.saveOff = 0
	e.loops = nil
	e.inLoop = rv32LoopLabels(f)
	e.outBytes = 0
	e.frame = 0
	e.sretOff = -1

	// Pass 1: collect outgoing stack-argument bytes.
	maxStack := 0
	for _, blk := range f.Blocks {
		for _, in := range blk.Insts {
			if in.Op == "call" {
				if n := callStackWords(in); n > maxStack {
					maxStack = n
				}
			}
		}
	}
	e.outBytes = align(maxStack*4, 8)
	leaf := true
	for _, blk := range f.Blocks {
		for _, in := range blk.Insts {
			if in.Op == "call" && !in.Tail {
				leaf = false
				break
			}
		}
	}
	e.leaf = leaf

	// Pass 2: assign slots.  Permanent values (parameters, values live
	// across blocks, wide values) keep dedicated slots; short-lived words
	// share a per-block pool.  Alloca pointers are rematerialised as
	// sp+offset unless a phi copies them.
	e.direct = findDirectAllocas(f)
	sRegPool := []string{"s0", "s1", "s2", "s3", "s4", "s5", "s6", "s7",
		"s8", "s9", "s10", "s11"}
	regs := sRegPool
	// A leaf function has nothing to preserve across a call, so its variables
	// can live in caller-saved registers: no save, no restore, and no frame
	// slot when they all fit.  The pool is the registers the emitter itself
	// never names: a0/a1 carry the return value, a4/a5 are the q0/q1 pair and
	// t0-t6 are the constant, multiply and division scratch.  A local that a
	// parameter is stored into stays callee-saved: the prologue copies it
	// straight from a<i>, and two such copies could overwrite an argument a
	// later copy still has to read.
	leafLeft := leafRegPool
	if !e.leaf || f.Variadic {
		leafLeft = nil
	}
	e.regVar = map[string]string{}
	var usedVars []string
	saved := 0
	paramLocal := paramReceivingLocals(f)
	wordLocal := wordAllocas(f)
	regMinUse := rv32RegVarMinUse
	if e.sizeLevel > 0 && e.leaf && !f.Variadic {
		// A leaf has caller-saved registers available without a save/restore
		// pair, so a local below the default four-use threshold is still
		// cheaper in a register than in a frame slot (store + reload).
		regMinUse = 1
	}
	for _, c := range allocaCandidates(f, regMinUse) {
		var r string
		switch {
		case paramLocal[c.name] || !wordLocal[c.name] || len(leafLeft) == 0:
			if saved >= len(sRegPool) {
				continue
			}
			r = sRegPool[saved]
			saved++
		default:
			r = leafLeft[0]
			leafLeft = leafLeft[1:]
		}
		e.regVar[c.name] = r
		usedVars = append(usedVars, r)
	}
	if e.leaf && !f.Variadic {
		regs = append(append([]string{}, leafRegPool...), sRegPool...)
	}
	e.sRegs = calleeSavedOnly(usedVars)
	taken := append([]string{}, usedVars...)
	var usedParams []string
	e.paramReg, usedParams = planParamRegs(f, remainingRegs(sRegPool, e.sRegs), 3)
	taken = append(taken, usedParams...)
	e.sRegs = append(e.sRegs, usedParams...)
	e.regAlias = map[string]string{}
	e.aliasVar = map[string]string{}
	// Block-local values can live in caller-saved registers.  The cross map
	// does not depend on the slot layout, so the first layout pass only
	// supplies it.  Blocks with calls may use unused callee-saved registers
	// for values live across a call; those registers are saved once.
	freeS := remainingRegs(regs, taken)
	regSkip := map[string]string{}
	for name := range e.regVar {
		regSkip[name] = "reg"
	}
	first := layoutSlots(f, e.outBytes, 0, regSkip, false)
	ssaReg := planSSARegs(f, first.cross, e.regVar, e.paramReg, freeS, e.sizeLevel > 0)
	if len(ssaReg) > 0 {
		usedSSA := map[string]bool{}
		for _, r := range ssaReg {
			usedSSA[r] = true
		}
		var left []string
		for _, r := range freeS {
			if !usedSSA[r] {
				left = append(left, r)
			}
		}
		freeS = left
	}
	blockSkip := map[string]string{}
	for name, r := range e.paramReg {
		blockSkip[name] = r
	}
	for name, r := range ssaReg {
		blockSkip[name] = r
	}
	// A register that already holds a variable or a cross-block SSA value for
	// the whole function is not available to a block-local value: a leaf
	// function keeps both in caller-saved registers, and handing the same
	// register to a temporary inside a block would destroy the lifetime value.
	blockRegs := map[string]string{}
	for name, r := range e.regVar {
		blockRegs[name] = r
	}
	for name, r := range ssaReg {
		if blockRegs[name] == "" {
			blockRegs[name] = r
		}
	}
	e.alloc = planBlockAllocCallSafe(f, first.cross, blockRegs, blockSkip, freeS)
	for name, r := range ssaReg {
		e.alloc[name] = r
	}
	usedCallSafe := map[string]bool{}
	freeSSet := map[string]bool{}
	for _, r := range freeS {
		freeSSet[r] = true
	}
	for _, r := range ssaReg {
		usedCallSafe[r] = true
	}
	for _, r := range e.alloc {
		if freeSSet[r] {
			usedCallSafe[r] = true
		}
	}
	for _, r := range regs {
		if usedCallSafe[r] && isCalleeSavedReg(r) {
			e.sRegs = append(e.sRegs, r)
		}
	}
	skip := map[string]string{}
	for name := range regSkip {
		skip[name] = "reg"
	}
	for name := range e.alloc {
		skip[name] = "reg"
	}
	saveSlots := len(e.sRegs)
	if sretType(f.Ret) {
		saveSlots++
	}
	if !leaf {
		saveSlots++
	}
	// Cache the hottest global symbol addresses in low frame slots in size
	// modes; `la` is an 8-byte auipc/addi pair every time, while a cached low
	// slot is a single compressed lwsp.
	e.symSlot = map[string]int{}
	e.symOrder = nil
	reserve := saveSlots * 4
	if e.sizeLevel > 0 {
		e.symOrder = rv32HotSymbols(f, 16)
		for i, name := range e.symOrder {
			e.symSlot[name] = e.outBytes + saveSlots*4 + i*4
		}
		reserve += len(e.symOrder) * 4
	}
	// Keep the callee-saved and return-address slots in the low reserved
	// window right above the outgoing argument area.  Appending them after
	// the layout put them past multi-KiB local arrays, where every prologue
	// store and epilogue load needed a 32-bit offset calculation.
	L := layoutSlots(f, e.outBytes, reserve, skip, false)
	e.slots = L.slots
	e.allocas = L.allocas
	e.phiTmp = L.phiTmp
	e.poolLo = L.poolLo
	e.poolHi = L.poolHi
	e.slotTy = L.slotTy
	e.cross = L.cross
	e.paramTgt, e.skipInst = findParamStores(f, e.direct, e.regVar)
	cur := e.outBytes
	e.sRegOff = map[string]int{}
	for _, r := range e.sRegs {
		cur = align(cur, 4)
		e.sRegOff[r] = cur
		cur += 4
	}
	// A hidden return pointer for aggregates wider than two words occupies
	// one callee-saved frame slot.  The pointer arrives in a0 and all normal
	// parameters shift one word; the caller's placement and callStackWords
	// mirror that shift.
	if sretType(f.Ret) {
		cur = align(cur, 4)
		e.sretOff = cur
		cur += 4
	}
	// ra save slot, below the vararg save area.  A leaf function never
	// clobbers ra, so it skips the slot and the save/restore pair.
	cur = align(cur, 4)
	raOff := cur
	e.raOff = raOff
	if !leaf {
		cur += 4
	}
	if f.Variadic {
		// The save area must end exactly at the top of the frame so the
		// cursor walks from a7 straight into the caller's first stack
		// argument.  Pad below the save area, not above it.
		e.frame = align(L.end+8*4, 16)
		e.saveOff = e.frame - 8*4
	} else if L.end == 0 {
		e.frame = 0
	} else {
		e.frame = align(L.end, 16)
	}
	noteFrame(f.Name, e.frame)
	// ra lives below the vararg save area, so keep the save area at the top
	// and contiguous with the caller's stack arguments.
	e.b.WriteString("\t.section .text." + sanitize(f.Name) + ",\"ax\",@progbits\n")
	if !f.Private && !strings.HasPrefix(f.Name, ".") {
		e.b.WriteString("\t.globl " + f.Name + "\n")
	}
	e.b.WriteString("\t.type " + f.Name + ",@function\n")
	e.label(sym(f.Name))
	if e.frame > 0 {
		e.adjustSP(-e.frame)
	}
	if !leaf {
		e.storeSlot(raOff, "ra")
	}
	for _, r := range e.sRegs {
		e.storeSlot(e.sRegOff[r], r)
	}
	if f.Variadic {
		for i := 0; i < 8; i++ {
			e.storeSlotKeep(e.saveOff+i*4, fmt.Sprintf("a%d", i))
		}
	}
	// Spill parameters.  A hot word parameter goes straight into its
	// callee-saved register instead of a memory slot.
	type paramPlace struct {
		p        Param
		w        int
		off      int
		reg      int
		sw       int
		target   string
		regParam string
	}
	places := make([]paramPlace, 0, len(f.Params))
	ri, sw := 0, 0
	if e.sretOff >= 0 {
		e.storeSlot(e.sretOff, "a0")
		ri = 1
	}
	// Place parameters first. Stack parameters must be copied after every
	// register parameter has been saved: q0 aliases a4/a5, which may hold an
	// argument for a later parameter.
	for _, p := range f.Params {
		sz := p.Ty.Size()
		words := (sz + 3) / 4
		if words < 1 {
			words = 1
		}
		pl := paramPlace{p: p, w: words, off: e.slots[p.Name], reg: -1, sw: -1}
		if words == 1 {
			if t := e.paramTgt[p.Name]; t != "" {
				pl.target = t
			} else {
				pl.regParam = e.paramReg[p.Name]
			}
		}
		if words == 2 && ri&1 == 1 {
			ri++
		}
		if ri+words <= 8 {
			pl.reg = ri
			ri += words
		} else {
			if words == 2 && sw&1 == 1 {
				sw++
			}
			pl.sw = sw
			sw += words
		}
		places = append(places, pl)
	}
	for _, pl := range places {
		if pl.reg < 0 {
			continue
		}
		if pl.w == 1 && pl.target != "" {
			src := fmt.Sprintf("a%d", pl.reg)
			if reg := e.regVar[pl.target]; reg != "" {
				e.line("mv %s, %s", reg, src)
			} else {
				e.storeSlot(e.allocas[pl.target], src)
			}
			continue
		}
		if pl.w == 1 && pl.regParam != "" {
			e.line("mv %s, a%d", pl.regParam, pl.reg)
			continue
		}
		for k := 0; k < pl.w; k++ {
			e.storeSlot(pl.off+k*4, fmt.Sprintf("a%d", pl.reg+k))
		}
	}
	for _, pl := range places {
		if pl.sw < 0 {
			continue
		}
		if pl.w == 1 && pl.target != "" {
			e.loadSlot(e.frame+pl.sw*4, "q0")
			if reg := e.regVar[pl.target]; reg != "" {
				e.line("mv %s, q0", reg)
			} else {
				e.storeSlot(e.allocas[pl.target], "q0")
			}
			continue
		}
		if pl.w == 1 && pl.regParam != "" {
			e.loadSlot(e.frame+pl.sw*4, "q0")
			e.line("mv %s, q0", pl.regParam)
			continue
		}
		for k := 0; k < pl.w; k++ {
			e.loadSlot(e.frame+(pl.sw+k)*4, "q0")
			e.storeSlot(pl.off+k*4, "q0")
		}
	}
	for _, name := range e.symOrder {
		e.line("la t5, %s", name)
		e.storeSlot(e.symSlot[name], "t5")
	}
	e.epilogue = fmt.Sprintf(".Lret_%s", sanitize(f.Name))
	// Blocks.
	for i, blk := range f.Blocks {
		if i == 0 {
			// entry already has the prologue; its phis are unreachable
			// except through a branch, whose copies are emitted there.
		}
		e.label(blockLabel(f, blk.Label))
		e.cur = blk.Label
		e.curInsts = blk.Insts
		e.regAlias = map[string]string{}
		e.aliasVar = map[string]string{}
		e.lastUse = blockLastUses(blk)
		for i, in := range blk.Insts {
			e.instIdx = i
			if err := e.emitInst(in); err != nil {
				return err
			}
		}
	}
	// Epilogue.  A function whose every return became a tail call has no
	// path to the epilogue, so do not emit an unreachable copy of it.
	hasReturn := false
	for _, blk := range f.Blocks {
		for _, in := range blk.Insts {
			if in.Op == "ret" || in.Op == "unreachable" {
				hasReturn = true
				break
			}
		}
		if hasReturn {
			break
		}
	}
	if hasReturn {
		e.label(e.epilogue)
		e.emitEpilogueRestore()
		e.line("ret")
	}
	e.b.WriteString(fmt.Sprintf("\t.size %s, .-%s\n\n", f.Name, f.Name))
	return nil
}

func sym(name string) string {
	if name == "" {
		return name
	}
	if name[0] >= '0' && name[0] <= '9' {
		return "L" + name
	}
	return name
}

func sanitize(s string) string {
	r := strings.NewReplacer(".", "_", "-", "_", "@", "_", "$", "_")
	return r.Replace(s)
}

func blockLabel(f *Func, name string) string {
	return fmt.Sprintf(".L%s_%s", sanitize(f.Name), sanitize(name))
}

// rv32LoopLabels marks blocks that can reach themselves through at least one
// CFG edge.  Constant-multiply strength reduction skips non-power-of-two
// shapes in loops: the later hoist pass keeps such a constant in a register
// for the whole loop, where MUL is one instruction and shift/add is longer.
func rv32LoopLabels(f *Func) map[string]bool {
	succ := map[string][]string{}
	for i, blk := range f.Blocks {
		var outs []string
		term := false
		for _, in := range blk.Insts {
			switch in.Op {
			case "br":
				outs = append(outs, in.Labels...)
				term = true
			case "switch":
				outs = append(outs, in.Labels...)
				for _, c := range in.Cases {
					outs = append(outs, c.Dest)
				}
				term = true
			case "ret", "unreachable":
				term = true
			}
		}
		if !term && i+1 < len(f.Blocks) {
			outs = append(outs, f.Blocks[i+1].Label)
		}
		succ[blk.Label] = outs
	}
	loops := map[string]bool{}
	for _, start := range f.Blocks {
		seen := map[string]bool{}
		stack := append([]string{}, succ[start.Label]...)
		for len(stack) > 0 {
			n := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			if n == start.Label {
				loops[start.Label] = true
				break
			}
			if seen[n] {
				continue
			}
			seen[n] = true
			stack = append(stack, succ[n]...)
		}
	}
	return loops
}

func (e *rv32) slot(name string) int { return e.slots[name] }

// loadSlot/storeSlot handle frame offsets beyond the 12-bit signed immediate
// of lw/sw. Deep or unoptimised functions easily exceed 2 KiB of slots.
func (e *rv32) emitEpilogueRestore() {
	for _, r := range e.sRegs {
		e.loadSlot(e.sRegOff[r], r)
	}
	if !e.leaf {
		e.loadSlot(e.raOff, "ra")
	}
	if e.frame > 0 {
		e.adjustSP(e.frame)
	}
}

// t5/t6 are not used by the instruction emitter itself, so they are safe
// temporaries even while q0..t4 hold a live 64-bit value.
func (e *rv32) loadSlot(off int, reg string) {
	if off >= -2048 && off <= 2047 {
		e.line("lw %s, %d(sp)", reg, off)
		return
	}
	scratch := "t5"
	if reg == "t5" {
		scratch = "t6"
	}
	e.line("li %s, %d", scratch, off)
	e.line("add %s, sp, %s", scratch, scratch)
	e.line("lw %s, 0(%s)", reg, scratch)
}

func (e *rv32) storeSlot(off int, reg string) {
	if off >= e.poolLo && off < e.poolHi {
		// Filled only for a value that stays inside this block, so the
		// peephole may drop the store when nothing loads the slot again
		// before the block ends.  The global "is this offset ever read"
		// test cannot see that: pool offsets are reused by every block.
		if off >= -2048 && off <= 2047 {
			e.line("sw %s, %d(sp) # goc32pool", reg, off)
			return
		}
	}
	if off >= -2048 && off <= 2047 {
		e.line("sw %s, %d(sp)", reg, off)
		return
	}
	scratch := "t5"
	if reg == "t5" {
		scratch = "t6"
	}
	e.line("li %s, %d", scratch, off)
	e.line("add %s, sp, %s", scratch, scratch)
	e.line("sw %s, 0(%s)", reg, scratch)
}

// storeSlotKeep is storeSlot for values another function reads (outgoing stack
// arguments and the vararg register save area).  The peephole must not treat
// the absence of a local load as proof that the store is dead.
func (e *rv32) storeSlotKeep(off int, reg string) {
	if off >= -2048 && off <= 2047 {
		e.line("sw %s, %d(sp) # goc32keep", reg, off)
		return
	}
	scratch := "t5"
	if reg == "t5" {
		scratch = "t6"
	}
	e.line("li %s, %d", scratch, off)
	e.line("add %s, sp, %s", scratch, scratch)
	e.line("sw %s, 0(%s) # goc32keep", reg, scratch)
}

// loadSized reads 1, 2 or 4 bytes from a frame offset into reg.  The direct
// alloca path uses it so a char/short/int local costs one load and no pointer.
func (e *rv32) loadSized(off, size int, reg string) {
	op := "lw"
	switch size {
	case 1:
		op = "lbu"
	case 2:
		op = "lhu"
	}
	if off >= -2048 && off <= 2047 {
		e.line("%s %s, %d(sp)", op, reg, off)
		return
	}
	scratch := "t5"
	if reg == "t5" {
		scratch = "t6"
	}
	e.line("li %s, %d", scratch, off)
	e.line("add %s, sp, %s", scratch, scratch)
	e.line("%s %s, 0(%s)", op, reg, scratch)
}

func (e *rv32) storeSized(off, size int, reg string) {
	op := "sw"
	switch size {
	case 1:
		op = "sb"
	case 2:
		op = "sh"
	}
	if off >= -2048 && off <= 2047 {
		e.line("%s %s, %d(sp)", op, reg, off)
		return
	}
	scratch := "t5"
	if reg == "t5" {
		scratch = "t6"
	}
	e.line("li %s, %d", scratch, off)
	e.line("add %s, sp, %s", scratch, scratch)
	e.line("%s %s, 0(%s)", op, reg, scratch)
}

func (e *rv32) addrSp(off int, reg string) {
	if off >= -2048 && off <= 2047 {
		e.line("addi %s, sp, %d", reg, off)
		return
	}
	e.line("li %s, %d", reg, off)
	e.line("add %s, sp, %s", reg, reg)
}

func (e *rv32) adjustSP(n int) {
	if n >= -2048 && n <= 2047 {
		e.line("addi sp, sp, %d", n)
		return
	}
	// li carries the sign, so a single add is enough. Subtracting the
	// immediate as well (as this did) turned a negative frame into an
	// upward move and every >2 KiB frame wrote above the task window.
	e.line("li t5, %d", n)
	e.line("add sp, sp, t5")
}

func (e *rv32) addImm(reg string, imm int) {
	if imm >= -2048 && imm <= 2047 {
		e.line("addi %s, %s, %d", reg, reg, imm)
		return
	}
	e.line("li t5, %d", imm)
	e.line("add %s, %s, t5", reg, reg)
}

// rv32HotSymbols picks the most frequently materialised global symbols for
// frame-slot caching in size modes.  A `la` pair costs 8 bytes every time; a
// low cached slot costs one compressed lwsp after a single prologue init.
func rv32HotSymbols(f *Func, limit int) []string {
	counts := map[string]int{}
	for _, blk := range f.Blocks {
		for _, in := range blk.Insts {
			for _, op := range in.Ops {
				if op.Kind == VGlobal {
					counts[op.Name]++
				}
			}
			for _, c := range in.Cases {
				if c.Val.Kind == VGlobal {
					counts[c.Val.Name]++
				}
			}
		}
	}
	type cand struct {
		name string
		n    int
	}
	var cands []cand
	for name, n := range counts {
		if n >= 2 {
			cands = append(cands, cand{name, n})
		}
	}
	sort.Slice(cands, func(i, j int) bool {
		if cands[i].n != cands[j].n {
			return cands[i].n > cands[j].n
		}
		return cands[i].name < cands[j].name
	})
	if len(cands) > limit {
		cands = cands[:limit]
	}
	out := make([]string, 0, len(cands))
	for _, c := range cands {
		out = append(out, c.name)
	}
	return out
}

func (e *rv32) loadVal(v Value, reg string) error {
	switch v.Kind {
	case VLocal:
		if src, ok := e.alloc[v.Name]; ok {
			if reg != src {
				e.line("mv %s, %s", reg, src)
			}
			return nil
		}
		if src, ok := e.paramReg[v.Name]; ok {
			if reg != src {
				e.line("mv %s, %s", reg, src)
			}
			return nil
		}
		if src, ok := e.regAlias[v.Name]; ok {
			if reg != src {
				e.line("mv %s, %s", reg, src)
			}
			return nil
		}
		if off, ok := e.allocas[v.Name]; ok {
			e.addrSp(off, reg)
			return nil
		}
		off, ok := e.slots[v.Name]
		if !ok {
			return fmt.Errorf("unknown local %%%s", v.Name)
		}
		e.loadSlot(off, reg)
	case VGlobal:
		if off, ok := e.symSlot[v.Name]; ok {
			e.loadSlot(off, reg)
			return nil
		}
		e.line("la %s, %s", reg, v.Name)
	case VInt:
		e.line("li %s, %d", reg, v.I)
	case VBool:
		e.line("li %s, %d", reg, v.U&1)
	case VNull, VUndef:
		e.line("li %s, 0", reg)
	default:
		return fmt.Errorf("cannot materialise value %s", v)
	}
	return nil
}

// loadValTo returns the register that holds v.  A value produced by a load
// from a register variable is already live in its callee-saved register, so
// the consumer can use it directly instead of making a copy in a scratch.
func (e *rv32) loadValTo(v Value, scratch string) (string, error) {
	if v.Kind == VLocal {
		if src, ok := e.alloc[v.Name]; ok {
			return src, nil
		}
		if src, ok := e.paramReg[v.Name]; ok {
			return src, nil
		}
		if src, ok := e.regAlias[v.Name]; ok {
			return src, nil
		}
	}
	if err := e.loadVal(v, scratch); err != nil {
		return "", err
	}
	return scratch, nil
}

func (e *rv32) nextInst() *Inst {
	for _, blk := range e.fn.Blocks {
		if blk.Label != e.cur {
			continue
		}
		if e.instIdx+1 < len(blk.Insts) {
			return blk.Insts[e.instIdx+1]
		}
		return nil
	}
	return nil
}

func (e *rv32) storeDst(name string, reg string) error {
	if dst := e.alloc[name]; dst != "" {
		if reg != dst {
			e.line("mv %s, %s", dst, reg)
		}
		return nil
	}
	off, ok := e.slots[name]
	if !ok {
		return fmt.Errorf("unknown destination %%%s", name)
	}
	e.storeSlot(off, reg)
	return nil
}

func (e *rv32) loadPair(v Value, lo, hi string) error {
	if v.Kind == VLocal {
		off, ok := e.slots[v.Name]
		if !ok {
			return fmt.Errorf("unknown local %%%s", v.Name)
		}
		e.loadSlot(off, lo)
		e.loadSlot(off+4, hi)
		return nil
	}
	if v.Kind == VInt || v.Kind == VBool || v.Kind == VNull || v.Kind == VUndef {
		if err := e.loadAggWord(v, 0, lo); err != nil {
			return err
		}
		return e.loadAggWord(v, 1, hi)
	}
	if err := e.loadVal(v, lo); err != nil {
		return err
	}
	e.line("li %s, 0", hi)
	return nil
}

func (e *rv32) emitInst(in *Inst) error {
	switch in.Op {
	case "alloca":
		if e.direct[in.Dst] {
			return nil
		}
		if _, ok := e.slots[in.Dst]; !ok {
			// Rematerialised as sp+offset at each use.
			return nil
		}
		off := e.allocas[in.Dst]
		e.addrSp(off, "q0")
		return e.storeDst(in.Dst, "q0")
	case "sextload":
		dst := "q1"
		if r, ok := e.alloc[in.Dst]; ok {
			dst = r
		}
		base, err := e.loadValTo(in.Ops[0], "q0")
		if err != nil {
			return err
		}
		op := "lh"
		sz := 2
		if in.SrcTy != nil {
			sz = in.SrcTy.Size()
		}
		if sz == 1 {
			op = "lb"
		}
		e.line("%s %s, %d(%s)", op, dst, in.Off, base)
		return e.storeDst(in.Dst, dst)
	case "load":
		dst := "q1"
		if r, ok := e.alloc[in.Dst]; ok {
			dst = r
		}
		if v := in.Ops[0]; v.Kind == VLocal && e.direct[v.Name] {
			off := e.allocas[v.Name] + in.Off
			if reg := e.regVar[v.Name]; reg != "" && in.Off == 0 {
				if dst != "q1" {
					if dst != reg {
						e.line("mv %s, %s", dst, reg)
					}
					return nil
				}
				if !e.cross[in.Dst] {
					e.regAlias[in.Dst] = reg
					e.aliasVar[in.Dst] = v.Name
					return nil
				}
				e.line("mv q1, %s", reg)
			} else if in.Ty.Size() == 8 {
				e.loadSlot(off, "q1")
				e.loadSlot(off+4, "t2")
				off2 := e.slots[in.Dst]
				e.storeSlot(off2, "q1")
				e.storeSlot(off2+4, "t2")
				return nil
			} else {
				e.loadSized(off, in.Ty.Size(), dst)
			}
			return e.storeDst(in.Dst, dst)
		}
		base, err := e.loadValTo(in.Ops[0], "q0")
		if err != nil {
			return err
		}
		sz := in.Ty.Size()
		switch sz {
		case 1:
			e.line("lbu %s, %d(%s)", dst, in.Off, base)
		case 2:
			e.line("lhu %s, %d(%s)", dst, in.Off, base)
		case 4:
			e.line("lw %s, %d(%s)", dst, in.Off, base)
		case 8:
			e.line("lw q1, %d(%s)", in.Off, base)
			e.line("lw t2, %d(%s)", in.Off+4, base)
			off := e.slots[in.Dst]
			e.storeSlot(off, "q1")
			e.storeSlot(off+4, "t2")
			return nil
		default:
			// Aggregate load: copy bytes into the destination slot.
			off := e.slots[in.Dst]
			for i := 0; i < sz; i += 4 {
				e.line("lw q1, %d(%s)", in.Off+i, base)
				e.storeSlot(off+i, "q1")
			}
			return nil
		}
		return e.storeDst(in.Dst, dst)
	case "store":
		if e.skipInst[in] {
			return nil
		}
		if v := in.Ops[1]; v.Kind == VLocal && e.direct[v.Name] {
			sz := in.Ty.Size()
			if reg := e.regVar[v.Name]; reg != "" && in.Off == 0 {
				// A pending load of this variable is a snapshot of the old
				// value.  If the snapshot is still used after this store,
				// write it back to its slot before overwriting the register.
				for name, av := range e.aliasVar {
					if av != v.Name {
						continue
					}
					if e.lastUse[name] > e.instIdx {
						e.line("mv q1, %s", reg)
						if err := e.storeDst(name, "q1"); err != nil {
							return err
						}
					}
					delete(e.regAlias, name)
					delete(e.aliasVar, name)
				}
				if c, ok := rv32SubwordConst(in.Ops[0], sz); ok {
					e.line("li %s, %d", reg, c)
					return nil
				}
				src, err := e.loadValTo(in.Ops[0], "q0")
				if err != nil {
					return err
				}
				if src != reg {
					e.line("mv %s, %s", reg, src)
				}
				switch sz {
				case 1:
					e.line("andi %s, %s, 255", reg, reg)
				case 2:
					e.line("slli %s, %s, 16", reg, reg)
					e.line("srli %s, %s, 16", reg, reg)
				}
				return nil
			}
			if sz == 8 {
				if err := e.loadPair(in.Ops[0], "q0", "q1"); err != nil {
					return err
				}
				off := e.allocas[v.Name] + in.Off
				e.storeSlot(off, "q0")
				e.storeSlot(off+4, "q1")
				return nil
			}
			src, err := e.loadValTo(in.Ops[0], "q0")
			if err != nil {
				return err
			}
			e.storeSized(e.allocas[v.Name]+in.Off, sz, src)
			return nil
		}
		sz := in.Ty.Size()
		if sz == 1 || sz == 2 || sz == 4 {
			val, err := e.loadValTo(in.Ops[0], "q0")
			if err != nil {
				return err
			}
			ptr, err := e.loadValTo(in.Ops[1], "q1")
			if err != nil {
				return err
			}
			op := map[int]string{1: "sb", 2: "sh", 4: "sw"}[sz]
			e.line("%s %s, %d(%s)", op, val, in.Off, ptr)
			return nil
		}
		if err := e.loadVal(in.Ops[0], "q0"); err != nil {
			return err
		}
		if err := e.loadVal(in.Ops[1], "q1"); err != nil {
			return err
		}
		switch sz {
		case 8:
			if err := e.loadAggWord(in.Ops[0], 0, "q0"); err != nil {
				return err
			}
			if err := e.loadAggWord(in.Ops[0], 1, "t2"); err != nil {
				return err
			}
			e.line("sw q0, %d(q1)", in.Off)
			e.line("sw t2, %d(q1)", in.Off+4)
		default:
			off := 0
			if in.Ops[0].Kind == VLocal {
				off = e.slots[in.Ops[0].Name]
			}
			for i := 0; i < sz; i += 4 {
				e.loadSlot(off+i, "t2")
				e.line("sw t2, %d(q1)", in.Off+i)
			}
		}
		return nil
	case "getelementptr":
		return e.emitGEP(in)
	case "add", "sub", "mul", "sdiv", "udiv", "srem", "urem",
		"shl", "lshr", "ashr", "and", "or", "xor":
		return e.emitBin(in)
	case "icmp":
		return e.emitICmp(in)
	case "br":
		return e.emitBr(in)
	case "switch":
		return e.emitSwitch(in)
	case "ret":
		if in.Ty != nil && in.Ty.Kind != KVoid && len(in.Ops) > 0 {
			if sretType(in.Ty) {
				// The caller passed a destination pointer in a0; copy the whole
				// aggregate there and return the pointer (the target ABI shape).
				if e.sretOff < 0 {
					return fmt.Errorf("ret aggregate without sret slot in %s", e.fn.Name)
				}
				e.loadSlot(e.sretOff, "q0")
				e.line("mv q1, q0")
				n := words(in.Ty)
				for w := 0; w < n; w++ {
					if err := e.loadAggWord(in.Ops[0], w, "t2"); err != nil {
						return err
					}
					e.line("sw t2, 0(q0)")
					if w+1 < n {
						e.line("addi q0, q0, 4")
					}
				}
				e.line("mv a0, q1")
			} else if in.Ty.Size() > 4 {
				if err := e.loadPair(in.Ops[0], "a0", "a1"); err != nil {
					return err
				}
			} else if err := e.loadVal(in.Ops[0], "a0"); err != nil {
				return err
			}
		}
		e.line("j %s", e.epilogue)
		return nil
	case "trunc", "zext", "sext", "bitcast", "ptrtoint", "inttoptr":
		return e.emitCast(in)
	case "select":
		return e.emitSelect(in)
	case "phi":
		// Values are copied on the incoming edges.
		return nil
	case "call":
		return e.emitCall(in)
	case "unreachable":
		e.line("j %s", e.epilogue)
		return nil
	}
	return fmt.Errorf("unsupported instruction %s", in.Op)
}

func (e *rv32) emitGEP(in *Inst) error {
	base, err := e.loadValTo(in.Ops[0], "q0")
	if err != nil {
		return err
	}
	out := "q0"
	if r, ok := e.alloc[in.Dst]; ok {
		out = r
	}
	curReg := base
	cur := in.Ty
	addConst := func(off int) {
		if off == 0 {
			return
		}
		// The result goes straight to the destination register.  out never
		// aliases a live operand, including curReg.
		if off >= -2048 && off <= 2047 {
			e.line("addi %s, %s, %d", out, curReg, off)
		} else {
			e.line("li t5, %d", off)
			e.line("add %s, %s, t5", out, curReg)
		}
		curReg = out
	}
	for i := 1; i < len(in.Ops); i++ {
		idx := in.Ops[i]
		var scale int
		if i == 1 {
			scale = cur.Size()
		} else if cur != nil && cur.Kind == KArray {
			cur = cur.Elem
			scale = cur.Size()
		} else if cur != nil && cur.Kind == KStruct {
			// constant field index
			if idx.Kind != VInt {
				return fmt.Errorf("non-constant struct GEP index")
			}
			off := 0
			for j := 0; j < int(idx.I) && j < len(cur.Fields); j++ {
				off = align(off, cur.Fields[j].Align()) + cur.Fields[j].Size()
			}
			cur = cur.Fields[int(idx.I)]
			addConst(off)
			continue
		} else {
			scale = 1
		}
		if idx.Kind == VInt {
			addConst(int(idx.I) * scale)
			continue
		}
		idxReg, err := e.loadValTo(idx, "q1")
		if err != nil {
			return err
		}
		if scale == 1 {
			e.line("add %s, %s, %s", out, curReg, idxReg)
		} else {
			if scale&(scale-1) == 0 {
				k := 0
				for s := scale; s > 1; s >>= 1 {
					k++
				}
				e.line("slli q1, %s, %d", idxReg, k)
			} else {
				e.line("li t2, %d", scale)
				e.line("mul q1, %s, t2", idxReg)
			}
			e.line("add %s, %s, q1", out, curReg)
		}
		curReg = out
	}
	if _, ok := e.alloc[in.Dst]; ok {
		if curReg != out {
			e.line("mv %s, %s", out, curReg)
		}
		return nil
	}
	return e.storeDst(in.Dst, curReg)
}

func (e *rv32) emitBin(in *Inst) error {
	wide := in.Ty.Size() > 4
	if wide {
		return e.emitBin64(in)
	}
	out := "q0"
	if r, ok := e.alloc[in.Dst]; ok {
		out = r
	}
	if handled, err := e.emitConstDiv(in, out); handled {
		return err
	}
	if in.Op == "mul" {
		if xop, c, ok := rv32MulConstOperand(in); ok {
			if handled, err := e.emitMulByConst(in, out, xop, c); err != nil || handled {
				return err
			}
		}
	}
	r0, err := e.loadValTo(in.Ops[0], "q0")
	if err != nil {
		return err
	}
	r1, err := e.loadValTo(in.Ops[1], "q1")
	if err != nil {
		return err
	}
	op := map[string]string{
		"add": "add", "sub": "sub", "mul": "mul",
		"sdiv": "div", "udiv": "divu", "srem": "rem", "urem": "remu",
		"shl": "sll", "lshr": "srl", "ashr": "sra",
		"and": "and", "or": "or", "xor": "xor",
	}[in.Op]
	if op == "" {
		return fmt.Errorf("unsupported binop %s", in.Op)
	}
	e.line("%s %s, %s, %s", op, out, r0, r1)
	return e.storeDst(in.Dst, out)
}

func (e *rv32) emitBin64(in *Inst) error {
	offd := e.slots[in.Dst]
	if in.Op == "shl" || in.Op == "lshr" || in.Op == "ashr" {
		if c, ok := irConstLow32(e.fn, in.Ops[1]); ok && e.sizeLevel > 0 {
			if err := e.loadAggWord(in.Ops[0], 0, "q0"); err != nil {
				return err
			}
			if err := e.loadAggWord(in.Ops[0], 1, "t2"); err != nil {
				return err
			}
			k := int(c & 63)
			switch {
			case k == 0:
			case k < 32:
				switch in.Op {
				case "shl":
					e.line("srli t3, q0, %d", 32-k)
					e.line("slli q0, q0, %d", k)
					e.line("slli t2, t2, %d", k)
					e.line("or t2, t2, t3")
				case "lshr":
					e.line("slli t3, t2, %d", 32-k)
					e.line("srli q0, q0, %d", k)
					e.line("or q0, q0, t3")
					e.line("srli t2, t2, %d", k)
				case "ashr":
					e.line("slli t3, t2, %d", 32-k)
					e.line("srli q0, q0, %d", k)
					e.line("or q0, q0, t3")
					e.line("srai t2, t2, %d", k)
				}
			case k == 32:
				switch in.Op {
				case "shl":
					e.line("mv t2, q0")
					e.line("li q0, 0")
				case "lshr":
					e.line("mv q0, t2")
					e.line("li t2, 0")
				case "ashr":
					e.line("mv q0, t2")
					e.line("srai t2, t2, 31")
				}
			default:
				k2 := k - 32
				switch in.Op {
				case "shl":
					e.line("slli t2, q0, %d", k2)
					e.line("li q0, 0")
				case "lshr":
					e.line("srli q0, t2, %d", k2)
					e.line("li t2, 0")
				case "ashr":
					e.line("srai q0, t2, %d", k2)
					e.line("srai t2, t2, 31")
				}
			}
			e.storeSlot(offd, "q0")
			e.storeSlot(offd+4, "t2")
			return nil
		}
		if err := e.loadAggWord(in.Ops[0], 0, "q0"); err != nil {
			return err
		}
		if err := e.loadAggWord(in.Ops[0], 1, "t2"); err != nil {
			return err
		}
		if err := e.loadAggWord(in.Ops[1], 0, "q1"); err != nil {
			return err
		}
		e.line("andi q1, q1, 63")
		zeroL, highL, doneL := e.newLabel(), e.newLabel(), e.newLabel()
		e.line("beqz q1, %s", zeroL)
		e.line("li t5, 32")
		e.line("bge q1, t5, %s", highL)
		// 1 <= count <= 31; result low in t3, high in t4.
		if e.sizeLevel > 0 {
			// RV32 masks shifts to 5 bits, so -count is 32-count.
			e.line("sub t6, zero, q1")
		} else {
			e.line("li t6, 32")
			e.line("sub t6, t6, q1")
		}
		switch in.Op {
		case "shl":
			e.line("sll t3, q0, q1")
			e.line("srl t5, q0, t6")
			e.line("sll t4, t2, q1")
			e.line("or t4, t4, t5")
		case "lshr":
			e.line("srl t3, q0, q1")
			e.line("sll t5, t2, t6")
			e.line("or t3, t3, t5")
			e.line("srl t4, t2, q1")
		case "ashr":
			e.line("srl t3, q0, q1")
			e.line("sll t5, t2, t6")
			e.line("or t3, t3, t5")
			e.line("sra t4, t2, q1")
		}
		e.line("j %s", doneL)
		e.label(highL)
		// 32 <= count <= 63.  Shift the high word by count-32.
		if e.sizeLevel <= 0 {
			e.line("addi q1, q1, -32")
		}
		switch in.Op {
		case "shl":
			e.line("sll t4, q0, q1")
			e.line("li t3, 0")
		case "lshr":
			e.line("srl t3, t2, q1")
			e.line("li t4, 0")
		case "ashr":
			e.line("sra t3, t2, q1")
			e.line("srai t4, t2, 31")
		}
		e.line("j %s", doneL)
		e.label(zeroL)
		e.line("mv t3, q0")
		e.line("mv t4, t2")
		e.label(doneL)
		e.storeSlot(offd, "t3")
		e.storeSlot(offd+4, "t4")
		return nil
	}
	if err := e.loadAggWord(in.Ops[0], 0, "q0"); err != nil {
		return err
	}
	if err := e.loadAggWord(in.Ops[0], 1, "t2"); err != nil {
		return err
	}
	if err := e.loadAggWord(in.Ops[1], 0, "q1"); err != nil {
		return err
	}
	if err := e.loadAggWord(in.Ops[1], 1, "t3"); err != nil {
		return err
	}
	switch in.Op {
	case "add":
		e.line("add q0, q0, q1")
		e.line("sltu t4, q0, q1")
		e.line("add t2, t2, t3")
		e.line("add t2, t2, t4")
	case "sub":
		e.line("sltu t4, q0, q1")
		e.line("sub q0, q0, q1")
		e.line("sub t2, t2, t3")
		e.line("sub t2, t2, t4")
	case "mul":
		// Full 64-bit low product: lo*lo supplies the low word and the
		// high half of its product; the two cross terms supply the rest.
		e.line("mulhu t4, q0, q1")
		e.line("mul t5, t2, q1")
		e.line("mul t6, q0, t3")
		e.line("mul q0, q0, q1")
		e.line("add t4, t4, t5")
		e.line("add t4, t4, t6")
		e.line("mv t2, t4")
	case "and":
		e.line("and q0, q0, q1")
		e.line("and t2, t2, t3")
	case "or":
		e.line("or q0, q0, q1")
		e.line("or t2, t2, t3")
	case "xor":
		e.line("xor q0, q0, q1")
		e.line("xor t2, t2, t3")
	default:
		return fmt.Errorf("unsupported 64-bit op %s", in.Op)
	}
	e.storeSlot(offd, "q0")
	e.storeSlot(offd+4, "t2")
	return nil
}

func (e *rv32) emitICmp(in *Inst) error {
	wide := in.Ty.Size() > 4
	if wide {
		return e.emitICmp64(in)
	}
	out := "q0"
	if r, ok := e.alloc[in.Dst]; ok {
		out = r
	}
	r0, err := e.loadValTo(in.Ops[0], "q0")
	if err != nil {
		return err
	}
	r1, err := e.loadValTo(in.Ops[1], "q1")
	if err != nil {
		return err
	}
	switch in.Pred {
	case "eq":
		e.line("xor %s, %s, %s", out, r0, r1)
		e.line("seqz %s, %s", out, out)
	case "ne":
		e.line("xor %s, %s, %s", out, r0, r1)
		e.line("snez %s, %s", out, out)
	case "slt":
		e.line("slt %s, %s, %s", out, r0, r1)
	case "sgt":
		e.line("slt %s, %s, %s", out, r1, r0)
	case "sle":
		e.line("slt %s, %s, %s", out, r1, r0)
		e.line("xori %s, %s, 1", out, out)
	case "sge":
		e.line("slt %s, %s, %s", out, r0, r1)
		e.line("xori %s, %s, 1", out, out)
	case "ult":
		e.line("sltu %s, %s, %s", out, r0, r1)
	case "ugt":
		e.line("sltu %s, %s, %s", out, r1, r0)
	case "ule":
		e.line("sltu %s, %s, %s", out, r1, r0)
		e.line("xori %s, %s, 1", out, out)
	case "uge":
		e.line("sltu %s, %s, %s", out, r0, r1)
		e.line("xori %s, %s, 1", out, out)
	default:
		return fmt.Errorf("unsupported icmp predicate %s", in.Pred)
	}
	return e.storeDst(in.Dst, out)
}

func (e *rv32) emitICmp64(in *Inst) error {
	if err := e.loadPair(in.Ops[0], "q0", "t2"); err != nil {
		return err
	}
	if err := e.loadPair(in.Ops[1], "q1", "t3"); err != nil {
		return err
	}
	switch in.Pred {
	case "eq", "ne":
		e.line("xor q0, q0, q1")
		e.line("xor t2, t2, t3")
		e.line("or q0, q0, t2")
		if in.Pred == "eq" {
			e.line("seqz q0, q0")
		} else {
			e.line("snez q0, q0")
		}
	case "slt", "sgt", "sle", "sge", "ult", "ugt", "ule", "uge":
		cmp := "slt"
		if strings.HasPrefix(in.Pred, "u") {
			cmp = "sltu"
		}
		// Emit a 64-bit unsigned less-than into t4.  The high words decide
		// first (signed or unsigned as requested); equal high words fall
		// back to an unsigned comparison of the low words.
		less := func(loA, hiA, loB, hiB string) {
			e.line("%s t4, %s, %s", cmp, hiA, hiB)
			e.line("xor t5, %s, %s", hiA, hiB)
			e.line("seqz t5, t5")
			e.line("sltu t6, %s, %s", loA, loB)
			e.line("and t5, t5, t6")
			e.line("or t4, t4, t5")
		}
		switch in.Pred {
		case "slt", "ult":
			less("q0", "t2", "q1", "t3")
			e.line("mv q0, t4")
		case "sgt", "ugt":
			less("q1", "t3", "q0", "t2")
			e.line("mv q0, t4")
		case "sle", "ule":
			less("q1", "t3", "q0", "t2")
			e.line("xori q0, t4, 1")
		case "sge", "uge":
			less("q0", "t2", "q1", "t3")
			e.line("xori q0, t4, 1")
		}
	default:
		return fmt.Errorf("unsupported 64-bit icmp %s", in.Pred)
	}
	return e.storeDst(in.Dst, "q0")
}

func (e *rv32) emitCast(in *Inst) error {
	src := in.Ops[0]
	dstTy := in.Ty
	srcSz := 4
	if in.SrcTy != nil {
		srcSz = in.SrcTy.Size()
	}
	dstSz := dstTy.Size()
	out := "q0"
	if r, ok := e.alloc[in.Dst]; ok {
		out = r
	}
	if bits, ok := floatBitcastConst(in); ok {
		if err := e.loadVal(Value{Kind: VInt, U: uint64(bits), I: int64(int32(bits))}, out); err != nil {
			return err
		}
		return e.storeDst(in.Dst, out)
	}
	if in.Op == "trunc" {
		if srcSz > 4 {
			if err := e.loadAggWord(src, 0, out); err != nil {
				return err
			}
		} else if err := e.loadVal(src, out); err != nil {
			return err
		}
		switch dstSz {
		case 1:
			e.line("andi %s, %s, 255", out, out)
		case 2:
			e.line("li q1, 65535")
			e.line("and %s, %s, q1", out, out)
		case 4:
		}
		return e.storeDst(in.Dst, out)
	}
	if srcSz > 4 && dstSz <= 4 {
		if err := e.loadAggWord(src, 0, out); err != nil {
			return err
		}
		return e.storeDst(in.Dst, out)
	}
	// zext / sext / bitcast / ptrtoint / inttoptr
	if err := e.loadVal(src, out); err != nil {
		return err
	}
	if in.Op == "sext" && srcSz < 4 {
		sh := uint(32 - srcSz*8)
		e.line("slli %s, %s, %d", out, out, sh)
		e.line("srai %s, %s, %d", out, out, sh)
	}
	if dstSz > 4 {
		off := e.slots[in.Dst]
		e.storeSlot(off, out)
		if in.Op == "sext" {
			e.line("srai q1, %s, 31", out)
			e.storeSlot(off+4, "q1")
		} else {
			e.storeSlot(off+4, "zero")
		}
		return nil
	}
	return e.storeDst(in.Dst, out)
}

func (e *rv32) emitSelect(in *Inst) error {
	out := "q0"
	if r, ok := e.alloc[in.Dst]; ok {
		out = r
	}
	if err := e.loadVal(in.Ops[0], "q0"); err != nil {
		return err
	}
	fl, tl := e.newLabel(), e.newLabel()
	done := e.newLabel()
	e.line("bnez q0, %s", tl)
	e.label(fl)
	if err := e.loadVal(in.Ops[2], out); err != nil {
		return err
	}
	e.line("j %s", done)
	e.label(tl)
	if err := e.loadVal(in.Ops[1], out); err != nil {
		return err
	}
	e.label(done)
	return e.storeDst(in.Dst, out)
}

var labelSeq int

func (e *rv32) newLabel() string {
	labelSeq++
	return fmt.Sprintf(".Ltmp%d", labelSeq)
}

func (e *rv32) emitBr(in *Inst) error {
	if len(in.Labels) == 1 {
		if err := e.emitPhiCopies(in.Labels[0], e.curBlockName()); err != nil {
			return err
		}
		e.line("j %s", blockLabel(e.fn, in.Labels[0]))
		return nil
	}
	cond, err := e.loadValTo(in.Ops[0], "q0")
	if err != nil {
		return err
	}
	tr := e.newLabel()
	e.line("bnez %s, %s", cond, tr)
	// false edge
	if err := e.emitPhiCopies(in.Labels[1], e.curBlockName()); err != nil {
		return err
	}
	e.line("j %s", blockLabel(e.fn, in.Labels[1]))
	e.label(tr)
	// true edge
	if err := e.emitPhiCopies(in.Labels[0], e.curBlockName()); err != nil {
		return err
	}
	e.line("j %s", blockLabel(e.fn, in.Labels[0]))
	return nil
}

func (e *rv32) emitSwitch(in *Inst) error {
	if in.Ty != nil && in.Ty.Size() > 4 {
		if err := e.loadPair(in.Ops[0], "q0", "t2"); err != nil {
			return err
		}
		for _, c := range in.Cases {
			lo := int64(int32(uint32(c.Val.U)))
			hi := int64(int32(uint32(c.Val.U >> 32)))
			e.line("li q1, %d", lo)
			e.line("xor q1, q0, q1")
			e.line("li t3, %d", hi)
			e.line("xor t3, t2, t3")
			e.line("or q1, q1, t3")
			e.line("beqz q1, %s", blockLabel(e.fn, c.Dest))
		}
	} else {
		cond, err := e.loadValTo(in.Ops[0], "q0")
		if err != nil {
			return err
		}
		if e.sizeLevel > 0 && !sameReg(cond, "q1") && e.emitRV32SwitchTable(in, cond) {
			return nil
		}
		for _, c := range in.Cases {
			e.line("li q1, %d", int64(int32(uint32(c.Val.U))))
			e.line("beq %s, q1, %s", cond, blockLabel(e.fn, c.Dest))
		}
	}
	if err := e.emitPhiCopies(in.Labels[0], e.curBlockName()); err != nil {
		return err
	}
	e.line("j %s", blockLabel(e.fn, in.Labels[0]))
	return nil
}

// emitRV32SwitchTable replaces a dense i32 switch compare chain with an inline
// 16-bit relative jump table.  All case destinations must be forward blocks in
// the same function; the table is emitted immediately after the indirect jump.
func (e *rv32) emitRV32SwitchTable(in *Inst, cond string) bool {
	if len(in.Cases) < 3 || len(in.Cases) > 256 {
		return false
	}
	curIdx := -1
	for i, b := range e.fn.Blocks {
		if b.Label == e.cur {
			curIdx = i
			break
		}
	}
	if curIdx < 0 {
		return false
	}
	blockIdx := map[string]int{}
	for i, b := range e.fn.Blocks {
		blockIdx[b.Label] = i
	}
	dests := map[int64]string{}
	var lo, hi int64
	for i, c := range in.Cases {
		v := int64(int32(uint32(c.Val.U)))
		if v < 0 {
			return false
		}
		if _, dup := dests[v]; dup {
			return false
		}
		if bi, ok := blockIdx[c.Dest]; !ok || bi <= curIdx {
			return false
		}
		dests[v] = blockLabel(e.fn, c.Dest)
		if i == 0 || v < lo {
			lo = v
		}
		if i == 0 || v > hi {
			hi = v
		}
	}
	if lo > 0x7fffffff {
		return false
	}
	span := hi - lo + 1
	if span <= 0 || span > 256 {
		return false
	}
	// Linear compare chain: roughly 6 bytes per case.  Table dispatch is about
	// 36 bytes of code plus two bytes per slot.
	if 2*int(span)+36 >= 6*len(in.Cases) {
		return false
	}
	def := e.newLabel()
	tbl := e.newLabel()
	if lo != 0 {
		e.line("li q1, %d", lo)
		e.line("sub q1, %s, q1", cond)
	} else {
		e.line("mv q1, %s", cond)
	}
	e.line("li t2, %d", span)
	e.line("bgeu q1, t2, %s", def)
	e.line("la t3, %s", tbl)
	e.line("slli q1, q1, 1")
	e.line("add t3, t3, q1")
	e.line("lh t4, 0(t3)")
	e.line("add t3, t3, t4")
	e.line("jalr zero, t3, 0")
	e.label(tbl)
	for i := int64(0); i < span; i++ {
		dest := def
		if d, ok := dests[lo+i]; ok {
			dest = d
		}
		e.line(".rvtblword %s", dest)
	}
	e.label(def)
	if err := e.emitPhiCopies(in.Labels[0], e.curBlockName()); err != nil {
		return false
	}
	e.line("j %s", blockLabel(e.fn, in.Labels[0]))
	return true
}

func (e *rv32) curBlockName() string {
	if e.cur == "" {
		return ""
	}
	return e.cur
}

func (e *rv32) emitPhiCopies(dest, pred string) error {
	var blk *Block
	for _, b := range e.fn.Blocks {
		if b.Label == dest {
			blk = b
			break
		}
	}
	if blk == nil {
		return nil
	}
	var phis []*Inst
	for _, in := range blk.Insts {
		if in.Op == "phi" {
			phis = append(phis, in)
		}
	}
	if len(phis) == 0 {
		return nil
	}
	// Load every incoming value into its temporary first; the sources may
	// include the phi destinations themselves.
	wordsOf := func(in *Inst) int {
		if in.Ty == nil {
			return 1
		}
		return words(in.Ty)
	}
	for _, in := range phis {
		idx := -1
		for i, l := range in.Labels {
			if l == pred {
				idx = i
				break
			}
		}
		if idx < 0 {
			continue
		}
		nw := wordsOf(in)
		if nw <= 1 {
			if err := e.loadVal(in.Ops[idx], "q0"); err != nil {
				return err
			}
			e.storeSlot(e.phiTmp[in.Dst], "q0")
			continue
		}
		for w := 0; w < nw; w++ {
			if err := e.loadAggWord(in.Ops[idx], w, "q0"); err != nil {
				return err
			}
			e.storeSlot(e.phiTmp[in.Dst]+w*4, "q0")
		}
	}
	for _, in := range phis {
		nw := wordsOf(in)
		if nw <= 1 {
			if r := e.alloc[in.Dst]; r != "" {
				e.loadSlot(e.phiTmp[in.Dst], r)
				continue
			}
			e.loadSlot(e.phiTmp[in.Dst], "q0")
			e.storeSlot(e.slots[in.Dst], "q0")
			continue
		}
		for w := 0; w < nw; w++ {
			e.loadSlot(e.phiTmp[in.Dst]+w*4, "q0")
			e.storeSlot(e.slots[in.Dst]+w*4, "q0")
		}
	}
	return nil
}

func (e *rv32) emitCall(in *Inst) error {
	name := in.Callee
	if strings.HasPrefix(name, "llvm.") {
		return e.emitIntrinsic(in)
	}
	// Place stack arguments first (at sp).
	// Compute register/stack placement.
	type place struct {
		reg  int
		word int
	}
	places := make([]place, len(in.Ops))
	sret := sretType(in.Ty)
	ri := 0
	if sret {
		ri = 1
	}
	sw := 0
	for i, ty := range in.OpTys {
		w := words(ty)
		if w == 2 && ri&1 == 1 {
			ri++
		}
		if ri+w <= 8 && ri < 8 {
			places[i] = place{reg: ri, word: -1}
			ri += w
		} else {
			if w == 2 && sw&1 == 1 {
				sw++
			}
			places[i] = place{reg: -1, word: sw}
			sw += w
		}
	}
	// Store stack arguments.
	for i, v := range in.Ops {
		p := places[i]
		if p.reg >= 0 {
			continue
		}
		ty := in.OpTys[i]
		if ty.Size() > 4 {
			for w := 0; w < words(ty); w++ {
				if err := e.loadAggWord(v, w, "q0"); err != nil {
					return err
				}
				e.storeSlotKeep(p.word*4+w*4, "q0")
			}
		} else {
			if err := e.loadVal(v, "q0"); err != nil {
				return err
			}
			e.storeSlotKeep(p.word*4, "q0")
		}
	}
	// Load register arguments.
	for i, v := range in.Ops {
		p := places[i]
		if p.reg < 0 {
			continue
		}
		ty := in.OpTys[i]
		if ty.Size() > 4 {
			for w := 0; w < words(ty); w++ {
				if err := e.loadAggWord(v, w, fmt.Sprintf("a%d", p.reg+w)); err != nil {
					return err
				}
			}
		} else if err := e.loadVal(v, fmt.Sprintf("a%d", p.reg)); err != nil {
			return err
		}
	}
	if sret {
		if in.Dst == "" {
			return fmt.Errorf("sret call %s without destination", name)
		}
		e.addrSp(e.slots[in.Dst], "a0")
	}
	if in.Tail && !in.Indirect && sw == 0 && !sret {
		// Restore the current frame and jump: the callee returns directly to
		// our caller.  Arguments are in a0-a7, which the restore does not
		// touch; the callee's result is already in a0 (or a0/a1).
		e.emitEpilogueRestore()
		e.line("j %s", name)
		return nil
	}
	if in.Indirect {
		// a4/a5 may be argument 4/5 here (q0/q1 are those physical
		// registers), so use a plain temporary for the call target.
		if err := e.loadVal(Value{Kind: VLocal, Name: in.Callee}, "t2"); err != nil {
			return err
		}
		e.line("jalr ra, t2, 0")
	} else {
		if e.sizeLevel > 0 {
			var args []string
			for i, v := range in.Ops {
				_ = v
				p := places[i]
				if p.reg < 0 {
					continue
				}
				nw := 1
				if in.OpTys[i] != nil {
					nw = words(in.OpTys[i])
				}
				for w := 0; w < nw; w++ {
					args = append(args, fmt.Sprintf("a%d", p.reg+w))
				}
			}
			if sret {
				args = append(args, "a0")
			}
			e.line("call %s # goc32args=%s", name, strings.Join(args, ","))
		} else {
			e.line("call %s", name)
		}
	}
	if in.Dst != "" && in.Ty != nil && in.Ty.Kind != KVoid {
		if sret {
			// The callee wrote the aggregate straight into this slot.
		} else if in.Ty.Size() <= 4 && in.Ty.Kind != KStruct && in.Ty.Kind != KArray &&
			!e.cross[in.Dst] && e.lastUse[in.Dst] > e.instIdx {
			// A result consumed later in the same block can stay in a0 instead of
			// taking the store+load round trip, as long as no intervening call
			// clobbers a0.  (Blocks containing calls are not block-allocated, so
			// no non-call instruction writes a0.)
			if e.a0PreservedUntil(e.lastUse[in.Dst]) {
				e.regAlias[in.Dst] = "a0"
				return nil
			}
		}
		if sret {
			return nil
		}
		if in.Ty.Size() > 4 {
			off := e.slots[in.Dst]
			e.storeSlot(off, "a0")
			e.storeSlot(off+4, "a1")
		} else {
			e.storeSlot(e.slots[in.Dst], "a0")
		}
	}
	return nil
}

// a0PreservedUntil reports whether no call in the current block between the
// current instruction and end can clobber a0.
func (e *rv32) a0PreservedUntil(end int) bool {
	if e.curInsts == nil {
		return false
	}
	if end >= len(e.curInsts) {
		end = len(e.curInsts) - 1
	}
	for k := e.instIdx + 1; k <= end; k++ {
		if e.curInsts[k].Op == "call" {
			return false
		}
	}
	return true
}

func words(t *Type) int {
	if t == nil {
		return 1
	}
	w := (t.Size() + 3) / 4
	if w < 1 {
		w = 1
	}
	return w
}

// sretType reports a return type that is passed back through a hidden
// destination pointer: an aggregate wider than two words (RV32: >8 bytes).
func sretType(t *Type) bool {
	return t != nil && t.Kind != KVoid && t.Size() > 8
}

// loadAggWord loads word w of an aggregate SSA value into reg.
// loadAggWord loads word w of an aggregate or 64-bit scalar SSA value into
// reg.  VInt constants carry the full 64-bit bit pattern in U, so their low
// and high words are materialised directly instead of going through a 32-bit
// local slot.
func (e *rv32) loadAggWord(v Value, w int, reg string) error {
	switch v.Kind {
	case VLocal:
		if w == 0 {
			if src, ok := e.alloc[v.Name]; ok {
				if src != reg {
					e.line("mv %s, %s", reg, src)
				}
				return nil
			}
			if src, ok := e.paramReg[v.Name]; ok {
				if src != reg {
					e.line("mv %s, %s", reg, src)
				}
				return nil
			}
			if src, ok := e.regAlias[v.Name]; ok {
				if src != reg {
					e.line("mv %s, %s", reg, src)
				}
				return nil
			}
			if off, ok := e.allocas[v.Name]; ok {
				e.addrSp(off, reg)
				return nil
			}
		}
		off, ok := e.slots[v.Name]
		if !ok {
			return fmt.Errorf("aggregate word from unknown local %%%s", v.Name)
		}
		e.loadSlot(off+w*4, reg)
		return nil
	case VInt:
		word := int64(int32(uint32(v.U >> uint(w*32))))
		e.line("li %s, %d", reg, word)
		return nil
	case VBool:
		if w == 0 {
			e.line("li %s, %d", reg, v.U&1)
		} else {
			e.line("li %s, 0", reg)
		}
		return nil
	case VNull, VUndef:
		e.line("li %s, 0", reg)
		return nil
	}
	return fmt.Errorf("aggregate word from non-local %s", v.String())
}

func callStackWords(in *Inst) int {
	ri := 0
	if sretType(in.Ty) {
		ri = 1
	}
	sw := 0
	for _, ty := range in.OpTys {
		w := words(ty)
		if w == 2 && ri&1 == 1 {
			ri++
		}
		if ri+w <= 8 && ri < 8 {
			ri += w
		} else {
			if w == 2 && sw&1 == 1 {
				sw++
			}
			sw += w
		}
	}
	return sw
}

func (e *rv32) emitIntrinsic(in *Inst) error {
	switch {
	case in.Callee == "llvm.goc.inlineasm":
		if len(in.Ops) == 0 {
			return fmt.Errorf("inline asm without template")
		}
		tmpl, err := inlineAsmTemplate(e.m, in.Ops[0])
		if err != nil {
			return err
		}
		writeInlineAsm(&e.b, tmpl)
		return nil
	case strings.HasPrefix(in.Callee, "llvm.va_start"):
		// The argument is the address of the va_list object. It points at
		// the first variadic slot: the register save area at the top of the
		// frame, or the caller's stack arguments immediately above it.
		if err := e.loadVal(in.Ops[0], "q1"); err != nil {
			return err
		}
		if e.nFixed < 8 {
			e.addrSp(e.saveOff+e.nFixed*4, "q0")
		} else {
			e.addrSp(e.frame+(e.nFixed-8)*4, "q0")
		}
		e.line("sw q0, 0(q1)")
		return nil
	case strings.HasPrefix(in.Callee, "llvm.va_end"):
		return nil
	case strings.HasPrefix(in.Callee, "llvm.va_copy"):
		if err := e.loadVal(in.Ops[0], "q0"); err != nil {
			return err
		}
		if err := e.loadVal(in.Ops[1], "q1"); err != nil {
			return err
		}
		e.line("lw t2, 0(q1)")
		e.line("sw t2, 0(q0)")
		return nil
	case strings.HasPrefix(in.Callee, "llvm.memcpy"), strings.HasPrefix(in.Callee, "llvm.memmove"):
		if len(in.Ops) < 3 {
			return fmt.Errorf("memcpy with %d args", len(in.Ops))
		}
		if err := e.loadVal(in.Ops[0], "a0"); err != nil {
			return err
		}
		if err := e.loadVal(in.Ops[1], "a1"); err != nil {
			return err
		}
		if err := e.loadVal(in.Ops[2], "a2"); err != nil {
			return err
		}
		e.line("call memcpy")
		return nil
	case strings.HasPrefix(in.Callee, "llvm.memset"):
		if len(in.Ops) < 3 {
			return fmt.Errorf("memset with %d args", len(in.Ops))
		}
		if err := e.loadVal(in.Ops[0], "a0"); err != nil {
			return err
		}
		if err := e.loadVal(in.Ops[1], "a1"); err != nil {
			return err
		}
		if err := e.loadVal(in.Ops[2], "a2"); err != nil {
			return err
		}
		e.line("call memset")
		return nil
	}
	// Unknown intrinsic: return zero.
	if in.Dst != "" {
		e.line("li q0, 0")
		return e.storeDst(in.Dst, "q0")
	}
	return nil
}
