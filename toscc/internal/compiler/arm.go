package compiler

import (
	"fmt"
	"math/bits"
	"sort"
	"strings"
)

// ARM Thumb-2 backend (ARMv7-M / Cortex-M3). It runs the same SSA-out TIR
// through the shared graph-coloring register allocator as RV32. Vregs use the
// AAPCS callee-saved registers r4..r10, r0..r3 are ABI argument/return and
// low scratch registers, r11 is unused, and r12 is the call/address scratch.
type ARMOptions struct {
	CPU    string
	Thumb1 bool
}

type ARMStats struct {
	AsmBytes int
}

type armGen struct {
	m            *Module
	fn           *Func
	sb           strings.Builder
	err          error
	labelBase    string
	seq          int
	alloc        *RegAllocResult
	regNames     []string
	hasCalls     bool
	usePool      bool
	pushRegs     []string
	pushBytes    int
	frame        int
	outArea      int
	indirectAt   int
	spillBase    int
	objOff       []int
	globalName   map[int]string
	thumb1       bool
	calleeColors int
	// thumb1Wide uses long-branch sequences for functions whose size exceeds
	// the Thumb-1 unconditional B reach (+/-2 KiB).
	thumb1Wide bool
	// sharedEpi emits one epilogue at the end of the function and branches
	// from each return/tail-call block to it.
	sharedEpi bool
	epiLabel  string
	globBase  map[string]string
	globOff   map[string]int
	// Thumb-1 branch range tracking used to select short B/Bcc encodings.
	trackPos     bool
	totalInstr   int
	curPos       int
	labelPos     map[string]int
	prevLabelPos map[string]int
	pendingLits  map[string]bool
	// curBytes accumulates a conservative byte estimate for pool placement.
	curBytes int
}

func EmitARM(m *Module, opts ARMOptions) (string, ARMStats, error) {
	m = cloneModule(m)
	pruneUnreachableFunctions(m)
	thumb1 := opts.Thumb1 || strings.HasPrefix(opts.CPU, "cortex-m0") ||
		strings.HasPrefix(opts.CPU, "cortex-m1")
	var glayout *armGlobalLayout
	if m.FullC {
		glayout = layoutARMGlobals(m)
	}
	var sb strings.Builder
	var stats ARMStats
	sb.WriteString("\t.syntax unified\n\t.thumb\n\t.text\n")
	for fidx, fn := range m.Funcs {
		if m.FullC && !thumb1 {
			foldSwitchChains(fn)
		}
		lowerARMCalls(fn, thumb1)
		g := &armGen{
			m:          m,
			fn:         fn,
			labelBase:  fmt.Sprintf("a%d", fidx),
			globalName: map[int]string{},
			indirectAt: -1,
			thumb1:     thumb1,
		}
		if glayout != nil {
			g.globBase = glayout.baseBySym
			g.globOff = glayout.offBySym
		}
		if !m.FullC {
			for _, gl := range m.Globals {
				g.globalName[gl.Base] = gl.Name
			}
		}
		if err := g.prepare(); err != nil {
			return "", stats, fmt.Errorf("function %s: %w", fn.Name, err)
		}
		if err := g.emitFunc(); err != nil {
			return "", stats, fmt.Errorf("function %s: %w", fn.Name, err)
		}
		sb.WriteString(g.sb.String())
	}
	codeText := mergeARMTails(sb.String(), thumb1)
	codeText = outlineARMRepeatedStraightLine(codeText, thumb1)
	codeText = peepholeARMMovForward(codeText, thumb1)
	codeText = peepholeARMRedundantCmp(codeText)
	if !thumb1 {
		codeText = peepholeARMThumb2CBZ(codeText)
	}
	sb.Reset()
	sb.WriteString(codeText)
	if !strings.HasSuffix(codeText, "\n") {
		sb.WriteByte('\n')
	}
	for _, raw := range m.TopAsm {
		sb.WriteString("\n")
		sb.WriteString(raw)
		if !strings.HasSuffix(raw, "\n") {
			sb.WriteByte('\n')
		}
	}
	if m.FullC {
		emitARMGlobalsLayout(&sb, m, glayout)
	} else {
		emitARMGlobals(&sb, m)
	}
	stats.AsmBytes = sb.Len()
	return sb.String(), stats, nil
}

func (g *armGen) line(format string, args ...any) {
	s := fmt.Sprintf(format, args...)
	fmt.Fprintf(&g.sb, "\t%s\n", s)
	g.curBytes += armAsmLineMaxBytes(s)
	if g.trackPos {
		g.accountLine(s)
	}
}

// armAsmLineMaxBytes is a conservative upper bound on a Thumb instruction
// line's encoded size (4 bytes for any instruction). Data directives are
// accounted by their element count; labels and section directives take none.
func armAsmLineMaxBytes(s string) int {
	t := strings.TrimSpace(s)
	if t == "" {
		return 0
	}
	if strings.HasPrefix(t, ".word") || strings.HasPrefix(t, ".long") {
		f := strings.Fields(t)
		n := len(f) - 1
		if n < 1 {
			n = 1
		}
		return 4 * n
	}
	if strings.HasPrefix(t, ".short") {
		f := strings.Fields(t)
		n := len(f) - 1
		if n < 1 {
			n = 1
		}
		return 2 * n
	}
	if strings.HasPrefix(t, ".byte") {
		f := strings.Fields(t)
		n := len(f) - 1
		if n < 1 {
			n = 1
		}
		return n
	}
	if strings.HasPrefix(t, ".") {
		if strings.HasPrefix(t, ".p2align") || strings.HasPrefix(t, ".balign") || strings.HasPrefix(t, ".align") {
			return 4
		}
		return 0
	}
	return 4
}

func (g *armGen) accountLine(s string) {
	fields := strings.Fields(s)
	if len(fields) == 0 {
		return
	}
	op := fields[0]
	switch op {
	case ".ltorg":
		if len(g.pendingLits) > 0 {
			if g.curPos%4 != 0 {
				g.curPos += 4 - g.curPos%4
			}
			g.curPos += 4 * len(g.pendingLits)
			g.pendingLits = map[string]bool{}
		}
		return
	case ".word":
		n := 0
		if len(fields) > 1 {
			rest := strings.TrimSpace(strings.TrimPrefix(s, ".word"))
			n = strings.Count(rest, ",") + 1
		}
		g.curPos += 4 * n
		return
	case ".byte":
		n := 0
		if len(fields) > 1 {
			rest := strings.TrimSpace(strings.TrimPrefix(s, ".byte"))
			n = strings.Count(rest, ",") + 1
		}
		g.curPos += n
		return
	case ".balign", ".p2align":
		if op == ".balign" && len(fields) > 1 {
			align := 0
			fmt.Sscanf(fields[1], "%d", &align)
			if align > 1 && g.curPos%align != 0 {
				g.curPos += align - g.curPos%align
			}
		}
		return
	}
	if strings.HasPrefix(op, ".") {
		return
	}
	if op == "bl" || op == "movw" || op == "movt" {
		g.curPos += 4
		return
	}
	if op == "ldr" || op == "ldr.w" {
		if idx := strings.Index(s, "="); idx >= 0 {
			expr := strings.TrimSpace(s[idx+1:])
			if g.pendingLits != nil {
				g.pendingLits[expr] = true
			}
		}
	}
	g.curPos += 2
}

func (g *armGen) label(s string) {
	fmt.Fprintf(&g.sb, "%s:\n", s)
	if g.trackPos && g.labelPos != nil {
		g.labelPos[s] = g.curPos
	}
}

func (g *armGen) resolveLabelPos(name string) (int, bool) {
	if g.labelPos != nil {
		if p, ok := g.labelPos[name]; ok {
			return p, true
		}
	}
	if g.prevLabelPos != nil {
		if p, ok := g.prevLabelPos[name]; ok {
			return p, true
		}
	}
	return 0, false
}
func (g *armGen) nextLabel(prefix string) string {
	g.seq++
	return fmt.Sprintf(".L%s_%s_%d", g.labelBase, prefix, g.seq)
}
func (g *armGen) blockLabel(id int) string {
	return fmt.Sprintf(".L%s_b%d", g.labelBase, id)
}

func isLowReg(reg string) bool {
	return len(reg) == 2 && reg[0] == 'r' && reg[1] >= '0' && reg[1] <= '7'
}

func (g *armGen) scratchA() string { return "r3" }
func (g *armGen) scratchB() string {
	if g.thumb1 {
		return "r7"
	}
	return "r2"
}

func (g *armGen) tmpReg() string {
	if g.thumb1 {
		return "r7"
	}
	return "r12"
}

func (g *armGen) thumb1Literal(reg, expr string) {
	if !isLowReg(reg) {
		low := "r7"
		if reg == "r7" {
			low = "r3"
		}
		g.thumb1Literal(low, expr)
		g.line("mov %s, %s", reg, low)
		return
	}
	lit := g.nextLabel("lit")
	end := g.nextLabel("lite")
	g.line("ldr %s, %s", reg, lit)
	g.line("b %s", end)
	g.line(".balign 4")
	g.label(lit)
	g.line(".word %s", expr)
	g.label(end)
}

// thumb2ModImm reports whether v is encodable as a Thumb-2 modified
// immediate (MOV.W/AND.W/ORR.W/EOR.W/CMP.W).
func thumb2ModImm(v uint32) bool {
	for rot := 0; rot < 32; rot += 2 {
		if bits.RotateLeft32(v, rot) <= 0xff {
			return true
		}
	}
	b := v & 0xff
	if v == b*0x01010101 {
		return true
	}
	if v>>24 == 0 && (v>>8)&0xff == 0 && (v>>16)&0xff == b {
		return true
	}
	if v&0xff == 0 && (v>>16)&0xff == 0 && (v>>8)&0xff == v>>24 {
		return true
	}
	return false
}

func (g *armGen) mov32(reg string, v int32) {
	u := uint32(v)
	lo := u & 0xffff
	hi := u >> 16
	if hi == 0 && lo <= 255 && isLowReg(reg) {
		g.line("movs %s, #%d", reg, lo)
		return
	}
	if g.thumb1 {
		if g.usePool {
			g.line("ldr %s, =0x%08x", reg, u)
		} else {
			g.thumb1Literal(reg, fmt.Sprintf("0x%08x", u))
		}
		return
	}
	if !isLowReg(reg) {
		if hi == 0 {
			g.line("movw %s, #%d", reg, lo)
			return
		}
		if thumb2ModImm(u) {
			g.line("mov.w %s, #0x%08x", reg, u)
			return
		}
		if nv := ^u; nv <= 0xff {
			g.line("mvn %s, #%d", reg, nv)
			return
		}
	}
	if g.usePool {
		g.line("ldr %s, =0x%08x", reg, u)
		return
	}
	if hi == 0 {
		g.line("movw %s, #%d", reg, lo)
		return
	}
	g.line("movw %s, #%d", reg, lo)
	g.line("movt %s, #%d", reg, hi)
}

func armInvCond(cc string) string {
	switch cc {
	case "eq":
		return "ne"
	case "ne":
		return "eq"
	case "lt":
		return "ge"
	case "ge":
		return "lt"
	case "le":
		return "gt"
	case "gt":
		return "le"
	case "lo":
		return "hs"
	case "hs":
		return "lo"
	case "ls":
		return "hi"
	case "hi":
		return "ls"
	}
	return "ne"
}

func (g *armGen) addrSym(reg, name string) {
	if g.thumb1 && !g.usePool {
		g.thumb1Literal(reg, name)
		return
	}
	if g.usePool {
		g.line("ldr %s, =%s", reg, name)
		return
	}
	g.line("movw %s, #:lower16:%s", reg, name)
	g.line("movt %s, #:upper16:%s", reg, name)
}

func (g *armGen) addImm(reg string, imm int32, scratch string) {
	if imm == 0 {
		return
	}
	if g.thumb1 {
		if reg == scratch {
			scratch = "r7"
			if reg == "r7" {
				scratch = "r3"
			}
		}
		if imm > 0 && imm <= 255 && isLowReg(reg) {
			g.line("adds %s, #%d", reg, imm)
			return
		}
		if imm < 0 && -imm <= 255 && isLowReg(reg) {
			g.line("subs %s, #%d", reg, -imm)
			return
		}
		g.mov32(scratch, imm)
		g.line("adds %s, %s", reg, scratch)
		return
	}
	if reg == scratch {
		scratch = "r12"
		if reg == "r12" {
			scratch = "r3"
		}
	}
	g.mov32(scratch, imm)
	g.line("add %s, %s, %s", reg, reg, scratch)
}

func armAlignUp(v, a int) int {
	if a < 1 {
		a = 1
	}
	return (v + a - 1) &^ (a - 1)
}

func (g *armGen) spillOff(slot int) int { return g.spillBase + 4*slot }

func (g *armGen) colorReg(v int) (string, bool) {
	if g.alloc == nil {
		return "", false
	}
	c, ok := g.alloc.Color[v]
	if !ok || c < 0 || c >= len(g.regNames) {
		return "", false
	}
	return g.regNames[c], true
}

func (g *armGen) loadSpillScratch(dst string, off int, _ string) {
	if g.thumb1 {
		if off >= 0 && off <= 1020 && off%4 == 0 {
			g.line("ldr %s, [sp, #%d]", dst, off)
			return
		}
		g.mov32(dst, int32(off))
		g.line("add %s, sp", dst)
		g.line("ldr %s, [%s]", dst, dst)
		return
	}
	if off >= 0 && off <= 4092 && off%4 == 0 {
		g.line("ldr %s, [sp, #%d]", dst, off)
		return
	}
	g.mov32(dst, int32(off))
	g.line("add %s, sp, %s", dst, dst)
	g.line("ldr %s, [%s]", dst, dst)
}

func (g *armGen) storeSpillScratch(src string, off int, _ string) {
	if g.thumb1 {
		if off >= 0 && off <= 1020 && off%4 == 0 {
			g.line("str %s, [sp, #%d]", src, off)
			return
		}
		addr := g.tmpReg()
		if addr == src {
			addr = g.scratchA()
		}
		g.mov32(addr, int32(off))
		g.line("add %s, sp", addr)
		g.line("str %s, [%s]", src, addr)
		return
	}
	if off >= 0 && off <= 4092 && off%4 == 0 {
		g.line("str %s, [sp, #%d]", src, off)
		return
	}
	addr := g.tmpReg()
	if addr == src {
		addr = g.scratchA()
	}
	g.mov32(addr, int32(off))
	g.line("add %s, sp, %s", addr, addr)
	g.line("str %s, [%s]", src, addr)
}

func (g *armGen) loadSlotSelf(reg string, off int) {
	if g.thumb1 {
		if off >= 0 && off <= 1020 && off%4 == 0 {
			g.line("ldr %s, [sp, #%d]", reg, off)
			return
		}
		g.mov32(reg, int32(off))
		g.line("add %s, sp", reg)
		g.line("ldr %s, [%s]", reg, reg)
		return
	}
	if off >= 0 && off <= 4092 && off%4 == 0 {
		g.line("ldr %s, [sp, #%d]", reg, off)
		return
	}
	g.mov32(reg, int32(off))
	g.line("add %s, sp, %s", reg, reg)
	g.line("ldr %s, [%s]", reg, reg)
}

func (g *armGen) getSrc(op Operand, scratch string) (string, error) {
	if op.Kind == OpndImm {
		g.mov32(scratch, op.Imm)
		return scratch, nil
	}
	if op.Reg < 0 || op.Reg >= len(g.fn.VTypes) {
		return "", fmt.Errorf("bad vreg operand %d", op.Reg)
	}
	if r, ok := g.colorReg(op.Reg); ok {
		return r, nil
	}
	if slot, ok := g.alloc.SpillSlot[op.Reg]; ok {
		g.loadSpillScratch(scratch, g.spillOff(slot), "r1")
		return scratch, nil
	}
	return "", fmt.Errorf("vreg %d has no location", op.Reg)
}

func (g *armGen) storeSpilledResult(dst int, reg string) error {
	if dst < 0 {
		return nil
	}
	if r, ok := g.colorReg(dst); ok {
		if r != reg {
			g.line("mov %s, %s", r, reg)
		}
		return nil
	}
	if slot, ok := g.alloc.SpillSlot[dst]; ok {
		g.storeSpillScratch(reg, g.spillOff(slot), "r1")
		return nil
	}
	return fmt.Errorf("destination vreg %d has no location", dst)
}

func (g *armGen) resultReg(in *Instr) string {
	if r, ok := g.colorReg(in.Dst); ok {
		return r
	}
	return "r3"
}

func (g *armGen) loadCallArg(dst string, op Operand) error {
	if op.Kind == OpndImm {
		g.mov32(dst, op.Imm)
		return nil
	}
	if op.Reg < 0 || op.Reg >= len(g.fn.VTypes) {
		return fmt.Errorf("bad call arg vreg %d", op.Reg)
	}
	if r, ok := g.colorReg(op.Reg); ok {
		if r != dst {
			g.line("mov %s, %s", dst, r)
		}
		return nil
	}
	if slot, ok := g.alloc.SpillSlot[op.Reg]; ok {
		g.loadSpillScratch(dst, g.spillOff(slot), g.tmpReg())
		return nil
	}
	return fmt.Errorf("call arg vreg %d has no location", op.Reg)
}

// lowerARMCalls rewrites helper-style TIR ops into ordinary calls so the
// register allocator sees every call site (caller-saved colors become
// unavailable to values live across it) and codegen only needs one call path.
func lowerARMCalls(fn *Func, thumb1 bool) {
	for _, blk := range fn.Blocks {
		for i := range blk.Instrs {
			in := &blk.Instrs[i]
			switch in.Op {
			case OpMemcpy:
				*in = Instr{Op: OpCall, Dst: -1, FuncName: "memcpy",
					Args: []Operand{in.X, in.Y, immOp(int32(in.Len))}, Line: in.Line}
			case OpMemset:
				*in = Instr{Op: OpCall, Dst: -1, FuncName: "memset",
					Args: []Operand{in.X, in.Y, immOp(int32(in.Len))}, Line: in.Line}
			case OpDiv, OpMod:
				if !thumb1 {
					continue
				}
				name := "__arm_sdiv"
				if in.Op == OpMod {
					name = "__arm_smod"
				}
				if in.Unsigned {
					if in.Op == OpDiv {
						name = "__arm_udiv"
					} else {
						name = "__arm_umod"
					}
				}
				*in = Instr{Op: OpCall, Dst: in.Dst, FuncName: name,
					Args: []Operand{in.X, in.Y}, Line: in.Line}
			}
		}
	}
}

// armCallPrefs biases call results, return values and the first three call
// arguments toward the AAPCS r0..r2 registers exposed as caller-saved colors.
func armCallPrefs(fn *Func, calleeColors int) map[int]int {
	pref := map[int]int{}
	for _, blk := range fn.Blocks {
		for i := range blk.Instrs {
			in := &blk.Instrs[i]
			switch in.Op {
			case OpCall, OpCallIndirect, OpTailCall:
				if in.Op != OpTailCall && in.Dst >= 0 {
					if _, ok := pref[in.Dst]; !ok {
						pref[in.Dst] = calleeColors
					}
				}
				for ai, a := range in.Args {
					if ai >= 3 {
						break
					}
					if a.Kind == OpndReg {
						if _, ok := pref[a.Reg]; !ok {
							pref[a.Reg] = calleeColors + ai
						}
					}
				}
			case OpRet:
				if in.HasVal && in.X.Kind == OpndReg {
					if _, ok := pref[in.X.Reg]; !ok {
						pref[in.X.Reg] = calleeColors
					}
				}
			}
		}
	}
	return pref
}

func (g *armGen) prepare() error {
	fnInstr := 0
	for _, blk := range g.fn.Blocks {
		fnInstr += len(blk.Instrs)
	}
	hoistRepeatedConstantsARM(g.fn, g.thumb1)
	foldARMIndexedOps(g.fn, g.thumb1)
	minGlobUses := 4
	if g.thumb1 {
		minGlobUses = 5
	}
	fuseARMFlatGlobals(g.fn, g.globBase, g.globOff, minGlobUses, g.thumb1)
	if g.thumb1 {
		// Thumb-1 ALU/load/store instructions require low registers; r7 is the
		// reserved low scratch, so r4..r6 (callee-saved) plus r0 (caller-saved)
		// are the allocatable vreg registers.
		g.regNames = []string{"r4", "r5", "r6", "r0", "r1", "r2"}
		g.calleeColors = 3
		// Quadratic degree weighting helps large functions with heavy spill
		// pressure, while small functions prefer the simpler linear metric.
		useSq := fnInstr >= 1500
		useW := 1
		if useSq {
			useW = 4
		}
		g.alloc = allocRegisters(g.fn, RegAllocConfig{
			Palette:            []int{0, 1, 2, 3, 4, 5},
			CoalesceMoves:      true,
			CalleeColors:       3,
			Pref:               armCallPrefs(g.fn, 3),
			ReuseSpills:        true,
			SpillUseWeight:     useW,
			SpillDegreeSquared: useSq,
		})
	} else {
		g.regNames = []string{"r4", "r5", "r6", "r7", "r8", "r9", "r10", "r11", "r0", "r1"}
		g.calleeColors = 8
		g.alloc = allocRegisters(g.fn, RegAllocConfig{
			Palette:            []int{0, 1, 2, 3, 4, 5, 6, 7, 8, 9},
			CoalesceMoves:      true,
			CalleeColors:       8,
			Pref:               armCallPrefs(g.fn, 8),
			ReuseSpills:        true,
			SpillUseWeight:     4,
			SpillDegreeSquared: true,
		})
	}
	pruneNoopMoves(g.fn, g.alloc)
	simplifyCFGPostSSA(g.fn)

	totalInstr, maxBlockInstr := 0, 0
	maxExtra := 0
	hasIndirect := false
	hasCalls := false
	usedColors := map[int]bool{}
	for _, blk := range g.fn.Blocks {
		if len(blk.Instrs) > maxBlockInstr {
			maxBlockInstr = len(blk.Instrs)
		}
		totalInstr += len(blk.Instrs)
		for i := range blk.Instrs {
			in := &blk.Instrs[i]
			switch in.Op {
			case OpCall, OpTailCall:
				hasCalls = true
				if n := len(in.Args) - 4; n > maxExtra {
					maxExtra = n
				}
			case OpCallIndirect:
				hasCalls = true
				hasIndirect = true
				if n := len(in.Args) - 4; n > maxExtra {
					maxExtra = n
				}
			}
			mark := func(op Operand) {
				if op.Kind == OpndReg {
					if c, ok := g.alloc.Color[op.Reg]; ok && c < g.calleeColors {
						usedColors[c] = true
					}
				}
			}
			in.eachUseRO(mark)
			if d, ok := in.writesVReg(); ok {
				if c, ok := g.alloc.Color[d]; ok && c < g.calleeColors {
					usedColors[c] = true
				}
			}
		}
	}
	g.hasCalls = hasCalls
	g.totalInstr = totalInstr
	if g.thumb1 {
		// Save lr in every Thumb-1 function so long internal branches can use
		// BL (32-bit range) without losing the function return address.
		g.hasCalls = true
		g.usePool = true
		g.thumb1Wide = totalInstr > 250 || len(g.fn.Blocks) > 60
	} else {
		// Thumb-2 literal loads reach +/-4 KiB; the pool is emitted only at
		// safe (non-fallthrough) block boundaries by emitFunc.
		g.usePool = true
	}

	g.pushRegs = nil
	if g.thumb1 {
		g.pushRegs = append(g.pushRegs, "r7")
	}
	for c := 0; c < g.calleeColors; c++ {
		if usedColors[c] {
			g.pushRegs = append(g.pushRegs, g.regNames[c])
		}
	}
	if g.hasCalls {
		g.pushRegs = append(g.pushRegs, "lr")
	}
	// Odd push lists still need 8-byte SP alignment. Prefer padding with an
	// unused low callee-saved register (no extra code bytes, 16-bit PUSH/POP)
	// over emitting a 4-byte SP adjust around the body.
	if len(g.pushRegs)%2 == 1 {
		usedPush := map[string]bool{}
		for _, r := range g.pushRegs {
			usedPush[r] = true
		}
		padCands := []string{"r4", "r5", "r6", "r7", "r8", "r9", "r10", "r11"}
		if g.thumb1 {
			padCands = []string{"r4", "r5", "r6", "r7"}
		}
		for _, cand := range padCands {
			if !usedPush[cand] {
				g.pushRegs = append(g.pushRegs, cand)
				break
			}
		}
	}
	g.sortPushRegs()
	g.pushBytes = 4 * len(g.pushRegs)

	g.outArea = armAlignUp(maxExtra*4, 8)
	g.indirectAt = -1
	if hasIndirect {
		g.indirectAt = g.outArea
		g.outArea += 4
	}
	g.spillBase = g.outArea
	off := g.spillBase + 4*g.alloc.NumSpills
	g.objOff = make([]int, len(g.fn.Objects))
	for i, obj := range g.fn.Objects {
		off = armAlignUp(off, obj.Align)
		g.objOff[i] = off
		off += obj.Size
	}
	// Keep SP 8-byte aligned in the function body and at call sites.
	frame := armAlignUp(off, 8)
	if (g.pushBytes+frame)%8 != 0 {
		frame += 4
	}
	g.frame = frame
	return nil
}

func (g *armGen) sortPushRegs() {
	if len(g.pushRegs) == 0 {
		return
	}
	rank := func(r string) int {
		switch r {
		case "lr":
			return 100
		case "pc":
			return 101
		}
		if len(r) >= 2 && r[0] == 'r' {
			n := 0
			for i := 1; i < len(r); i++ {
				if r[i] < '0' || r[i] > '9' {
					break
				}
				n = n*10 + int(r[i]-'0')
			}
			return n
		}
		return 50
	}
	sort.SliceStable(g.pushRegs, func(i, j int) bool { return rank(g.pushRegs[i]) < rank(g.pushRegs[j]) })
}

func (g *armGen) subSP(n int) {
	if n == 0 {
		return
	}
	if g.thumb1 {
		for n > 0 {
			chunk := n
			if chunk > 508 {
				chunk = 508
			}
			g.line("sub sp, sp, #%d", chunk)
			n -= chunk
		}
		return
	}
	if n <= 508 && n%4 == 0 {
		g.line("sub sp, sp, #%d", n)
		return
	}
	for n > 0 {
		chunk := n
		if chunk > 4092 {
			chunk = 4092
		}
		g.line("subw sp, sp, #%d", chunk)
		n -= chunk
	}
}
func (g *armGen) addSP(n int) {
	if n == 0 {
		return
	}
	if g.thumb1 {
		for n > 0 {
			chunk := n
			if chunk > 508 {
				chunk = 508
			}
			g.line("add sp, sp, #%d", chunk)
			n -= chunk
		}
		return
	}
	if n <= 508 && n%4 == 0 {
		g.line("add sp, sp, #%d", n)
		return
	}
	for n > 0 {
		chunk := n
		if chunk > 4092 {
			chunk = 4092
		}
		g.line("addw sp, sp, #%d", chunk)
		n -= chunk
	}
}

func (g *armGen) emitAddrLocalTo(reg string, obj int) error {
	if obj < 0 || obj >= len(g.objOff) {
		return fmt.Errorf("bad stack object %d", obj)
	}
	off := g.objOff[obj]
	if g.thumb1 {
		if off == 0 {
			g.line("mov %s, sp", reg)
			return nil
		}
		if off >= 0 && off <= 1020 && off%4 == 0 {
			g.line("add %s, sp, #%d", reg, off)
			return nil
		}
		g.mov32(reg, int32(off))
		g.line("add %s, sp", reg)
		return nil
	}
	if off >= 0 && off <= 4095 {
		if off == 0 {
			g.line("mov %s, sp", reg)
		} else {
			g.line("add %s, sp, #%d", reg, off)
		}
		return nil
	}
	tmp := g.tmpReg()
	if reg == tmp {
		g.mov32(tmp, int32(off))
		g.line("add %s, sp, %s", tmp, tmp)
		return nil
	}
	g.mov32(tmp, int32(off))
	g.line("add %s, sp, %s", reg, tmp)
	return nil
}

func (g *armGen) loadIncomingWord(reg string, off int) {
	if g.thumb1 {
		if off >= 0 && off <= 1020 && off%4 == 0 {
			g.line("ldr %s, [sp, #%d]", reg, off)
			return
		}
		g.mov32(reg, int32(off))
		g.line("add %s, sp", reg)
		g.line("ldr %s, [%s]", reg, reg)
		return
	}
	if off >= 0 && off <= 4092 {
		g.line("ldr %s, [sp, #%d]", reg, off)
		return
	}
	tmp := g.tmpReg()
	g.mov32(tmp, int32(off))
	g.line("add %s, sp, %s", tmp, tmp)
	g.line("ldr %s, [%s]", reg, tmp)
}

type armRegMove struct {
	dst, src string
}

func (g *armGen) emitParallelMoves(pending []armRegMove, temp string) {
	for len(pending) > 0 {
		progress := false
		for i := range pending {
			usedAsSource := false
			for j := range pending {
				if j != i && pending[j].src == pending[i].dst {
					usedAsSource = true
					break
				}
			}
			if !usedAsSource {
				g.line("mov %s, %s", pending[i].dst, pending[i].src)
				pending = append(pending[:i], pending[i+1:]...)
				progress = true
				break
			}
		}
		if progress {
			continue
		}
		g.line("mov %s, %s", temp, pending[0].dst)
		for j := range pending {
			if pending[j].src == pending[0].dst {
				pending[j].src = temp
			}
		}
	}
}

func (g *armGen) emitParamCopies(temp string) error {
	n := len(g.fn.Params)
	var pending []armRegMove
	// Store spilled register parameters first, while r0..r3 still hold the
	// incoming values.
	for i := 0; i < 4 && i < n; i++ {
		p := g.fn.Params[i]
		if _, ok := g.colorReg(p); ok {
			continue
		}
		if slot, ok := g.alloc.SpillSlot[p]; ok {
			g.storeSpillScratch(fmt.Sprintf("r%d", i), g.spillOff(slot), temp)
		} else {
			return fmt.Errorf("parameter vreg %d has no location", p)
		}
	}
	for i := 0; i < 4 && i < n; i++ {
		p := g.fn.Params[i]
		r, ok := g.colorReg(p)
		if !ok {
			continue
		}
		src := fmt.Sprintf("r%d", i)
		if r != src {
			pending = append(pending, armRegMove{dst: r, src: src})
		}
	}
	g.emitParallelMoves(pending, temp)
	for i := 4; i < n; i++ {
		off := g.frame + g.pushBytes + (i-4)*4
		p := g.fn.Params[i]
		if r, ok := g.colorReg(p); ok {
			g.loadIncomingWord(r, off)
		} else if slot, ok := g.alloc.SpillSlot[p]; ok {
			g.loadIncomingWord(temp, off)
			g.storeSpillScratch(temp, g.spillOff(slot), "r1")
		} else {
			return fmt.Errorf("parameter vreg %d has no location", p)
		}
	}
	return nil
}

func (g *armGen) emitPrologue() error {
	if len(g.pushRegs) > 0 {
		g.line("push {%s}", strings.Join(g.pushRegs, ", "))
	}
	g.subSP(g.frame)

	tmp := g.tmpReg()
	// Save raw variadic argument registers before parameter copies.
	if g.fn.VaSaveVar >= 0 && g.fn.VaSaveVar < len(g.objOff) {
		if err := g.emitAddrLocalTo(tmp, g.fn.VaSaveVar); err != nil {
			return err
		}
		for i := 0; i < 4; i++ {
			g.line("str r%d, [%s, #%d]", i, tmp, 4*i)
		}
	}

	if err := g.emitParamCopies(tmp); err != nil {
		return err
	}
	if g.fn.VaSaveVar >= 0 && g.fn.VaSaveVar < len(g.objOff) {
		if err := g.emitAddrLocalTo(tmp, g.fn.VaSaveVar); err != nil {
			return err
		}
		for j := 0; j < 4; j++ {
			off := g.frame + g.pushBytes + j*4
			g.mov32("r3", int32(off))
			if g.thumb1 {
				g.line("add r3, sp")
			} else {
				g.line("add r3, sp, r3")
			}
			g.line("ldr r3, [r3]")
			g.line("str r3, [%s, #%d]", tmp, 16+4*j)
		}
	}
	return nil
}

func (g *armGen) retEpilogue(nextBlk int) {
	if g.sharedEpi {
		if nextBlk != -1 {
			g.emitUncondJump(g.epiLabel)
		}
		return
	}
	g.emitEpilogue()
}

func (g *armGen) emitEpilogue() {
	g.addSP(g.frame)
	if len(g.pushRegs) > 0 {
		regs := append([]string(nil), g.pushRegs...)
		if g.hasCalls {
			for i := range regs {
				if regs[i] == "lr" {
					regs[i] = "pc"
				}
			}
			g.line("pop {%s}", strings.Join(regs, ", "))
			return
		}
		g.line("pop {%s}", strings.Join(regs, ", "))
	}
	g.line("bx lr")
}

func (g *armGen) condCode(cc CmpCond, uns bool) string {
	switch cc {
	case CmpEq:
		return "eq"
	case CmpNe:
		return "ne"
	case CmpLt:
		if uns {
			return "lo"
		}
		return "lt"
	case CmpLe:
		if uns {
			return "ls"
		}
		return "le"
	case CmpGt:
		if uns {
			return "hi"
		}
		return "gt"
	case CmpGe:
		if uns {
			return "hs"
		}
		return "ge"
	}
	return "eq"
}

func (g *armGen) emitFunc() error {
	g.line("")
	g.line(".p2align 1")
	if g.fn.Name == "main" || g.fn.Export {
		g.line(".globl %s", g.fn.Name)
	}
	g.line(".type %s, %%function", g.fn.Name)
	g.line(".thumb_func")
	g.label(g.fn.Name)
	if err := g.emitPrologue(); err != nil {
		return err
	}
	prefix := g.sb.String()
	useCount := map[int]int{}
	exits := 0
	for _, blk := range g.fn.Blocks {
		for i := range blk.Instrs {
			in := &blk.Instrs[i]
			in.eachUseRO(func(op Operand) {
				if op.Kind == OpndReg {
					useCount[op.Reg]++
				}
			})
			if in.Op == OpRet || in.Op == OpTailCall {
				exits++
			}
		}
	}
	g.sharedEpi = exits > 0
	g.epiLabel = ".L" + g.labelBase + "_epi"
	modes := []int{0, 1, 2, 3, 6, 7, 8, 9, 10, 11, 12}
	if len(g.fn.Blocks) <= 2 {
		modes = []int{1}
	}
	baseSeq := g.seq
	bestCost := 0
	bestSeq := baseSeq
	bestBody := ""
	bestMode := -1
	var firstErr error
	for _, mode := range modes {
		baseLayout := layoutBlocksMode(g.fn, mode)
		for variant := 0; variant < 3; variant++ {
			layout := baseLayout
			if variant > 0 {
				layout = returnBlockLastLayout(g.fn, baseLayout, variant == 2)
				if layout == nil {
					continue
				}
			}
			body, cost, seq, err := g.renderBodyLayout(layout, useCount, baseSeq)
			if err != nil {
				if firstErr == nil {
					firstErr = err
				}
				continue
			}
			if bestMode < 0 || cost < bestCost {
				bestMode = mode
				bestCost = cost
				bestBody = body
				bestSeq = seq
			}
		}
	}
	if bestMode < 0 {
		if firstErr != nil {
			return firstErr
		}
		return fmt.Errorf("no block layout emitted for %s", g.fn.Name)
	}
	bestBody = peepholeARMStackSpills(bestBody, g.spillBase, g.alloc.NumSpills, g.thumb1)
	g.sb.Reset()
	g.sb.WriteString(prefix)
	g.sb.WriteString(bestBody)
	g.seq = bestSeq
	g.line(".size %s, .-%s", g.fn.Name, g.fn.Name)
	return nil
}

func (g *armGen) renderBodyLayout(layout []*Block, useCount map[int]int, baseSeq int) (string, int, int, error) {
	if !g.thumb1 {
		trial := *g
		trial.sb = strings.Builder{}
		trial.seq = baseSeq
		trial.curBytes = 0
		if err := trial.emitBodyLayout(layout, useCount); err != nil {
			return "", 0, 0, err
		}
		return trial.sb.String(), estimateARMBodyBytes(trial.sb.String(), false), trial.seq, nil
	}
	var prevBody string
	var prevLabels map[string]int
	lastCost, lastSeq := 0, baseSeq
	for pass := 0; pass < 6; pass++ {
		trial := *g
		trial.sb = strings.Builder{}
		trial.seq = baseSeq
		trial.trackPos = true
		trial.curPos = 0
		trial.curBytes = 0
		trial.labelPos = map[string]int{}
		trial.prevLabelPos = prevLabels
		trial.pendingLits = map[string]bool{}
		if err := trial.emitBodyLayout(layout, useCount); err != nil {
			return "", 0, 0, err
		}
		body := trial.sb.String()
		prevLabels = trial.labelPos
		lastCost, lastSeq = trial.curPos, trial.seq
		if body == prevBody {
			return body, lastCost, lastSeq, nil
		}
		prevBody = body
	}
	return prevBody, lastCost, lastSeq, nil
}

func (g *armGen) emitBodyLayout(layout []*Block, useCount map[int]int) error {
	poolStart := g.curBytes
	// Threshold is a conservative encoded-byte estimate (each instruction is
	// charged up to 4 bytes), keeping literal loads within reach while avoiding
	// per-function duplicate pool entries. Thumb-1's unsigned 8-bit literal
	// offset only reaches 1020 bytes, so it uses a tighter bound.
	poolThreshold := 1500
	if g.thumb1 {
		poolThreshold = 1000
	}
	emitPool := func(falls bool) {
		skip := ""
		if falls {
			skip = g.nextLabel("pool")
			g.line("b %s", skip)
		}
		g.line(".ltorg")
		if falls {
			g.label(skip)
		}
		poolStart = g.curBytes
	}
	for bi, blk := range layout {
		if bi > 0 && g.usePool && g.curBytes-poolStart > poolThreshold {
			emitPool(armBlockFallsThrough(layout[bi-1], blk.ID))
		}
		nextBlk := -1
		if bi+1 < len(layout) {
			nextBlk = layout[bi+1].ID
		}
		g.label(g.blockLabel(blk.ID))
		for i := 0; i < len(blk.Instrs); i++ {
			if g.usePool && g.curBytes-poolStart > poolThreshold {
				emitPool(true)
			}
			in := &blk.Instrs[i]
			if !g.thumb1 && (in.Op == OpShr || in.Op == OpAshr) && i+1 < len(blk.Instrs) {
				nxt := &blk.Instrs[i+1]
				if nxt.Op == OpAnd && nxt.X.Kind == OpndReg && nxt.X.Reg == in.Dst &&
					nxt.Y.Kind == OpndImm && in.Y.Kind == OpndImm && in.Y.Imm >= 0 && in.Y.Imm <= 31 &&
					useCount[in.Dst] == 1 {
					mask := nxt.Y.Imm
					if mask > 0 && (mask&(mask+1)) == 0 {
						n := bits.Len32(uint32(mask))
						if int(in.Y.Imm)+n <= 32 {
							rx, err := g.getSrc(in.X, "r3")
							if err != nil {
								return fmt.Errorf("block %d: %w", blk.ID, err)
							}
							rd := g.resultReg(nxt)
							g.line("ubfx %s, %s, #%d, #%d", rd, rx, in.Y.Imm, n)
							if err := g.storeSpilledResult(nxt.Dst, rd); err != nil {
								return fmt.Errorf("block %d: %w", blk.ID, err)
							}
							i++
							continue
						}
					}
				}
			}
			if in.Op == OpCmp && i+1 < len(blk.Instrs) {
				br := &blk.Instrs[i+1]
				if br.Op == OpBrCond && br.X.Kind == OpndReg && br.X.Reg == in.Dst &&
					useCount[in.Dst] == 1 {
					if err := g.emitFusedCmpBranch(in, br, nextBlk); err != nil {
						return fmt.Errorf("block %d: %w", blk.ID, err)
					}
					i++
					continue
				}
			}
			if err := g.emitInstr(in, nextBlk); err != nil {
				return fmt.Errorf("block %d: %w", blk.ID, err)
			}
		}
	}
	if g.sharedEpi {
		g.label(g.epiLabel)
		g.emitEpilogue()
	}
	if g.usePool {
		g.line(".ltorg")
	}
	return nil
}

func armBlockFallsThrough(blk *Block, nextBlk int) bool {
	if len(blk.Instrs) == 0 {
		return true
	}
	last := &blk.Instrs[len(blk.Instrs)-1]
	switch last.Op {
	case OpRet, OpTailCall:
		return false
	case OpJmp:
		return last.Then == nextBlk
	case OpBrCond:
		if last.Then == last.Else || last.Then == nextBlk || last.Else == nextBlk {
			return true
		}
		return false
	case OpSwitch:
		return !(last.Else >= 0 && last.Else != nextBlk)
	}
	return true
}

func (g *armGen) emitUncondJump(target string) {
	if g.thumb1 {
		if g.trackPos {
			if tp, ok := g.resolveLabelPos(target); ok {
				d := tp - (g.curPos + 4)
				if d >= -2020 && d <= 2018 {
					g.line("b %s", target)
					return
				}
			}
			// Every Thumb-1 function saves lr and returns with POP {...,pc}, so
			// a BL can serve as a 32-bit-range internal jump without losing lr.
			g.line("bl %s", target)
			return
		}
		if g.thumb1Wide {
			g.line("bl %s", target)
			return
		}
	}
	g.line("b %s", target)
}

func (g *armGen) branchCond(cc, target string) {
	if !g.thumb1 {
		g.line("b%s %s", cc, target)
		return
	}
	if g.trackPos {
		if tp, ok := g.resolveLabelPos(target); ok {
			d := tp - (g.curPos + 4)
			if d >= -236 && d <= 234 {
				g.line("b%s %s", cc, target)
				return
			}
		}
	}
	// Thumb-1 conditional branches only reach +/-254 bytes. Invert a short
	// branch around an unconditional branch when the target is farther away.
	skip := g.nextLabel("bc")
	g.line("b%s %s", armInvCond(cc), skip)
	g.emitUncondJump(target)
	g.label(skip)
}

func (g *armGen) emitCompareOperands(in *Instr) (string, error) {
	rx, err := g.getSrc(in.X, "r3")
	if err != nil {
		return "", err
	}
	if in.Y.Kind == OpndImm && in.Y.Imm >= 0 && in.Y.Imm <= 255 {
		g.line("cmp %s, #%d", rx, in.Y.Imm)
		return "imm", nil
	}
	if !g.thumb1 && in.Y.Kind == OpndImm && in.Y.Imm >= 0 && thumb2ModImm(uint32(in.Y.Imm)) {
		g.line("cmp.w %s, #0x%08x", rx, uint32(in.Y.Imm))
		return "imm", nil
	}
	ry, err := g.getSrc(in.Y, g.scratchB())
	if err != nil {
		return "", err
	}
	g.line("cmp %s, %s", rx, ry)
	return "reg", nil
}

func (g *armGen) emitFusedCmpBranch(cmp *Instr, br *Instr, nextBlk int) error {
	if _, err := g.emitCompareOperands(cmp); err != nil {
		return err
	}
	cc := g.condCode(cmp.Cond, cmp.Unsigned)
	if br.Then == br.Else {
		if br.Then != nextBlk {
			g.emitUncondJump(g.blockLabel(br.Then))
		}
		return nil
	}
	if br.Then == nextBlk {
		g.branchCond(armInvCond(cc), g.blockLabel(br.Else))
		return nil
	}
	if br.Else == nextBlk {
		g.branchCond(cc, g.blockLabel(br.Then))
		return nil
	}
	g.branchCond(cc, g.blockLabel(br.Then))
	g.emitUncondJump(g.blockLabel(br.Else))
	return nil
}

func (g *armGen) emitCallArgs(args []Operand) error {
	temp := g.tmpReg()
	if !g.thumb1 {
		// Thumb-2 has two low registers (r2, r3) outside the allocation
		// palette; r2 keeps stack-argument moves/stores in 16-bit encodings.
		temp = "r2"
	}
	// Stack arguments first. Allocated registers can be stored directly into
	// the outgoing argument area; immediates and spilled values go through the
	// reserved low temp register.
	for i := 4; i < len(args); i++ {
		off := (i - 4) * 4
		op := args[i]
		if op.Kind == OpndImm {
			g.mov32(temp, op.Imm)
			g.line("str %s, [sp, #%d]", temp, off)
			continue
		}
		if op.Reg < 0 || op.Reg >= len(g.fn.VTypes) {
			return fmt.Errorf("bad call arg vreg %d", op.Reg)
		}
		if r, ok := g.colorReg(op.Reg); ok {
			g.line("str %s, [sp, #%d]", r, off)
			continue
		}
		if slot, ok := g.alloc.SpillSlot[op.Reg]; ok {
			g.loadSpillScratch(temp, g.spillOff(slot), "r1")
		} else {
			return fmt.Errorf("call arg vreg %d has no location", op.Reg)
		}
		g.line("str %s, [sp, #%d]", temp, off)
	}
	var pending []armRegMove
	var deferred [4]Operand
	var hasDeferred [4]bool
	for i := 0; i < 4 && i < len(args); i++ {
		op := args[i]
		dst := fmt.Sprintf("r%d", i)
		if op.Kind == OpndReg {
			if r, ok := g.colorReg(op.Reg); ok {
				if r != dst {
					pending = append(pending, armRegMove{dst: dst, src: r})
				}
				continue
			}
		}
		deferred[i] = op
		hasDeferred[i] = true
	}
	g.emitParallelMoves(pending, temp)
	for i := 0; i < 4 && i < len(args); i++ {
		if hasDeferred[i] {
			if err := g.loadCallArg(fmt.Sprintf("r%d", i), deferred[i]); err != nil {
				return err
			}
		}
	}
	return nil
}

func (g *armGen) emitBinaryOp(op OpKind, rd, rx, ry string) {
	if g.thumb1 {
		// Thumb-1 has 16-bit three-operand ADD/SUB but only two-operand
		// (Rdn,Rm) ALU operations for AND/ORR/EOR/shift/MUL.
		switch op {
		case OpAdd:
			g.line("adds %s, %s, %s", rd, rx, ry)
		case OpSub:
			g.line("subs %s, %s, %s", rd, rx, ry)
		case OpMul:
			if rd == rx || rd == ry {
				if rd == ry {
					ry = rx
				}
				g.line("muls %s, %s", rd, ry)
			} else {
				g.line("movs %s, %s", rd, rx)
				g.line("muls %s, %s", rd, ry)
			}
		case OpAnd, OpOr, OpXor, OpShl, OpShr, OpAshr:
			mn := map[OpKind]string{OpAnd: "ands", OpOr: "orrs", OpXor: "eors", OpShl: "lsls", OpShr: "lsrs", OpAshr: "asrs"}[op]
			if rd == rx {
				g.line("%s %s, %s", mn, rd, ry)
				return
			}
			if (op == OpAnd || op == OpOr || op == OpXor) && rd == ry {
				g.line("%s %s, %s", mn, rd, rx)
				return
			}
			if rd == ry {
				// Non-commutative shift with destination aliasing the shift
				// count: preserve it through the reserved scratch.
				g.line("movs r7, %s", rx)
				g.line("%s r7, %s", mn, ry)
				g.line("movs %s, r7", rd)
				return
			}
			g.line("movs %s, %s", rd, rx)
			g.line("%s %s, %s", mn, rd, ry)
		}
		return
	}
	switch op {
	case OpAdd:
		if isLowReg(rd) && isLowReg(rx) && isLowReg(ry) {
			g.line("adds %s, %s, %s", rd, rx, ry)
		} else {
			g.line("add %s, %s, %s", rd, rx, ry)
		}
	case OpSub:
		if isLowReg(rd) && isLowReg(rx) && isLowReg(ry) {
			g.line("subs %s, %s, %s", rd, rx, ry)
		} else {
			g.line("sub %s, %s, %s", rd, rx, ry)
		}
	case OpMul:
		if isLowReg(rd) && isLowReg(rx) && isLowReg(ry) && (rd == rx || rd == ry) {
			if rd == ry {
				ry = rx
			}
			g.line("muls %s, %s", rd, ry)
		} else {
			g.line("mul %s, %s, %s", rd, rx, ry)
		}
	case OpAnd, OpOr, OpXor, OpShl, OpShr, OpAshr:
		mn := map[OpKind]string{OpAnd: "and", OpOr: "orr", OpXor: "eor", OpShl: "lsl", OpShr: "lsr", OpAshr: "asr"}[op]
		if isLowReg(rd) && isLowReg(ry) && rd == rx {
			g.line("%ss %s, %s", mn, rd, ry)
			return
		}
		if (op == OpAnd || op == OpOr || op == OpXor) && isLowReg(rd) && isLowReg(rx) && rd == ry {
			g.line("%ss %s, %s", mn, rd, rx)
			return
		}
		g.line("%s %s, %s, %s", mn, rd, rx, ry)
	}
}

func (g *armGen) emitInstr(in *Instr, nextBlk int) error {
	switch in.Op {
	case OpMov:
		if in.Dst >= 0 {
			if r, ok := g.colorReg(in.Dst); ok {
				if in.X.Kind == OpndReg {
					if sr, ok := g.colorReg(in.X.Reg); ok {
						if sr != r {
							g.line("mov %s, %s", r, sr)
						}
						return nil
					}
				}
				src, err := g.getSrc(in.X, r)
				if err != nil {
					return err
				}
				if src != r {
					g.line("mov %s, %s", r, src)
				}
				return nil
			}
			if slot, ok := g.alloc.SpillSlot[in.Dst]; ok {
				if in.X.Kind == OpndReg {
					if sr, ok := g.colorReg(in.X.Reg); ok {
						g.storeSpillScratch(sr, g.spillOff(slot), "r1")
						return nil
					}
				}
				src, err := g.getSrc(in.X, "r3")
				if err != nil {
					return err
				}
				g.storeSpillScratch(src, g.spillOff(slot), "r1")
				return nil
			}
			return fmt.Errorf("mov dest vreg %d unallocated", in.Dst)
		}
		return nil
	case OpAdd, OpSub, OpMul, OpAnd, OpOr, OpXor, OpShl, OpShr, OpAshr:
		if in.Op == OpSub && in.X.Kind == OpndImm && in.X.Imm == 0 {
			ry, err := g.getSrc(in.Y, g.scratchB())
			if err != nil {
				return err
			}
			rd := g.resultReg(in)
			if isLowReg(rd) && isLowReg(ry) {
				g.line("rsbs %s, %s, #0", rd, ry)
			} else {
				g.line("rsb %s, %s, #0", rd, ry)
			}
			return g.storeSpilledResult(in.Dst, rd)
		}
		if (in.Op == OpShl || in.Op == OpShr || in.Op == OpAshr) && in.Y.Kind == OpndImm {
			imm := in.Y.Imm
			if imm >= 0 && imm <= 31 {
				rx, err := g.getSrc(in.X, "r3")
				if err != nil {
					return err
				}
				rd := g.resultReg(in)
				mn := map[OpKind]string{OpShl: "lsl", OpShr: "lsr", OpAshr: "asr"}[in.Op]
				if isLowReg(rd) && isLowReg(rx) {
					g.line("%ss %s, %s, #%d", mn, rd, rx, imm)
				} else {
					g.line("%s %s, %s, #%d", mn, rd, rx, imm)
				}
				return g.storeSpilledResult(in.Dst, rd)
			}
		}
		if in.Op == OpXor && in.Y.Kind == OpndImm && in.Y.Imm == -1 {
			rx, err := g.getSrc(in.X, "r3")
			if err != nil {
				return err
			}
			rd := g.resultReg(in)
			if isLowReg(rd) && isLowReg(rx) {
				g.line("mvns %s, %s", rd, rx)
			} else {
				g.line("mvn %s, %s", rd, rx)
			}
			return g.storeSpilledResult(in.Dst, rd)
		}
		if (in.Op == OpAdd || in.Op == OpSub) && in.Y.Kind == OpndImm {
			imm := in.Y.Imm
			op := in.Op
			if imm < 0 && -imm <= 255 {
				imm = -imm
				if op == OpAdd {
					op = OpSub
				} else {
					op = OpAdd
				}
			}
			if imm >= 0 && imm <= 255 {
				rx, err := g.getSrc(in.X, "r3")
				if err != nil {
					return err
				}
				rd := g.resultReg(in)
				if isLowReg(rd) && isLowReg(rx) {
					if rd == rx {
						mn := "adds"
						if op == OpSub {
							mn = "subs"
						}
						g.line("%s %s, #%d", mn, rd, imm)
						return g.storeSpilledResult(in.Dst, rd)
					}
					if imm <= 7 {
						mn := "adds"
						if op == OpSub {
							mn = "subs"
						}
						g.line("%s %s, %s, #%d", mn, rd, rx, imm)
						return g.storeSpilledResult(in.Dst, rd)
					}
				}
			}
		}
		if !g.thumb1 && (in.Op == OpAdd || in.Op == OpSub) && in.Y.Kind == OpndImm {
			imm := in.Y.Imm
			op := in.Op
			if imm < 0 && -imm <= 4095 {
				imm = -imm
				if op == OpAdd {
					op = OpSub
				} else {
					op = OpAdd
				}
			}
			if imm > 0 && imm <= 4095 {
				rx, err := g.getSrc(in.X, "r3")
				if err != nil {
					return err
				}
				rd := g.resultReg(in)
				mn := "addw"
				if op == OpSub {
					mn = "subw"
				}
				g.line("%s %s, %s, #%d", mn, rd, rx, imm)
				return g.storeSpilledResult(in.Dst, rd)
			}
		}
		if !g.thumb1 && (in.Op == OpAnd || in.Op == OpOr || in.Op == OpXor) && in.Y.Kind == OpndImm {
			imm := in.Y.Imm
			if in.Op == OpAnd && imm == -1 {
				rx, err := g.getSrc(in.X, "r3")
				if err != nil {
					return err
				}
				rd := g.resultReg(in)
				if rd != rx {
					g.line("mov %s, %s", rd, rx)
				}
				return g.storeSpilledResult(in.Dst, rd)
			}
			if in.Op == OpAnd && imm > 0 && (imm == 0xff || imm == 0xffff || (imm&(imm+1)) == 0) {
				rx, err := g.getSrc(in.X, "r3")
				if err != nil {
					return err
				}
				rd := g.resultReg(in)
				switch {
				case imm == 0xff:
					g.line("uxtb %s, %s", rd, rx)
				case imm == 0xffff:
					g.line("uxth %s, %s", rd, rx)
				default:
					n := bits.Len32(uint32(imm))
					g.line("ubfx %s, %s, #0, #%d", rd, rx, n)
				}
				return g.storeSpilledResult(in.Dst, rd)
			}
			if imm >= 0 && thumb2ModImm(uint32(imm)) {
				rx, err := g.getSrc(in.X, "r3")
				if err != nil {
					return err
				}
				rd := g.resultReg(in)
				mn := "and.w"
				if in.Op == OpOr {
					mn = "orr.w"
				} else if in.Op == OpXor {
					mn = "eor.w"
				}
				g.line("%s %s, %s, #0x%x", mn, rd, rx, imm)
				return g.storeSpilledResult(in.Dst, rd)
			}
		}
		rx, err := g.getSrc(in.X, "r3")
		if err != nil {
			return err
		}
		ry, err := g.getSrc(in.Y, g.scratchB())
		if err != nil {
			return err
		}
		rd := g.resultReg(in)
		g.emitBinaryOp(in.Op, rd, rx, ry)
		return g.storeSpilledResult(in.Dst, rd)
	case OpDiv, OpMod:
		if g.thumb1 {
			return fmt.Errorf("Thumb-1 division must be lowered to a call")
		}
		if in.Op == OpDiv {
			rx, err := g.getSrc(in.X, "r3")
			if err != nil {
				return err
			}
			ry, err := g.getSrc(in.Y, g.scratchB())
			if err != nil {
				return err
			}
			rd := g.resultReg(in)
			mn := "sdiv"
			if in.Unsigned {
				mn = "udiv"
			}
			g.line("%s %s, %s, %s", mn, rd, rx, ry)
			return g.storeSpilledResult(in.Dst, rd)
		}
		rx, err := g.getSrc(in.X, "r3")
		if err != nil {
			return err
		}
		ry, err := g.getSrc(in.Y, g.scratchB())
		if err != nil {
			return err
		}
		rd := g.resultReg(in)
		q := rd
		if q == rx || q == ry {
			q = g.tmpReg()
		}
		mn := "sdiv"
		if in.Unsigned {
			mn = "udiv"
		}
		g.line("%s %s, %s, %s", mn, q, rx, ry)
		g.line("mls %s, %s, %s, %s", rd, q, ry, rx)
		return g.storeSpilledResult(in.Dst, rd)
	case OpCmp:
		if _, err := g.emitCompareOperands(in); err != nil {
			return err
		}
		rd := g.resultReg(in)
		cc := g.condCode(in.Cond, in.Unsigned)
		if g.thumb1 {
			tL := g.nextLabel("cmp_t")
			dL := g.nextLabel("cmp_d")
			g.branchCond(cc, tL)
			g.line("movs %s, #0", rd)
			g.line("b %s", dL)
			g.label(tL)
			g.line("movs %s, #1", rd)
			g.label(dL)
			return g.storeSpilledResult(in.Dst, rd)
		}
		inv := armInvCond(cc)
		g.line("ite %s", cc)
		g.line("mov%s %s, #1", cc, rd)
		g.line("mov%s %s, #0", inv, rd)
		return g.storeSpilledResult(in.Dst, rd)
	case OpLoadGlobal:
		name := g.globalName[in.Word]
		if name == "" {
			return fmt.Errorf("unknown legacy global word %d", in.Word)
		}
		rd := g.resultReg(in)
		g.addrSym(rd, name)
		g.line("ldr %s, [%s]", rd, rd)
		return g.storeSpilledResult(in.Dst, rd)
	case OpStoreGlobal:
		name := g.globalName[in.Word]
		if name == "" {
			return fmt.Errorf("unknown legacy global word %d", in.Word)
		}
		g.addrSym("r3", name)
		ry, err := g.getSrc(in.X, g.scratchB())
		if err != nil {
			return err
		}
		g.line("str %s, [r3]", ry)
		return nil
	case OpArrayLoad:
		name := g.globalName[in.Word]
		if name == "" {
			return fmt.Errorf("unknown legacy array word %d", in.Word)
		}
		sb := g.scratchB()
		g.addrSym("r3", name)
		if in.X.Kind == OpndImm {
			off := in.X.Imm * 4
			if off >= 0 && off <= 255 {
				g.line("adds r3, #%d", off)
			} else {
				g.mov32(sb, off)
				g.line("adds r3, r3, %s", sb)
			}
		} else {
			ry, err := g.getSrc(in.X, sb)
			if err != nil {
				return err
			}
			g.line("lsls %s, %s, #2", sb, ry)
			g.line("adds r3, r3, %s", sb)
		}
		rd := g.resultReg(in)
		g.line("ldr %s, [r3]", rd)
		return g.storeSpilledResult(in.Dst, rd)
	case OpArrayStore:
		name := g.globalName[in.Word]
		if name == "" {
			return fmt.Errorf("unknown legacy array word %d", in.Word)
		}
		sb := g.scratchB()
		g.addrSym("r3", name)
		if in.X.Kind == OpndImm {
			off := in.X.Imm * 4
			if off >= 0 && off <= 255 {
				g.line("adds r3, #%d", off)
			} else {
				g.mov32(sb, off)
				g.line("adds r3, r3, %s", sb)
			}
		} else {
			ry, err := g.getSrc(in.X, sb)
			if err != nil {
				return err
			}
			g.line("lsls %s, %s, #2", sb, ry)
			g.line("adds r3, r3, %s", sb)
		}
		rv, err := g.getSrc(in.Y, sb)
		if err != nil {
			return err
		}
		g.line("str %s, [r3]", rv)
		return nil
	case OpAddrGlobal:
		rd := g.resultReg(in)
		g.addrSym(rd, in.SymName)
		return g.storeSpilledResult(in.Dst, rd)
	case OpAddrFunc:
		rd := g.resultReg(in)
		g.addrSym(rd, in.SymName)
		return g.storeSpilledResult(in.Dst, rd)
	case OpAddrLocal:
		rd := g.resultReg(in)
		if err := g.emitAddrLocalTo(rd, in.Var); err != nil {
			return err
		}
		return g.storeSpilledResult(in.Dst, rd)
	case OpLoad:
		sb := g.scratchB()
		if g.thumb1 {
			base, err := g.getSrc(in.X, "r3")
			if err != nil {
				return err
			}
			off := in.Offset
			direct := false
			switch in.Width {
			case 1:
				direct = off >= 0 && off <= 31
			case 2:
				direct = off >= 0 && off <= 62 && off%2 == 0
			case 4:
				direct = off >= 0 && off <= 124 && off%4 == 0
			default:
				return fmt.Errorf("unsupported load width %d", in.Width)
			}
			rd := g.resultReg(in)
			if in.Width == 1 && !in.Unsigned || in.Width == 2 && !in.Unsigned {
				// Thumb-1 has no LDRSB/LDRSH register-offset form: load
				// unsigned with an immediate offset (or a formed address)
				// and sign-extend.
				load, ext := "ldrb", "sxtb"
				if in.Width == 2 {
					load, ext = "ldrh", "sxth"
				}
				if direct {
					g.line("%s %s, [%s, #%d]", load, rd, base, off)
					g.line("%s %s, %s", ext, rd, rd)
					return g.storeSpilledResult(in.Dst, rd)
				}
				addr := "r3"
				if base != addr {
					g.line("movs %s, %s", addr, base)
				}
				g.addImm(addr, off, sb)
				g.line("%s %s, [%s]", load, rd, addr)
				g.line("%s %s, %s", ext, rd, rd)
				return g.storeSpilledResult(in.Dst, rd)
			}
			if direct {
				switch in.Width {
				case 1:
					g.line("ldrb %s, [%s, #%d]", rd, base, off)
				case 2:
					g.line("ldrh %s, [%s, #%d]", rd, base, off)
				case 4:
					g.line("ldr %s, [%s, #%d]", rd, base, off)
				}
				return g.storeSpilledResult(in.Dst, rd)
			}
			addr := "r3"
			if base != addr {
				g.line("movs %s, %s", addr, base)
			}
			g.addImm(addr, off, sb)
			switch in.Width {
			case 1:
				g.line("ldrb %s, [%s]", rd, addr)
			case 2:
				g.line("ldrh %s, [%s]", rd, addr)
			case 4:
				g.line("ldr %s, [%s]", rd, addr)
			}
			return g.storeSpilledResult(in.Dst, rd)
		}
		base, err := g.getSrc(in.X, "r3")
		if err != nil {
			return err
		}
		off := in.Offset
		direct := off >= 0 && off <= 4095
		if !direct {
			if base != "r3" {
				g.line("mov r3, %s", base)
			}
			g.addImm("r3", off, sb)
			base = "r3"
			off = 0
		}
		rd := g.resultReg(in)
		switch in.Width {
		case 1:
			if in.Unsigned {
				g.line("ldrb %s, [%s, #%d]", rd, base, off)
			} else {
				g.line("ldrsb %s, [%s, #%d]", rd, base, off)
			}
		case 2:
			if in.Unsigned {
				g.line("ldrh %s, [%s, #%d]", rd, base, off)
			} else {
				g.line("ldrsh %s, [%s, #%d]", rd, base, off)
			}
		case 4:
			g.line("ldr %s, [%s, #%d]", rd, base, off)
		default:
			return fmt.Errorf("unsupported load width %d", in.Width)
		}
		return g.storeSpilledResult(in.Dst, rd)
	case OpStore:
		sb := g.scratchB()
		if g.thumb1 {
			base, err := g.getSrc(in.X, "r3")
			if err != nil {
				return err
			}
			off := in.Offset
			direct := false
			switch in.Width {
			case 1:
				direct = off >= 0 && off <= 31
			case 2:
				direct = off >= 0 && off <= 62 && off%2 == 0
			case 4:
				direct = off >= 0 && off <= 124 && off%4 == 0
			default:
				return fmt.Errorf("unsupported store width %d", in.Width)
			}
			addr := base
			if !direct {
				addr = "r3"
				if base != addr {
					g.line("movs %s, %s", addr, base)
				}
				g.addImm(addr, off, sb)
				off = 0
			}
			rv, err := g.getSrc(in.Y, sb)
			if err != nil {
				return err
			}
			switch in.Width {
			case 1:
				g.line("strb %s, [%s, #%d]", rv, addr, off)
			case 2:
				g.line("strh %s, [%s, #%d]", rv, addr, off)
			case 4:
				g.line("str %s, [%s, #%d]", rv, addr, off)
			}
			return nil
		}
		base, err := g.getSrc(in.X, "r3")
		if err != nil {
			return err
		}
		off := in.Offset
		direct := off >= 0 && off <= 4095
		if !direct {
			if base != "r3" {
				g.line("mov r3, %s", base)
			}
			g.addImm("r3", off, sb)
			base = "r3"
			off = 0
		}
		rv, err := g.getSrc(in.Y, sb)
		if err != nil {
			return err
		}
		switch in.Width {
		case 1:
			g.line("strb %s, [%s, #%d]", rv, base, off)
		case 2:
			g.line("strh %s, [%s, #%d]", rv, base, off)
		case 4:
			g.line("str %s, [%s, #%d]", rv, base, off)
		default:
			return fmt.Errorf("unsupported store width %d", in.Width)
		}
		return nil
	case OpLoadIndexed, OpStoreIndexed:
		isLoad := in.Op == OpLoadIndexed
		var scratches []string
		if g.thumb1 {
			scratches = []string{"r3", "r7"}
		} else {
			scratches = []string{"r2", "r3", "r12"}
		}
		used := map[string]bool{}
		resolve := func(op Operand) (string, error) {
			if op.Kind == OpndReg {
				if r, ok := g.colorReg(op.Reg); ok {
					return r, nil
				}
			}
			for _, sc := range scratches {
				if !used[sc] {
					used[sc] = true
					return g.getSrc(op, sc)
				}
			}
			return "", fmt.Errorf("out of ARM indexed-address scratch registers")
		}
		freeScratch := func(excl ...string) string {
			for _, sc := range scratches {
				if used[sc] {
					continue
				}
				ok := true
				for _, e := range excl {
					if sc == e {
						ok = false
					}
				}
				if ok {
					return sc
				}
			}
			return ""
		}
		base, err := resolve(in.X)
		if err != nil {
			return err
		}
		if g.thumb1 {
			if isLoad {
				idxReg, err := resolve(in.Y)
				if err != nil {
					return err
				}
				if in.IndexScale != 0 {
					if used[idxReg] {
						g.line("lsls %s, %s, #%d", idxReg, idxReg, in.IndexScale)
					} else {
						tmp := freeScratch(base, idxReg)
						if tmp == "" {
							return fmt.Errorf("no Thumb-1 scratch for scaled index")
						}
						g.line("movs %s, %s", tmp, idxReg)
						g.line("lsls %s, %s, #%d", tmp, tmp, in.IndexScale)
						idxReg = tmp
					}
				}
				rd := g.resultReg(in)
				// Thumb-1 byte/halfword loads have no register-offset form:
				// form the address in a low scratch register, then load with
				// an immediate offset of zero.
				addr := freeScratch(base, idxReg, rd)
				if addr == "" {
					return fmt.Errorf("no Thumb-1 scratch for indexed load")
				}
				if addr != base {
					g.line("movs %s, %s", addr, base)
				}
				g.line("adds %s, %s, %s", addr, addr, idxReg)
				switch in.Width {
				case 1:
					g.line("ldrb %s, [%s]", rd, addr)
					if !in.Unsigned {
						g.line("sxtb %s, %s", rd, rd)
					}
				case 2:
					g.line("ldrh %s, [%s]", rd, addr)
					if !in.Unsigned {
						g.line("sxth %s, %s", rd, rd)
					}
				case 4:
					g.line("ldr %s, [%s]", rd, addr)
				}
				return g.storeSpilledResult(in.Dst, rd)
			}
			return fmt.Errorf("Thumb-1 indexed store is folded out")
		}
		idxReg, err := resolve(in.Y)
		if err != nil {
			return err
		}
		if isLoad {
			rd := g.resultReg(in)
			if in.IndexScale != 0 {
				switch in.Width {
				case 1:
					if in.Unsigned {
						g.line("ldrb %s, [%s, %s, lsl #%d]", rd, base, idxReg, in.IndexScale)
					} else {
						g.line("ldrsb %s, [%s, %s, lsl #%d]", rd, base, idxReg, in.IndexScale)
					}
				case 2:
					if in.Unsigned {
						g.line("ldrh %s, [%s, %s, lsl #%d]", rd, base, idxReg, in.IndexScale)
					} else {
						g.line("ldrsh %s, [%s, %s, lsl #%d]", rd, base, idxReg, in.IndexScale)
					}
				case 4:
					g.line("ldr %s, [%s, %s, lsl #%d]", rd, base, idxReg, in.IndexScale)
				}
			} else {
				switch in.Width {
				case 1:
					if in.Unsigned {
						g.line("ldrb %s, [%s, %s]", rd, base, idxReg)
					} else {
						g.line("ldrsb %s, [%s, %s]", rd, base, idxReg)
					}
				case 2:
					if in.Unsigned {
						g.line("ldrh %s, [%s, %s]", rd, base, idxReg)
					} else {
						g.line("ldrsh %s, [%s, %s]", rd, base, idxReg)
					}
				case 4:
					g.line("ldr %s, [%s, %s]", rd, base, idxReg)
				}
			}
			return g.storeSpilledResult(in.Dst, rd)
		}
		valReg, err := resolve(in.Z)
		if err != nil {
			return err
		}
		if in.IndexScale != 0 {
			switch in.Width {
			case 1:
				g.line("strb %s, [%s, %s, lsl #%d]", valReg, base, idxReg, in.IndexScale)
			case 2:
				g.line("strh %s, [%s, %s, lsl #%d]", valReg, base, idxReg, in.IndexScale)
			case 4:
				g.line("str %s, [%s, %s, lsl #%d]", valReg, base, idxReg, in.IndexScale)
			}
		} else {
			switch in.Width {
			case 1:
				g.line("strb %s, [%s, %s]", valReg, base, idxReg)
			case 2:
				g.line("strh %s, [%s, %s]", valReg, base, idxReg)
			case 4:
				g.line("str %s, [%s, %s]", valReg, base, idxReg)
			}
		}
		return nil
	case OpMemcpy, OpMemset:
		if in.Len <= 0 {
			return nil
		}
		return fmt.Errorf("unlowered memory op %d", in.Op)
	case OpCall:
		if err := g.emitCallArgs(in.Args); err != nil {
			return err
		}
		g.line("bl %s", in.FuncName)
		return g.storeSpilledResult(in.Dst, "r0")
	case OpTailCall:
		if err := g.emitCallArgs(in.Args); err != nil {
			return err
		}
		g.line("bl %s", in.FuncName)
		if !in.NoReturn {
			g.retEpilogue(nextBlk)
		}
		return nil
	case OpCallIndirect:
		if g.indirectAt < 0 {
			return fmt.Errorf("indirect call slot missing")
		}
		if err := g.loadCallArg("r0", in.X); err != nil {
			return err
		}
		tmp := g.tmpReg()
		if g.thumb1 {
			if g.indirectAt >= 0 && g.indirectAt <= 1020 && g.indirectAt%4 == 0 {
				g.line("str r0, [sp, #%d]", g.indirectAt)
			} else {
				g.mov32(tmp, int32(g.indirectAt))
				g.line("add %s, sp", tmp)
				g.line("str r0, [%s]", tmp)
			}
		} else if g.indirectAt <= 4092 {
			g.line("str r0, [sp, #%d]", g.indirectAt)
		} else {
			g.mov32(tmp, int32(g.indirectAt))
			g.line("add %s, sp, %s", tmp, tmp)
			g.line("str r0, [%s]", tmp)
		}
		if err := g.emitCallArgs(in.Args); err != nil {
			return err
		}
		g.loadSlotSelf(tmp, g.indirectAt)
		g.line("blx %s", tmp)
		return g.storeSpilledResult(in.Dst, "r0")
	case OpRet:
		if in.HasVal {
			if err := g.loadCallArg("r0", in.X); err != nil {
				return err
			}
		}
		g.retEpilogue(nextBlk)
		return nil
	case OpJmp:
		if in.Then != nextBlk {
			g.emitUncondJump(g.blockLabel(in.Then))
		}
		return nil
	case OpBrCond:
		rx, err := g.getSrc(in.X, "r3")
		if err != nil {
			return err
		}
		g.line("cmp %s, #0", rx)
		if in.Then == in.Else {
			if in.Then != nextBlk {
				g.emitUncondJump(g.blockLabel(in.Then))
			}
			return nil
		}
		if in.Then == nextBlk {
			g.branchCond("eq", g.blockLabel(in.Else))
			return nil
		}
		if in.Else == nextBlk {
			g.branchCond("ne", g.blockLabel(in.Then))
			return nil
		}
		g.branchCond("ne", g.blockLabel(in.Then))
		g.emitUncondJump(g.blockLabel(in.Else))
		return nil
	case OpSwitch:
		sb := g.scratchB()
		if len(in.SwitchVals) > 0 && len(in.SwitchTargets) > 0 && in.Else >= 0 {
			minV, maxV := in.SwitchVals[0], in.SwitchVals[0]
			for _, v := range in.SwitchVals[1:] {
				if v < minV {
					minV = v
				}
				if v > maxV {
					maxV = v
				}
			}
			span := int64(maxV) - int64(minV) + 1
			nvals := int64(len(in.SwitchVals))
			// TBH tables need assembler support for .short (label-(base+4))/2;
			// keep the word table/compare-chain path until that expression form
			// is implemented in the in-tree assembler.
			useTBH := false
			useWord := !useTBH && span > 0 && span <= nvals && span <= 512 && nvals >= 8
			if useTBH || useWord {
				rx, err := g.getSrc(in.X, "r3")
				if err != nil {
					return err
				}
				if rx != "r3" {
					if g.thumb1 {
						g.line("movs r3, %s", rx)
					} else {
						g.line("mov r3, %s", rx)
					}
				}
				if minV != 0 {
					if minV > -256 && minV < 256 && !g.thumb1 {
						if minV > 0 {
							g.line("subw r3, r3, #%d", minV)
						} else {
							g.line("addw r3, r3, #%d", -minV)
						}
					} else {
						g.mov32(sb, minV)
						if g.thumb1 {
							g.line("subs r3, %s", sb)
						} else {
							g.line("sub r3, r3, %s", sb)
						}
					}
				}
				if span-1 <= 255 {
					g.line("cmp r3, #%d", span-1)
				} else {
					g.mov32(sb, int32(span-1))
					g.line("cmp r3, %s", sb)
				}
				g.branchCond("hi", g.blockLabel(in.Else))
				targets := make([]int, int(span))
				def := in.Else
				for i := range targets {
					targets[i] = def
				}
				for i, v := range in.SwitchVals {
					if i >= len(in.SwitchTargets) {
						break
					}
					idx := int64(v) - int64(minV)
					if idx >= 0 && idx < span {
						targets[idx] = in.SwitchTargets[i]
					}
				}
				if useTBH {
					base := g.nextLabel("jti")
					g.label(base)
					g.line("tbh [pc, r3, lsl #1]")
					for _, t := range targets {
						g.line(".short (%s-(%s+4))/2", g.blockLabel(t), base)
					}
					return nil
				}
				table := g.nextLabel("jt")
				g.addrSym(sb, table)
				g.line("lsls r3, r3, #2")
				g.line("adds r3, %s, r3", sb)
				g.line("ldr r3, [r3]")
				g.line("bx r3")
				g.line(".balign 4")
				g.label(table)
				for _, t := range targets {
					g.line(".word %s+1", g.blockLabel(t))
				}
				return nil
			}
		}
		rx, err := g.getSrc(in.X, "r3")
		if err != nil {
			return err
		}
		if !g.thumb1 && !isLowReg(rx) {
			nimm := 0
			for _, v := range in.SwitchVals {
				if v >= 0 && v <= 255 {
					nimm++
				}
			}
			if nimm >= 2 {
				g.line("mov r3, %s", rx)
				rx = "r3"
			}
		}
		for i, v := range in.SwitchVals {
			if i >= len(in.SwitchTargets) {
				break
			}
			if v >= 0 && v <= 255 {
				g.line("cmp %s, #%d", rx, v)
			} else if !g.thumb1 && v >= 0 && thumb2ModImm(uint32(v)) {
				g.line("cmp.w %s, #0x%08x", rx, uint32(v))
			} else {
				g.mov32(sb, v)
				g.line("cmp %s, %s", rx, sb)
			}
			g.branchCond("eq", g.blockLabel(in.SwitchTargets[i]))
		}
		if in.Else >= 0 && in.Else != nextBlk {
			g.emitUncondJump(g.blockLabel(in.Else))
		}
		return nil
	case OpInlineAsm:
		g.sb.WriteString(in.InlineAsm)
		if !strings.HasSuffix(in.InlineAsm, "\n") {
			g.sb.WriteByte('\n')
		}
		return nil
	case OpFMul, OpFDiv, OpPrintInt, OpPrintFix, OpPrintStr, OpStrLen,
		OpStrCmp, OpStrCpy, OpStrCat, OpAtoi, OpNative:
		return fmt.Errorf("csc/fixed op %d is not supported by the ARM backend yet", in.Op)
	case OpVarGet, OpVarSet, OpPhi:
		return fmt.Errorf("frontend pseudo op %d survived into ARM backend", in.Op)
	}
	return fmt.Errorf("unsupported TIR op %d", in.Op)
}

func emitARMGlobals(sb *strings.Builder, m *Module) {
	if m.FullC {
		var data, ro, bss []*GlobalVar
		for _, gl := range m.Globals {
			if gl.Extern {
				continue
			}
			switch {
			case gl.ReadOnly:
				ro = append(ro, gl)
			case len(gl.Init) == 0:
				bss = append(bss, gl)
			default:
				data = append(data, gl)
			}
		}
		emitARMSection(sb, ".data", "aw", "%progbits", data, false)
		emitARMSection(sb, ".rodata", "a", "%progbits", ro, false)
		emitARMSection(sb, ".bss", "aw", "%nobits", bss, true)
		return
	}
	if len(m.Globals) == 0 {
		return
	}
	sb.WriteString("\n\t.bss\n")
	for _, gl := range m.Globals {
		bytes := 4
		if gl.ArrayLen > 0 {
			bytes = gl.ArrayLen * 4
		}
		fmt.Fprintf(sb, "\t.balign 4\n")
		fmt.Fprintf(sb, "\t.globl %s\n", gl.Name)
		fmt.Fprintf(sb, "\t.type %s, %%object\n", gl.Name)
		fmt.Fprintf(sb, "\t.size %s, %d\n", gl.Name, bytes)
		fmt.Fprintf(sb, "%s:\n", gl.Name)
		fmt.Fprintf(sb, "\t.zero %d\n", bytes)
	}
}

func emitARMSection(sb *strings.Builder, sec, flags, kind string, list []*GlobalVar, nobits bool) {
	if len(list) == 0 {
		return
	}
	fmt.Fprintf(sb, "\n\t.section %s,\"%s\",%s\n", sec, flags, kind)
	for _, gl := range list {
		align := gl.Align
		if align < 1 {
			align = 1
		}
		size := gl.Size
		if size < len(gl.Init) {
			size = len(gl.Init)
		}
		fmt.Fprintf(sb, "\t.balign %d\n", align)
		fmt.Fprintf(sb, "\t.globl %s\n", gl.Name)
		fmt.Fprintf(sb, "\t.type %s, %%object\n", gl.Name)
		fmt.Fprintf(sb, "\t.size %s, %d\n", gl.Name, size)
		fmt.Fprintf(sb, "%s:\n", gl.Name)
		if nobits {
			fmt.Fprintf(sb, "\t.zero %d\n", size)
			continue
		}
		buf := make([]byte, size)
		copy(buf, gl.Init)
		rels := append([]GlobalReloc(nil), gl.Relocs...)
		sort.Slice(rels, func(i, j int) bool { return rels[i].Offset < rels[j].Offset })
		pos := 0
		for _, rel := range rels {
			if rel.Offset < pos || rel.Offset+4 > len(buf) {
				continue
			}
			if rel.Offset > pos {
				emitARMDataBytes(sb, buf[pos:rel.Offset])
			}
			fmt.Fprintf(sb, "\t.word %s\n", symOff(rel.Sym, int64(rel.Addend)))
			pos = rel.Offset + 4
		}
		if pos < len(buf) {
			emitARMDataBytes(sb, buf[pos:])
		}
	}
}

func emitARMDataBytes(sb *strings.Builder, data []byte) {
	for len(data) > 0 {
		n := len(data)
		if n > 16 {
			n = 16
		}
		sb.WriteString("\t.byte ")
		for i := 0; i < n; i++ {
			if i > 0 {
				sb.WriteString(", ")
			}
			fmt.Fprintf(sb, "%d", data[i])
		}
		sb.WriteString("\n")
		data = data[n:]
	}
}
