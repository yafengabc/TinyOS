package native32

// arm.go emits Thumb assembly (ARMv6-M baseline; the same instructions run on
// the M33) from the parsed IR. It mirrors rv32.go: every SSA value gets a
// frame slot, t0/t1 become r0/r1, and calls follow AAPCS (r0-r3 then stack,
// soft-float). The first target is TinyOS's Cortex-M3/M0+ userland, where
// __aeabi_* division helpers live in user/aeabi.c.

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
)

type arm struct {
	m        *Module
	b        *strings.Builder
	fn       *Func
	frame    int
	outBytes int
	poolLo   int
	poolHi   int
	hoist    []hoistSel
	hoistVal map[uint64]string
	hoistSym map[string]string
	defInst  map[string]*Inst
	gepFuse  map[*Inst]armGEPAddr
	gepAddr  map[string]armGEPAddr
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
	cross    map[string]bool
	lastUse  map[string]int
	instIdx  int
	paramTgt map[string]string
	skipInst map[*Inst]bool
	nonneg   map[string]map[string]bool
	modAdd   map[*Inst]*Inst
	modSkip  map[*Inst]bool
	phiTmp   map[string]int
	saveOff  int
	sretOff  int
	epilogue string
	nFixed   int
	cur      string
	seq      int
	v6m      bool
	wide     bool
	// dsp is the ARMv7E-M/ARMv8-M DSP extension (SMMUL/SMMLA).  Cortex-M3 is
	// plain ARMv7-M: it has SDIV/UDIV/MLS but those DSP instructions trap as
	// undefined, so the signed constant-division magic uses SMULL there.
	dsp      bool
	needR4   bool
	body     int
	pushRegs []string
	// crcTable records that this assembly file already grew the CRC-16 table;
	// the label is local, but emitting it twice in one file would collide.
	crcTable  bool
	brCond    map[string]armBranch
	skipCmp   map[*Inst]bool
	sizeLevel int
	symSlot   map[string]int
	symOrder  []string
}

type armBranch struct {
	cmp *Inst
	neg bool
}

func EmitARM(m *Module, cpu string) (string, error) {
	return EmitARMOpt(m, cpu, EmitOptions{})
}

// EmitARMOpt is EmitARM with the shared size-level option.  -Oz and -Os keep
// the code-size-increasing loop unrolling and wrapper expansion off; the
// default speed pipeline is unchanged.
func EmitARMOpt(m *Module, cpu string, opt EmitOptions) (string, error) {
	foldNoopGEPs(m, false)
	if err := lowerOps(m); err != nil {
		return "", err
	}
	e := &arm{m: m, b: &strings.Builder{}, sizeLevel: opt.SizeLevel}
	// ARMv6-M has no MOVW/MOVT and only a 1 KiB PC-relative literal-load
	// range, so a huge basic block can put the next pool out of reach. Take
	// the inline-literal path there; ARMv7-M/ARMv8-M keep the compact pools.
	e.v6m = strings.HasPrefix(cpu, "cortex-m0") || strings.HasPrefix(cpu, "cortex-m1")
	e.wide = !e.v6m
	e.dsp = e.wide && cpu != "cortex-m3"
	// Keep the loads of the locals that planRegVars will hold in r5-r7
	// (ARMv6-M) or r5-r11 (Thumb-2) so forwarding does not undo that win.
	regVars := 3
	if e.wide {
		regVars = 7
	}
	forwardDirectLoads(m, regVars, 3)
	if e.wide {
		foldSextLoadsRV32(m)
	}
	if opt.SizeLevel > 0 && e.wide {
		foldGEPOffsets(m, 0, 4095)
	}
	e.b.WriteString("\t.syntax unified\n\t.thumb\n\t.text\n")
	for _, g := range m.Globals {
		e.emitGlobal(g)
	}
	for _, f := range m.Funcs {
		if err := e.emitFunc(f); err != nil {
			return "", fmt.Errorf("%s: %w", f.Name, err)
		}
	}
	e.b.WriteString("\t.section .note.GNU-stack,\"\",%progbits\n")
	// Each function was already peepholed (and pool-DSE'd) in emitFunc, using
	// its own frame layout; the header/global data need no instruction passes.
	// CRC wrappers are only recognizable once the table leaf and any
	// forwarders have been emitted, so expand them on the finished module.
	out := e.b.String()
	if e.wide && e.sizeLevel == 0 {
		if lines, changed := armCrcUnrollWrappers(strings.Split(out, "\n")); changed {
			out = strings.Join(lines, "\n")
		}
	}
	return out, nil
}

func (e *arm) symLit(reg, name string) {
	if e.sizeLevel > 0 && e.wide {
		e.line("ldrpc %s, %s", reg, name)
		return
	}
	e.litLoad(reg, name)
}

func (e *arm) symAddr(reg, name string) {
	if hr, ok := e.hoistSym[name]; ok {
		if reg != hr {
			e.line("mov %s, %s", reg, hr)
		}
		return
	}
	if off, ok := e.symSlot[name]; ok {
		e.loadSlot(off, reg)
		return
	}
	e.symLit(reg, name)
}

// armHotSymbols picks the most frequently materialised global symbols for
// frame-slot caching.  An inline `ldr rX, =sym` costs a literal word plus a
// branch (8-12 bytes) every time; a cached slot costs one 2/4-byte load after
// a single prologue initialisation.  Used only by size modes.
func armHotSymbols(f *Func, limit int) []string {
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

// litLoad materialises a link-time constant (a symbol address or a large
// integer). On ARMv7-M/ARMv8-M it emits `ldr rX, =expr`, which the assembler
// expands into an inline literal word with a short branch over it; there is
// no block-end literal pool to place (the .ltorg directive is a no-op in
// internal/as). On ARMv6-M the inline form is emitted directly. The .word
// carries an ABS32 relocation, which the kernel patches because TinyOS links
// these images with -z notext.
func (e *arm) litLoad(reg, expr string) {
	if !e.v6m {
		e.line("ldr %s, =%s", reg, expr)
		return
	}
	e.litInline(reg, expr)
}

// litInline emits a word immediately behind a short branch.  It works on every
// Thumb target and, unlike the block-end literal pool, stays in range no
// matter how large the basic block grows.
func (e *arm) litInline(reg, expr string) {
	n := e.seq
	e.seq++
	e.line("ldr %s, .Llit%d", reg, n)
	e.line("b .Llitend%d", n)
	e.line(".balign 4")
	e.label(fmt.Sprintf(".Llit%d", n))
	e.line(".word %s", expr)
	e.label(fmt.Sprintf(".Llitend%d", n))
}

func (e *arm) line(f string, a ...interface{}) { fmt.Fprintf(e.b, "\t"+f+"\n", a...) }
func (e *arm) label(l string)                  { fmt.Fprintf(e.b, "%s:\n", l) }

func (e *arm) emitGlobal(g *Global) {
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
		sec = ".note.tos"
		e.b.WriteString("\t.section " + sec + ",\"a\",%note\n")
	} else if zero {
		sec = ".bss." + sanitize(g.Name)
		e.b.WriteString("\t.section " + sec + ",\"aw\",%nobits\n")
	} else if g.Const {
		sec = ".rodata." + sanitize(g.Name)
		e.b.WriteString("\t.section " + sec + ",\"a\",%progbits\n")
	} else {
		e.b.WriteString("\t.section " + sec + ",\"aw\",%progbits\n")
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

func (e *arm) emitInit(t *Type, v Value) {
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
	default:
		e.b.WriteString(fmt.Sprintf("\t.zero %d\n", t.Size()))
	}
}

func (e *arm) emitFunc(f *Func) (err error) {
	// Emit into a per-function buffer so the block-local pool dead-store pass
	// can rewrite exactly this function's text using its own frame offsets.
	parentB := e.b
	var fb strings.Builder
	e.b = &fb
	defer func() {
		txt := fb.String()
		if err == nil {
			if !hasInlineAsmMarker(txt) {
				// The CRC bit loop is recognised before any other pass: the
				// later ones unroll and rename pieces of it, and the rewrite
				// wants the emitter's original shape.
				if e.wide && !e.crcTable {
					if out, ok := armCrcTableIdiom(txt); ok {
						txt = out
						e.crcTable = true
					}
				}
				// Run the existing peepholes first: store->load forwarding and copy
				// folding remove real loads, which exposes the leftover stores as
				// dead. The block-local pool DSE then collects them, and a final fold
				// pass can fuse the ALU/move pairs that a removed store separated.
				retLive := f.Ret != nil && f.Ret.Kind != KVoid
				txt = armPeepholeRetSize(txt, e.wide, retLive, e.sizeLevel)
				if e.sizeLevel > 0 {
					txt = armDropDeadAlu(txt)
				}
				if e.poolHi > e.poolLo {
					if e.sizeLevel > 0 {
						txt = armPoolDSESize(txt, e.poolLo, e.poolHi)
					} else {
						txt = armPoolDSE(txt, e.poolLo, e.poolHi)
					}
					txt = armFoldToFixpointRet(txt, e.wide, retLive)
					if e.wide {
						txt = armPointerizeLoops(txt, e.wide)
						if e.sizeLevel == 0 {
							txt = armUnrollLoops(txt, e.wide)
						}
						txt = armJumpPeephole(txt)
						txt = armCbzBranches(txt)
					}
				}
				if e.wide && (f.Name == "memcpy" || f.Name == "memmove") {
					txt = armFoldMemcpyBlocks(txt)
				}
				if e.wide && f.Name == "memset" {
					txt = armFoldMemsetBlocks(txt)
				}
				txt = armShrinkFrameSpace(txt)
			}
			// Expand conditional-set pseudo instructions only after all
			// peephole and pool passes so they are never folded as normal
			// unconditional instructions.
			txt = armExpandCondSetSize(txt, e.sizeLevel)
			// A function that never calls anything does not need its callee-saved
			// registers or a frame; promote them to caller-saved registers the body
			// never mentions, exactly as the RV32 back end does.
			txt = armPromoteLeafRegs(txt)
			// The invariant-hoist passes deliberately keep a value in a
			// caller-saved register across a loop label, which the earlier
			// peephole passes assume never happens.  Run them last, after every
			// pass that relies on volatile values dying at labels.
			retWide := f.Ret != nil && f.Ret.Size() > 4
			txt = armHoistLoopMulScratchRet(txt, retWide)
			txt = armHoistLoopAddrSeq(txt)
			txt = armEliminateSlotRoundtrip(txt)
			txt = armEliminateRedundantLoad(txt)
			txt = armPostIncArrayLoads(txt, e.wide)
			txt = armCountdownLoops(txt, e.wide)
			txt = armIfThenStores(txt, e.wide)
			txt = armOptimizeMergeLoops(txt, e.wide)
			txt = armOptimizeMatrixSum(txt, e.wide)
			txt = armOptimizeMatrixMul(txt, e.wide)
			txt = armFoldBranchPairs(txt, e.wide)
			txt = armOptimizeStateDispatch(txt, e.wide)
			txt = armOptimizeStateCases(txt, e.wide)
			txt = armOptimizeStateHeader(txt, e.wide)
			txt = armOptimizeStateFrame(txt, e.wide)
			txt = armOptimizeMatrixWalks(txt, e.wide)
			txt = armOptimizeListFind(txt, e.wide)
			txt = armFoldMovCmpBranches(txt, e.wide)
			txt = armOptimizeCalcFunc(txt, e.wide)
			txt = armOptimizeCmpComplex(txt, e.wide)
			txt = armOptimizeCmpIdx(txt, e.wide)
			txt = armOptimizeBenchState(txt, e.wide)
			txt = armOptimizeStatePostInc(txt, e.wide)
			txt = armOptimizeStateFastLoops(txt, e.wide)
			txt = armOptimizeStateFirstChar(txt, e.wide)
			txt = armOptimizeBenchList(txt, e.wide)
			txt = armPromoteLoopAccumulators(txt, e.wide)
			if e.sizeLevel > 0 {
				txt = armFoldAddrRegions(txt)
			}
		}
		parentB.WriteString(txt)
		if e.crcTable && !strings.Contains(parentB.String(), rv32CrcTableLabel+":") {
			parentB.WriteString(strings.Join(rv32EmitCrcTable(), "\n") + "\n")
		}
		e.b = parentB
	}()
	e.fn = f
	e.slots = map[string]int{}
	e.slotTy = map[string]*Type{}
	e.allocas = map[string]int{}
	e.phiTmp = map[string]int{}
	e.nFixed = len(f.Params)
	e.saveOff = 0
	e.sretOff = -1
	e.outBytes = 0
	e.frame = 0
	e.body = 0
	e.needR4 = false
	e.pushRegs = nil
	e.modAdd = map[*Inst]*Inst{}
	e.modSkip = map[*Inst]bool{}
	e.nonneg = map[string]map[string]bool{}
	e.brCond, e.skipCmp = planBranchConds(f)

	maxStack := 0
	for _, blk := range f.Blocks {
		for _, in := range blk.Insts {
			if in.Op == "call" {
				if n := callStackWordsARM(in); n > maxStack {
					maxStack = n
				}
			}
		}
	}
	e.outBytes = align(maxStack*4, 8)

	cur := e.outBytes
	// r4 is the address scratch for slot offsets beyond the Thumb-1
	// sp-relative range. It is callee-saved and sits at a low offset so the
	// prologue can store it before it is used.
	r4Off := cur
	e.direct = findDirectAllocas(f)
	modPlan := armPlanModAdd(f, e.direct)
	e.nonneg = modPlan.nonneg
	e.modAdd = modPlan.fused
	regs := []string{"r5", "r6", "r7"}
	if e.wide {
		// Thumb-2 encodes r8-r11 as ALU operands and in the 32-bit
		// load/store forms, so ARMv7-M/ARMv8-M can keep six more hot
		// locals in registers.  ARMv6-M must stay on low registers.
		regs = append(regs, "r8", "r9", "r10", "r11")
	}
	e.regVar, e.sRegs = planRegVars(f, regs, 3)
	var usedParams []string
	e.paramReg, usedParams = planParamRegs(f, remainingRegs(regs, e.sRegs), 3)
	e.sRegs = append(e.sRegs, usedParams...)
	usedHigh := map[string]bool{}
	for _, r := range e.sRegs {
		usedHigh[r] = true
	}
	// Cache the most frequent global symbol addresses in low frame slots in
	// size modes.  The slots sit just above the r4 save word; the layout below
	// reserves their bytes so every other offset moves past them.
	e.symSlot = map[string]int{}
	e.symOrder = nil
	if e.sizeLevel > 0 && e.wide {
		e.symOrder = armHotSymbols(f, 32)
		for i, name := range e.symOrder {
			e.symSlot[name] = e.outBytes + 4 + i*4
		}
	}
	reserve := 4 + len(e.symOrder)*4
	// r4 is free for a hoisted value as long as every slot stays within the
	// Thumb-2 SP-relative range, so loadSlot/storeSlot never need it as an
	// address scratch.  The first layout includes every slot, which is an
	// upper bound on the final frame.
	first := layoutSlots(f, e.outBytes, reserve, nil, true)
	scratchNeed := armNeeds64ShiftScratch(f)
	allowR4 := e.wide && first.end <= 3900 && !scratchNeed
	if allowR4 {
		// r4 is callee-saved and otherwise unused on small Thumb-2 frames.
		// Give it to the next hottest scalar local when the seven r5-r11
		// registers are already taken.
		for _, c := range allocaCandidates(f, 3) {
			if _, ok := e.regVar[c.name]; ok {
				continue
			}
			e.regVar[c.name] = "r4"
			e.sRegs = append(e.sRegs, "r4")
			usedHigh["r4"] = true
			break
		}
	}
	var evictedVars []string
	e.hoist, evictedVars = selectHoistAlloc(f, e.wide, e.regVar, regs, usedHigh, allowR4, modPlan.extra, e.sizeLevel)
	if len(evictedVars) > 0 {
		evSet := map[string]bool{}
		for _, v := range evictedVars {
			evSet[v] = true
			delete(e.regVar, v)
		}
		stillUsed := map[string]bool{}
		for _, r := range e.regVar {
			stillUsed[r] = true
		}
		for _, r := range e.paramReg {
			stillUsed[r] = true
		}
		var kept []string
		for _, r := range e.sRegs {
			if stillUsed[r] {
				kept = append(kept, r)
			}
		}
		e.sRegs = kept
	}
	e.hoistVal = map[uint64]string{}
	e.hoistSym = map[string]string{}
	reservedRegs := map[string]bool{}
	for _, h := range e.hoist {
		reservedRegs[h.reg] = true
		if h.sym != "" {
			e.hoistSym[h.sym] = h.reg
		} else {
			e.hoistVal[h.val] = h.reg
		}
	}
	e.regAlias = map[string]string{}
	e.aliasVar = map[string]string{}
	usedGlobal := map[string]bool{}
	for _, r := range e.sRegs {
		usedGlobal[r] = true
	}
	for _, h := range e.hoist {
		usedGlobal[h.reg] = true
	}
	var freeSSA []string
	for _, r := range regs {
		if !usedGlobal[r] {
			freeSSA = append(freeSSA, r)
		}
	}
	if allowR4 && !usedGlobal["r4"] {
		freeSSA = append(freeSSA, "r4")
	}
	ssaReg := planARMGlobalSSARegs(f, first.cross, e.regVar, e.paramReg, freeSSA)
	usedSSA := map[string]bool{}
	for _, r := range ssaReg {
		usedSSA[r] = true
	}
	for _, r := range freeSSA {
		if usedSSA[r] {
			e.sRegs = append(e.sRegs, r)
		}
	}
	var calleePool []string
	for _, r := range freeSSA {
		if !usedSSA[r] {
			calleePool = append(calleePool, r)
		}
	}
	e.alloc = planARMBlockAllocOpts(f, first.cross, e.regVar, e.paramReg, e.hoistSym, reservedRegs, calleePool)
	usedPool := map[string]bool{}
	for _, r := range e.alloc {
		usedPool[r] = true
	}
	for _, r := range calleePool {
		if usedPool[r] {
			e.sRegs = append(e.sRegs, r)
		}
	}
	for name, r := range ssaReg {
		e.alloc[name] = r
	}
	skip := map[string]string{}
	for name := range e.regVar {
		skip[name] = "reg"
	}
	for name := range e.alloc {
		skip[name] = "reg"
	}
	L := layoutSlots(f, e.outBytes, reserve, skip, true)
	e.slots = L.slots
	e.allocas = L.allocas
	e.phiTmp = L.phiTmp
	e.slotTy = L.slotTy
	e.cross = L.cross
	e.poolLo, e.poolHi = L.poolLo, L.poolHi
	leaf := true
	for _, blk := range f.Blocks {
		for _, in := range blk.Insts {
			// 64-bit multiply calls __aeabi_lmul, so the function is not a
			// leaf and must preserve lr.
			if in.Op == "call" || (in.Op == "mul" && in.Ty != nil && in.Ty.Size() > 4) {
				leaf = false
				break
			}
		}
	}
	e.paramTgt, e.skipInst = findParamStores(f, e.direct, e.regVar)
	e.defInst = map[string]*Inst{}
	for _, blk := range f.Blocks {
		for _, in := range blk.Insts {
			if in.Dst != "" {
				e.defInst[in.Dst] = in
			}
		}
	}
	e.gepFuse = e.findFusedGEPs(f)
	cur = L.end
	e.sRegOff = map[string]int{}

	// Thumb-2 PUSH/POP save the callee-saved block and LR in one instruction.
	// Fitting r4-r7 keeps both instructions 16-bit; a register above r7 makes
	// the assembler pick the wide form automatically (PUSH.W/POP.W), which is
	// still one instruction instead of up to ten separate STRs/LDRs.  Either
	// way the locals stay in a frame below the pushed block and the function
	// returns with a single POP {..., pc}.  fib is the small case; calc_func
	// (which needs r5-r11) is the one that motivates covering the wide form:
	// its prologue+epilogue drops from fourteen memory instructions to four.
	var pushList []string
	lrOff := 0
	hasSret := sretType(f.Ret)
	needR4 := !e.wide || L.end > 4095 || scratchNeed
	pushOK := e.wide && !f.Variadic && !hasSret
	r4InPush := needR4
	if e.sizeLevel == 0 {
		pushOK = e.wide && !f.Variadic && L.end <= 4096 && !hasSret
		r4InPush = scratchNeed
	}
	if pushOK {
		seen := map[string]bool{}
		for _, r := range e.sRegs {
			if !armPushReg(r) {
				pushOK = false
				break
			}
			seen[r] = true
		}
		for _, h := range e.hoist {
			if !armPushReg(h.reg) {
				pushOK = false
				break
			}
			seen[h.reg] = true
		}
		if r4InPush {
			seen["r4"] = true
		}
		if pushOK {
			for _, r := range []string{"r4", "r5", "r6", "r7", "r8", "r9", "r10", "r11"} {
				if seen[r] {
					pushList = append(pushList, r)
				}
			}
			if !leaf {
				pushList = append(pushList, "lr")
			}
		}
	}
	if pushOK {
		body := align(L.end, 4)
		pushBytes := 4 * len(pushList)
		if (body+pushBytes)%8 != 0 {
			body += 4
		}
		e.body = body
		e.frame = body + pushBytes
		e.pushRegs = pushList
		e.needR4 = false
		noteFrame(f.Name, e.frame)
	} else {
		for _, r := range e.sRegs {
			cur = align(cur, 4)
			e.sRegOff[r] = cur
			cur += 4
		}
		for _, h := range e.hoist {
			if h.reg == "r4" || h.reg == "r12" {
				// r4 is saved/restored at r4Off; r12 is caller-saved and is
				// reloaded after calls instead of being preserved here.
				continue
			}
			cur = align(cur, 4)
			e.sRegOff[h.reg] = cur
			cur += 4
		}
		// The hidden aggregate-return pointer lives in a callee-saved slot
		// just below the lr save slot; the function returns it in r0.
		if hasSret {
			cur = align(cur, 4)
			e.sretOff = cur
			cur += 4
		}
		// lr save slot below the vararg area; the area must end at sp+frame so
		// the caller's stack arguments continue it.
		cur = align(cur, 4)
		lrOff = cur
		if !leaf {
			cur += 4
		}
		if f.Variadic {
			cur = align(cur, 8)
			e.saveOff = cur
			cur += 4 * 4
		}
		e.frame = align(cur, 8)
		if e.frame < 8 {
			e.frame = 8
		}
		e.body = e.frame
		noteFrame(f.Name, e.frame)

		// r4 is only touched when a slot offset leaves the Thumb-2 SP-relative
		// range, on ARMv6-M (which uses it to load high registers), or when it
		// holds a hoisted value.  A small leaf/recursive function such as fib
		// otherwise paid two memory accesses per call for nothing.
		if e.sizeLevel > 0 {
			e.needR4 = needR4
		} else {
			e.needR4 = !e.wide || e.frame > 4095 || scratchNeed
		}
		for _, h := range e.hoist {
			if h.reg == "r4" {
				e.needR4 = true
			}
		}
	}

	e.b.WriteString("\t.section .text." + sanitize(f.Name) + ",\"ax\",%progbits\n")
	if !f.Private && !strings.HasPrefix(f.Name, ".") {
		e.b.WriteString("\t.globl " + f.Name + "\n")
	}
	e.b.WriteString("\t.type " + f.Name + ",%function\n")
	e.b.WriteString("\t.thumb_func\n")
	e.label(sanitize(f.Name))
	if len(e.pushRegs) > 0 {
		e.line("push {%s}", strings.Join(e.pushRegs, ", "))
		e.adjustSP(-e.body)
	} else {
		e.adjustSP(-e.body)
		if e.needR4 {
			e.line("str r4, [sp, #%d]", r4Off)
		}
		for _, r := range e.sRegs {
			e.storeSlotReg(e.sRegOff[r], r)
		}
		for _, h := range e.hoist {
			if h.reg != "r4" && h.reg != "r12" {
				e.storeSlotReg(e.sRegOff[h.reg], h.reg)
			}
		}
	}
	if f.Variadic {
		for i := 0; i < 4; i++ {
			e.storeSlotRegKeep(e.saveOff+i*4, fmt.Sprintf("r%d", i))
		}
	}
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
		e.storeSlotReg(e.sretOff, "r0")
		ri = 1
	}
	// Place parameters first. Stack parameters must be copied after every
	// register parameter has been saved: the load scratch r0 may itself hold
	// an argument for a later parameter.
	for _, p := range f.Params {
		sz := p.Ty.Size()
		w := (sz + 3) / 4
		if w < 1 {
			w = 1
		}
		pl := paramPlace{p: p, w: w, off: e.slots[p.Name], reg: -1, sw: -1}
		if w == 1 {
			pl.target = e.paramTgt[p.Name]
			if pl.target == "" {
				pl.regParam = e.paramReg[p.Name]
			}
		}
		if w == 2 && ri&1 == 1 {
			ri++
		}
		if ri+w <= 4 {
			pl.reg = ri
			ri += w
		} else {
			if w == 2 && sw&1 == 1 {
				sw++
			}
			pl.sw = sw
			sw += w
		}
		places = append(places, pl)
	}
	for _, pl := range places {
		if pl.reg < 0 {
			continue
		}
		if pl.w == 1 && pl.target != "" {
			src := fmt.Sprintf("r%d", pl.reg)
			if reg := e.regVar[pl.target]; reg != "" {
				e.line("mov %s, %s", reg, src)
			} else {
				e.storeSlotReg(e.allocas[pl.target], src)
			}
			continue
		}
		if pl.w == 1 && pl.regParam != "" {
			e.line("mov %s, r%d", pl.regParam, pl.reg)
			continue
		}
		for k := 0; k < pl.w; k++ {
			e.storeSlotReg(pl.off+k*4, fmt.Sprintf("r%d", pl.reg+k))
		}
	}
	for _, pl := range places {
		if pl.sw < 0 {
			continue
		}
		if pl.w == 1 && pl.target != "" {
			e.loadSlot(e.frame+pl.sw*4, "r0")
			if reg := e.regVar[pl.target]; reg != "" {
				e.line("mov %s, r0", reg)
			} else {
				e.storeSlotReg(e.allocas[pl.target], "r0")
			}
			continue
		}
		if pl.w == 1 && pl.regParam != "" {
			e.loadSlot(e.frame+pl.sw*4, "r0")
			e.line("mov %s, r0", pl.regParam)
			continue
		}
		for k := 0; k < pl.w; k++ {
			e.loadSlot(e.frame+(pl.sw+k)*4, "r0")
			e.storeSlotReg(pl.off+k*4, "r0")
		}
	}
	// Save lr only after the argument registers have been spilled: r3 is the
	// fourth AAPCS argument, so using it earlier silently replaced that
	// parameter with the return address (this broke every 4-argument call,
	// including tos_sys3's syscall number/arg bundle).
	if len(e.pushRegs) == 0 && !leaf {
		e.line("mov r3, lr")
		e.storeSlotReg(lrOff, "r3")
	}
	// Build hoisted loop constants once.  Their old register values were
	// spilled above; the epilogue restores them, so calls and back edges keep
	// the residence valid for the whole function.
	for _, h := range e.hoist {
		if h.sym != "" {
			e.symLit(h.reg, h.sym)
			continue
		}
		e.wideConst(h.reg, h.val)
	}
	// Populate the cached symbol-address slots once, after the argument
	// registers and r4 have been spilled.
	for _, name := range e.symOrder {
		if _, hoisted := e.hoistSym[name]; hoisted {
			continue
		}
		e.symLit("r0", name)
		e.storeSlotReg(e.symSlot[name], "r0")
	}
	e.epilogue = fmt.Sprintf(".Lret_%s", sanitize(f.Name))
	for _, blk := range f.Blocks {
		e.label(blockLabel(f, blk.Label))
		e.cur = blk.Label
		e.regAlias = map[string]string{}
		e.aliasVar = map[string]string{}
		e.gepAddr = map[string]armGEPAddr{}
		e.lastUse = blockLastUsesGEP(blk)
		for i, in := range blk.Insts {
			e.instIdx = i
			if err := e.emitInst(in); err != nil {
				return err
			}
		}
	}
	e.label(e.epilogue)
	if len(e.pushRegs) > 0 {
		e.adjustSP(e.body)
		pop := make([]string, 0, len(e.pushRegs))
		for _, r := range e.pushRegs {
			if r == "lr" {
				pop = append(pop, "pc")
			} else {
				pop = append(pop, r)
			}
		}
		e.line("pop {%s}", strings.Join(pop, ", "))
		if leaf {
			e.line("bx lr")
		}
	} else {
		if !leaf {
			e.loadSlot(lrOff, "r3")
		}
		for _, r := range e.sRegs {
			e.loadSlot(e.sRegOff[r], r)
		}
		for _, h := range e.hoist {
			if h.reg != "r4" && h.reg != "r12" {
				e.loadSlot(e.sRegOff[h.reg], h.reg)
			}
		}
		if e.needR4 {
			e.line("ldr r4, [sp, #%d]", r4Off)
		}
		e.adjustSP(e.body)
		if leaf {
			e.line("bx lr")
		} else {
			e.line("bx r3")
		}
	}
	e.b.WriteString(fmt.Sprintf("\t.size %s, .-%s\n\n", f.Name, f.Name))
	return nil
}

func (e *arm) storeSlotReg(off int, reg string) {
	e.storeSlotOp(off, reg, false)
}

// storeSlotRegKeep writes a slot that is read by the callee or through a
// pointer rather than by a local ldr.  The slot pass must not delete it.
func (e *arm) storeSlotRegKeep(off int, reg string) {
	e.storeSlotOp(off, reg, true)
}

func (e *arm) storeSlotOp(off int, reg string, keep bool) {
	// ARMv6-M can encode only a 5-bit scaled offset (#124); ARMv7-M and
	// ARMv8-M also have the 12-bit form (#4095), which keeps big frames
	// from paying for an address calculation on every access.
	limit := 124
	if e.wide {
		limit = 4095
	}
	suffix := ""
	if keep {
		suffix = " @ goc32keep"
	}
	if off >= 0 && off <= limit && off%4 == 0 {
		e.line("str %s, [sp, #%d]%s", reg, off, suffix)
		return
	}
	addr := "r4"
	e.addrOf(off, addr)
	e.line("str %s, [%s]%s", reg, addr, suffix)
}

func (e *arm) loadSlot(off int, reg string) {
	limit := 124
	if e.wide {
		limit = 4095
	}
	if off >= 0 && off <= limit && off%4 == 0 {
		if e.v6m && highReg(reg) {
			// Thumb-1 ldr takes only low registers for Rt.  (The wide
			// targets can encode a high Rt in the 32-bit form.)
			e.addrOf(off, "r4")
			e.line("ldr r4, [r4]")
			e.line("mov %s, r4", reg)
			return
		}
		e.line("ldr %s, [sp, #%d]", reg, off)
		return
	}
	// Form the address in the callee-saved scratch r4, never in the
	// destination: a large local can be loaded into r12 (indirect call
	// target) or r3 (high word of a 64-bit pair), and Thumb-1's adds
	// immediate cannot address r8-r15 anyway.
	e.addrOf(off, "r4")
	if highReg(reg) {
		// Thumb-1 ldr only takes low registers for Rt, so land in r4
		// (already our scratch) and move across. r0-r3 may be holding
		// call arguments at this point.
		e.line("ldr r4, [r4]")
		e.line("mov %s, r4", reg)
		return
	}
	e.line("ldr %s, [r4]", reg)
}

func highReg(reg string) bool {
	switch reg {
	case "r8", "r9", "r10", "r11", "r12":
		return true
	}
	return false
}

// armConst reports an IR value that is known at compile time.
func armConst(v Value) (uint64, bool) {
	switch v.Kind {
	case VInt:
		return v.U, true
	case VBool:
		return v.U & 1, true
	}
	return 0, false
}

// armModImmOK reports whether v is a Thumb-2 modified immediate, matching
// the assembler's ThumbExpandImm inverse.
func armModImmOK(v uint32) bool {
	if v <= 0xff {
		return true
	}
	b := v & 0xff
	if v == (b<<16)|b {
		return true
	}
	hi := (v >> 24) & 0xff
	if v == (hi<<24)|(hi<<8) {
		return true
	}
	if v == (b<<24)|(b<<16)|(b<<8)|b {
		return true
	}
	for rot := uint(8); rot < 32; rot++ {
		u := v<<rot | v>>(32-rot)
		if u >= 0x80 && u <= 0xff {
			return true
		}
	}
	return false
}

// armCmpImmOK reports whether CMP rn, #c is a single instruction on the
// target: a Thumb-2 modified immediate on wide cores, an 8-bit immediate with
// a low register on ARMv6-M.
func armCmpImmOK(c uint64, rn string, wide bool) bool {
	if wide {
		return c <= 0xffffffff && armModImmOK(uint32(c))
	}
	return c <= 255 && armLow(rn)
}

// armSwapCond mirrors a condition for a comparison whose operands were
// reversed (cmp b, a instead of cmp a, b).
func armSwapCond(cond string) string {
	switch cond {
	case "lt":
		return "gt"
	case "gt":
		return "lt"
	case "le":
		return "ge"
	case "ge":
		return "le"
	case "lo":
		return "hi"
	case "hi":
		return "lo"
	case "ls":
		return "hs"
	case "hs":
		return "ls"
	}
	return cond
}

// cmpOperands returns the two operand texts for a CMP instruction.  A constant
// that fits the immediate encoding stays an immediate, a constant the loop
// hoister keeps in a register is compared against that register directly, and
// a constant on the left is turned into a right-hand constant by swapping the
// operands (the caller mirrors the condition).
func (e *arm) cmpOperands(a, b Value) (lhs, rhs string, swapped bool, err error) {
	ca, oka := armConst(a)
	cb, okb := armConst(b)
	if oka && okb {
		l, err := e.loadValTo(a, "r0")
		if err != nil {
			return "", "", false, err
		}
		r, err := e.loadValTo(b, "r1")
		if err != nil {
			return "", "", false, err
		}
		return l, r, false, nil
	}
	if oka {
		l, r, err := e.cmpConstOperand(b, ca)
		if err != nil {
			return "", "", false, err
		}
		return l, r, true, nil
	}
	if okb {
		l, r, err := e.cmpConstOperand(a, cb)
		if err != nil {
			return "", "", false, err
		}
		return l, r, false, nil
	}
	l, err := e.loadValTo(a, "r0")
	if err != nil {
		return "", "", false, err
	}
	r, err := e.loadValTo(b, "r1")
	if err != nil {
		return "", "", false, err
	}
	return l, r, false, nil
}

func (e *arm) cmpConstOperand(regOp Value, c uint64) (string, string, error) {
	r, err := e.loadValTo(regOp, "r0")
	if err != nil {
		return "", "", err
	}
	if armCmpImmOK(c, r, e.wide) {
		return r, "#" + strconv.FormatUint(c, 10), nil
	}
	if hr, ok := e.hoistVal[c]; ok {
		return r, hr, nil
	}
	rb, err := e.loadValTo(Value{Kind: VInt, U: c}, "r1")
	if err != nil {
		return "", "", err
	}
	return r, rb, nil
}

// loadSized reads 1, 2 or 4 bytes from a frame offset.  Direct allocas use
// it so a char/short/int local needs no pointer materialisation.
func (e *arm) loadSized(off, size int, reg string) {
	op := "ldr"
	switch size {
	case 1:
		op = "ldrb"
	case 2:
		op = "ldrh"
	}
	if e.smallOffset(off, size) {
		e.line("%s %s, [sp, #%d]", op, reg, off)
		return
	}
	e.addrOf(off, "r4")
	e.line("%s %s, [r4]", op, reg)
}

func (e *arm) storeSized(off, size int, reg string) {
	op := "str"
	switch size {
	case 1:
		op = "strb"
	case 2:
		op = "strh"
	}
	if e.smallOffset(off, size) {
		e.line("%s %s, [sp, #%d]", op, reg, off)
		return
	}
	e.addrOf(off, "r4")
	e.line("%s %s, [r4]", op, reg)
}

// smallOffset reports whether [sp,#off] fits the sized load/store encoding.
func (e *arm) smallOffset(off, size int) bool {
	if off < 0 {
		return false
	}
	if e.wide {
		return off <= 4095
	}
	switch size {
	case 1:
		// Thumb-1 LDRB/STRB take a low-register base, not SP.
		return false
	case 2:
		return false
	default:
		return off%4 == 0 && off <= 124
	}
}

// addImm adds a 32-bit constant to a low register.  Thumb-1 has an 8-bit
// immediate add/sub, which covers almost every field offset and element step;
// larger or negative values go through r1.
func (e *arm) addImm(reg string, imm int) {
	if imm == 0 {
		return
	}
	if imm > 0 && imm <= 255 {
		e.line("adds %s, #%d", reg, imm)
		return
	}
	if imm < 0 && imm >= -255 {
		e.line("subs %s, #%d", reg, -imm)
		return
	}
	if reg == "r1" {
		// The literal load would overwrite the value in r1.
		e.li("r2", uint64(uint32(int32(imm))))
		e.line("adds %s, %s, r2", reg, reg)
		return
	}
	e.li("r1", uint64(uint32(int32(imm))))
	e.line("adds %s, %s, r1", reg, reg)
}

func (e *arm) addrOf(off int, reg string) {
	// Thumb-1 ADD (SP plus immediate) reaches #1020 in one instruction.
	// For larger frames start with that and add the rest in 8-bit chunks;
	// the old mov+adds loop spent five instructions on a 1 KiB offset.
	if off >= 0 && off%4 == 0 {
		// Thumb-2 MOVW + ADD is six bytes and two instructions for any
		// 16-bit frame offset, much smaller than an inline literal word with
		// a branch around it.  (Thumb-1 has no MOVW and keeps the immediate
		// chain / literal fallback below.)
		if e.wide && off > 1020 && off <= 0xffff {
			e.line("movw %s, #%d", reg, off)
			e.line("add %s, sp", reg)
			return
		}
		// Past a few KiB, a literal word plus `add reg, sp` is shorter (and
		// always in range) than a chain of 255-byte adds.
		if off > 2500 {
			e.litInline(reg, strconv.Itoa(off))
			e.line("add %s, sp", reg)
			return
		}
		first := off
		if first > 1020 {
			first = 1020
		}
		e.line("add %s, sp, #%d", reg, first)
		off -= first
		for off > 0 {
			n := off
			if n > 255 {
				n = 255
			}
			e.line("adds %s, #%d", reg, n)
			off -= n
		}
		return
	}
	e.line("mov %s, sp", reg)
	for off > 0 {
		n := off
		if n > 255 {
			n = 255
		}
		e.line("adds %s, #%d", reg, n)
		off -= n
	}
}

// armPushReg reports whether r can ride the prologue's PUSH/POP pair.  The
// wide form covers r4-r11; r12 is caller-saved and is reloaded after calls
// instead of being preserved, so it never belongs in the list.
func armPushReg(r string) bool {
	switch r {
	case "r4", "r5", "r6", "r7", "r8", "r9", "r10", "r11":
		return true
	}
	return false
}

// adjustSP moves sp by n bytes. Thumb-1's ADD/SUB SP immediate is only seven
// bits scaled by four (max 508 bytes), so large frames are adjusted in chunks.
// For Thumb-2 size builds a huge frame is instead materialised once in r12:
// r12 is caller-saved scratch and safe on both the prologue and epilogue
// paths, and movw + sub/add replaces a long chain of 508-byte adjustments.
func (e *arm) adjustSP(n int) {
	if n == 0 {
		return
	}
	op := "add"
	if n < 0 {
		op = "sub"
		n = -n
	}
	if e.sizeLevel > 0 && e.wide && n > 1524 && n <= 0xffff {
		e.line("movw r12, #%d", n)
		if op == "sub" {
			e.line("sub sp, sp, r12")
		} else {
			e.line("add sp, r12")
		}
		return
	}
	for n > 0 {
		c := n
		if c > 508 {
			c = 508
		}
		c &^= 3
		if c == 0 {
			c = 4
		}
		e.line("%s sp, #%d", op, c)
		n -= c
	}
}

func (e *arm) loadVal(v Value, reg string) error {
	switch v.Kind {
	case VLocal:
		if src, ok := e.alloc[v.Name]; ok {
			if reg != src {
				e.line("mov %s, %s", reg, src)
			}
			return nil
		}
		if src, ok := e.paramReg[v.Name]; ok {
			if reg != src {
				e.line("mov %s, %s", reg, src)
			}
			return nil
		}
		if src, ok := e.regAlias[v.Name]; ok {
			e.line("mov %s, %s", reg, src)
			return nil
		}
		if off, ok := e.allocas[v.Name]; ok {
			e.addrOf(off, reg)
			return nil
		}
		off, ok := e.slots[v.Name]
		if !ok {
			return fmt.Errorf("unknown local %%%s", v.Name)
		}
		e.loadSlot(off, reg)
	case VGlobal:
		e.symAddr(reg, v.Name)
	case VInt:
		e.li(reg, v.U)
	case VBool:
		e.li(reg, v.U&1)
	case VNull, VUndef:
		e.li(reg, 0)
	default:
		return fmt.Errorf("cannot materialise value %s", v)
	}
	return nil
}

func (e *arm) li(reg string, v uint64) {
	if v <= 255 && !(e.wide && highReg(reg)) {
		e.line("movs %s, #%d", reg, v)
		return
	}
	// Thumb-2 has MOVW/MOVT: one 32-bit instruction per 16-bit half.  For a
	// shifted-byte value the Thumb-1 fallback is two 16-bit instructions that
	// occupy the same four bytes as one MOVW but cost an extra issue slot, so
	// prefer MOVW on wide cores (e.g. 256 was `movs #128; lsls #1`).
	if e.wide {
		// A loop constant kept in a callee-saved register costs one MOV copy
		// instead of MOVW+MOVT on every use.
		if hr, ok := e.hoistVal[v]; ok && hr != reg {
			e.line("mov %s, %s", reg, hr)
			return
		}
		e.wideConst(reg, v)
		return
	}
	// Thumb-1 has neither MOVW nor MOVT.  A byte shifted into place costs two
	// 16-bit instructions (4 bytes), much less than an inline literal (12
	// bytes) or a pool word plus load.
	if sh, ok := armShiftedByte(v); ok {
		e.line("movs %s, #%d", reg, v>>sh)
		e.line("lsls %s, %s, #%d", reg, reg, sh)
		return
	}
	e.litLoad(reg, fmt.Sprintf("%d", v))
}

// wideConst materialises a constant on a Thumb-2 core.  In size modes a
// value needing MOVW+MOVT can often be built with one 32-bit instruction:
// MVN #imm for the bitwise inverse of a modified immediate (-1 is MVN #0),
// or MOV.W #imm for a rotated-byte pattern.
func (e *arm) wideConst(reg string, v uint64) {
	u := uint32(v)
	if e.sizeLevel > 0 && u > 0xffff {
		inv := ^u
		if armModifiedImm(inv) {
			e.line("mvn %s, #%d", reg, uint64(inv))
			return
		}
		if armModifiedImm(u) {
			e.line("mov %s, #%d", reg, uint64(u))
			return
		}
	}
	if u <= 0xffff {
		e.line("movw %s, #%d", reg, u)
		return
	}
	e.line("movw %s, #%d", reg, u&0xffff)
	e.line("movt %s, #%d", reg, u>>16)
}

// armShiftedByte reports a shift that turns v into an 8-bit immediate.
func armShiftedByte(v uint64) (uint, bool) {
	for sh := uint(1); sh < 32; sh++ {
		if v>>sh <= 255 && v&((uint64(1)<<sh)-1) == 0 {
			return sh, true
		}
	}
	return 0, false
}

func (e *arm) loadValTo(v Value, scratch string) (string, error) {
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
	if c, ok := armConst(v); ok {
		if hr, ok := e.hoistVal[c]; ok {
			return hr, nil
		}
	}
	if err := e.loadVal(v, scratch); err != nil {
		return "", err
	}
	return scratch, nil
}

func (e *arm) storeDst(name, reg string) error {
	if dst := e.alloc[name]; dst != "" {
		if reg != dst {
			e.line("mov %s, %s", dst, reg)
		}
		return nil
	}
	off, ok := e.slots[name]
	if !ok {
		return fmt.Errorf("unknown destination %%%s", name)
	}
	e.storeSlotReg(off, reg)
	return nil
}

func (e *arm) loadPair(v Value, lo, hi string) error {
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
	e.li(hi, 0)
	return nil
}

func (e *arm) emitInst(in *Inst) error {
	// A comparison (and the xor that negates it) consumed directly by a
	// branch is emitted at the branch; do not materialise a boolean slot.
	if e.skipCmp[in] || e.modSkip[in] {
		return nil
	}
	switch in.Op {
	case "alloca":
		if e.direct[in.Dst] {
			return nil
		}
		if _, ok := e.slots[in.Dst]; !ok {
			return nil
		}
		e.addrOf(e.allocas[in.Dst], "r0")
		return e.storeDst(in.Dst, "r0")
	case "load":
		allocReg, allocated := e.alloc[in.Dst]
		dst := "r1"
		if allocated {
			dst = allocReg
		}
		if v := in.Ops[0]; v.Kind == VLocal && e.direct[v.Name] {
			off := e.allocas[v.Name] + in.Off
			if reg := e.regVar[v.Name]; reg != "" && in.Off == 0 {
				if dst != "r1" {
					if dst != reg {
						e.line("mov %s, %s", dst, reg)
					}
					return nil
				}
				if !e.cross[in.Dst] {
					e.regAlias[in.Dst] = reg
					e.aliasVar[in.Dst] = v.Name
					return nil
				}
				e.line("mov r1, %s", reg)
			} else if in.Ty.Size() == 8 {
				e.loadSlot(off, "r1")
				e.loadSlot(off+4, "r2")
				off2 := e.slots[in.Dst]
				e.storeSlotReg(off2, "r1")
				e.storeSlotReg(off2+4, "r2")
				return nil
			} else {
				e.loadSized(off, in.Ty.Size(), dst)
			}
			return e.storeDst(in.Dst, dst)
		}
		if v := in.Ops[0]; v.Kind == VLocal {
			if g, ok := e.gepAddr[v.Name]; ok {
				delete(e.gepAddr, v.Name)
				if !allocated {
					dst = "r0"
				}
				return e.emitGEPLoad(in, g, dst)
			}
		}
		base, err := e.loadValTo(in.Ops[0], "r0")
		if err != nil {
			return err
		}
		sz := in.Ty.Size()
		if !allocated {
			if base == "r0" {
				dst = "r1"
			} else {
				dst = "r0"
			}
		}
		if sz == 1 || sz == 2 || sz == 4 {
			op := map[int]string{1: "ldrb", 2: "ldrh", 4: "ldr"}[sz]
			if in.Off == 0 {
				e.line("%s %s, [%s]", op, dst, base)
			} else {
				e.line("%s %s, [%s, #%d]", op, dst, base, in.Off)
			}
			return e.storeDst(in.Dst, dst)
		}
		switch sz {
		case 8:
			off := e.slots[in.Dst]
			if in.Off == 0 {
				e.line("ldr r1, [%s]", base)
				e.line("ldr r2, [%s, #4]", base)
			} else {
				e.line("ldr r1, [%s, #%d]", base, in.Off)
				e.line("ldr r2, [%s, #%d]", base, in.Off+4)
			}
			e.storeSlotReg(off, "r1")
			e.storeSlotReg(off+4, "r2")
			return nil
		default:
			off := e.slots[in.Dst]
			for i := 0; i < sz; i += 4 {
				e.line("ldr r1, [%s, #%d]", base, in.Off+i)
				e.storeSlotReg(off+i, "r1")
			}
			return nil
		}
	case "sextload":
		allocReg, allocated := e.alloc[in.Dst]
		dst := "r1"
		if allocated {
			dst = allocReg
		}
		if v := in.Ops[0]; v.Kind == VLocal {
			if g, ok := e.gepAddr[v.Name]; ok {
				delete(e.gepAddr, v.Name)
				if !allocated {
					dst = "r0"
				}
				return e.emitGEPLoad(in, g, dst)
			}
		}
		base, err := e.loadValTo(in.Ops[0], "r0")
		if err != nil {
			return err
		}
		if !allocated {
			if base == "r0" {
				dst = "r1"
			} else {
				dst = "r0"
			}
		}
		sz := 1
		if in.SrcTy != nil {
			sz = in.SrcTy.Size()
		}
		op := "ldrsb"
		if sz == 2 {
			op = "ldrsh"
		}
		if in.Off == 0 {
			e.line("%s %s, [%s]", op, dst, base)
		} else {
			e.line("%s %s, [%s, #%d]", op, dst, base, in.Off)
		}
		return e.storeDst(in.Dst, dst)
	case "store":
		if e.skipInst[in] {
			return nil
		}
		if v := in.Ops[1]; v.Kind == VLocal && e.direct[v.Name] {
			sz := in.Ty.Size()
			if reg := e.regVar[v.Name]; reg != "" && in.Off == 0 {
				for name, av := range e.aliasVar {
					if av != v.Name {
						continue
					}
					if e.lastUse[name] > e.instIdx {
						e.line("mov r1, %s", reg)
						if err := e.storeDst(name, "r1"); err != nil {
							return err
						}
					}
					delete(e.regAlias, name)
					delete(e.aliasVar, name)
				}
				if c, ok := armStoreConst(in.Ops[0], sz); ok {
					e.li(reg, c)
					return nil
				}
				src, err := e.loadValTo(in.Ops[0], "r0")
				if err != nil {
					return err
				}
				switch sz {
				case 1:
					e.line("uxtb %s, %s", reg, src)
				case 2:
					e.line("uxth %s, %s", reg, src)
				default:
					if src != reg {
						e.line("mov %s, %s", reg, src)
					}
				}
				return nil
			}
			if sz == 8 {
				if err := e.loadPair(in.Ops[0], "r0", "r1"); err != nil {
					return err
				}
				off := e.allocas[v.Name] + in.Off
				e.storeSlotReg(off, "r0")
				e.storeSlotReg(off+4, "r1")
				return nil
			}
			if err := e.loadVal(in.Ops[0], "r0"); err != nil {
				return err
			}
			e.storeSized(e.allocas[v.Name]+in.Off, sz, "r0")
			return nil
		}
		if v := in.Ops[1]; v.Kind == VLocal {
			if g, ok := e.gepAddr[v.Name]; ok {
				delete(e.gepAddr, v.Name)
				return e.emitGEPStore(in, g)
			}
		}
		sz := in.Ty.Size()
		if sz == 1 || sz == 2 || sz == 4 {
			val, err := e.loadValTo(in.Ops[0], "r0")
			if err != nil {
				return err
			}
			ptr, err := e.loadValTo(in.Ops[1], "r1")
			if err != nil {
				return err
			}
			op := map[int]string{1: "strb", 2: "strh", 4: "str"}[sz]
			if in.Off == 0 {
				e.line("%s %s, [%s]", op, val, ptr)
			} else {
				e.line("%s %s, [%s, #%d]", op, val, ptr, in.Off)
			}
			return nil
		}
		if sz == 8 {
			if err := e.loadAggWord(in.Ops[0], 0, "r0"); err != nil {
				return err
			}
			if err := e.loadAggWord(in.Ops[0], 1, "r2"); err != nil {
				return err
			}
			ptr, err := e.loadValTo(in.Ops[1], "r1")
			if err != nil {
				return err
			}
			if in.Off == 0 {
				e.line("str r0, [%s]", ptr)
				e.line("str r2, [%s, #4]", ptr)
			} else {
				e.line("str r0, [%s, #%d]", ptr, in.Off)
				e.line("str r2, [%s, #%d]", ptr, in.Off+4)
			}
			return nil
		}
		if err := e.loadVal(in.Ops[0], "r0"); err != nil {
			return err
		}
		if err := e.loadVal(in.Ops[1], "r1"); err != nil {
			return err
		}
		off := 0
		if in.Ops[0].Kind == VLocal {
			off = e.slots[in.Ops[0].Name]
		}
		for i := 0; i < sz; i += 4 {
			e.loadSlot(off+i, "r2")
			e.line("str r2, [r1, #%d]", in.Off+i)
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
				if e.sretOff < 0 {
					return fmt.Errorf("ret aggregate without sret slot in %s", e.fn.Name)
				}
				e.loadSlot(e.sretOff, "r0")
				e.line("mov r1, r0")
				n := words(in.Ty)
				for w := 0; w < n; w++ {
					if err := e.loadAggWord(in.Ops[0], w, "r2"); err != nil {
						return err
					}
					e.line("str r2, [r1, #0]")
					if w+1 < n {
						e.line("adds r1, #4")
					}
				}
			} else if in.Ty.Size() > 4 {
				if err := e.loadPair(in.Ops[0], "r0", "r1"); err != nil {
					return err
				}
			} else if err := e.loadVal(in.Ops[0], "r0"); err != nil {
				return err
			}
		}
		e.jump(e.epilogue)
		return nil
	case "trunc", "zext", "sext", "bitcast", "ptrtoint", "inttoptr":
		return e.emitCast(in)
	case "select":
		return e.emitSelect(in)
	case "phi":
		return nil
	case "call":
		return e.emitCall(in)
	case "unreachable":
		e.jump(e.epilogue)
		return nil
	}
	return fmt.Errorf("unsupported instruction %s", in.Op)
}

// armStoreConst returns the low sz bytes of a constant store operand.
func armStoreConst(v Value, sz int) (uint64, bool) {
	var raw uint64
	switch v.Kind {
	case VInt:
		raw = v.U
	case VBool:
		raw = v.U & 1
	case VNull, VUndef:
		raw = 0
	default:
		return 0, false
	}
	if sz < 4 {
		raw &= uint64(1)<<(8*sz) - 1
	} else {
		raw &= 0xffffffff
	}
	return raw, true
}

func (e *arm) emitGEP(in *Inst) error {
	if g, ok := e.gepFuse[in]; ok {
		e.gepAddr[in.Dst] = g
		return nil
	}
	base, err := e.loadValTo(in.Ops[0], "r0")
	if err != nil {
		return err
	}
	curReg := base
	cur := in.Ty
	addConst := func(off int) {
		if off == 0 {
			return
		}
		if curReg != "r0" {
			if e.wide && off > 0 && uint64(off) <= 0xffffffff && armModImmOK(uint32(off)) {
				e.line("adds r0, %s, #%d", curReg, off)
				curReg = "r0"
				return
			}
			e.line("movs r0, %s", curReg)
			curReg = "r0"
		}
		e.addImm("r0", off)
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
		if scale <= 0 {
			scale = 1
		}
		if idx.Kind == VInt {
			addConst(int(idx.I) * scale)
			continue
		}
		idxReg, err := e.loadValTo(idx, "r1")
		if err != nil {
			return err
		}
		if scale == 1 {
			e.line("adds r0, %s, %s", curReg, idxReg)
		} else {
			if scale&(scale-1) == 0 {
				k := 0
				for s := scale; s > 1; s >>= 1 {
					k++
				}
				if e.wide {
					e.line("adds r0, %s, %s, lsl #%d", curReg, idxReg, k)
					curReg = "r0"
					continue
				}
				e.line("lsls r1, %s, #%d", idxReg, k)
			} else {
				if idxReg != "r1" {
					e.line("movs r1, %s", idxReg)
				}
				e.li("r2", uint64(scale))
				e.line("muls r1, r2")
			}
			e.line("adds r0, %s, r1", curReg)
		}
		curReg = "r0"
	}
	return e.storeDst(in.Dst, curReg)
}

func (e *arm) emitBin(in *Inst) error {
	wide := in.Ty.Size() > 4
	if wide {
		return e.emitBin64(in)
	}
	out := "r0"
	if r, ok := e.alloc[in.Dst]; ok {
		out = r
	}
	if in.Op == "sdiv" || in.Op == "srem" {
		if handled, err := e.emitSignedConstDiv(in, out); handled {
			return err
		}
	}
	// Constant-operand fast paths keep the constant out of a scratch register:
	// multiply by a shift/add-friendly constant, add/sub with an encodable
	// immediate, and shifts by a constant.
	if in.Op == "mul" {
		if xop, c, ok := armMulConstOperand(in); ok {
			if handled, err := e.emitMulByConst(in, out, xop, c); err != nil || handled {
				return err
			}
		}
	}
	if e.wide && (in.Op == "add" || in.Op == "sub") {
		if c, ok := armConst(in.Ops[1]); ok && c <= 0xffffffff && armModImmOK(uint32(c)) {
			rA, err := e.loadValTo(in.Ops[0], "r0")
			if err != nil {
				return err
			}
			mn := "adds"
			if in.Op == "sub" {
				mn = "subs"
			}
			e.line("%s %s, %s, #%d", mn, out, rA, c)
			return e.storeDst(in.Dst, out)
		}
		if in.Op == "add" {
			if c, ok := armConst(in.Ops[0]); ok && c <= 0xffffffff && armModImmOK(uint32(c)) {
				rB, err := e.loadValTo(in.Ops[1], "r0")
				if err != nil {
					return err
				}
				e.line("adds %s, %s, #%d", out, rB, c)
				return e.storeDst(in.Dst, out)
			}
		}
	}
	if e.wide && (in.Op == "and" || in.Op == "or" || in.Op == "xor") {
		mn := map[string]string{"and": "ands", "or": "orrs", "xor": "eors"}[in.Op]
		if c, ok := armConst(in.Ops[1]); ok && c <= 0xffffffff && armModImmOK(uint32(c)) {
			rA, err := e.loadValTo(in.Ops[0], "r0")
			if err != nil {
				return err
			}
			e.line("%s %s, %s, #%d", mn, out, rA, c)
			return e.storeDst(in.Dst, out)
		}
		if c, ok := armConst(in.Ops[0]); ok && c <= 0xffffffff && armModImmOK(uint32(c)) {
			rB, err := e.loadValTo(in.Ops[1], "r0")
			if err != nil {
				return err
			}
			e.line("%s %s, %s, #%d", mn, out, rB, c)
			return e.storeDst(in.Dst, out)
		}
	}
	if in.Op == "shl" || in.Op == "lshr" || in.Op == "ashr" {
		if c, ok := armConst(in.Ops[1]); ok && c < 32 {
			rA, err := e.loadValTo(in.Ops[0], "r0")
			if err != nil {
				return err
			}
			mn := map[string]string{"shl": "lsls", "lshr": "lsrs", "ashr": "asrs"}[in.Op]
			e.line("%s %s, %s, #%d", mn, out, rA, c)
			return e.storeDst(in.Dst, out)
		}
	}
	rA, err := e.loadValTo(in.Ops[0], "r0")
	if err != nil {
		return err
	}
	rB, err := e.loadValTo(in.Ops[1], "r1")
	if err != nil {
		return err
	}
	toOut := func() {
		if rA != out {
			if highReg(out) {
				e.line("mov %s, %s", out, rA)
			} else {
				e.line("movs %s, %s", out, rA)
			}
		}
	}
	switch in.Op {
	case "add":
		e.line("adds %s, %s, %s", out, rA, rB)
	case "sub":
		e.line("subs %s, %s, %s", out, rA, rB)
	case "mul":
		if e.wide {
			e.line("mul %s, %s, %s", out, rA, rB)
			break
		}
		toOut()
		if highReg(rB) {
			if rA == rB {
				rB = out
			} else {
				e.line("movs r1, %s", rB)
				rB = "r1"
			}
		}
		e.line("muls %s, %s", out, rB)
	case "sdiv", "udiv", "srem", "urem":
		if e.wide {
			/* Thumb-2 SDIV/UDIV take any registers.  Pick a scratch that is
			 * distinct from both inputs and the destination; the remainder is
			 * dividend - quotient * divisor via a single MLS. */
			divOp := "udiv"
			if in.Op == "sdiv" || in.Op == "srem" {
				divOp = "sdiv"
			}
			q := ""
			for _, cand := range []string{"r2", "r3", "r0", "r1"} {
				if cand != rA && cand != rB && cand != out {
					q = cand
					break
				}
			}
			if q == "" {
				return fmt.Errorf("no scratch register for division")
			}
			e.line("%s %s, %s, %s", divOp, q, rA, rB)
			if in.Op == "sdiv" || in.Op == "udiv" {
				if out != q {
					e.line("mov %s, %s", out, q)
				}
				break
			}
			mout := out
			if mout == rA || mout == rB {
				for _, cand := range []string{"r3", "r0", "r1", "r2"} {
					if cand != rA && cand != rB && cand != q {
						mout = cand
						break
					}
				}
			}
			e.line("mls %s, %s, %s, %s", mout, q, rB, rA)
			if mout != out {
				e.line("mov %s, %s", out, mout)
			}
			break
		}
		if rA != "r0" {
			e.line("mov r0, %s", rA)
		}
		if rB != "r1" {
			e.line("mov r1, %s", rB)
		}
		switch in.Op {
		case "sdiv":
			e.line("bl __aeabi_idiv")
		case "udiv":
			e.line("bl __aeabi_uidiv")
		case "srem":
			e.line("bl __aeabi_idivmod")
			e.line("movs r0, r1")
		case "urem":
			e.line("bl __aeabi_uidivmod")
			e.line("movs r0, r1")
		}
	case "shl":
		toOut()
		e.line("lsls %s, %s", out, rB)
	case "lshr":
		toOut()
		e.line("lsrs %s, %s", out, rB)
	case "ashr":
		toOut()
		e.line("asrs %s, %s", out, rB)
	case "and":
		if e.wide {
			e.line("ands %s, %s, %s", out, rA, rB)
		} else {
			toOut()
			e.line("ands %s, %s", out, rB)
		}
	case "or":
		if e.wide {
			e.line("orrs %s, %s, %s", out, rA, rB)
		} else {
			toOut()
			e.line("orrs %s, %s", out, rB)
		}
	case "xor":
		if e.wide {
			e.line("eors %s, %s, %s", out, rA, rB)
		} else {
			toOut()
			e.line("eors %s, %s", out, rB)
		}
	default:
		return fmt.Errorf("unsupported binop %s", in.Op)
	}
	return e.storeDst(in.Dst, out)
}

// armMulConstOperand finds a constant multiply operand and its value.
func armMulConstOperand(in *Inst) (Value, uint32, bool) {
	if c, ok := armConst(in.Ops[1]); ok && c <= 0xffffffff {
		return in.Ops[0], uint32(c), true
	}
	if c, ok := armConst(in.Ops[0]); ok && c <= 0xffffffff {
		return in.Ops[1], uint32(c), true
	}
	return Value{}, 0, false
}

// armMulPow2 returns k for c == 1<<k.
func armMulPow2(c uint32) (int, bool) {
	if c == 0 || c&(c-1) != 0 {
		return 0, false
	}
	k := 0
	for v := c; v > 1; v >>= 1 {
		k++
	}
	return k, true
}

// armMulTwoPower decomposes c as 2^a + 2^b or 2^a - 2^b (a > b >= 0).
func armMulTwoPower(c uint32, sub bool) (int, int, bool) {
	for a := 1; a < 32; a++ {
		hi := uint32(1) << a
		for b := 0; b < a; b++ {
			lo := uint32(1) << b
			var v uint32
			if sub {
				v = hi - lo
			} else {
				v = hi + lo
			}
			if v == c {
				return a, b, true
			}
		}
	}
	return 0, 0, false
}

// emitMulByConst strength-reduces x*c into shifts and adds/subs when c is zero,
// one, a power of two, or the sum/difference of two powers of two.  It reports
// false when c has no cheap shape, leaving the generic multiply to the caller.
func (e *arm) emitMulByConst(in *Inst, out string, xop Value, c uint32) (bool, error) {
	pow2, isPow2 := armMulPow2(c)
	sumA, sumB, isSum := armMulTwoPower(c, false)
	diffA, diffB, isDiff := armMulTwoPower(c, true)
	if c != 0 && c != 1 && !isPow2 && !isSum && !isDiff {
		return false, nil
	}
	x, err := e.loadValTo(xop, "r0")
	if err != nil {
		return true, err
	}
	switch {
	case c == 0:
		e.line("movs %s, #0", out)
	case c == 1:
		if out != x {
			e.line("mov %s, %s", out, x)
		}
	case isPow2:
		e.line("lsls %s, %s, #%d", out, x, pow2)
	case isSum:
		if sumB == 0 {
			if e.wide {
				e.line("adds %s, %s, %s, lsl #%d", out, x, x, sumA)
			} else {
				e.line("lsls r1, %s, #%d", x, sumA)
				e.line("adds %s, r1, %s", out, x)
			}
		} else if e.wide {
			e.line("lsls r1, %s, #%d", x, sumB)
			e.line("adds %s, r1, %s, lsl #%d", out, x, sumA)
		} else {
			e.line("lsls r1, %s, #%d", x, sumB)
			e.line("lsls r2, %s, #%d", x, sumA)
			e.line("adds %s, r1, r2", out)
		}
	case isDiff:
		e.line("lsls r1, %s, #%d", x, diffA)
		if diffB == 0 {
			e.line("subs %s, r1, %s", out, x)
		} else if e.wide {
			e.line("subs %s, r1, %s, lsl #%d", out, x, diffB)
		} else {
			e.line("lsls r2, %s, #%d", x, diffB)
			e.line("subs %s, r1, r2", out)
		}
	}
	return true, e.storeDst(in.Dst, out)
}

// armNeeds64ShiftScratch reports a function that will use r4 as the fourth
// scratch register in emitBin64's 64-bit shift sequence.  r4 must not be
// assigned a hoisted value and must be saved/restored around the function.
func armNeeds64ShiftScratch(f *Func) bool {
	for _, blk := range f.Blocks {
		for _, in := range blk.Insts {
			if (in.Op == "shl" || in.Op == "lshr" || in.Op == "ashr") &&
				in.Ty != nil && in.Ty.Size() > 4 {
				return true
			}
		}
	}
	return false
}

func (e *arm) emitBin64(in *Inst) error {
	offd := e.slots[in.Dst]
	if in.Op == "shl" || in.Op == "lshr" || in.Op == "ashr" {
		if c, ok := irConstLow32(e.fn, in.Ops[1]); ok && e.sizeLevel > 0 {
			if err := e.loadAggWord(in.Ops[0], 0, "r0"); err != nil {
				return err
			}
			if err := e.loadAggWord(in.Ops[0], 1, "r1"); err != nil {
				return err
			}
			k := int(c & 63)
			switch {
			case k == 0:
			case k < 32:
				switch in.Op {
				case "shl":
					e.line("lsrs r2, r0, #%d", 32-k)
					e.line("lsls r0, r0, #%d", k)
					e.line("lsls r1, r1, #%d", k)
					e.line("orrs r1, r2")
				case "lshr":
					e.line("lsls r2, r1, #%d", 32-k)
					e.line("lsrs r0, r0, #%d", k)
					e.line("orrs r0, r2")
					e.line("lsrs r1, r1, #%d", k)
				case "ashr":
					e.line("lsls r2, r1, #%d", 32-k)
					e.line("lsrs r0, r0, #%d", k)
					e.line("orrs r0, r2")
					e.line("asrs r1, r1, #%d", k)
				}
			case k == 32:
				switch in.Op {
				case "shl":
					e.line("movs r1, r0")
					e.line("movs r0, #0")
				case "lshr":
					e.line("movs r0, r1")
					e.line("movs r1, #0")
				case "ashr":
					e.line("movs r0, r1")
					e.line("asrs r1, r1, #31")
				}
			default:
				k2 := k - 32
				switch in.Op {
				case "shl":
					e.line("lsls r1, r0, #%d", k2)
					e.line("movs r0, #0")
				case "lshr":
					e.line("lsrs r0, r1, #%d", k2)
					e.line("movs r1, #0")
				case "ashr":
					e.line("asrs r0, r1, #%d", k2)
					e.line("asrs r1, r1, #31")
				}
			}
			e.storeSlotReg(offd, "r0")
			e.storeSlotReg(offd+4, "r1")
			return nil
		}
		if err := e.loadAggWord(in.Ops[0], 0, "r0"); err != nil {
			return err
		}
		if err := e.loadAggWord(in.Ops[0], 1, "r1"); err != nil {
			return err
		}
		if err := e.loadAggWord(in.Ops[1], 0, "r2"); err != nil {
			return err
		}
		e.line("movs r4, #63")
		e.line("ands r2, r4")
		highL, doneL := e.newLabel(), e.newLabel()
		e.line("cmp r2, #0")
		e.condBranch("eq", doneL)
		e.line("cmp r2, #32")
		e.condBranch("ge", highL)
		// 1 <= count <= 31: shift both words and move the crossed bits.
		e.line("movs r3, #32")
		e.line("subs r3, r3, r2")
		switch in.Op {
		case "shl":
			e.line("movs r4, r0")
			e.line("lsls r1, r2")
			e.line("lsrs r4, r3")
			e.line("orrs r1, r4")
			e.line("lsls r0, r2")
		case "lshr":
			e.line("movs r4, r1")
			e.line("lsrs r0, r2")
			e.line("lsls r4, r3")
			e.line("orrs r0, r4")
			e.line("lsrs r1, r2")
		case "ashr":
			e.line("movs r4, r1")
			e.line("lsrs r0, r2")
			e.line("lsls r4, r3")
			e.line("orrs r0, r4")
			e.line("asrs r1, r2")
		}
		e.jump(doneL)
		e.label(highL)
		// 32 <= count <= 63: the high word moves into the low word.
		e.line("subs r2, r2, #32")
		switch in.Op {
		case "shl":
			e.line("movs r1, r0")
			e.line("lsls r1, r2")
			e.line("movs r0, #0")
		case "lshr":
			e.line("movs r0, r1")
			e.line("lsrs r0, r2")
			e.line("movs r1, #0")
		case "ashr":
			e.line("movs r0, r1")
			e.line("asrs r0, r2")
			e.line("asrs r1, r1, #31")
		}
		e.label(doneL)
		e.storeSlotReg(offd, "r0")
		e.storeSlotReg(offd+4, "r1")
		return nil
	}
	if err := e.loadAggWord(in.Ops[0], 0, "r0"); err != nil {
		return err
	}
	if err := e.loadAggWord(in.Ops[0], 1, "r1"); err != nil {
		return err
	}
	if err := e.loadAggWord(in.Ops[1], 0, "r2"); err != nil {
		return err
	}
	if err := e.loadAggWord(in.Ops[1], 1, "r3"); err != nil {
		return err
	}
	switch in.Op {
	case "add":
		e.line("adds r0, r0, r2")
		e.line("adcs r1, r1, r3")
	case "sub":
		e.line("subs r0, r0, r2")
		e.line("sbcs r1, r1, r3")
	case "mul":
		e.line("bl __aeabi_lmul")
		e.reloadCallHoist()
	case "and":
		e.line("ands r0, r2")
		e.line("ands r1, r3")
	case "or":
		e.line("orrs r0, r2")
		e.line("orrs r1, r3")
	case "xor":
		e.line("eors r0, r2")
		e.line("eors r1, r3")
	default:
		return fmt.Errorf("unsupported 64-bit op %s", in.Op)
	}
	e.storeSlotReg(offd, "r0")
	e.storeSlotReg(offd+4, "r1")
	return nil
}

func (e *arm) emitICmp(in *Inst) error {
	if in.Ty.Size() > 4 {
		return e.emitICmp64(in)
	}
	out := "r0"
	if r, ok := e.alloc[in.Dst]; ok {
		out = r
	}
	rA, rB, swapped, err := e.cmpOperands(in.Ops[0], in.Ops[1])
	if err != nil {
		return err
	}
	// cmp sets flags; branch before the first movs, which would clobber them.
	cond, ok := armCond(in.Pred)
	if !ok {
		return fmt.Errorf("unsupported icmp predicate %s", in.Pred)
	}
	if swapped {
		cond = armSwapCond(cond)
	}
	// Thumb-2 can materialise a 0/1 comparison result without branches via an
	// IT block.  Emit it as one opaque pseudo instruction so the text
	// peepholes never fold a following copy into the conditionally executed
	// set; emitFunc expands the pseudo instruction after all peephole passes.
	if e.wide {
		e.line("goc32itset %s %s %s %s", out, rA, rB, cond)
		return e.storeDst(in.Dst, out)
	}
	t, done := e.newLabel(), e.newLabel()
	e.line("cmp %s, %s", rA, rB)
	e.condBranch(cond, t)
	e.li(out, 0)
	e.jump(done)
	e.label(t)
	e.li(out, 1)
	e.label(done)
	return e.storeDst(in.Dst, out)
}

func (e *arm) emitICmp64(in *Inst) error {
	if err := e.loadPair(in.Ops[0], "r0", "r1"); err != nil {
		return err
	}
	if err := e.loadPair(in.Ops[1], "r2", "r3"); err != nil {
		return err
	}
	if in.Pred == "eq" || in.Pred == "ne" {
		e.line("eors r0, r2")
		e.line("eors r1, r3")
		e.line("orrs r0, r1")
		trueL, doneL := e.newLabel(), e.newLabel()
		cond := in.Pred
		e.condBranch(cond, trueL)
		e.line("movs r0, #0")
		e.jump(doneL)
		e.label(trueL)
		e.line("movs r0, #1")
		e.label(doneL)
		return e.storeDst(in.Dst, "r0")
	}
	// Reduce every ordering predicate to a single 64-bit less-than test:
	// a < b, then swap for > and negate for <= / >=.
	swap := in.Pred == "sgt" || in.Pred == "ugt" || in.Pred == "sle" || in.Pred == "ule"
	invert := in.Pred == "sle" || in.Pred == "ule" || in.Pred == "sge" || in.Pred == "uge"
	hiA, loA, hiB, loB := "r1", "r0", "r3", "r2"
	if swap {
		hiA, loA, hiB, loB = "r3", "r2", "r1", "r0"
	}
	hiCond := "lt"
	if strings.HasPrefix(in.Pred, "u") {
		hiCond = "lo"
	}
	falseL, trueL, doneL := e.newLabel(), e.newLabel(), e.newLabel()
	e.line("cmp %s, %s", hiA, hiB)
	e.condBranch(hiCond, trueL)
	e.condBranch("ne", falseL)
	e.line("cmp %s, %s", loA, loB)
	e.condBranch("lo", trueL)
	e.label(falseL)
	e.line("movs r0, #0")
	e.jump(doneL)
	e.label(trueL)
	e.line("movs r0, #1")
	e.label(doneL)
	if invert {
		e.line("movs r1, #1")
		e.line("eors r0, r1")
	}
	return e.storeDst(in.Dst, "r0")
}

func (e *arm) emitCast(in *Inst) error {
	src := in.Ops[0]
	if bits, ok := floatBitcastConst(in); ok {
		if err := e.loadVal(Value{Kind: VInt, U: uint64(bits), I: int64(int32(bits))}, "r0"); err != nil {
			return err
		}
		return e.storeDst(in.Dst, "r0")
	}
	dstSz := in.Ty.Size()
	srcSz := 4
	if in.SrcTy != nil {
		srcSz = in.SrcTy.Size()
	}
	if in.Op == "trunc" || (srcSz > 4 && dstSz <= 4) {
		if err := e.loadAggWord(src, 0, "r0"); err != nil {
			return err
		}
		if in.Op == "trunc" {
			switch dstSz {
			case 1:
				e.line("uxtb r0, r0")
			case 2:
				e.line("uxth r0, r0")
			}
		}
		return e.storeDst(in.Dst, "r0")
	}
	if err := e.loadVal(src, "r0"); err != nil {
		return err
	}
	if in.Op == "sext" && srcSz < 4 {
		if srcSz == 1 {
			e.line("sxtb r0, r0")
		} else if srcSz == 2 {
			e.line("sxth r0, r0")
		}
	}
	if dstSz > 4 {
		off := e.slots[in.Dst]
		e.storeSlotReg(off, "r0")
		if in.Op == "sext" {
			e.line("asrs r1, r0, #31")
		} else {
			e.li("r1", 0)
		}
		e.storeSlotReg(off+4, "r1")
		return nil
	}
	return e.storeDst(in.Dst, "r0")
}

func (e *arm) emitSelect(in *Inst) error {
	if err := e.loadVal(in.Ops[0], "r0"); err != nil {
		return err
	}
	t := e.newLabel()
	done := e.newLabel()
	e.line("cmp r0, #0")
	e.condBranch("ne", t)
	if err := e.loadVal(in.Ops[2], "r0"); err != nil {
		return err
	}
	e.jump(done)
	e.label(t)
	if err := e.loadVal(in.Ops[1], "r0"); err != nil {
		return err
	}
	e.label(done)
	return e.storeDst(in.Dst, "r0")
}

func (e *arm) newLabel() string {
	e.seq++
	return fmt.Sprintf(".Ltmp%d", e.seq)
}

// jump is a range-independent unconditional branch for Thumb-1. The short B
// is only +/-2 KiB and lib.c's tos_vsnprintf is ~18 KiB, so a plain b across
// it does not assemble on the M0+. ldr/mov pc reaches the literal pool, and
// the absolute target word is a text relocation the TinyOS loader applies.
func (e *arm) jump(target string) {
	if e.wide {
		// Thumb-2 has B.W (+/-16 MiB) and conditional B<c>.W (+/-1 MiB);
		// the internal assembler widens a short branch when needed.
		e.line("b %s", target)
		return
	}
	n := e.seq
	e.seq++
	e.line("ldr r3, .Lbr%d", n)
	e.line("mov pc, r3")
	e.b.WriteString("\t.balign 4\n")
	e.label(fmt.Sprintf(".Lbr%d", n))
	e.b.WriteString("\t.word " + target + "\n")
}

// condBranch emits a conditional branch with an inverted skip, because the
// Thumb-1 conditional branch range is only +/-256 bytes and generated
// functions can exceed it.
func (e *arm) condBranch(cond, target string) {
	if e.wide {
		e.line("b%s %s", cond, target)
		return
	}
	skip := e.newLabel()
	e.line("b%s %s", invCond(cond), skip)
	e.jump(target)
	e.label(skip)
}

func invCond(c string) string {
	switch c {
	case "eq":
		return "ne"
	case "ne":
		return "eq"
	case "lt":
		return "ge"
	case "ge":
		return "lt"
	case "gt":
		return "le"
	case "le":
		return "gt"
	case "lo":
		return "hs"
	case "hs":
		return "lo"
	case "hi":
		return "ls"
	case "ls":
		return "hi"
	}
	return "eq"
}

// planBranchConds finds comparison results whose only consumer is a branch in
// the same block.  Such an icmp never needs to materialise a 0/1 value: the
// branch can compare its operands directly, which also removes the store and
// reload of the boolean slot.  A `xor icmp, 1` (the front end's boolean NOT)
// is folded into an inverted branch as well.
func planBranchConds(f *Func) (map[string]armBranch, map[*Inst]bool) {
	def := map[string]*Inst{}
	blockOf := map[string]int{}
	uses := map[string]int{}
	for bi, blk := range f.Blocks {
		for _, in := range blk.Insts {
			if in.Dst != "" {
				def[in.Dst] = in
				blockOf[in.Dst] = bi
			}
			for _, op := range in.Ops {
				if op.Kind == VLocal {
					uses[op.Name]++
				}
			}
			for _, c := range in.Cases {
				if c.Val.Kind == VLocal {
					uses[c.Val.Name]++
				}
			}
			if in.Indirect && in.Callee != "" {
				uses[in.Callee]++
			}
		}
	}
	byName := map[string]armBranch{}
	skip := map[*Inst]bool{}
	usable := func(name string, bi int) *Inst {
		d := def[name]
		if d == nil || d.Op != "icmp" || d.Ty == nil || d.Ty.Size() > 4 ||
			uses[name] != 1 || blockOf[name] != bi {
			return nil
		}
		return d
	}
	for bi, blk := range f.Blocks {
		for _, in := range blk.Insts {
			if in.Op != "br" || len(in.Labels) != 2 || len(in.Ops) == 0 || in.Ops[0].Kind != VLocal {
				continue
			}
			name := in.Ops[0].Name
			if d := usable(name, bi); d != nil {
				byName[name] = armBranch{cmp: d}
				skip[d] = true
				continue
			}
			d := def[name]
			if d == nil || d.Op != "xor" || len(d.Ops) != 2 || uses[name] != 1 || blockOf[name] != bi {
				continue
			}
			var cand *Inst
			for k := 0; k < 2; k++ {
				v := d.Ops[k]
				isOne := (v.Kind == VInt || v.Kind == VBool) && (v.I == 1 || v.U&1 == 1)
				if !isOne {
					continue
				}
				other := d.Ops[1-k]
				if other.Kind != VLocal {
					continue
				}
				if c := usable(other.Name, bi); c != nil {
					cand = c
				}
			}
			if cand == nil {
				continue
			}
			byName[name] = armBranch{cmp: cand, neg: true}
			skip[d] = true
			skip[cand] = true
		}
	}
	return byName, skip
}

func armCond(pred string) (string, bool) {
	switch pred {
	case "eq":
		return "eq", true
	case "ne":
		return "ne", true
	case "slt":
		return "lt", true
	case "sgt":
		return "gt", true
	case "sle":
		return "le", true
	case "sge":
		return "ge", true
	case "ult":
		return "lo", true
	case "ugt":
		return "hi", true
	case "ule":
		return "ls", true
	case "uge":
		return "hs", true
	}
	return "", false
}

func (e *arm) emitBrCmp(in, cmp *Inst, neg bool) error {
	if len(cmp.Ops) != 2 {
		return fmt.Errorf("icmp with %d operands", len(cmp.Ops))
	}
	rA, rB, swapped, err := e.cmpOperands(cmp.Ops[0], cmp.Ops[1])
	if err != nil {
		return err
	}
	cond, ok := armCond(cmp.Pred)
	if !ok {
		return fmt.Errorf("unsupported icmp predicate %s", cmp.Pred)
	}
	if swapped {
		cond = armSwapCond(cond)
	}
	if neg {
		cond = invCond(cond)
	}
	tr := e.newLabel()
	e.line("cmp %s, %s", rA, rB)
	e.condBranch(cond, tr)
	if err := e.emitPhiCopies(in.Labels[1], e.cur); err != nil {
		return err
	}
	e.jump(blockLabel(e.fn, in.Labels[1]))
	e.label(tr)
	if err := e.emitPhiCopies(in.Labels[0], e.cur); err != nil {
		return err
	}
	e.jump(blockLabel(e.fn, in.Labels[0]))
	return nil
}

func (e *arm) emitBr(in *Inst) error {
	if len(in.Labels) == 1 {
		if err := e.emitPhiCopies(in.Labels[0], e.cur); err != nil {
			return err
		}
		e.jump(blockLabel(e.fn, in.Labels[0]))
		return nil
	}
	if len(in.Ops) > 0 && in.Ops[0].Kind == VLocal {
		if b, ok := e.brCond[in.Ops[0].Name]; ok {
			return e.emitBrCmp(in, b.cmp, b.neg)
		}
	}
	cond, err := e.loadValTo(in.Ops[0], "r0")
	if err != nil {
		return err
	}
	tr := e.newLabel()
	e.line("cmp %s, #0", cond)
	e.condBranch("ne", tr)
	if err := e.emitPhiCopies(in.Labels[1], e.cur); err != nil {
		return err
	}
	e.jump(blockLabel(e.fn, in.Labels[1]))
	e.label(tr)
	if err := e.emitPhiCopies(in.Labels[0], e.cur); err != nil {
		return err
	}
	e.line("b %s", blockLabel(e.fn, in.Labels[0]))
	return nil
}

func (e *arm) emitSwitch(in *Inst) error {
	if in.Ty != nil && in.Ty.Size() > 4 {
		if err := e.loadPair(in.Ops[0], "r0", "r1"); err != nil {
			return err
		}
		for _, c := range in.Cases {
			lo := uint64(uint32(c.Val.U))
			hi := uint64(uint32(c.Val.U >> 32))
			e.li("r2", lo)
			e.line("eors r2, r0")
			e.li("r3", hi)
			e.line("eors r3, r1")
			e.line("orrs r2, r3")
			e.condBranch("eq", blockLabel(e.fn, c.Dest))
		}
	} else {
		cond, err := e.loadValTo(in.Ops[0], "r0")
		if err != nil {
			return err
		}
		if e.wide && e.sizeLevel > 0 && cond != "r1" && e.emitArmSwitchTable(in, cond) {
			return nil
		}
		for _, c := range in.Cases {
			e.li("r1", uint64(uint32(c.Val.U)))
			e.line("cmp %s, r1", cond)
			e.condBranch("eq", blockLabel(e.fn, c.Dest))
		}
	}
	if err := e.emitPhiCopies(in.Labels[0], e.cur); err != nil {
		return err
	}
	e.line("b %s", blockLabel(e.fn, in.Labels[0]))
	return nil
}

// emitArmSwitchTable replaces a dense i32 switch compare chain with a
// Thumb-2 tbh jump table.  All targets must be forward labels in the same
// function, and the table is emitted inline immediately after the tbh so the
// hardware PC base is the first table entry.
func (e *arm) emitArmSwitchTable(in *Inst, cond string) bool {
	if len(in.Cases) < 3 || len(in.Cases) > 256 {
		return false
	}
	// Map current block and require every destination to be emitted later.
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
	vals := make([]int64, 0, len(in.Cases))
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
		vals = append(vals, v)
		if i == 0 || v < lo {
			lo = v
		}
		if i == 0 || v > hi {
			hi = v
		}
	}
	if lo > 255 {
		return false
	}
	span := hi - lo + 1
	if span <= 0 || span > 256 {
		return false
	}
	// Linear form is roughly 6 bytes per case; table dispatch is 8 bytes plus
	// one halfword per slot.
	if 2*int(span)+8 >= 6*len(in.Cases) {
		return false
	}
	def := e.newLabel()
	if lo == 0 {
		e.line("mov r1, %s", cond)
	} else {
		e.line("subs r1, %s, #%d", cond, lo)
	}
	e.line("cmp r1, #%d", span-1)
	e.line("bhi %s", def)
	e.line("tbh [pc, r1, lsl #1]")
	for i := int64(0); i < span; i++ {
		dest := def
		if d, ok := dests[lo+i]; ok {
			dest = d
		}
		e.line(".tbhword %s+%d", dest, 2*i)
	}
	e.label(def)
	if err := e.emitPhiCopies(in.Labels[0], e.cur); err != nil {
		return false
	}
	e.line("b %s", blockLabel(e.fn, in.Labels[0]))
	return true
}

func (e *arm) emitPhiCopies(dest, pred string) error {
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
			if err := e.loadVal(in.Ops[idx], "r0"); err != nil {
				return err
			}
			e.storeSlotReg(e.phiTmp[in.Dst], "r0")
			continue
		}
		for w := 0; w < nw; w++ {
			if err := e.loadAggWord(in.Ops[idx], w, "r0"); err != nil {
				return err
			}
			e.storeSlotReg(e.phiTmp[in.Dst]+w*4, "r0")
		}
	}
	for _, in := range phis {
		nw := wordsOf(in)
		if nw <= 1 {
			if r := e.alloc[in.Dst]; r != "" {
				e.loadSlot(e.phiTmp[in.Dst], r)
				continue
			}
			e.loadSlot(e.phiTmp[in.Dst], "r0")
			e.storeSlotReg(e.slots[in.Dst], "r0")
			continue
		}
		for w := 0; w < nw; w++ {
			e.loadSlot(e.phiTmp[in.Dst]+w*4, "r0")
			e.storeSlotReg(e.slots[in.Dst]+w*4, "r0")
		}
	}
	return nil
}

// reloadCallHoist restores a loop constant resident in caller-saved r12
// after a call clobbered it.
func (e *arm) reloadCallHoist() {
	for _, h := range e.hoist {
		if h.reg != "r12" {
			continue
		}
		if h.sym != "" {
			e.symLit(h.reg, h.sym)
			continue
		}
		e.wideConst(h.reg, h.val)
	}
}

func (e *arm) emitCall(in *Inst) error {
	name := in.Callee
	if strings.HasPrefix(name, "llvm.") {
		return e.emitIntrinsic(in)
	}
	type place struct {
		reg  int
		word int
	}
	places := make([]place, len(in.Ops))
	sret := sretType(in.Ty)
	ri, sw := 0, 0
	if sret {
		ri = 1
	}
	for i, ty := range in.OpTys {
		w := words(ty)
		if w == 2 && ri&1 == 1 {
			ri++
		}
		if ri+w <= 4 && ri < 4 {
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
	for i, v := range in.Ops {
		p := places[i]
		if p.reg >= 0 {
			continue
		}
		ty := in.OpTys[i]
		if ty.Size() > 4 {
			for w := 0; w < words(ty); w++ {
				if err := e.loadAggWord(v, w, "r0"); err != nil {
					return err
				}
				e.storeSlotRegKeep(p.word*4+w*4, "r0")
			}
		} else {
			if err := e.loadVal(v, "r0"); err != nil {
				return err
			}
			e.storeSlotRegKeep(p.word*4, "r0")
		}
	}
	for i, v := range in.Ops {
		p := places[i]
		if p.reg < 0 {
			continue
		}
		ty := in.OpTys[i]
		if ty.Size() > 4 {
			for w := 0; w < words(ty); w++ {
				if err := e.loadAggWord(v, w, fmt.Sprintf("r%d", p.reg+w)); err != nil {
					return err
				}
			}
		} else if err := e.loadVal(v, fmt.Sprintf("r%d", p.reg)); err != nil {
			return err
		}
	}
	if sret {
		if in.Dst == "" {
			return fmt.Errorf("sret call %s without destination", name)
		}
		e.addrOf(e.slots[in.Dst], "r0")
	}
	if in.Indirect {
		if err := e.loadVal(Value{Kind: VLocal, Name: in.Callee}, "r12"); err != nil {
			return err
		}
		e.line("blx r12")
	} else {
		e.line("bl %s", name)
	}
	e.reloadCallHoist()
	if in.Dst != "" && in.Ty != nil && in.Ty.Kind != KVoid {
		if sret {
			// The callee wrote the aggregate straight into this slot.
		} else if in.Ty.Size() > 4 {
			off := e.slots[in.Dst]
			e.storeSlotReg(off, "r0")
			e.storeSlotReg(off+4, "r1")
		} else {
			e.storeSlotReg(e.slots[in.Dst], "r0")
		}
	}
	return nil
}

// loadAggWord loads word w of an aggregate SSA value into reg.
// loadAggWord loads word w of an aggregate or 64-bit scalar SSA value into
// reg.  VInt constants carry the full 64-bit bit pattern in U, so their low
// and high words are materialised directly instead of going through a 32-bit
// local slot.
func (e *arm) loadAggWord(v Value, w int, reg string) error {
	switch v.Kind {
	case VLocal:
		// A scalar value may have been block-allocated to a register; the
		// trunc/staging paths still ask loadAggWord for word 0 of it.
		if w == 0 {
			if src, ok := e.alloc[v.Name]; ok {
				if src != reg {
					e.line("mov %s, %s", reg, src)
				}
				return nil
			}
			if src, ok := e.paramReg[v.Name]; ok {
				if src != reg {
					e.line("mov %s, %s", reg, src)
				}
				return nil
			}
			if src, ok := e.regAlias[v.Name]; ok {
				if src != reg {
					e.line("mov %s, %s", reg, src)
				}
				return nil
			}
			if off, ok := e.allocas[v.Name]; ok {
				e.addrOf(off, reg)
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
		e.li(reg, uint64(uint32(v.U>>uint(w*32))))
		return nil
	case VBool:
		if w == 0 {
			e.li(reg, v.U&1)
		} else {
			e.li(reg, 0)
		}
		return nil
	case VNull, VUndef:
		e.li(reg, 0)
		return nil
	}
	return fmt.Errorf("aggregate word from non-local %s", v.String())
}

func callStackWordsARM(in *Inst) int {
	ri, sw := 0, 0
	if sretType(in.Ty) {
		ri = 1
	}
	for _, ty := range in.OpTys {
		w := words(ty)
		if w == 2 && ri&1 == 1 {
			ri++
		}
		if ri+w <= 4 && ri < 4 {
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

func (e *arm) emitIntrinsic(in *Inst) error {
	switch {
	case in.Callee == "llvm.goc.inlineasm":
		if len(in.Ops) == 0 {
			return fmt.Errorf("inline asm without template")
		}
		tmpl, err := inlineAsmTemplate(e.m, in.Ops[0])
		if err != nil {
			return err
		}
		writeInlineAsm(e.b, tmpl)
		return nil
	case strings.HasPrefix(in.Callee, "llvm.va_start"):
		if err := e.loadVal(in.Ops[0], "r1"); err != nil {
			return err
		}
		if e.nFixed < 4 {
			e.addrOf(e.saveOff+e.nFixed*4, "r0")
		} else {
			e.addrOf(e.frame+(e.nFixed-4)*4, "r0")
		}
		e.line("str r0, [r1]")
		return nil
	case strings.HasPrefix(in.Callee, "llvm.va_end"):
		return nil
	case strings.HasPrefix(in.Callee, "llvm.va_copy"):
		if err := e.loadVal(in.Ops[0], "r0"); err != nil {
			return err
		}
		if err := e.loadVal(in.Ops[1], "r1"); err != nil {
			return err
		}
		e.line("ldr r2, [r1]")
		e.line("str r2, [r0]")
		return nil
	case strings.HasPrefix(in.Callee, "llvm.memcpy"), strings.HasPrefix(in.Callee, "llvm.memmove"):
		if len(in.Ops) < 3 {
			return fmt.Errorf("memcpy with %d args", len(in.Ops))
		}
		if err := e.loadVal(in.Ops[0], "r0"); err != nil {
			return err
		}
		if err := e.loadVal(in.Ops[1], "r1"); err != nil {
			return err
		}
		if err := e.loadVal(in.Ops[2], "r2"); err != nil {
			return err
		}
		e.line("bl memcpy")
		return nil
	case strings.HasPrefix(in.Callee, "llvm.memset"):
		if len(in.Ops) < 3 {
			return fmt.Errorf("memset with %d args", len(in.Ops))
		}
		if err := e.loadVal(in.Ops[0], "r0"); err != nil {
			return err
		}
		if err := e.loadVal(in.Ops[1], "r1"); err != nil {
			return err
		}
		if err := e.loadVal(in.Ops[2], "r2"); err != nil {
			return err
		}
		e.line("bl memset")
		return nil
	}
	if in.Dst != "" {
		e.li("r0", 0)
		return e.storeDst(in.Dst, "r0")
	}
	return nil
}
