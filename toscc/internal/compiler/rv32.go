package compiler

import (
	"fmt"
	"math/bits"
	"sort"
	"strconv"
	"strings"
)

// RV32 backend: emits RV32IM assembly in GNU/LLVM assembler syntax. The
// caller assembles and links it with a small startup object. Register
// allocation uses s0..s11 (12 callee-saved registers) so values live across
// calls never need caller-save spilling; t0..t6 are scratch registers.
type RV32Stats struct {
	AsmBytes int
	MaxFrame int
}

type RV32Options struct {
	// Compressed enables size optimizations that only pay off when the
	// assembler target supports the C extension (rv32imc): using the
	// compressible s0/s1 registers as a global-address cache/base in leaf
	// functions, at the cost of saving them in the frame.
	Compressed bool
	// TinyOSPIE emits position-independent TinyOS user code: every
	// translation unit loads its own tp/gp data base from its local
	// .rvdata/.rvbss2 symbols and saves/restores the previous bases.
	TinyOSPIE bool
	// Speed enables -O2 tradeoffs: prefer fallthrough/fewer jumps over the
	// absolute shortest layout, skip call-overhead outlining and size-only
	// compressed-base trampolines.
	Speed bool
	// Zba enables Zba address-generation instructions (sh1add/sh2add/sh3add)
	// for targets that implement the extension. RP2350's Hazard3 cores do;
	// ESP32-C3/C6 do not.
	Zba bool
	// Zcmp enables the push/pop prologue/epilogue instructions when the
	// saved-register list and frame fit the encoding. Requires Compressed.
	Zcmp bool
	// Zbb enables basic bit-manipulation instructions (zext.h/sext.b/sext.h).
	Zbb bool
	// Zbs enables single-bit instructions (bseti/bclri/binvi/bexti/bext).
	Zbs bool
}

// RV32MarchHasZba reports whether a RISC-V -march string enables the Zba
// address-generation extension (for example rv32imac_zba).  A bare "b"
// implies Zba, Zbb and Zbs, so that spelling is accepted as well.
func RV32MarchHasZba(march string) bool {
	base, ext, hasExt := strings.Cut(march, "_")
	if strings.IndexByte(base, 'b') >= 0 {
		return true
	}
	if !hasExt {
		return false
	}
	for _, e := range strings.Split(ext, "_") {
		if strings.EqualFold(e, "zba") {
			return true
		}
	}
	return false
}

// RV32MarchHasZcmp reports whether a RISC-V -march string enables the Zcmp
// push/pop extension (directly or through the combined Zce extension).
func RV32MarchHasZcmp(march string) bool {
	_, ext, hasExt := strings.Cut(march, "_")
	if !hasExt {
		return false
	}
	for _, e := range strings.Split(ext, "_") {
		if strings.EqualFold(e, "zcmp") || strings.EqualFold(e, "zce") {
			return true
		}
	}
	return false
}

func rv32MarchExt(march string, names ...string) bool {
	base, ext, hasExt := strings.Cut(march, "_")
	if strings.IndexByte(base, 'b') >= 0 {
		return true // the B extension implies Zba, Zbb and Zbs
	}
	if !hasExt {
		return false
	}
	for _, e := range strings.Split(ext, "_") {
		for _, n := range names {
			if strings.EqualFold(e, n) {
				return true
			}
		}
	}
	return false
}

// RV32MarchHasZbb reports whether a RISC-V -march string enables Zbb.
func RV32MarchHasZbb(march string) bool { return rv32MarchExt(march, "zbb") }

// RV32MarchHasZbs reports whether a RISC-V -march string enables Zbs.
func RV32MarchHasZbs(march string) bool { return rv32MarchExt(march, "zbs") }

type rematKind int

const (
	rematImm rematKind = iota + 1
	rematTP
	rematGP
	rematSP
)

type rematDef struct {
	kind rematKind
	imm  int32
	off  int32
}

type fusedAddrInfo struct {
	base string
	off  int32
}

type rvGen struct {
	m        *Module
	fn       *Func
	fidx     int
	alloc    *RegAllocResult
	useCount map[int]int
	// rawUseCount is the use count before coalesced no-op moves are pruned.
	// A pruned move may be the only edge carrying a value to a shared-color
	// vreg (e.g. a phi copy), so destructive single-use peepholes must check
	// this count rather than the post-prune one.
	rawUseCount map[int]int
	sb          strings.Builder
	err         error

	frame    int
	hasCalls bool
	leaf     bool
	// leafMixed allocates callee-saved s0..s11 in a leaf under Zcmp so high
	// register pressure avoids spills; caller-saved registers are still
	// tried first, and cm.push/cm.popret save the used s registers.
	leafMixed         bool
	noLeafMixed       bool
	reserveS0Base     bool
	shortSwitchTables bool
	compressed        bool
	regNames          []string
	raOff             int
	savedColors       []int
	colorOff          map[int]int
	spillBase         int
	spillCount        int
	epilogue          string
	labelBase         string
	globalOff         map[int]int    // legacy global base word -> byte offset from tp
	symOff            map[string]int // full-C global symbol -> byte offset from tp
	symOff2           map[string]int // second hot window (gp-relative) offsets
	objOff            []int          // stack object -> byte offset from sp
	remat             map[int]rematDef
	fusedAddr         map[int]fusedAddrInfo
	labelSeq          int
	swSeq             int
	tables            strings.Builder

	// RV32C: optional compressed data base (s0 = compBaseSrc + shift) and
	// compressed variable-array address scratch (s1 instead of t4).
	useCompBase   bool
	compBaseSrc   string // "tp" or "gp"
	compBaseShift int32  // s0 = compBaseSrc + shift; accesses use off-shift
	needAddrTmp   bool
	compS0Off     int
	compS1Off     int

	// Temporary sp adjustment while staging arguments 8+ at the call site.
	spBias int
	// -O2 speed mode.
	speed bool
	// Zba address-generation instructions (shNadd) enabled.
	zba bool
	// Zcmp push/pop prologue/epilogue enabled for this function.
	zcmp        bool
	useZcmp     bool
	zcmpRegList string
	zcmpAdj     int
	zcmpExtra   int
	// Zbb/Zbs bit manipulation extensions enabled.
	zbb bool
	zbs bool

	// TinyOSPIE per-translation-unit data bases (tp/gp).
	tinyosPIE   bool
	setupTPBase bool // this function must load/save the TU's tp base
	setupGPBase bool // this function must load/save the TU's gp base
	needTPBase  bool
	needGPBase  bool
	// directTP/directGP keep tp/gp out of a size-mode function whose few
	// global references are cheaper as PC-relative addresses than as a
	// save+install+restore base setup.
	directTP  bool
	directGP  bool
	tpSaveOff int
	gpSaveOff int
}

func (g *rvGen) regName(c int) string {
	if c >= 0 && c < len(g.regNames) {
		return g.regNames[c]
	}
	return fmt.Sprintf("s%d", c)
}

func (g *rvGen) E(format string, args ...any) {
	fmt.Fprintf(&g.sb, "\t"+format+"\n", args...)
}

func (g *rvGen) L(label string) {
	fmt.Fprintf(&g.sb, "%s:\n", label)
}

func (g *rvGen) errf(format string, args ...any) {
	if g.err == nil {
		g.err = fmt.Errorf(format, args...)
	}
}

func (g *rvGen) blockLabel(id int) string {
	return fmt.Sprintf(".L%s_b%d", g.labelBase, id)
}

func (g *rvGen) spillOff(slot int) int {
	return g.spillBase + 4*slot + g.spBias
}

func (g *rvGen) colorSlotOff(c int) int {
	return g.colorOff[c]
}

func (g *rvGen) loadReg(op Operand, scratch string) string {
	if op.Kind == OpndImm {
		if op.Imm == 0 {
			return "zero"
		}
		g.E("li %s, %d", scratch, op.Imm)
		return scratch
	}
	if c, ok := g.alloc.Color[op.Reg]; ok {
		return g.regName(c)
	}
	if slot, ok := g.alloc.SpillSlot[op.Reg]; ok {
		if rd, ok := g.remat[op.Reg]; ok {
			g.emitRemat(scratch, rd)
			return scratch
		}
		g.E("lw %s, %d(sp)", scratch, g.spillOff(slot))
		return scratch
	}
	g.errf("vreg %d has no register or spill slot", op.Reg)
	return "zero"
}

// destTarget returns the register to compute a destination into and whether
// the value must be stored to its spill slot afterwards.
func (g *rvGen) destTarget(dst int) (string, bool) {
	if c, ok := g.alloc.Color[dst]; ok {
		return g.regName(c), false
	}
	if _, ok := g.alloc.SpillSlot[dst]; ok {
		return "t2", true
	}
	g.errf("destination vreg %d has no register or spill slot", dst)
	return "t2", false
}

func (g *rvGen) finishDest(dst int, spilled bool) {
	if spilled {
		slot := g.alloc.SpillSlot[dst]
		g.E("sw t2, %d(sp)", g.spillOff(slot))
	}
}

func (g *rvGen) li(reg string, imm int32) {
	g.E("li %s, %d", reg, imm)
}

func fits12(v int64) bool { return v >= -2048 && v <= 2047 }

// EmitRV32 generates RV32 assembly for the whole module. The default options
// target RV32IMC (size-first); use EmitRV32Opts with Compressed:false for plain
// RV32IM.
func EmitRV32(m *Module) (string, RV32Stats, error) {
	return EmitRV32Opts(m, RV32Options{Compressed: true})
}

// tinyosBaseSetup decides which functions install and save/restore the
// TinyOSPIE per-TU tp/gp bases. A non-exported function whose address is never
// taken is only called from within the same TU, so it inherits the base from
// its caller; entry functions (exported, main, or address-taken) install the
// base if they themselves or any reachable internal callee need it. If the TU
// has raw top-level assembler, every function keeps its own base setup so the
// opaque asm cannot rely on an inherited value.
func tinyosBaseSetup(m *Module, tpOff, gpOff map[string]int) (setupTP, setupGP []bool) {
	n := len(m.Funcs)
	directTP := make([]bool, n)
	directGP := make([]bool, n)
	rawRefs := len(m.TopAsm) > 0
	addrTaken := map[string]bool{}
	for _, gl := range m.Globals {
		for _, rel := range gl.Relocs {
			addrTaken[rel.Sym] = true
		}
	}
	for fi, fn := range m.Funcs {
		for _, blk := range fn.Blocks {
			for i := range blk.Instrs {
				in := &blk.Instrs[i]
				switch in.Op {
				case OpAddrGlobal:
					if _, ok := tpOff[in.SymName]; ok {
						directTP[fi] = true
					}
					if _, ok := gpOff[in.SymName]; ok {
						directGP[fi] = true
					}
				case OpLoadGlobal, OpStoreGlobal, OpArrayLoad, OpArrayStore:
					directTP[fi] = true
				case OpAddrFunc:
					addrTaken[in.SymName] = true
				case OpInlineAsm:
					if in.InlineAsm != "" {
						rawRefs = true
					}
				}
			}
		}
	}
	if !rawRefs {
		entry := make([]bool, n)
		for fi, fn := range m.Funcs {
			if fn.Export || fi == m.Entry || addrTaken[fn.Name] {
				entry[fi] = true
			}
		}
		setupTP = make([]bool, n)
		setupGP = make([]bool, n)
		for start := 0; start < n; start++ {
			if !entry[start] {
				continue
			}
			seen := make([]bool, n)
			stack := []int{start}
			needTP, needGP := false, false
			for len(stack) > 0 {
				fi := stack[len(stack)-1]
				stack = stack[:len(stack)-1]
				if seen[fi] {
					continue
				}
				seen[fi] = true
				if directTP[fi] {
					needTP = true
				}
				if directGP[fi] {
					needGP = true
				}
				fn := m.Funcs[fi]
				for _, blk := range fn.Blocks {
					for i := range blk.Instrs {
						in := &blk.Instrs[i]
						if in.Op != OpCall && in.Op != OpTailCall {
							continue
						}
						ci, ok := m.FuncIndex[in.FuncName]
						if !ok || ci < 0 || ci >= n || entry[ci] || seen[ci] {
							continue
						}
						stack = append(stack, ci)
					}
				}
			}
			setupTP[start] = needTP
			setupGP[start] = needGP
		}
		return setupTP, setupGP
	}
	return directTP, directGP
}

// EmitRV32Opts is EmitRV32 with explicit target code-size options.
func EmitRV32Opts(m *Module, opts RV32Options) (string, RV32Stats, error) {
	m = cloneModule(m)
	lowerCSCBuiltinsForRV32(m)
	// Like GCC's .text.startup + --gc-sections, omit functions that are no
	// longer reachable from main after constant folding/inlining. This only
	// affects RV32 output; the shared module used by RIR8 stays untouched.
	pruneUnreachableFunctions(m)
	if opts.Zbb {
		for _, fn := range m.Funcs {
			foldZbbMinMax(fn)
			foldZbbRotates(fn)
		}
	}
	var stats RV32Stats
	var sb strings.Builder
	globalName := map[int]string{}
	globalOff := map[int]int{}
	for _, gl := range m.Globals {
		globalName[gl.Base] = gl.Name
		globalOff[gl.Base] = gl.Base * 4
	}
	// Full-C globals are all emitted contiguously in .rvdata (placed at the
	// start of .data, where tp=__rv_globals points), so addresses and direct
	// scalar accesses can use tp-relative offsets.
	var fullOff, fullOff2 map[string]int
	var fullOrder []*GlobalVar
	if m.FullC {
		for _, fn := range m.Funcs {
			// RV32 jump tables cost 4*span bytes in .rodata plus dispatch;
			// require at least one case per three slots so sparse switches
			// such as printf's format dispatch stay smaller compare chains.
			foldSwitchChainsRatio(fn, 3)
			markSwitchKnownRanges(fn)
			foldSwitchLookup(fn)
		}
		fullOrder, fullOff, fullOff2 = layoutFullGlobals(m)
	}
	sb.WriteString("\t.text\n")
	// In TinyOSPIE builds, static internal functions share their TU's tp/gp
	// bases with the caller: only entry functions (exported, main, or
	// address-taken) load/save the bases, and only if their reachable static
	// helpers need them. This removes duplicate base setup/save/restore from
	// internal helpers in both size and -O2 modes.
	var setupTP, setupGP []bool
	if m.FullC && opts.TinyOSPIE {
		setupTP, setupGP = tinyosBaseSetup(m, fullOff, fullOff2)
	}
	funcCodes := make([]string, len(m.Funcs))
	funcSizes := make([]int, len(m.Funcs))
	bodyEstimate := estimateBodyBytes
	if opts.Speed {
		bodyEstimate = estimateBodyBytesLegacy
	}
	genOne := func(fidx int, fn *Func, setTP, setGP, noLeafMixed, reserveS0, shortSwitch bool) (string, int, bool, int, bool, error) {
		cfn := cloneFunc(fn)
		g := &rvGen{
			m: m, fn: cfn, fidx: fidx, labelBase: fmt.Sprintf("f%d", fidx),
			compressed:        opts.Compressed,
			tinyosPIE:         opts.TinyOSPIE,
			speed:             opts.Speed,
			zba:               opts.Zba,
			zcmp:              opts.Zcmp,
			zbb:               opts.Zbb,
			zbs:               opts.Zbs,
			noLeafMixed:       noLeafMixed,
			reserveS0Base:     reserveS0,
			shortSwitchTables: shortSwitch && !funcHasInlineAsm(fn),
			setupTPBase:       setTP, setupGPBase: setGP,
			tpSaveOff: -1, gpSaveOff: -1,
			useCount: map[int]int{}, colorOff: map[int]int{}, globalOff: globalOff,
			symOff: fullOff, symOff2: fullOff2,
		}
		g.prepare(globalName)
		spills := 0
		if g.alloc != nil {
			spills = g.alloc.NumSpills
		}
		if err := g.genFunction(globalName); err != nil {
			return "", 0, false, 0, false, fmt.Errorf("function %s: %w", fn.Name, err)
		}
		if g.err != nil {
			return "", 0, false, 0, false, fmt.Errorf("function %s: %w", fn.Name, g.err)
		}
		code := g.sb.String()
		if opts.Zcmp && opts.Compressed {
			code = combineZcmpMoves(code)
		}
		return code, g.frame, g.leaf, spills, g.useCompBase, nil
	}
	shortSwitchDefault := opts.Compressed && !opts.Speed
	genOneSafe := func(fidx int, fn *Func, setTP, setGP, noLeafMixed, reserveS0 bool) (string, int, bool, int, bool, error) {
		code, frame, leaf, spills, usedCompBase, err := genOne(fidx, fn, setTP, setGP, noLeafMixed, reserveS0, shortSwitchDefault)
		if err != nil || !shortSwitchDefault {
			return code, frame, leaf, spills, usedCompBase, err
		}
		// Short jump-table offsets are PC-relative to the dispatch site and
		// must fit signed 16 bits within the function. Fall back to .word
		// tables for huge functions before the assembler sees them.
		if asmUpperBoundTextBytes(code) > 30000 {
			return genOne(fidx, fn, setTP, setGP, noLeafMixed, reserveS0, false)
		}
		return code, frame, leaf, spills, usedCompBase, nil
	}
	for fidx, fn := range m.Funcs {
		setTP, setGP := false, false
		if setupTP != nil {
			setTP, setGP = setupTP[fidx], setupGP[fidx]
		}
		code, frame, leaf, spills, _, err := genOneSafe(fidx, fn, setTP, setGP, true, false)
		if err != nil {
			return "", stats, err
		}
		// A leaf under Zcmp usually prefers caller-saved registers, but with
		// high pressure allowing s registers lets cm.push/popret replace
		// stack spills. Emit both variants only when the old palette spilled
		// and keep whichever body is smaller; this avoids regressions in
		// functions where uncompressed s2..s11 operands cost more than the
		// few spills they remove.
		if leaf && spills > 0 && m.FullC && opts.Zcmp && opts.Compressed {
			code2, frame2, _, spills2, _, err2 := genOneSafe(fidx, fn, setTP, setGP, false, false)
			if err2 != nil {
				return "", stats, err2
			}
			sz1, sz2 := bodyEstimate(code), bodyEstimate(code2)
			if sz1 < 8 {
				sz1 = 8
			}
			if sz2 < 8 {
				sz2 = 8
			}
			useMixed := sz2 < sz1
			// In -O2 prefer the mixed Zcmp palette when it removes loop
			// spills; the saved frame registers cost far less than reloading
			// spilled values on every iteration, even if operands occupy
			// uncompressed s registers. Keep the size increase bounded.
			if opts.Speed && spills2 < spills && sz2 <= sz1+384 {
				useMixed = true
			}
			if useMixed {
				code, frame = code2, frame2
			}
		}
		// For a non-leaf full-C function with enough globals, also try
		// reserving s0 as a shifted tp/gp base for compressed c.lw/c.sw.
		// Keep the smaller actual body, so the extra variant never regresses.
		if !leaf && m.FullC && opts.Compressed && !opts.Speed && countGlobalBaseRefs(fn) >= 8 {
			code2, frame2, _, _, usedCompBase, err2 := genOneSafe(fidx, fn, setTP, setGP, true, true)
			// A reserved-s0 variant that did not actually choose the s0
			// global base only renames compressed stack/pointer registers
			// to uncompressed ones and cannot be smaller.
			if err2 == nil && usedCompBase {
				sz1, sz2 := bodyEstimate(code), bodyEstimate(code2)
				if sz1 < 8 {
					sz1 = 8
				}
				if sz2 < 8 {
					sz2 = 8
				}
				if sz2 < sz1 {
					code, frame = code2, frame2
				}
			}
		}
		if frame > stats.MaxFrame {
			stats.MaxFrame = frame
		}
		funcCodes[fidx] = code
		funcSizes[fidx] = bodyEstimate(code)
		if funcSizes[fidx] < 8 {
			funcSizes[fidx] = 8
		}
	}
	funcOrder := make([]int, len(m.Funcs))
	for i := range funcOrder {
		funcOrder[i] = i
	}
	if m.FullC {
		funcOrder = orderFunctionsForShortCalls(m, funcSizes)
	}
	for _, fi := range funcOrder {
		sb.WriteString(funcCodes[fi])
	}
	// Outline repeated prologue/epilogue and straight-line sequences across
	// functions before globals/sections are appended. For TinyOS PIE, only
	// large translation units benefit: in small programs the outlined call
	// sites and helper sections cost more (and can disturb page-sized
	// layouts) than the repeated sequences they replace.
	codeText := sb.String()
	if !opts.Speed && (!opts.TinyOSPIE || len(codeText) > 100000) {
		codeText = outlineFunctionSequences(codeText)
		codeText = outlineRepeatedStraightLine(codeText)
		codeText = outlineRepeatedTails(codeText)
	}
	sb.Reset()
	sb.WriteString(codeText)
	for _, raw := range m.TopAsm {
		sb.WriteString("\n")
		sb.WriteString(raw)
		if !strings.HasSuffix(raw, "\n") {
			sb.WriteByte('\n')
		}
	}
	if m.FullC {
		emitFullGlobals(&sb, fullOrder, fullOff, fullOff2)
	} else if len(m.Globals) > 0 {
		sb.WriteString("\n\t.bss\n")
		for _, gl := range m.Globals {
			bytes := 4
			if gl.ArrayLen > 0 {
				bytes = gl.ArrayLen * 4
			}
			fmt.Fprintf(&sb, "\t.balign 4\n")
			fmt.Fprintf(&sb, "\t.type %s, @object\n", gl.Name)
			fmt.Fprintf(&sb, "\t.size %s, %d\n", gl.Name, bytes)
			fmt.Fprintf(&sb, "%s:\n", gl.Name)
			fmt.Fprintf(&sb, "\t.zero %d\n", bytes)
		}
	}
	stats.AsmBytes = sb.Len()
	return sb.String(), stats, nil
}

// orderFunctionsForShortCalls reorders functions to cluster call-graph
// neighbours so the linker can relax more call/jump instructions to 2-byte
// RVC forms (c.jal/c.j, +/-2 KiB range). Function bodies only reference other
// functions by symbol, so emission order is free.
func orderFunctionsForShortCalls(m *Module, sizes []int) []int {
	n := len(m.Funcs)
	funcs := m.Funcs
	identity := make([]int, n)
	for i := range identity {
		identity[i] = i
	}
	if n < 30 {
		return identity
	}
	idx := make(map[string]int, n)
	for i, fn := range funcs {
		idx[fn.Name] = i
	}
	w := make([][]int, n)
	for i := range w {
		w[i] = make([]int, n)
	}
	extCalls := make([]int, n)
	total := make([]int, n)
	for i, fn := range funcs {
		for _, blk := range fn.Blocks {
			for k := range blk.Instrs {
				in := &blk.Instrs[k]
				if in.Op != OpCall && in.Op != OpTailCall {
					continue
				}
				j, ok := idx[in.FuncName]
				if !ok {
					extCalls[i]++
					continue
				}
				if j == i {
					continue
				}
				w[i][j]++
				w[j][i]++
				total[i]++
				total[j]++
			}
		}
	}
	// Greedy insertion starting from the most strongly connected function.
	start := 0
	bestT := -1
	mainIdx := -1
	if mi, ok := m.FuncIndex["main"]; ok && mi >= 0 && mi < n {
		mainIdx = mi
	}
	for i := 0; i < n; i++ {
		if i == mainIdx {
			continue
		}
		if total[i] > bestT {
			bestT, start = total[i], i
		}
	}
	if bestT <= 0 {
		return identity
	}
	placed := make([]bool, n)
	order := []int{start}
	placed[start] = true
	for len(order) < n {
		bestW, bestP, bestU := -1, -1, -1
		for pos, p := range order {
			for u := 0; u < n; u++ {
				if placed[u] || w[p][u] <= bestW {
					continue
				}
				bestW, bestP, bestU = w[p][u], pos, u
			}
		}
		if bestU < 0 {
			bestU = -1
			bestT = -1
			for u := 0; u < n; u++ {
				if !placed[u] && total[u] > bestT {
					bestT, bestU = total[u], u
				}
			}
			if bestU < 0 {
				break
			}
			order = append(order, bestU)
			placed[bestU] = true
			continue
		}
		pos := bestP + 1
		order = append(order, 0)
		copy(order[pos+1:], order[pos:])
		order[pos] = bestU
		placed[bestU] = true
	}
	// Score approximate 12-bit call/jump relaxation: a call within +/-2 KiB
	// becomes c.jal (2 bytes instead of 4). Call-site sizes come from the
	// already-emitted function text so the estimated distances track real
	// compressed code rather than raw TIR instruction counts. External runtime
	// objects are linked before the user object, so external-call-heavy
	// functions want the start of the user block.
	estSize := make([]int, n)
	for i := range funcs {
		sz := 4
		if i < len(sizes) {
			sz = sizes[i]
		}
		if sz < 8 {
			sz = 8
		}
		estSize[i] = sz
	}
	type callEdge struct{ a, b, w int }
	var edges []callEdge
	for i := 0; i < n; i++ {
		for j := i + 1; j < n; j++ {
			if w[i][j] > 0 {
				edges = append(edges, callEdge{i, j, w[i][j]})
			}
		}
	}
	posOf := make([]int, n)
	scoreOrder := func(ord []int) int {
		cur := 0
		for _, fi := range ord {
			posOf[fi] = cur
			cur += estSize[fi]
		}
		score := 0
		for i := 0; i < n; i++ {
			if extCalls[i] > 0 {
				center := posOf[i] + estSize[i]/2
				if center <= 2048 {
					score += 2 * extCalls[i]
				}
			}
		}
		for _, e := range edges {
			d := posOf[e.a] - posOf[e.b]
			if d < 0 {
				d = -d
			}
			if d <= 2048 {
				score += 2 * e.w
			}
		}
		return score
	}
	// Best rotation.
	bestScore := -1 << 60
	var bestOrd []int
	for r := 0; r < len(order); r++ {
		ord := make([]int, len(order))
		for k := range order {
			ord[k] = order[(r+k)%len(order)]
		}
		if sc := scoreOrder(ord); sc > bestScore {
			bestScore = sc
			bestOrd = ord
		}
	}
	if bestOrd == nil {
		bestOrd = append([]int(nil), order...)
		bestScore = scoreOrder(bestOrd)
	}
	order = bestOrd
	// Adjacent-swap hill climbing.
	for pass := 0; pass < 200; pass++ {
		improved := false
		for i := 0; i+1 < len(order); i++ {
			order[i], order[i+1] = order[i+1], order[i]
			if sc := scoreOrder(order); sc > bestScore {
				bestScore = sc
				improved = true
			} else {
				order[i], order[i+1] = order[i+1], order[i]
			}
		}
		if !improved {
			break
		}
	}
	// Relocation hill climbing with deterministic PRNG.
	state := uint32(0x9e3779b9)
	rnd := func() uint32 {
		state = state*1664525 + 1013904223
		return state
	}
	trial := make([]int, n)
	for iter := 0; iter < n*n*4; iter++ {
		a := int(rnd() % uint32(n))
		b := int(rnd() % uint32(n))
		if a == b {
			continue
		}
		copy(trial, order)
		v := trial[a]
		if a < b {
			copy(trial[a:b], trial[a+1:b+1])
		} else {
			copy(trial[b+1:a+1], trial[b:a])
		}
		trial[b] = v
		if sc := scoreOrder(trial); sc > bestScore {
			bestScore = sc
			copy(order, trial)
			iter = 0
		}
	}
	return order
}

// layoutFullGlobals orders full-C globals for .rvdata and assigns tp-relative
// offsets. Globals whose addresses are used frequently are greedily packed
// into the first 2 KiB addressable by a 12-bit tp-relative immediate; large
// globals are pushed behind them because each access site only cares about
// the base address, not the object's size.
func layoutFullGlobals(m *Module) ([]*GlobalVar, map[string]int, map[string]int) {
	counts := map[string]int{}
	for _, fn := range m.Funcs {
		for _, blk := range fn.Blocks {
			for i := range blk.Instrs {
				in := &blk.Instrs[i]
				if in.Op == OpAddrGlobal {
					counts[in.SymName]++
				}
			}
		}
	}
	var all []*GlobalVar
	var cand []*GlobalVar
	for _, gl := range m.Globals {
		if gl.Extern {
			continue
		}
		all = append(all, gl)
		if counts[gl.Name] > 0 && gl.Size > 0 {
			cand = append(cand, gl)
		}
	}
	selected := map[string]bool{}
	packWindow := func(limit, bias int, eligible func(*GlobalVar) bool, closingEligible func(*GlobalVar) bool) (map[string]int, []*GlobalVar) {
		offs := map[string]int{}
		var small []*GlobalVar
		for _, gl := range cand {
			if selected[gl.Name] || !eligible(gl) {
				continue
			}
			if gl.Size <= limit-8 {
				small = append(small, gl)
			}
		}
		// 0/1 knapsack: every retained symbol saves the same per reference,
		// so maximize the total reference count under the window capacity.
		capBytes := limit - 8
		n := len(small)
		dp := make([][]int, n+1)
		take := make([][]bool, n+1)
		for i := range dp {
			dp[i] = make([]int, capBytes+1)
			take[i] = make([]bool, capBytes+1)
		}
		for i := 0; i < n; i++ {
			for j := 0; j <= capBytes; j++ {
				dp[i+1][j] = dp[i][j]
			}
			sz := small[i].Size
			val := counts[small[i].Name]
			for j := sz; j <= capBytes; j++ {
				if cand := dp[i][j-sz] + val; cand > dp[i+1][j] {
					dp[i+1][j] = cand
					take[i+1][j] = true
				}
			}
		}
		bestCap := 0
		for j := 0; j <= capBytes; j++ {
			if dp[n][j] > dp[n][bestCap] {
				bestCap = j
			}
		}
		var chosen []*GlobalVar
		for i, j := n, bestCap; i > 0; i-- {
			if take[i][j] {
				chosen = append(chosen, small[i-1])
				j -= small[i-1].Size
			}
		}
		// Pack larger alignments first so aligned sizes add without padding.
		sort.SliceStable(chosen, func(i, j int) bool {
			ai, aj := maxInt(chosen[i].Align, 1), maxInt(chosen[j].Align, 1)
			if ai != aj {
				return ai > aj
			}
			return chosen[i].Name < chosen[j].Name
		})
		off := 0
		var order []*GlobalVar
		aligned := func(off int, gl *GlobalVar) (int, bool) {
			al := gl.Align
			if al < 1 {
				al = 1
			}
			noff := (off + al - 1) &^ (al - 1)
			return noff, noff <= limit-1
		}
		for _, gl := range chosen {
			noff, ok := aligned(off, gl)
			if !ok || noff+gl.Size > limit-8 {
				continue
			}
			offs[gl.Name] = noff - bias
			off = noff + gl.Size
			order = append(order, gl)
			selected[gl.Name] = true
		}
		// Leave a few bytes for a hot closing object whose base address fits
		// the window even if the object itself extends beyond the window.
		var closing *GlobalVar
		closingCount := -1
		for _, gl := range cand {
			if selected[gl.Name] || !closingEligible(gl) {
				continue
			}
			if _, ok := aligned(off, gl); !ok {
				continue
			}
			if counts[gl.Name] > closingCount {
				closing = gl
				closingCount = counts[gl.Name]
			}
		}
		if closing != nil {
			noff, _ := aligned(off, closing)
			offs[closing.Name] = noff - bias
			order = append(order, closing)
			selected[closing.Name] = true
		}
		return offs, order
	}
	// Zero-initialized globals prefer the NOBITS gp window; initialized and
	// read-only globals can only use the tp window at the start of .data.
	// gp points 2 KiB into .rvbss2, so signed 12-bit offsets address a 4 KiB
	// zero-initialized window from [gp-2048, gp+2047].
	gpOff, gpOrder := packWindow(4096, 2048,
		func(gl *GlobalVar) bool { return len(gl.Init) == 0 && gl.Align <= 4 },
		func(gl *GlobalVar) bool { return len(gl.Init) == 0 && gl.Align <= 4 },
	)
	// Initialized data uses the tp window centered on __rv_globals: positive
	// offsets live in .rvdata after the symbol, negative offsets in .rvneg
	// before it, giving another 4 KiB signed-12-bit window.
	tpOff := map[string]int{}
	var initCand []*GlobalVar
	for _, gl := range cand {
		if !selected[gl.Name] && len(gl.Init) != 0 && gl.Align <= 4 {
			initCand = append(initCand, gl)
		}
	}
	sort.SliceStable(initCand, func(i, j int) bool {
		a, b := initCand[i], initCand[j]
		ca, cb := counts[a.Name], counts[b.Name]
		sa, sb := maxInt(a.Size, 1), maxInt(b.Size, 1)
		return ca*sb > cb*sa
	})
	alignUpI := func(off, al int) int {
		if al < 1 {
			al = 1
		}
		return (off + al - 1) &^ (al - 1)
	}
	offPos, offNeg := 0, 0
	var posItems, negItems []*GlobalVar
	negInternal := map[string]int{}
	for _, gl := range initCand {
		noffP := alignUpI(offPos, gl.Align)
		if noffP+gl.Size <= 2040 {
			tpOff[gl.Name] = noffP
			offPos = noffP + gl.Size
			posItems = append(posItems, gl)
			selected[gl.Name] = true
			continue
		}
		noffN := alignUpI(offNeg, gl.Align)
		if noffN+gl.Size <= 2048 {
			negInternal[gl.Name] = noffN
			offNeg = noffN + gl.Size
			negItems = append(negItems, gl)
			selected[gl.Name] = true
		}
	}
	negSize := alignUpI(offNeg, 4)
	for _, gl := range negItems {
		tpOff[gl.Name] = negInternal[gl.Name] - negSize
	}
	var closingInit *GlobalVar
	closingCount := -1
	for _, gl := range initCand {
		if selected[gl.Name] {
			continue
		}
		if alignUpI(offPos, gl.Align) > 2047 {
			continue
		}
		if counts[gl.Name] > closingCount {
			closingInit = gl
			closingCount = counts[gl.Name]
		}
	}
	if closingInit != nil {
		noff := alignUpI(offPos, closingInit.Align)
		tpOff[closingInit.Name] = noff
		posItems = append(posItems, closingInit)
		selected[closingInit.Name] = true
	}
	tpOrder := make([]*GlobalVar, 0, len(negItems)+len(posItems))
	tpOrder = append(tpOrder, negItems...)
	tpOrder = append(tpOrder, posItems...)
	order := make([]*GlobalVar, 0, len(all))
	for _, gl := range tpOrder {
		order = append(order, gl)
	}
	for _, gl := range gpOrder {
		order = append(order, gl)
	}
	for _, gl := range all {
		if !selected[gl.Name] {
			order = append(order, gl)
		}
	}
	return order, tpOff, gpOff
}

func emitOneGlobal(sb *strings.Builder, gl *GlobalVar) {
	align := gl.Align
	if align < 1 {
		align = 1
	}
	fmt.Fprintf(sb, "\t.balign %d\n", align)
	if gl.Export {
		fmt.Fprintf(sb, "\t.globl %s\n", gl.Name)
	}
	fmt.Fprintf(sb, "\t.type %s, @object\n", gl.Name)
	fmt.Fprintf(sb, "\t.size %s, %d\n", gl.Name, gl.Size)
	fmt.Fprintf(sb, "%s:\n", gl.Name)
	if len(gl.Init) == 0 {
		fmt.Fprintf(sb, "\t.zero %d\n", gl.Size)
	} else if len(gl.Relocs) == 0 {
		for i := 0; i < len(gl.Init); i += 16 {
			emitDataBytes(sb, gl.Init[i:minInt(i+16, len(gl.Init))])
		}
	} else {
		rels := append([]GlobalReloc(nil), gl.Relocs...)
		sort.Slice(rels, func(i, j int) bool { return rels[i].Offset < rels[j].Offset })
		pos := 0
		for _, rel := range rels {
			if rel.Offset > pos && rel.Offset <= len(gl.Init) {
				for p := pos; p < rel.Offset; p += 16 {
					end := minInt(p+16, rel.Offset)
					emitDataBytes(sb, gl.Init[p:end])
				}
			}
			if rel.Addend > 0 {
				fmt.Fprintf(sb, "\t.word %s+%d\n", rel.Sym, rel.Addend)
			} else if rel.Addend < 0 {
				fmt.Fprintf(sb, "\t.word %s%d\n", rel.Sym, rel.Addend)
			} else {
				fmt.Fprintf(sb, "\t.word %s\n", rel.Sym)
			}
			pos = rel.Offset + 4
		}
		if pos < len(gl.Init) {
			for p := pos; p < len(gl.Init); p += 16 {
				end := minInt(p+16, len(gl.Init))
				emitDataBytes(sb, gl.Init[p:end])
			}
		}
	}
}

func emitFullGlobals(sb *strings.Builder, list []*GlobalVar, tpOff, gpOff map[string]int) {
	if len(list) == 0 {
		return
	}
	// Hot tp-window globals live contiguously in .rvdata at the start of
	// .data (tp=__rv_globals); zero-initialized hot globals live in .rvbss2
	// at the start of .bss (gp=__rv_globals2), also within a 2 KiB window.
	var negWindow, window, gpWindow, rodata, data, bss, notes []*GlobalVar
	for _, gl := range list {
		if gl.Name == "tos_stack_note" || gl.Name == "tos_heap_note" || gl.Name == "tos_window_note" {
			notes = append(notes, gl)
			continue
		}
		if off, ok := tpOff[gl.Name]; ok {
			if off < 0 {
				negWindow = append(negWindow, gl)
			} else {
				window = append(window, gl)
			}
			continue
		}
		if _, ok := gpOff[gl.Name]; ok {
			gpWindow = append(gpWindow, gl)
			continue
		}
		switch {
		case gl.ReadOnly:
			rodata = append(rodata, gl)
		case len(gl.Init) != 0:
			data = append(data, gl)
		default:
			bss = append(bss, gl)
		}
	}
	emitSec := func(name, flags, kind string, gs []*GlobalVar) {
		if len(gs) == 0 {
			return
		}
		fmt.Fprintf(sb, "\n\t.pushsection %s,\"%s\",@%s\n", name, flags, kind)
		for _, gl := range gs {
			emitOneGlobal(sb, gl)
		}
		sb.WriteString("\t.popsection\n")
	}
	// Negative tp offsets and positive tp offsets must live in the same
	// per-TU .rvdata input section: each TU's .Lrv_globals label is local and
	// another object's .rvdata can be linked between separate .rvneg and
	// .rvdata sections, which would shift every negative offset.
	if len(negWindow) > 0 || len(window) > 0 {
		sb.WriteString("\n\t.pushsection .rvdata,\"aw\",@progbits\n")
		for _, gl := range negWindow {
			emitOneGlobal(sb, gl)
		}
		if len(negWindow) > 0 {
			sb.WriteString("\t.balign 4\n")
		}
		sb.WriteString("\t.Lrv_globals:\n")
		for _, gl := range window {
			emitOneGlobal(sb, gl)
		}
		sb.WriteString("\t.popsection\n")
	}
	if len(gpWindow) > 0 {
		fmt.Fprintf(sb, "\n\t.pushsection .rvbss2,\"aw\",@nobits\n\t.Lrv_globals2:\n")
		for _, gl := range gpWindow {
			emitOneGlobal(sb, gl)
		}
		sb.WriteString("\t.popsection\n")
	}
	if len(notes) > 0 {
		sb.WriteString("\n\t.pushsection .note.tos,\"a\",@note\n")
		for _, gl := range notes {
			emitOneGlobal(sb, gl)
		}
		sb.WriteString("\t.popsection\n")
	}
	emitSec(".rodata", "a", "progbits", rodata)
	emitSec(".data", "aw", "progbits", data)
	emitSec(".bss", "aw", "nobits", bss)
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func emitDataBytes(sb *strings.Builder, data []byte) {
	sb.WriteString("\t.byte ")
	for i, b := range data {
		if i > 0 {
			sb.WriteString(", ")
		}
		fmt.Fprintf(sb, "%d", b)
	}
	sb.WriteString("\n")
}

// computeDirectGlobals decides whether a size-mode TinyOSPIE function should
// avoid installing tp/gp for just one or two global references. A base costs
// about 12 bytes (save, auipc/addi setup, restore); a direct PC-relative
// access costs about 8 bytes vs 4 for a base-relative one, so up to two
// references per base are cheaper without the base.
func (g *rvGen) computeDirectGlobals() {
	g.directTP, g.directGP = false, false
	if !g.tinyosPIE || g.speed || !g.m.FullC || g.symOff == nil {
		return
	}
	tpRefs, gpRefs := 0, 0
	for _, blk := range g.fn.Blocks {
		for i := range blk.Instrs {
			in := &blk.Instrs[i]
			switch in.Op {
			case OpAddrGlobal:
				if _, ok := g.symOff[in.SymName]; ok {
					tpRefs++
				} else if _, ok := g.symOff2[in.SymName]; ok {
					gpRefs++
				}
			case OpLoadGlobal, OpStoreGlobal, OpArrayLoad, OpArrayStore:
				// Legacy global ops use baseReg() directly; keep the base
				// path for this whole function.
				return
			}
		}
	}
	if g.setupTPBase && tpRefs > 0 && tpRefs <= 2 {
		g.directTP = true
	}
	if g.setupGPBase && gpRefs > 0 && gpRefs <= 2 {
		g.directGP = true
	}
}

func (g *rvGen) prepare(globalName map[int]string) {
	hoistRepeatedConstantsSpeed(g.fn, g.speed, g.zbb, g.zbs)
	if g.m.FullC {
		sinkPureALU(g.fn)
	}
	g.computeDirectGlobals()
	objUses := make([]int, len(g.fn.Objects))
	for _, blk := range g.fn.Blocks {
		for i := range blk.Instrs {
			in := &blk.Instrs[i]
			in.eachUseRO(func(op Operand) {
				if op.Kind == OpndReg {
					g.useCount[op.Reg]++
				}
			})
			if in.Op == OpCall || in.Op == OpCallIndirect {
				g.hasCalls = true
			}
			if in.Op == OpAddrLocal && in.Var >= 0 && in.Var < len(objUses) {
				objUses[in.Var]++
			}
		}
	}
	g.leaf = !g.hasCalls
	g.rawUseCount = make(map[int]int, len(g.useCount))
	for v, n := range g.useCount {
		g.rawUseCount[v] = n
	}
	// Leaf functions have no calls, so they can allocate caller-saved
	// registers (a0..a7, t6) and need no prologue/epilogue saves. t0..t5 are
	// permanently reserved as codegen scratch. A chosen return value is
	// precolored to a0 so the final result often needs no move.
	// Non-leaf functions use callee-saved s0..s11, which survive calls.
	palette := make([]int, 0, 21)
	fixed := map[int]int{}
	reserveFixed := false
	calleeColors := 0
	if g.leaf && g.m.FullC && g.zcmp && g.compressed && !g.noLeafMixed {
		// Zcmp leaf mixed palette: caller-saved registers are preferred by
		// the allocator (CalleeColors > 0), but spills can use s0..s11; the
		// used s registers are saved by the leaf's cm.push/cm.popret frame.
		g.regNames = []string{
			"s0", "s1", "s2", "s3", "s4", "s5", "s6", "s7", "s8", "s9", "s10", "s11",
			"a0", "a1", "a2", "a3", "a4", "a5", "a6", "a7", "t6",
		}
		for i := range g.regNames {
			if g.reserveS0Base && g.regNames[i] == "s0" {
				continue
			}
			palette = append(palette, i)
		}
		calleeColors = 12
		g.leafMixed = true
	} else if g.leaf {
		g.regNames = []string{"a0", "a1", "a2", "a3", "a4", "a5", "a6", "a7", "t6"}
		for i := range g.regNames {
			palette = append(palette, i)
		}
		// Keep incoming parameters in their ABI argument registers. Other
		// values may reuse those registers as soon as the interfering
		// parameter dies (ReserveFixed is false).
		for i, p := range g.fn.Params {
			if i < 8 {
				fixed[p] = i
			}
		}
	} else if g.m.FullC {
		// Mixed palette: values live across a call are restricted to the
		// callee-saved s0..s11; everything else prefers caller-saved
		// a0..a7/t6, so small non-leaf functions avoid saving s registers.
		g.regNames = []string{
			"s0", "s1", "s2", "s3", "s4", "s5", "s6", "s7", "s8", "s9", "s10", "s11",
			"a0", "a1", "a2", "a3", "a4", "a5", "a6", "a7", "t6",
		}
		for i := range g.regNames {
			if g.reserveS0Base && g.regNames[i] == "s0" {
				continue
			}
			palette = append(palette, i)
		}
		calleeColors = 12
	} else {
		g.regNames = []string{"s0", "s1", "s2", "s3", "s4", "s5", "s6", "s7", "s8", "s9", "s10", "s11"}
		for i := range g.regNames {
			palette = append(palette, i)
		}
	}
	// Prefer ABI argument/return registers for call arguments, call results
	// and return values so argument setup and result moves disappear.
	pref := map[int]int{}
	argBase := -1
	if g.leafMixed {
		argBase = 12 // a0..a7 are colors 12..19 in the mixed palette
	} else if g.leaf {
		argBase = 0 // a0..a7 are colors 0..7 in the leaf palette
	} else if g.m.FullC {
		argBase = 12 // a0..a7 are colors 12..19 in the mixed palette
	}
	if argBase >= 0 {
		for _, blk := range g.fn.Blocks {
			for i := range blk.Instrs {
				in := &blk.Instrs[i]
				switch in.Op {
				case OpCall, OpCallIndirect:
					if in.Dst >= 0 {
						if _, ok := pref[in.Dst]; !ok {
							pref[in.Dst] = argBase
						}
					}
					for ai, a := range in.Args {
						if ai >= 8 {
							break
						}
						if a.Kind == OpndReg {
							if _, ok := pref[a.Reg]; !ok {
								pref[a.Reg] = argBase + ai
							}
						}
					}
				case OpRet:
					if in.HasVal && in.X.Kind == OpndReg {
						if _, ok := pref[in.X.Reg]; !ok {
							pref[in.X.Reg] = argBase
						}
					}
				}
			}
		}
	}
	// Score vregs that benefit from a compressed base/operand register:
	// word loads/stores whose immediate fits c.lw/c.sw and whose other
	// operand is compressible. The allocator uses this to place hot
	// cross-call pointers in s0/s1 instead of s2..s11.
	compressBenefit := map[int]int{}
	if calleeColors >= 2 {
		addCand := func(op Operand) {
			if op.Kind == OpndReg {
				compressBenefit[op.Reg]++
			}
		}
		for _, blk := range g.fn.Blocks {
			for i := range blk.Instrs {
				in := &blk.Instrs[i]
				if (in.Op == OpLoad || in.Op == OpStore) && in.Width == 4 &&
					in.Offset >= 0 && in.Offset <= 124 && in.Offset%4 == 0 {
					addCand(in.X)
					if in.Dst >= 0 {
						compressBenefit[in.Dst]++
					}
					if in.Op == OpStore {
						addCand(in.Y)
					}
				}
			}
		}
	}
	spillUseWeight, spillLoopWeight := 0, false
	if g.speed {
		spillUseWeight, spillLoopWeight = 4, true
	}
	g.alloc = allocRegisters(g.fn, RegAllocConfig{
		Palette: palette, Fixed: fixed, ReserveFixed: reserveFixed, CoalesceMoves: true,
		CalleeColors: calleeColors, Pref: pref, CompressBenefit: compressBenefit,
		SpillUseWeight: spillUseWeight, SpillLoopWeight: spillLoopWeight,
	})
	pruneNoopMoves(g.fn, g.alloc)
	simplifyCFGPostSSA(g.fn)
	// Recompute use counts after copy/CFG cleanup for the branch-fusion
	// peephole and refresh the leaf/call property (calls are never removed,
	// but this keeps the state tied to the final instruction stream).
	g.useCount = map[int]int{}
	g.hasCalls = false
	for _, blk := range g.fn.Blocks {
		for i := range blk.Instrs {
			in := &blk.Instrs[i]
			in.eachUseRO(func(op Operand) {
				if op.Kind == OpndReg {
					g.useCount[op.Reg]++
				}
			})
			if in.Op == OpCall || in.Op == OpCallIndirect {
				g.hasCalls = true
			}
		}
	}
	g.leaf = !g.hasCalls
	g.buildFusedGlobals()
	g.savedColors = make([]int, 0, 12)
	if !g.leaf || g.leafMixed {
		limit := len(g.regNames)
		if g.m.FullC {
			limit = 12 // only s0..s11 are callee-saved in the mixed palette
		}
		for c := 0; c < limit; c++ {
			if g.alloc.UsedColor[c] {
				g.savedColors = append(g.savedColors, c)
			}
		}
	}
	if g.compressed && !g.speed && (g.leaf || g.m.FullC) {
		g.decideCompressedBase()
	}
	g.needTPBase = g.setupTPBase && !g.directTP
	g.needGPBase = g.setupGPBase && !g.directGP
	g.useZcmp = false
	// Zcmp moves ra/s-reg saves to the top of the frame; the rest of the frame
	// (spills, objects, tp/gp) stays below it. Frames larger than stack_adj get
	// a separate sp adjustment outside the cm.push/cm.pop pair.
	if g.zcmp && g.compressed {
		g.layoutFrameZcmp(objUses)
	}
	if !g.useZcmp {
		g.layoutFrameNormal(objUses)
	}
	g.epilogue = fmt.Sprintf(".L%s_ret", g.labelBase)
	g.buildRematTable()
}

// layoutFrameNormal is the traditional frame layout: [ra] [saved s regs]
// [compressed-base saves] [tp/gp saves] [spill slots] [objects], 16-byte aligned.
func (g *rvGen) layoutFrameNormal(objUses []int) {
	off := 0
	if g.hasCalls {
		g.raOff = off
		off += 4
	}
	g.colorOff = map[int]int{}
	for _, c := range g.savedColors {
		g.colorOff[c] = off
		off += 4
	}
	if g.useCompBase {
		g.compS0Off = off
		off += 4
	}
	if g.needAddrTmp {
		g.compS1Off = off
		off += 4
	}
	if g.needTPBase {
		g.tpSaveOff = off
		off += 4
	}
	if g.needGPBase {
		g.gpSaveOff = off
		off += 4
	}
	g.spillBase = off
	g.spillCount = g.alloc.NumSpills
	off += 4 * g.spillCount
	objOff, end := g.placeFrameObjects(off, objUses)
	g.objOff = objOff
	g.frame = (end + 15) &^ 15
}

// layoutFrameZcmp lays out locals/spills at the bottom of the frame and lets
// cm.push/pop own the top save area. Every reg_list includes ra and a
// contiguous range s0..sL-1; holes in savedColors are filled by saving the
// unused lower s registers too (harmless, though it costs stack slots).
func (g *rvGen) layoutFrameZcmp(objUses []int) {
	maxColor := -1
	for _, c := range g.savedColors {
		if c < 0 || c > 11 {
			return
		}
		if c > maxColor {
			maxColor = c
		}
	}
	extraSaves := 0
	if g.useCompBase {
		extraSaves++
		if maxColor < 0 {
			maxColor = 0
		}
	}
	if g.needAddrTmp {
		extraSaves++
		if maxColor < 1 {
			maxColor = 1
		}
	}
	L := 0
	if maxColor >= 0 {
		L = maxColor + 1
		if L == 11 { // {ra,s0-s10} is not encodable; include s11 as well
			L = 12
		}
	}
	if L > 12 {
		return
	}
	// cm.push can only save a prefix s0..s(L-1); avoid inflating the frame by
	// pushing many unused gap registers just to reach one high s register.
	if L-(len(g.savedColors)+extraSaves) > 2 {
		return
	}
	rlist := 4 + L
	if rlist > 15 {
		rlist = 15
	}
	nreg := 1 + L
	if rlist == 15 {
		nreg = 13
	}
	minAdj, maxAdj := 0, 0
	switch {
	case rlist <= 7:
		minAdj, maxAdj = 16, 64
	case rlist <= 11:
		minAdj, maxAdj = 32, 80
	case rlist <= 14:
		minAdj, maxAdj = 48, 96
	default:
		minAdj, maxAdj = 64, 112
	}

	tpOff, gpOff := -1, -1
	off := 0
	if g.needTPBase {
		tpOff = off
		off += 4
	}
	if g.needGPBase {
		gpOff = off
		off += 4
	}
	spillBase := off
	off += 4 * g.alloc.NumSpills
	objOff, end := g.placeFrameObjects(off, objUses)
	if g.leaf && end == 0 && maxColor < 0 {
		return // frameless leaf: plain ret is smaller than save/restore ra
	}
	req := end + nreg*4
	frame := (req + 15) &^ 15
	if frame < minAdj {
		frame = minAdj
	}
	adj := frame
	extra := 0
	if frame > maxAdj {
		adj = maxAdj
		extra = frame - maxAdj
	}

	g.useZcmp = true
	g.frame = frame
	g.zcmpAdj, g.zcmpExtra = adj, extra
	g.tpSaveOff, g.gpSaveOff = tpOff, gpOff
	g.spillBase = spillBase
	g.spillCount = g.alloc.NumSpills
	g.objOff = objOff
	g.raOff = frame - nreg*4
	g.colorOff = map[int]int{}
	for _, c := range g.savedColors {
		g.colorOff[c] = g.raOff + 4*(c+1)
	}
	switch L {
	case 0:
		g.zcmpRegList = "{ra}"
	case 1:
		g.zcmpRegList = "{ra, s0}"
	case 12:
		g.zcmpRegList = "{ra, s0-s11}"
	default:
		g.zcmpRegList = fmt.Sprintf("{ra, s0-s%d}", L-1)
	}
}

// placeFrameObjects assigns stack-object offsets starting at start. Hot,
// compact objects stay within the first 2 KiB so their addresses use a single
// sp-relative addi and can fuse with field loads/stores; large cold objects go
// behind them.
func (g *rvGen) placeFrameObjects(start int, objUses []int) ([]int, int) {
	objOff := make([]int, len(g.fn.Objects))
	type objCand struct {
		idx        int
		count, sz  int
		align, key int64
	}
	cands := make([]objCand, len(g.fn.Objects))
	for i, obj := range g.fn.Objects {
		al := obj.Align
		if al < 1 {
			al = 1
		}
		sz := obj.Size
		if sz < 1 {
			sz = 1
		}
		c := objCand{idx: i, count: objUses[i], sz: obj.Size, align: int64(al)}
		// Prefer frequently addressed compact objects; ties keep declaration order.
		c.key = int64(objUses[i]) * 1_000_000 / int64((sz+3)&^3)
		cands[i] = c
	}
	sort.SliceStable(cands, func(i, j int) bool {
		if cands[i].count == 0 && cands[j].count == 0 {
			return cands[i].sz < cands[j].sz
		}
		if cands[i].count == 0 {
			return false
		}
		if cands[j].count == 0 {
			return true
		}
		if cands[i].key != cands[j].key {
			return cands[i].key > cands[j].key
		}
		if cands[i].count != cands[j].count {
			return cands[i].count > cands[j].count
		}
		return cands[i].idx < cands[j].idx
	})
	off := start
	placedObj := make([]bool, len(g.fn.Objects))
	var deferred []int
	for _, c := range cands {
		if c.count > 0 {
			noff := (off + int(c.align) - 1) &^ (int(c.align) - 1)
			if noff+c.sz <= 2040 {
				objOff[c.idx] = noff
				off = noff + c.sz
				placedObj[c.idx] = true
				continue
			}
		}
		deferred = append(deferred, c.idx)
	}
	// One remaining hot object can start inside the 2 KiB window even if it
	// extends beyond it; place it at the end of the compact area and shift
	// later cold objects past its full size.
	closePos := -1
	closeCount := -1
	closeOff := 0
	for di, idx := range deferred {
		cnt := objUses[idx]
		if cnt <= 0 {
			continue
		}
		al := g.fn.Objects[idx].Align
		if al < 1 {
			al = 1
		}
		noff := (off + al - 1) &^ (al - 1)
		if noff > 2047 {
			continue
		}
		if cnt > closeCount {
			closePos = di
			closeCount = cnt
			closeOff = noff
		}
	}
	if closePos >= 0 {
		idx := deferred[closePos]
		objOff[idx] = closeOff
		placedObj[idx] = true
		off = closeOff + g.fn.Objects[idx].Size
		deferred = append(deferred[:closePos], deferred[closePos+1:]...)
	}
	for _, idx := range deferred {
		obj := g.fn.Objects[idx]
		al := obj.Align
		if al < 1 {
			al = 1
		}
		off = (off + al - 1) &^ (al - 1)
		objOff[idx] = off
		off += obj.Size
	}
	_ = placedObj
	return objOff, off
}

func (g *rvGen) emitRemat(dst string, rd rematDef) {
	switch rd.kind {
	case rematImm:
		g.li(dst, rd.imm)
	case rematTP:
		g.E("addi %s, tp, %d", dst, rd.off)
	case rematGP:
		g.E("addi %s, gp, %d", dst, rd.off)
	case rematSP:
		g.E("addi %s, sp, %d", dst, int64(rd.off)+int64(g.spBias))
	}
}

// buildRematTable picks spilled constants and addresses with at most one use
// whose defining instruction can be recomputed in a single addi/li at the use
// site, instead of storing to the stack frame and reloading.
func (g *rvGen) buildFusedGlobals() {
	g.fusedAddr = map[int]fusedAddrInfo{}
	if !g.m.FullC || g.symOff == nil {
		return
	}
	for _, blk := range g.fn.Blocks {
		for i := range blk.Instrs {
			in := &blk.Instrs[i]
			if in.Op != OpAddrGlobal || in.Dst < 0 {
				continue
			}
			if g.directGlobal(in.SymName) {
				continue
			}
			base := ""
			var baseOff int64
			if off, ok := g.symOff[in.SymName]; ok && fits12(int64(off)) {
				base, baseOff = "tp", int64(off)
			} else if off, ok := g.symOff2[in.SymName]; ok && fits12(int64(off)) {
				base, baseOff = "gp", int64(off)
			}
			if base == "" {
				continue
			}
			// A coalesced no-op move removed by pruneNoopMoves still carries
			// this address to its destination vreg; skipping the definition
			// would leave that shared register without the address.
			if g.rawUseCount[in.Dst] != g.useCount[in.Dst] {
				continue
			}
			allowed := true
			uses := 0
			compressedUses := 0
			for _, b2 := range g.fn.Blocks {
				for j := range b2.Instrs {
					in2 := &b2.Instrs[j]
					if (in2.Op == OpLoad || in2.Op == OpStore) &&
						in2.X.Kind == OpndReg && in2.X.Reg == in.Dst {
						if in2.Op == OpStore && in2.Y.Kind == OpndReg && in2.Y.Reg == in.Dst {
							allowed = false
							break
						}
						if !fits12(baseOff + int64(in2.Offset)) {
							allowed = false
							break
						}
						uses++
						if in2.Width == 4 && in2.Offset >= 0 && in2.Offset <= 124 && in2.Offset%4 == 0 {
							if c, ok := g.alloc.Color[in.Dst]; ok && g.colorNameCompressed(c) {
								valReg := -1
								if in2.Op == OpLoad {
									valReg = in2.Dst
								} else if in2.Y.Kind == OpndReg {
									valReg = in2.Y.Reg
								}
								if valReg >= 0 {
									if vc, ok := g.alloc.Color[valReg]; ok && g.colorNameCompressed(vc) {
										compressedUses++
									}
								}
							}
						}
						continue
					}
					usesReg := false
					in2.eachUseRO(func(op Operand) {
						if op.Kind == OpndReg && op.Reg == in.Dst {
							usesReg = true
						}
					})
					if usesReg {
						allowed = false
						break
					}
				}
				if !allowed {
					break
				}
			}
			if allowed && uses > 0 && compressedUses <= 2 {
				g.fusedAddr[in.Dst] = fusedAddrInfo{base: base, off: int32(baseOff)}
			}
		}
	}
}

func (g *rvGen) buildRematTable() {
	g.remat = map[int]rematDef{}
	if !g.m.FullC || g.alloc == nil {
		return
	}
	uses := map[int]int{}
	for _, blk := range g.fn.Blocks {
		for i := range blk.Instrs {
			blk.Instrs[i].eachUseRO(func(op Operand) {
				if op.Kind == OpndReg {
					uses[op.Reg]++
				}
			})
		}
	}
	defs := map[int]rematDef{}
	defCount := map[int]int{}
	for _, blk := range g.fn.Blocks {
		for i := range blk.Instrs {
			in := &blk.Instrs[i]
			if d, ok := in.writesVReg(); ok && d >= 0 {
				defCount[d]++
			}
			if in.Dst < 0 {
				continue
			}
			switch in.Op {
			case OpMov:
				if in.X.Kind == OpndImm && fits12(int64(in.X.Imm)) {
					defs[in.Dst] = rematDef{kind: rematImm, imm: in.X.Imm}
				}
			case OpAddrGlobal:
				if off, ok := g.symOff[in.SymName]; ok && !g.directTP && fits12(int64(off)) {
					defs[in.Dst] = rematDef{kind: rematTP, off: int32(off)}
				} else if off, ok := g.symOff2[in.SymName]; ok && !g.directGP && fits12(int64(off)) {
					defs[in.Dst] = rematDef{kind: rematGP, off: int32(off)}
				}
			case OpAddrLocal:
				if in.Var >= 0 && in.Var < len(g.objOff) && fits12(int64(g.objOff[in.Var])) {
					defs[in.Dst] = rematDef{kind: rematSP, off: int32(g.objOff[in.Var])}
				}
			}
		}
	}
	for v, rd := range defs {
		if _, fused := g.fusedAddr[v]; fused {
			continue
		}
		if g.rawUseCount[v] != uses[v] {
			continue
		}
		if _, spilled := g.alloc.SpillSlot[v]; spilled && uses[v] <= 4 && defCount[v] == 1 {
			g.remat[v] = rd
		}
	}
}

func (g *rvGen) colorNameCompressed(c int) bool {
	name := g.regName(c)
	if name == "s0" || name == "s1" {
		return true
	}
	return len(name) == 2 && name[0] == 'a' && name[1] >= '0' && name[1] <= '5'
}

func (g *rvGen) vregCompressed(v int) bool {
	if v < 0 {
		return false
	}
	c, ok := g.alloc.Color[v]
	return ok && g.colorNameCompressed(c)
}

func (g *rvGen) opCompressed(op Operand) bool {
	return op.Kind == OpndReg && g.vregCompressed(op.Reg)
}

// compBaseSlotFree reports whether s0 is available for a compressed data base
// in the current function's register palette.
func (g *rvGen) compBaseSlotFree() bool {
	if g.leaf && !g.leafMixed {
		return true // leaf palette is a0..a7,t6; s0 is not allocatable
	}
	return !g.alloc.UsedColor[0]
}

// decideCompressedFullCBase looks for a shifted tp/gp window whose word
// accesses can use s0 as a compressed base for c.lw/c.sw. Only accesses whose
// value operand is already in a compressed register count; the cost of
// copying the base into s0 and saving/restoring it is subtracted.
func (g *rvGen) decideCompressedFullCBase() {
	g.useCompBase = false
	g.compBaseSrc = "tp"
	g.compBaseShift = 0
	if !g.compBaseSlotFree() {
		return
	}
	savings := map[string]map[int32]int{}
	for _, blk := range g.fn.Blocks {
		for i := range blk.Instrs {
			in := &blk.Instrs[i]
			if in.Op != OpLoad && in.Op != OpStore || in.Width != 4 ||
				in.X.Kind != OpndReg {
				continue
			}
			fa, ok := g.fusedAddr[in.X.Reg]
			if !ok || (fa.base != "tp" && fa.base != "gp") {
				continue
			}
			compressed := false
			if in.Op == OpLoad {
				if c, ok := g.alloc.Color[in.Dst]; ok && g.colorNameCompressed(c) {
					compressed = true
				}
			} else if in.Y.Kind == OpndReg {
				if c, ok := g.alloc.Color[in.Y.Reg]; ok && g.colorNameCompressed(c) {
					compressed = true
				}
			}
			if !compressed {
				continue
			}
			off := fa.off + in.Offset
			if !fits12(int64(off)) || off%4 != 0 {
				continue
			}
			m := savings[fa.base]
			if m == nil {
				m = map[int32]int{}
				savings[fa.base] = m
			}
			m[off] += 2
		}
	}
	bestSave, bestSrc, bestShift := 0, "tp", int32(0)
	for _, src := range []string{"tp", "gp"} {
		m := savings[src]
		if len(m) == 0 {
			continue
		}
		cand := map[int32]bool{}
		for off := range m {
			for d := int32(0); d <= 124; d += 4 {
				sh := off - d
				if fits12(int64(sh)) {
					cand[sh] = true
				}
			}
		}
		for sh := range cand {
			save := 0
			for off, w := range m {
				adj := off - sh
				if adj >= 0 && adj <= 124 && adj%4 == 0 {
					save += w
				}
			}
			if save > bestSave || (save == bestSave && save > 0 &&
				(absInt32(sh) < absInt32(bestShift) ||
					(absInt32(sh) == absInt32(bestShift) && sh < bestShift))) {
				bestSave, bestSrc, bestShift = save, src, sh
			}
		}
	}
	// Setup is always a 32-bit addi/mv from tp/gp into s0 (4 bytes); reserve
	// another 8 bytes for saving/restoring s0 in the frame.
	if bestSave > 12 {
		g.useCompBase = true
		g.compBaseSrc = bestSrc
		g.compBaseShift = bestShift
	}
}

func absInt32(v int32) int32 {
	if v < 0 {
		return -v
	}
	return v
}

// decideCompressedBase estimates whether using the compressible registers
// s0/s1 (saved in the frame) as the global data base and variable-array
// address scratch saves more compressed bytes than the prologue/epilogue
// save/restore costs.
func (g *rvGen) decideCompressedBase() {
	if g.m.FullC {
		g.decideCompressedFullCBase()
		return
	}
	g.compBaseSrc = "tp"
	g.compBaseShift = 0
	clwRange := func(off int) bool { return off >= 0 && off <= 124 && off%4 == 0 }
	scalarSavings := 0 // needs s0 as compressed data base
	varSavings := 0    // needs s1 as compressed address scratch
	for _, blk := range g.fn.Blocks {
		for i := range blk.Instrs {
			in := &blk.Instrs[i]
			switch in.Op {
			case OpLoadGlobal:
				off := g.globalOff[in.Word]
				if g.vregCompressed(in.Dst) && clwRange(off) {
					scalarSavings += 2
				}
			case OpStoreGlobal:
				off := g.globalOff[in.Word]
				if g.opCompressed(in.X) && clwRange(off) {
					scalarSavings += 2
				}
			case OpArrayLoad, OpArrayStore:
				baseOff := g.globalOff[in.Word]
				var valCompressed bool
				if in.Op == OpArrayLoad {
					valCompressed = g.vregCompressed(in.Dst)
				} else {
					valCompressed = g.opCompressed(in.Y)
				}
				if in.X.Kind == OpndImm {
					total := baseOff + int(in.X.Imm)*4
					if valCompressed && clwRange(total) {
						scalarSavings += 2
					}
				} else if valCompressed && clwRange(baseOff) {
					// Variable-index access compresses only its lw/sw; the
					// preceding add is already compressed for any registers
					// by the assembler (C.ADD takes full 5-bit fields).
					varSavings += 2
				}
			}
		}
	}
	// Frame/save overhead in bytes when starting from a frameless leaf:
	//   s0 only: addi16sp + sw s0 + mv s0,tp + lw s0 + addi16sp = 10
	//   s1 only: addi16sp + sw s1 + lw s1 + addi16sp         = 8
	//   both:    frame setup/save/mv/restore                 = 14
	gainS0 := scalarSavings - 10
	gainS1 := varSavings - 8
	gainBoth := scalarSavings + varSavings - 14
	if g.leafMixed {
		// In the Zcmp leaf mixed palette s0/s1 may already hold live values
		// from the allocator; only use them as compressed bases when free.
		const unavailable = -1 << 30
		if g.alloc.UsedColor[0] {
			gainS0, gainBoth = unavailable, unavailable
		}
		if g.alloc.UsedColor[1] {
			gainS1, gainBoth = unavailable, unavailable
		}
	}
	best := 0
	switch {
	case gainBoth > best:
		best = gainBoth
		g.useCompBase = true
		g.needAddrTmp = true
	case gainS0 > best:
		best = gainS0
		g.useCompBase = true
		g.needAddrTmp = false
	case gainS1 > best:
		best = gainS1
		g.useCompBase = false
		g.needAddrTmp = true
	}
}

func (g *rvGen) baseReg() string {
	if g.useCompBase && g.compBaseSrc == "tp" && g.compBaseShift == 0 {
		return "s0"
	}
	return "tp"
}

// countGlobalBaseRefs counts global address materializations in a function to
// gate the extra reserve-s0 code-generation candidate.
func countGlobalBaseRefs(fn *Func) int {
	n := 0
	for _, blk := range fn.Blocks {
		for i := range blk.Instrs {
			in := &blk.Instrs[i]
			if in.Op == OpAddrGlobal || in.Op == OpLoadGlobal || in.Op == OpStoreGlobal ||
				in.Op == OpArrayLoad || in.Op == OpArrayStore {
				n++
			}
		}
	}
	return n
}

// compBaseFor rewrites a tp/gp-relative access through s0 when a compressed
// base copy was selected for that source base.
func (g *rvGen) compBaseFor(base string, off int32) (string, int32) {
	if g.useCompBase && g.compBaseSrc == base {
		adj := int64(off) - int64(g.compBaseShift)
		if fits12(adj) {
			return "s0", int32(adj)
		}
	}
	return base, off
}

func (g *rvGen) directGlobal(name string) bool {
	if g.directTP {
		if _, ok := g.symOff[name]; ok {
			return true
		}
	}
	if g.directGP {
		if _, ok := g.symOff2[name]; ok {
			return true
		}
	}
	return false
}

func (g *rvGen) addrTmp() string {
	if g.needAddrTmp {
		return "s1"
	}
	return "t4"
}

func (g *rvGen) genFunction(globalName map[int]string) error {
	fnl := g.fn.Name
	g.E("")
	if g.compressed {
		// With the C extension instruction alignment is 2 bytes.
		g.E(".p2align 1")
	} else {
		g.E(".p2align 2")
	}
	if g.tinyosPIE {
		g.E(".section .text.%s,\"ax\",@progbits", fnl)
	}
	if fnl == "main" || g.fn.Export {
		g.E(".globl %s", fnl)
	}
	g.E(".type %s, @function", fnl)
	g.L(fnl)
	// Prologue (possibly outlined into a shared helper after emission).
	g.E("# __RV_PRO_BEGIN")
	if g.useZcmp {
		g.E("cm.push %s, -%d", g.zcmpRegList, g.zcmpAdj)
		if g.zcmpExtra > 0 {
			g.emitSpAdjust(-g.zcmpExtra)
		}
	} else {
		if g.frame > 0 {
			g.emitSpAdjust(-g.frame)
		}
		if g.hasCalls {
			g.E("sw ra, %d(sp)", g.raOff)
		}
		for _, c := range g.savedColors {
			g.E("sw %s, %d(sp)", g.regName(c), g.colorOff[c])
		}
		if g.useCompBase {
			g.E("sw s0, %d(sp)", g.compS0Off)
		}
		if g.needAddrTmp {
			g.E("sw s1, %d(sp)", g.compS1Off)
		}
	}
	if g.needTPBase {
		g.E("sw tp, %d(sp)", g.tpSaveOff)
	}
	if g.needGPBase {
		g.E("sw gp, %d(sp)", g.gpSaveOff)
	}
	if g.needTPBase {
		hi := fmt.Sprintf(".L%s_tpbase", g.labelBase)
		g.L(hi)
		g.E("auipc tp, %%pcrel_hi(.Lrv_globals)")
		g.E("addi tp, tp, %%pcrel_lo(%s)", hi)
	}
	if g.needGPBase {
		hi := fmt.Sprintf(".L%s_gpbase", g.labelBase)
		g.L(hi)
		g.E("auipc gp, %%pcrel_hi(.Lrv_globals2+2048)")
		g.E("addi gp, gp, %%pcrel_lo(%s)", hi)
	}
	if g.useCompBase {
		src := g.compBaseSrc
		if src == "" {
			src = "tp"
		}
		if g.compBaseShift == 0 {
			g.E("mv s0, %s", src)
		} else {
			g.E("addi s0, %s, %d", src, g.compBaseShift)
		}
	}
	if g.fn.VaSaveVar >= 0 && g.fn.VaSaveVar < len(g.objOff) {
		off := g.objOff[g.fn.VaSaveVar]
		for i := 0; i < 8; i++ {
			offi := off + 4*i
			if fits12(int64(offi)) {
				g.E("sw a%d, %d(sp)", i, offi)
			} else {
				g.E("li t0, %d", offi)
				g.E("add t0, sp, t0")
				g.E("sw a%d, 0(t0)", i)
			}
		}
	}
	g.E("# __RV_PRO_END")
	// Copy incoming arguments (a0..a7) to their allocated locations.
	// Stores are emitted first (the stack cannot clobber an argument source);
	// register copies are resolved as a parallel copy because a leaf function
	// may allocate parameter destinations over other incoming argument regs.
	g.emitParamCopies()
	// Body blocks in fallthrough-friendly layout order. Several greedy layout
	// heuristics win on different CFG shapes (diamond joins, loop exits, switch
	// arms), so generate each candidate into a scratch buffer and keep the one
	// with the shortest assembly. Each layout is also tried with a return block
	// moved last so it can fall through into the shared epilogue.
	prefix := g.sb.String()
	modes := []int{0, 1, 2, 3, 6, 7, 8, 9, 10, 11, 12}
	if len(g.fn.Blocks) <= 2 {
		modes = []int{1}
	}
	weights := loopBlockWeights(g.fn)
	dynCost := func(layout []*Block) int {
		cost := 0
		last := len(layout) - 1
		for i, blk := range layout {
			nextBlk := -1
			if i < last {
				nextBlk = layout[i+1].ID
			}
			w := 1
			if blk.ID >= 0 && blk.ID < len(weights) {
				w = weights[blk.ID]
			}
			t := blockTerm(g.fn, blk.ID)
			if t == nil {
				continue
			}
			switch t.Op {
			case OpJmp:
				if t.Then != nextBlk {
					cost += w
				}
			case OpBrCond:
				if t.Then == t.Else {
					if t.Then != nextBlk {
						cost += w
					}
				} else if t.Then == nextBlk || t.Else == nextBlk {
					// Branch itself executes whenever this block executes.
					cost += w
				} else {
					// Both targets need explicit control transfer: the
					// conditional branch plus a fallback jump to the false
					// target. That jump only runs on the false edge; weight
					// it by the false target's loop frequency so jumping to a
					// cold loop exit is cheaper than jumping back to a hot
					// loop body.
					cost += w
					ew := 1
					if t.Else >= 0 && t.Else < len(weights) {
						ew = weights[t.Else]
					}
					if ew > w {
						ew = w
					}
					cost += ew
				}
			case OpRet:
				if i != last && !(g.leaf && g.frame == 0) {
					cost += w
				}
			}
		}
		return cost
	}
	hasBest := false
	bestByteCost := 0
	bestSpeedCost := 0
	bestDynCost := 0
	var bestLayout []*Block
	var bestBody, bestTables string
	var bestErr error
	var bestLabelSeq, bestSwSeq int
	var firstErr error
	consider := func(layout []*Block) bool {
		if layout == nil {
			return false
		}
		trial := *g
		trial.sb = strings.Builder{}
		trial.tables = strings.Builder{}
		trial.labelSeq = 0
		trial.swSeq = 0
		trial.err = nil
		if err := trial.emitBodyLayout(layout, globalName); err != nil {
			if firstErr == nil {
				firstErr = err
			}
			return false
		}
		if trial.err != nil {
			if firstErr == nil {
				firstErr = trial.err
			}
			return false
		}
		bodyText := trial.sb.String()
		byteCost := estimateBodyBytes(bodyText)
		if g.speed {
			byteCost = estimateBodyBytesLegacy(bodyText)
		}
		dyn := dynCost(layout)
		// -O2 trades a little code size for fewer dynamically executed
		// jumps/branches; size mode keeps code bytes as the primary metric
		// and uses the dynamic score only to break exact-size ties.
		speedCost := byteCost + dyn*30 // byteUnits: 3 bytes per weighted branch
		better := false
		if !hasBest {
			better = true
		} else if g.speed {
			better = speedCost < bestSpeedCost ||
				(speedCost == bestSpeedCost && byteCost < bestByteCost)
		} else {
			better = byteCost < bestByteCost ||
				(byteCost == bestByteCost && dyn < bestDynCost)
		}
		if better {
			hasBest = true
			bestByteCost = byteCost
			bestSpeedCost = speedCost
			bestDynCost = dyn
			bestLayout = layout
			bestBody = trial.sb.String()
			bestTables = trial.tables.String()
			bestLabelSeq = trial.labelSeq
			bestSwSeq = trial.swSeq
			bestErr = trial.err
		}
		return better
	}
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
			consider(layout)
		}
	}
	// Try a loop-rotated version of the winning layout: the header moves
	// after the latch so the loop backedge becomes fallthrough and the test
	// branches backward to the body.
	if hasBest && len(g.fn.Blocks) > 2 {
		for _, moveExit := range []bool{true, false} {
			rot := rotateLoopLayoutMode(g.fn, bestLayout, moveExit)
			if rot == nil {
				continue
			}
			consider(rot)
			if variant := returnBlockLastLayout(g.fn, rot, false); variant != nil {
				consider(variant)
			}
			if variant := returnBlockLastLayout(g.fn, rot, true); variant != nil {
				consider(variant)
			}
		}
		// All-loop rotation can disturb an unrelated outer layout; when it is
		// rejected, try rotating individual loops greedily, hottest first.
		// Each accepted rotation becomes the new best layout and the search
		// resumes, so several nested/adjacent loops can still be rotated.
		for pass := 0; pass < 4; pass++ {
			loops := findLICMLoops(g.fn)
			if len(loops) == 0 {
				break
			}
			sort.SliceStable(loops, func(i, j int) bool {
				wi, wj := 0, 0
				if loops[i].header >= 0 && loops[i].header < len(weights) {
					wi = weights[loops[i].header]
				}
				if loops[j].header >= 0 && loops[j].header < len(weights) {
					wj = weights[loops[j].header]
				}
				if wi != wj {
					return wi > wj
				}
				return len(loops[i].body) < len(loops[j].body)
			})
			improved := false
			trials := 0
			for _, li := range loops {
				if trials >= 6 {
					break
				}
				for _, moveExit := range []bool{true, false} {
					rot := rotateOneLoop(g.fn, bestLayout, li, moveExit)
					if rot == nil {
						continue
					}
					trials++
					if consider(rot) {
						improved = true
						break
					}
				}
				if improved {
					break
				}
			}
			if !improved {
				break
			}
		}
	}
	if !hasBest {
		if firstErr != nil {
			return firstErr
		}
		return fmt.Errorf("no block layout emitted")
	}
	g.sb.Reset()
	g.sb.WriteString(prefix)
	g.sb.WriteString(bestBody)
	g.tables.Reset()
	g.tables.WriteString(bestTables)
	g.labelSeq = bestLabelSeq
	g.swSeq = bestSwSeq
	g.err = bestErr
	// Shared epilogue, only when some block actually returns normally. A
	// function whose only exits are tail calls restores its frame inline
	// before jumping and needs no trailing ret.
	hasRet := false
	for _, blk := range g.fn.Blocks {
		for i := range blk.Instrs {
			if blk.Instrs[i].Op == OpRet {
				hasRet = true
				break
			}
		}
		if hasRet {
			break
		}
	}
	if hasRet && !(g.leaf && g.frame == 0) {
		g.L(g.epilogue)
		g.E("# __RV_EPI_BEGIN")
		if g.useZcmp {
			g.emitFrameRestore(true)
		} else {
			g.emitFrameRestore(false)
			g.E("ret")
		}
		g.E("# __RV_EPI_END")
	}
	g.E(".size %s, .-%s", fnl, fnl)
	if g.tables.Len() > 0 {
		g.sb.WriteString(g.tables.String())
	}
	return g.err
}

func (g *rvGen) emitSpAdjust(delta int) {
	if fits12(int64(delta)) {
		g.E("addi sp, sp, %d", delta)
		return
	}
	g.E("li t0, %d", delta)
	g.E("add sp, sp, t0")
}

func (g *rvGen) emitFrameRestore(returning bool) {
	if g.frame == 0 {
		return
	}
	if g.useZcmp {
		// tp/gp are not part of the Zcmp register list; restore them from the
		// local area before cm.pop/cm.popret releases the frame.
		if g.needTPBase {
			g.E("lw tp, %d(sp)", g.tpSaveOff)
		}
		if g.needGPBase {
			g.E("lw gp, %d(sp)", g.gpSaveOff)
		}
		if g.zcmpExtra > 0 {
			g.emitSpAdjust(g.zcmpExtra)
		}
		if returning {
			g.E("cm.popret %s, %d", g.zcmpRegList, g.zcmpAdj)
		} else {
			g.E("cm.pop %s, %d", g.zcmpRegList, g.zcmpAdj)
		}
		return
	}
	for _, c := range g.savedColors {
		g.E("lw %s, %d(sp)", g.regName(c), g.colorOff[c])
	}
	if g.needAddrTmp {
		g.E("lw s1, %d(sp)", g.compS1Off)
	}
	if g.useCompBase {
		g.E("lw s0, %d(sp)", g.compS0Off)
	}
	if g.needTPBase {
		g.E("lw tp, %d(sp)", g.tpSaveOff)
	}
	if g.needGPBase {
		g.E("lw gp, %d(sp)", g.gpSaveOff)
	}
	if g.hasCalls {
		g.E("lw ra, %d(sp)", g.raOff)
	}
	g.emitSpAdjust(g.frame)
}

// emitParamCopies moves incoming a0..a7 parameters into their allocated
// registers/slots using a parallel-copy schedule (cycle broken by t0, which
// is reserved from allocation in leaf mode and unused here otherwise).
func (g *rvGen) emitParamCopies() {
	type copyPair struct{ dst, src string }
	var pending []copyPair
	for i, p := range g.fn.Params {
		src := fmt.Sprintf("a%d", i)
		if c, ok := g.alloc.Color[p]; ok {
			dst := g.regName(c)
			if dst != src {
				pending = append(pending, copyPair{dst: dst, src: src})
			}
		} else if slot, ok := g.alloc.SpillSlot[p]; ok {
			g.E("sw %s, %d(sp)", src, g.spillOff(slot))
		}
	}
	const tmp = "t0"
	for len(pending) > 0 {
		progress := false
		for i := 0; i < len(pending); i++ {
			c := pending[i]
			needed := false
			for j := range pending {
				if j != i && pending[j].src == c.dst {
					needed = true
					break
				}
			}
			if !needed {
				g.E("mv %s, %s", c.dst, c.src)
				pending = append(pending[:i], pending[i+1:]...)
				progress = true
				break
			}
		}
		if progress {
			continue
		}
		// cycle: save the old destination value of the first pending copy
		c := pending[0]
		g.E("mv %s, %s", tmp, c.dst)
		for j := range pending {
			if pending[j].src == c.dst {
				pending[j].src = tmp
			}
		}
	}
}

// estimateBodyBytes approximates the assembled RV32C size of a generated
// function body. It is used only to choose between block layouts, where the
// differences are jump/branch count and whether short branches stay within
// compressed RVC ranges. Ordinary instructions use an average 3-byte weight
// in legacy mode (layout-invariant lines cancel out), while jumps/conditional
// branches get their compressed or expanded size from the estimated label
// offsets. Precise mode also models RVC/Zcb instruction widths so candidate
// selection can see compressed loads/stores and register choices.
func estimateBodyBytes(body string) int { return estimateBodyBytesMode(body, true) }

func estimateBodyBytesLegacy(body string) int { return estimateBodyBytesMode(body, false) }

func estimateBodyBytesMode(body string, precise bool) int {
	lines := strings.Split(body, "\n")
	labels := map[string]int{}
	compReg := func(r string) bool {
		switch r {
		case "s0", "s1", "a0", "a1", "a2", "a3", "a4", "a5":
			return true
		}
		return false
	}
	const byteUnits = 10
	const normalUnits = 30 // ~3 bytes average per ordinary instruction
	lineSize := func(s string, pos int) int {
		f := strings.Fields(s)
		if len(f) == 0 {
			return 0
		}
		op := f[0]
		if op == "j" && len(f) >= 2 {
			if l, ok := labels[f[1]]; ok {
				off := l - pos
				if off >= -2048*byteUnits && off <= 2046*byteUnits {
					return 2 * byteUnits
				}
				return 4 * byteUnits
			}
			return 2 * byteUnits
		}
		if precise {
			trimReg := func(s string) string { return strings.TrimSuffix(s, ",") }
			memOp := func() (val, base string, off int, ok bool) {
				if len(f) < 3 {
					return "", "", 0, false
				}
				val = trimReg(f[1])
				m := f[2]
				i := strings.IndexByte(m, '(')
				if i <= 0 || !strings.HasSuffix(m, ")") {
					return "", "", 0, false
				}
				off, err := strconv.Atoi(m[:i])
				if err != nil {
					return "", "", 0, false
				}
				return val, m[i+1 : len(m)-1], off, true
			}
			switch op {
			case "lw":
				val, base, off, ok := memOp()
				if ok {
					if (base == "sp" && compReg(val) && off >= 0 && off <= 252 && off%4 == 0) ||
						(compReg(val) && compReg(base) && off >= 0 && off <= 124 && off%4 == 0) {
						return 2 * byteUnits
					}
				}
				return 4 * byteUnits
			case "sw":
				val, base, off, ok := memOp()
				if ok {
					if (base == "sp" && compReg(val) && off >= 0 && off <= 252 && off%4 == 0) ||
						(compReg(val) && compReg(base) && off >= 0 && off <= 124 && off%4 == 0) {
						return 2 * byteUnits
					}
				}
				return 4 * byteUnits
			case "lbu", "sb":
				val, base, off, ok := memOp()
				if ok && compReg(val) && compReg(base) && off >= 0 && off <= 3 {
					return 2 * byteUnits
				}
				return 4 * byteUnits
			case "mv":
				if len(f) >= 3 && trimReg(f[1]) != "zero" {
					return 2 * byteUnits
				}
				return 4 * byteUnits
			case "li":
				if len(f) >= 3 && trimReg(f[1]) != "zero" {
					if imm, err := strconv.Atoi(f[2]); err == nil && imm >= -32 && imm <= 31 {
						return 2 * byteUnits
					}
				}
				return 4 * byteUnits
			case "addi":
				if len(f) >= 4 {
					rd, rs := trimReg(f[1]), trimReg(f[2])
					if imm, err := strconv.Atoi(f[3]); err == nil {
						if rd == rs && rd != "zero" && rd != "sp" && imm != 0 && imm >= -32 && imm <= 31 {
							return 2 * byteUnits
						}
						if rs == "zero" && rd != "zero" && imm >= -32 && imm <= 31 {
							return 2 * byteUnits
						}
						if rd == "sp" && rs == "sp" && imm != 0 && imm%16 == 0 && imm >= -512 && imm <= 496 {
							return 2 * byteUnits
						}
						if rs == "sp" && compReg(rd) && imm >= 4 && imm <= 1020 && imm%4 == 0 {
							return 2 * byteUnits
						}
						if imm == 0 && rd != "zero" && rs != "zero" {
							return 2 * byteUnits
						}
					}
				}
				return 4 * byteUnits
			case "add", "and", "or", "xor", "sub":
				if len(f) >= 4 && compReg(trimReg(f[1])) && compReg(trimReg(f[2])) && compReg(trimReg(f[3])) {
					return 2 * byteUnits
				}
				return 4 * byteUnits
			case "slli":
				if len(f) >= 4 {
					rd, rs := trimReg(f[1]), trimReg(f[2])
					if imm, err := strconv.Atoi(f[3]); err == nil && rd == rs && rd != "zero" && imm > 0 && imm <= 31 {
						return 2 * byteUnits
					}
				}
				return 4 * byteUnits
			case "srli", "srai":
				if len(f) >= 4 {
					rd, rs := trimReg(f[1]), trimReg(f[2])
					if imm, err := strconv.Atoi(f[3]); err == nil && rd == rs && compReg(rd) && imm > 0 && imm <= 31 {
						return 2 * byteUnits
					}
				}
				return 4 * byteUnits
			case "andi":
				if len(f) >= 4 {
					rd, rs := trimReg(f[1]), trimReg(f[2])
					if imm, err := strconv.Atoi(f[3]); err == nil && rd == rs && compReg(rd) && imm >= -32 && imm <= 31 {
						return 2 * byteUnits
					}
				}
				return 4 * byteUnits
			}
		}
		switch op {
		case "beq", "bne":
			if len(f) >= 4 {
				r1 := strings.TrimSuffix(f[1], ",")
				r2 := strings.TrimSuffix(f[2], ",")
				if (r1 == "zero" && compReg(r2)) || (r2 == "zero" && compReg(r1)) {
					if l, ok := labels[f[3]]; ok {
						off := l - pos
						if off >= -256*byteUnits && off <= 254*byteUnits {
							return 2 * byteUnits
						}
					}
				}
			}
			return 4 * byteUnits
		case "blt", "bge", "bltu", "bgeu":
			return 4 * byteUnits
		case "beqz", "bnez", "bltz", "bgez", "blez", "bgtz":
			if len(f) >= 3 {
				r1 := strings.TrimSuffix(f[1], ",")
				if compReg(r1) {
					if l, ok := labels[f[2]]; ok {
						off := l - pos
						if off >= -256*byteUnits && off <= 254*byteUnits {
							return 2 * byteUnits
						}
					}
				}
			}
			return 4 * byteUnits
		case "ret", "jr", "nop":
			return 2 * byteUnits
		}
		return normalUnits
	}
	for pass := 0; pass < 3; pass++ {
		newLabels := map[string]int{}
		pos := 0
		for _, line := range lines {
			s := strings.TrimSpace(line)
			if s == "" {
				continue
			}
			if !strings.HasPrefix(line, "\t") && strings.HasSuffix(s, ":") {
				newLabels[strings.TrimSuffix(s, ":")] = pos
				continue
			}
			if !strings.HasPrefix(line, "\t") {
				continue
			}
			pos += lineSize(s, pos)
		}
		labels = newLabels
	}
	// One final pass with converged label offsets gives the total estimate.
	pos := 0
	for _, line := range lines {
		s := strings.TrimSpace(line)
		if s == "" || (!strings.HasPrefix(line, "\t") && strings.HasSuffix(s, ":")) {
			continue
		}
		if !strings.HasPrefix(line, "\t") {
			continue
		}
		pos += lineSize(s, pos)
	}
	return pos
}

// returnBlockLastLayout returns a copy of layout with one OpRet block moved to
// the end, letting it fall through into the shared epilogue and save its jump.
func returnBlockLastLayout(fn *Func, layout []*Block, fromEnd bool) []*Block {
	if len(layout) < 2 {
		return nil
	}
	last := layout[len(layout)-1]
	if len(last.Instrs) > 0 && last.Instrs[len(last.Instrs)-1].Op == OpRet {
		return nil
	}
	moveIdx := -1
	if fromEnd {
		for i := len(layout) - 2; i >= 0; i-- {
			blk := layout[i]
			if len(blk.Instrs) > 0 && blk.Instrs[len(blk.Instrs)-1].Op == OpRet {
				moveIdx = i
				break
			}
		}
	} else {
		for i, blk := range layout {
			if i == len(layout)-1 || len(blk.Instrs) == 0 {
				continue
			}
			if blk.Instrs[len(blk.Instrs)-1].Op == OpRet {
				moveIdx = i
				break
			}
		}
	}
	if moveIdx < 0 {
		return nil
	}
	out := make([]*Block, 0, len(layout))
	out = append(out, layout[:moveIdx]...)
	out = append(out, layout[moveIdx+1:]...)
	out = append(out, layout[moveIdx])
	return out
}

// rotateLoopLayout moves a loop header with a conditional exit immediately
// after one of its Jmp-backedges. The latch then falls through into the
// header test while the header's branch back to the loop body handles the
// repeat edge and its exit falls through to whatever follows. This replaces
// the per-iteration unconditional latch jump with an entry jump from the
// preheader, saving one branch per iteration without duplicating the test.
func rotateLoopLayout(fn *Func, layout []*Block) []*Block {
	return rotateLoopLayoutMode(fn, layout, true)
}

func rotateOneLoop(fn *Func, layout []*Block, li licmLoop, moveExit bool) []*Block {
	hb := fn.Blocks[li.header]
	t := blockTerm(fn, li.header)
	if hb == nil || t == nil || t.Op != OpBrCond {
		return nil
	}
	// Choose the backedge block ending in a direct jump to the header that
	// sits latest in the current layout.
	latchPos := -1
	var latch *Block
	headerPos := -1
	for pos, blk := range layout {
		if blk == hb {
			headerPos = pos
			continue
		}
		if !li.body[blk.ID] {
			continue
		}
		lt := blockTerm(fn, blk.ID)
		if lt != nil && lt.Op == OpJmp && lt.Then == li.header && pos > latchPos {
			latchPos = pos
			latch = blk
		}
	}
	if latch == nil {
		return nil
	}
	// Already in rotated form: header immediately follows the latch.
	if headerPos == latchPos+1 {
		return nil
	}
	var exitBlk *Block
	if moveExit {
		if !li.body[t.Then] && t.Then >= 0 && t.Then < len(fn.Blocks) {
			exitBlk = fn.Blocks[t.Then]
		} else if !li.body[t.Else] && t.Else >= 0 && t.Else < len(fn.Blocks) {
			exitBlk = fn.Blocks[t.Else]
		}
		if exitBlk == hb || exitBlk == latch {
			exitBlk = nil
		}
	}
	// Remove the header (and, when requested, the loop exit block), then
	// reinsert header then exit immediately after the latch. Placing the
	// exit right after the header lets the header's exit test fall through
	// to it while the repeat branch targets the body backward.
	skip := map[*Block]bool{hb: true}
	if exitBlk != nil {
		skip[exitBlk] = true
	}
	noHeader := make([]*Block, 0, len(layout))
	for _, blk := range layout {
		if !skip[blk] {
			noHeader = append(noHeader, blk)
		}
	}
	newPos := -1
	for pos, blk := range noHeader {
		if blk == latch {
			newPos = pos
			break
		}
	}
	if newPos < 0 {
		return nil
	}
	next := make([]*Block, 0, len(layout))
	next = append(next, noHeader[:newPos+1]...)
	next = append(next, hb)
	if exitBlk != nil {
		next = append(next, exitBlk)
	}
	next = append(next, noHeader[newPos+1:]...)
	return next
}

func rotateLoopLayoutMode(fn *Func, layout []*Block, moveExit bool) []*Block {
	loops := findLICMLoops(fn)
	if len(loops) == 0 {
		return nil
	}
	out := append([]*Block(nil), layout...)
	changed := false
	for _, li := range loops {
		if next := rotateOneLoop(fn, out, li, moveExit); next != nil {
			out = next
			changed = true
		}
	}
	if !changed {
		return nil
	}
	return out
}

func (g *rvGen) emitBodyLayout(layout []*Block, globalName map[int]string) error {
	for bi, blk := range layout {
		g.L(g.blockLabel(blk.ID))
		nextBlk := -1
		if bi+1 < len(layout) {
			nextBlk = layout[bi+1].ID
		}
		if err := g.genBlock(blk, nextBlk, bi == len(layout)-1, globalName); err != nil {
			return err
		}
	}
	return nil
}

func (g *rvGen) genBlock(blk *Block, nextBlk int, lastBlock bool, globalName map[int]string) error {
	instrs := blk.Instrs
	for i := 0; i < len(instrs); i++ {
		in := &instrs[i]
		// Fuse (1 << k) |/^/&~ with Zbs register bit operations.
		if g.zbs && in.Op == OpShl && in.Dst >= 0 && in.X.Kind == OpndImm && in.X.Imm == 1 &&
			g.rawUseCount[in.Dst] == 1 && i+1 < len(instrs) {
			nxt := &instrs[i+1]
			if (nxt.Op == OpOr || nxt.Op == OpXor) && nxt.Dst >= 0 {
				if other, ok := otherRegOperand(nxt, in.Dst); ok {
					op := "bset"
					if nxt.Op == OpXor {
						op = "binv"
					}
					g.emitZbsRegBit(op, nxt, other, in.Y)
					i++
					continue
				}
			}
			if i+2 < len(instrs) && nxt.Op == OpXor && nxt.Dst >= 0 &&
				nxt.X.Kind == OpndReg && nxt.X.Reg == in.Dst &&
				nxt.Y.Kind == OpndImm && nxt.Y.Imm == -1 && g.rawUseCount[nxt.Dst] == 1 {
				nxt2 := &instrs[i+2]
				if nxt2.Op == OpAnd && nxt2.Dst >= 0 {
					if other, ok := otherRegOperand(nxt2, nxt.Dst); ok {
						g.emitZbsRegBit("bclr", nxt2, other, in.Y)
						i += 2
						continue
					}
				}
			}
		}
		// Fuse ~y consumed by &, | or ^ into Zbb andn/orn/xnor.
		if g.zbb && in.Op == OpXor && in.Dst >= 0 && in.Y.Kind == OpndImm && in.Y.Imm == -1 &&
			in.X.Kind == OpndReg && g.rawUseCount[in.Dst] == 1 && i+1 < len(instrs) {
			nxt := &instrs[i+1]
			if (nxt.Op == OpAnd || nxt.Op == OpOr || nxt.Op == OpXor) && nxt.Dst >= 0 {
				if other, ok := otherRegOperand(nxt, in.Dst); ok {
					op := "andn"
					if nxt.Op == OpOr {
						op = "orn"
					} else if nxt.Op == OpXor {
						op = "xnor"
					}
					g.emitZbsRegBit(op, nxt, other, in.X)
					i++
					continue
				}
			}
		}
		// Fuse (x << 16/24) followed by >> 16/24 into Zbb zext.h/sext.h/sext.b.
		if g.zbb && in.Op == OpShl && in.Dst >= 0 && in.Y.Kind == OpndImm &&
			(in.Y.Imm == 16 || in.Y.Imm == 24) && g.rawUseCount[in.Dst] == 1 && i+1 < len(instrs) {
			nxt := &instrs[i+1]
			if (nxt.Op == OpAshr || nxt.Op == OpShr) && nxt.Dst >= 0 &&
				nxt.X.Kind == OpndReg && nxt.X.Reg == in.Dst &&
				nxt.Y.Kind == OpndImm && nxt.Y.Imm == in.Y.Imm {
				op := ""
				if nxt.Op == OpAshr {
					if in.Y.Imm == 24 {
						op = "sext.b"
					} else {
						op = "sext.h"
					}
				} else if in.Y.Imm == 16 {
					op = "zext.h"
				}
				if op != "" {
					g.emitZbbExtend(nxt, op, in.X)
					i++
					continue
				}
			}
		}
		// Fuse (x >> k) & 1 into Zbs bexti/bext.
		if g.zbs && (in.Op == OpShr || in.Op == OpAshr) && in.Dst >= 0 &&
			g.rawUseCount[in.Dst] == 1 && i+1 < len(instrs) {
			nxt := &instrs[i+1]
			if nxt.Op == OpAnd && nxt.Dst >= 0 && nxt.X.Kind == OpndReg && nxt.X.Reg == in.Dst &&
				nxt.Y.Kind == OpndImm && nxt.Y.Imm == 1 {
				g.emitZbsBext(nxt, in.X, in.Y)
				i++
				continue
			}
		}
		// Fuse a single-use scaled index (index << 1/2/3) with the address add
		// that consumes it: shNadd replaces slli+add when Zba is available.
		if g.zba && in.Op == OpShl && in.Dst >= 0 && in.Y.Kind == OpndImm &&
			in.Y.Imm >= 1 && in.Y.Imm <= 3 && g.rawUseCount[in.Dst] == 1 && i+1 < len(instrs) {
			nxt := &instrs[i+1]
			if nxt.Op == OpAdd {
				var base Operand
				ok := false
				if nxt.X.Kind == OpndReg && nxt.X.Reg == in.Dst && nxt.Y.Kind == OpndReg {
					base, ok = nxt.Y, true
				} else if nxt.Y.Kind == OpndReg && nxt.Y.Reg == in.Dst && nxt.X.Kind == OpndReg {
					base, ok = nxt.X, true
				}
				if ok {
					g.emitZbaShiftAdd(nxt, int(in.Y.Imm), in.X, base)
					i++
					continue
				}
			}
		}
		// Fuse a single-use stack-object address with the load/store that
		// consumes it: lw/sw off(sp) replaces addi+memory op.
		if in.Op == OpAddrLocal && i+1 < len(instrs) && g.rawUseCount[in.Dst] == 1 {
			nxt := &instrs[i+1]
			if (nxt.Op == OpLoad || nxt.Op == OpStore) &&
				nxt.X.Kind == OpndReg && nxt.X.Reg == in.Dst &&
				in.Var >= 0 && in.Var < len(g.objOff) {
				total := int64(g.objOff[in.Var]) + int64(nxt.Offset)
				if fits12(total) {
					g.emitMemAtBase(nxt, "sp", int32(total))
					i++
					continue
				}
			}
		}
		// Fuse a single-use tp-relative global address with the load/store
		// that consumes it: lw/sw off(tp) replaces addr + memory op.
		if in.Op == OpAddrGlobal && i+1 < len(instrs) && g.symOff != nil {
			nxt := &instrs[i+1]
			if (nxt.Op == OpLoad || nxt.Op == OpStore) &&
				nxt.X.Kind == OpndReg && nxt.X.Reg == in.Dst &&
				g.rawUseCount[in.Dst] == 1 {
				if g.directGlobal(in.SymName) {
					g.emitMemAbsFused(nxt, in.SymName)
					i++
					continue
				}
				if base, ok := g.symOff[in.SymName]; ok {
					total := int64(base) + int64(nxt.Offset)
					if fits12(total) {
						mbase, moff := g.compBaseFor("tp", int32(total))
						g.emitMemAtBase(nxt, mbase, moff)
						i++
						continue
					}
					g.emitMemAbsFused(nxt, in.SymName)
					i++
					continue
				}
				if base, ok := g.symOff2[in.SymName]; ok {
					total := int64(base) + int64(nxt.Offset)
					if fits12(total) {
						mbase, moff := g.compBaseFor("gp", int32(total))
						g.emitMemAtBase(nxt, mbase, moff)
						i++
						continue
					}
				}
			}
		}
		// Fuse a single-use Cmp immediately followed by BrCond.
		if in.Op == OpCmp && i+1 < len(instrs) {
			nxt := &instrs[i+1]
			if nxt.Op == OpBrCond && nxt.X.Kind == OpndReg && nxt.X.Reg == in.Dst && g.rawUseCount[in.Dst] == 1 {
				g.emitFusedCmpBranch(in.Cond, in.Unsigned, in.X, in.Y, nxt.Then, nxt.Else, nextBlk)
				i++
				continue
			}
		}
		lastInstr := lastBlock && i == len(instrs)-1
		g.genInstr(in, nextBlk, lastInstr, globalName)
	}
	return g.err
}

func (g *rvGen) genInstr(in *Instr, nextBlk int, lastInstr bool, globalName map[int]string) {
	if _, ok := g.fusedAddr[in.Dst]; ok && in.Op == OpAddrGlobal {
		return
	}
	if rd, ok := g.remat[in.Dst]; ok {
		switch {
		case rd.kind == rematImm && in.Op == OpMov && in.X.Kind == OpndImm:
			return
		case (rd.kind == rematTP || rd.kind == rematGP) && in.Op == OpAddrGlobal:
			return
		case rd.kind == rematSP && in.Op == OpAddrLocal:
			return
		}
	}
	switch in.Op {
	case OpMov:
		g.emitMov(in)
	case OpAdd, OpSub, OpMul, OpMulHigh, OpDiv, OpMod, OpAnd, OpOr, OpXor, OpShl, OpShr, OpAshr, OpMin, OpMax, OpRol, OpRor:
		g.emitBin(in)
	case OpClz, OpCtz, OpCpop, OpRev8, OpOrcB:
		g.emitUnaryZbb(in)
	case OpCmp:
		dreg, spilled := g.destTarget(in.Dst)
		g.emitCmpValue(dreg, in.Cond, in.Unsigned, in.X, in.Y)
		g.finishDest(in.Dst, spilled)
	case OpLoadGlobal:
		name := globalName[in.Word]
		if name == "" {
			g.errf("unknown global word %d", in.Word)
			return
		}
		dreg, spilled := g.destTarget(in.Dst)
		off := int64(g.globalOff[in.Word])
		base := g.baseReg()
		if fits12(off) {
			g.E("lw %s, %d(%s)", dreg, off, base)
		} else {
			g.li("t3", int32(off))
			g.E("add t3, %s, t3", base)
			g.E("lw %s, 0(t3)", dreg)
		}
		g.finishDest(in.Dst, spilled)
	case OpStoreGlobal:
		name := globalName[in.Word]
		if name == "" {
			g.errf("unknown global word %d", in.Word)
			return
		}
		rx := g.loadReg(in.X, "t0")
		off := int64(g.globalOff[in.Word])
		base := g.baseReg()
		if fits12(off) {
			g.E("sw %s, %d(%s)", rx, off, base)
		} else {
			g.li("t3", int32(off))
			g.E("add t3, %s, t3", base)
			g.E("sw %s, 0(t3)", rx)
		}
	case OpArrayLoad:
		name := globalName[in.Word]
		if name == "" {
			g.errf("unknown global array word %d", in.Word)
			return
		}
		dreg, spilled := g.destTarget(in.Dst)
		g.emitLoadArray(dreg, name, in.Word, in.X)
		g.finishDest(in.Dst, spilled)
	case OpArrayStore:
		name := globalName[in.Word]
		if name == "" {
			g.errf("unknown global array word %d", in.Word)
			return
		}
		g.emitStoreArray(name, in.Word, in.X, in.Y)
	case OpCall:
		g.emitCall(in)
	case OpCallIndirect:
		g.emitCallIndirect(in)
	case OpTailCall:
		g.emitArgs(in.Args)
		if !in.NoReturn {
			g.emitFrameRestore(false)
			g.E("j %s", in.FuncName)
		} else {
			// Noreturn callee never returns: keep the caller frame (and any
			// pointers into it) alive and jump directly without restoring.
			g.E("j %s", in.FuncName)
		}
	case OpRet:
		if in.HasVal {
			if in.X.Kind == OpndImm {
				if in.X.Imm == 0 {
					g.E("li a0, 0")
				} else {
					g.li("a0", in.X.Imm)
				}
			} else if c, ok := g.alloc.Color[in.X.Reg]; ok {
				if g.regName(c) != "a0" {
					g.E("mv a0, %s", g.regName(c))
				}
			} else if slot, ok := g.alloc.SpillSlot[in.X.Reg]; ok {
				if rd, rem := g.remat[in.X.Reg]; rem {
					g.emitRemat("a0", rd)
				} else {
					g.E("lw a0, %d(sp)", g.spillOff(slot))
				}
			} else {
				g.errf("return operand vreg %d unallocated", in.X.Reg)
			}
		}
		if g.leaf && g.frame == 0 {
			g.E("ret")
		} else if !lastInstr {
			g.E("j %s", g.epilogue)
		}
	case OpJmp:
		if in.Then != nextBlk {
			g.E("j %s", g.blockLabel(in.Then))
		}
	case OpBrCond:
		g.emitValueBranch(in.X, in.Then, in.Else, nextBlk)
	case OpAddrGlobal:
		g.emitAddrGlobal(in)
	case OpAddrFunc:
		g.emitAddrFunc(in)
	case OpAddrLocal:
		g.emitAddrLocal(in)
	case OpLoad:
		g.emitLoad(in)
	case OpStore:
		g.emitStore(in)
	case OpMemcpy:
		g.emitMemcpy(in)
	case OpMemset:
		g.emitMemset(in)
	case OpSwitch:
		g.emitSwitch(in, nextBlk)
	case OpLookup:
		g.emitLookup(in)
	case OpInlineAsm:
		g.sb.WriteString(in.InlineAsm)
		if !strings.HasSuffix(in.InlineAsm, "\n") {
			g.sb.WriteByte('\n')
		}
	case OpPhi, OpVarGet, OpVarSet:
		g.errf("frontend pseudo instruction survived into RV32 backend")
	default:
		g.errf("unsupported RV32 instruction %d", in.Op)
	}
}

func (g *rvGen) emitPCAddr(dst, sym string) {
	g.labelSeq++
	hi := fmt.Sprintf(".L%s_pca%d", g.labelBase, g.labelSeq)
	g.L(hi)
	g.E("auipc %s, %%pcrel_hi(%s)", dst, sym)
	g.E("addi %s, %s, %%pcrel_lo(%s)", dst, dst, hi)
}

func (g *rvGen) emitAddrGlobal(in *Instr) {
	dreg, spilled := g.destTarget(in.Dst)
	if g.directGlobal(in.SymName) {
		g.emitPCAddr(dreg, in.SymName)
		g.finishDest(in.Dst, spilled)
		return
	}
	if off, ok := g.symOff[in.SymName]; ok && fits12(int64(off)) {
		g.E("addi %s, tp, %d", dreg, off)
		g.finishDest(in.Dst, spilled)
		return
	}
	if off, ok := g.symOff2[in.SymName]; ok && fits12(int64(off)) {
		g.E("addi %s, gp, %d", dreg, off)
		g.finishDest(in.Dst, spilled)
		return
	}
	if g.tinyosPIE {
		g.emitPCAddr(dreg, in.SymName)
	} else {
		g.E("lui %s, %%hi(%s)", dreg, in.SymName)
		g.E("addi %s, %s, %%lo(%s)", dreg, dreg, in.SymName)
	}
	g.finishDest(in.Dst, spilled)
}

// emitMemAbsFused emits an absolute-symbol load/store without materializing
// the symbol address in a separate instruction: lui t3,%hi; lw/sw %lo(t3).
// foldSwitchChains converts dense chains of "cmp.eq x, const; br" blocks
// (produced by switch lowering) into OpSwitch jump tables before codegen.
func foldSwitchChains(fn *Func) {
	foldSwitchChainsRatio(fn, 4)
}

func foldSwitchChainsRatio(fn *Func, maxSpanPerCase int64) {
	for iter := 0; iter < 200; iter++ {
		preds, _ := buildCFG(fn)
		found := false
		for bi := range fn.Blocks {
			blk := fn.Blocks[bi]
			n := len(blk.Instrs)
			if n < 2 {
				continue
			}
			br := &blk.Instrs[n-1]
			cmp := &blk.Instrs[n-2]
			if br.Op != OpBrCond || cmp.Op != OpCmp || cmp.Cond != CmpEq ||
				cmp.Y.Kind != OpndImm || cmp.X.Kind != OpndReg ||
				br.X.Kind != OpndReg || br.X.Reg != cmp.Dst {
				continue
			}
			valOp := cmp.X
			vals := []int32{cmp.Y.Imm}
			targets := []int{br.Then}
			seen := map[int32]bool{cmp.Y.Imm: true}
			cur := blk
			curBr := br
			valid := true
			for steps := 0; steps < 300; steps++ {
				nxt := curBr.Else
				if nxt < 0 || nxt >= len(fn.Blocks) {
					break
				}
				nb := fn.Blocks[nxt]
				if len(preds[nxt]) != 1 || preds[nxt][0] != cur.ID {
					break
				}
				nn := len(nb.Instrs)
				if nn < 2 {
					break
				}
				nbr := &nb.Instrs[nn-1]
				ncmp := &nb.Instrs[nn-2]
				if nbr.Op != OpBrCond || ncmp.Op != OpCmp || ncmp.Cond != CmpEq ||
					ncmp.Y.Kind != OpndImm || ncmp.X != valOp ||
					nbr.X.Kind != OpndReg || nbr.X.Reg != ncmp.Dst {
					break
				}
				if seen[ncmp.Y.Imm] {
					valid = false
					break
				}
				seen[ncmp.Y.Imm] = true
				vals = append(vals, ncmp.Y.Imm)
				targets = append(targets, nbr.Then)
				cur = nb
				curBr = nbr
			}
			if !valid || len(vals) < 6 {
				continue
			}
			minV, maxV := vals[0], vals[0]
			for _, v := range vals[1:] {
				if v < minV {
					minV = v
				}
				if v > maxV {
					maxV = v
				}
			}
			span := int64(maxV) - int64(minV) + 1
			if span < int64(len(vals)) || span > int64(len(vals))*maxSpanPerCase || span > 512 {
				continue
			}
			sw := Instr{Op: OpSwitch, X: valOp, SwitchVals: vals, SwitchTargets: targets,
				Else: curBr.Else, Line: br.Line}
			blk.Instrs = append(blk.Instrs[:n-2], sw)
			found = true
			break
		}
		if !found {
			return
		}
		removeUnreachable(fn)
	}
}

// foldSwitchLookup rewrites a dense OpSwitch whose every arm (including the
// default) returns an immediate constant through a shared return block into a
// byte/halfword table lookup followed by return. This is the common shape of
// small mapping functions (token/opcode classification); it removes the jump
// table, dispatch chain and per-case li/ret blocks when the constant values
// fit in signed/unsigned 8/16-bit table entries.
func foldSwitchLookup(fn *Func) {
	preds, _ := buildCFG(fn)
	changed := false
	for _, blk := range fn.Blocks {
		n := len(blk.Instrs)
		if n == 0 {
			continue
		}
		sw := &blk.Instrs[n-1]
		if sw.Op != OpSwitch || len(sw.SwitchVals) == 0 {
			continue
		}
		resolve := func(bi int) (val int32, dst int, join int, ok bool) {
			if bi < 0 || bi >= len(fn.Blocks) {
				return 0, -1, -1, false
			}
			b := fn.Blocks[bi]
			if len(b.Instrs) == 1 {
				r := &b.Instrs[0]
				if r.Op == OpRet && r.HasVal && r.X.Kind == OpndImm {
					return r.X.Imm, -1, -1, true
				}
				return 0, -1, -1, false
			}
			if len(b.Instrs) != 2 {
				return 0, -1, -1, false
			}
			m, j := &b.Instrs[0], &b.Instrs[1]
			if m.Op != OpMov || m.Dst < 0 || m.X.Kind != OpndImm || j.Op != OpJmp {
				return 0, -1, -1, false
			}
			join = j.Then
			if join < 0 || join >= len(fn.Blocks) {
				return 0, -1, -1, false
			}
			jb := fn.Blocks[join]
			if len(jb.Instrs) != 1 {
				return 0, -1, -1, false
			}
			r := &jb.Instrs[0]
			if r.Op != OpRet || !r.HasVal || r.X.Kind != OpndReg || r.X.Reg != m.Dst {
				return 0, -1, -1, false
			}
			return m.X.Imm, m.Dst, join, true
		}
		// A target shared with other control flow would remain in the CFG,
		// so only fold when every arm is private to this switch (removing the
		// arm blocks then guarantees a size win).
		private := func(bi int) bool {
			if bi < 0 || bi >= len(fn.Blocks) {
				return false
			}
			p := preds[bi]
			return len(p) == 1 && p[0] == blk.ID
		}
		if !private(sw.Else) {
			continue
		}
		defVal, retDst, join, ok := resolve(sw.Else)
		if !ok {
			continue
		}
		armVals := make([]int32, len(sw.SwitchVals))
		good := true
		for i, target := range sw.SwitchTargets {
			if !private(target) {
				good = false
				break
			}
			v, d, j, ok := resolve(target)
			if !ok || d != retDst || j != join {
				good = false
				break
			}
			armVals[i] = v
		}
		if !good {
			continue
		}
		minV, maxV := sw.SwitchVals[0], sw.SwitchVals[0]
		for _, v := range sw.SwitchVals[1:] {
			if v < minV {
				minV = v
			}
			if v > maxV {
				maxV = v
			}
		}
		span := int64(maxV) - int64(minV) + 1
		if span <= 0 || span > 512 {
			continue
		}
		table := make([]int32, span)
		for i := range table {
			table[i] = defVal
		}
		for i, v := range sw.SwitchVals {
			table[int(v-minV)] = armVals[i]
		}
		lo, hi := table[0], table[0]
		for _, v := range table[1:] {
			if v < lo {
				lo = v
			}
			if v > hi {
				hi = v
			}
		}
		fits8s := lo >= -128 && hi <= 127
		fits8u := lo >= 0 && hi <= 255
		fits16s := lo >= -32768 && hi <= 32767
		fits16u := lo >= 0 && hi <= 65535
		if !fits8s && !fits8u && !fits16s && !fits16u {
			continue
		}
		if retDst < 0 {
			retDst = fn.newVReg(fn.RetType)
		}
		out := append([]Instr{}, blk.Instrs[:n-1]...)
		out = append(out,
			Instr{Op: OpLookup, Dst: retDst, X: sw.X, LookupMin: minV,
				LookupDefault: defVal, LookupVals: table, Line: sw.Line},
			Instr{Op: OpRet, HasVal: true, X: regOp(retDst), Line: sw.Line},
		)
		blk.Instrs = out
		changed = true
	}
	if changed {
		removeUnreachable(fn)
	}
}

func funcHasInlineAsm(fn *Func) bool {
	for _, blk := range fn.Blocks {
		for i := range blk.Instrs {
			switch blk.Instrs[i].Op {
			case OpInlineAsm, OpNative:
				return true
			}
		}
	}
	return false
}

// asmUpperBoundTextBytes overestimates the assembled size of a generated
// function's .text before its table data, conservatively budgeting 8 bytes per
// instruction line. Labels/comments/directives are ignored.
func asmUpperBoundTextBytes(code string) int {
	total := 0
	for _, line := range strings.Split(code, "\n") {
		t := strings.TrimSpace(line)
		if strings.HasPrefix(t, ".size ") {
			break
		}
		if !strings.HasPrefix(line, "\t") || t == "" ||
			strings.HasPrefix(t, ".") || strings.HasPrefix(t, "#") {
			continue
		}
		total += 8
	}
	return total
}

// markSwitchKnownRanges sets SwitchNoBounds on switch instructions whose
// index known bits fit the table range. It runs right after switch-chain
// formation, before register allocation eliminates the SSA phis that carry
// enum/state ranges across loops.
func markSwitchKnownRanges(fn *Func) {
	hasSwitch := false
	for _, blk := range fn.Blocks {
		for i := range blk.Instrs {
			if blk.Instrs[i].Op == OpSwitch {
				hasSwitch = true
				break
			}
		}
		if hasSwitch {
			break
		}
	}
	if !hasSwitch {
		return
	}
	kz, ko := computeKnownBits(fn)
	for _, blk := range fn.Blocks {
		for i := range blk.Instrs {
			sw := &blk.Instrs[i]
			if sw.Op != OpSwitch || len(sw.SwitchVals) == 0 || sw.X.Kind != OpndReg {
				continue
			}
			r := sw.X.Reg
			if r < 0 || r >= len(kz) || kz[r]&ko[r] != 0 {
				continue
			}
			minV, maxV := sw.SwitchVals[0], sw.SwitchVals[0]
			for _, v := range sw.SwitchVals[1:] {
				if v < minV {
					minV = v
				}
				if v > maxV {
					maxV = v
				}
			}
			if minV >= 0 && maxV >= minV &&
				ko[r] >= uint32(minV) && ^kz[r] <= uint32(maxV) {
				sw.SwitchNoBounds = true
			}
		}
	}
}

func (g *rvGen) emitSwitch(in *Instr, nextBlk int) {
	// Small switches stay as a direct compare chain: on RV32 the extra
	// compressed compares are offset by removing the table lookup,
	// pc-relative anchor, and indirect jump (which is costly on short
	// in-order pipelines). Constant-return switches were already folded to
	// OpLookup before codegen and still take the table-lookup path.
	if len(in.SwitchVals) <= 8 {
		idx := g.loadReg(in.X, "t0")
		for i, v := range in.SwitchVals {
			target := g.blockLabel(in.SwitchTargets[i])
			if v == 0 {
				g.E("beq %s, zero, %s", idx, target)
			} else {
				g.E("li t1, %d", v)
				g.E("beq %s, t1, %s", idx, target)
			}
		}
		if in.Else != nextBlk {
			g.E("j %s", g.blockLabel(in.Else))
		}
		return
	}
	minV, maxV := in.SwitchVals[0], in.SwitchVals[0]
	for _, v := range in.SwitchVals[1:] {
		if v < minV {
			minV = v
		}
		if v > maxV {
			maxV = v
		}
	}
	span := int(maxV) - int(minV) + 1
	table := make([]int, span)
	for i := range table {
		table[i] = in.Else
	}
	for i, v := range in.SwitchVals {
		table[int(v-minV)] = in.SwitchTargets[i]
	}
	g.swSeq++
	tlabel := fmt.Sprintf(".L%s_swtbl%d", g.labelBase, g.swSeq)
	rx := g.loadReg(in.X, "t0")
	idxReg := rx
	if minV != 0 {
		neg := -int64(minV)
		if rx == "t0" {
			if fits12(neg) {
				g.E("addi t0, t0, %d", neg)
			} else {
				g.E("li t1, %d", minV)
				g.E("sub t0, t0, t1")
			}
		} else if fits12(neg) {
			g.E("addi t0, %s, %d", rx, neg)
			idxReg = "t0"
		} else {
			g.E("li t1, %d", minV)
			g.E("sub t0, %s, t1", rx)
			idxReg = "t0"
		}
	}
	if !in.SwitchNoBounds {
		g.E("li t1, %d", span)
		g.E("bgeu %s, t1, %s", idxReg, g.blockLabel(in.Else))
	}
	short := g.shortSwitchTables
	anchorLabel := ""
	if short {
		if !g.zba {
			g.E("slli t0, %s, 1", idxReg)
		}
		anchorLabel = fmt.Sprintf(".L%s_swanch%d", g.labelBase, g.swSeq)
		g.L(anchorLabel)
		g.E("auipc t4, 0")
	} else if !g.zba {
		g.E("slli t0, %s, 2", idxReg)
	}
	hiLabel := fmt.Sprintf(".L%s_swhi%d", g.labelBase, g.swSeq)
	g.L(hiLabel)
	g.E("auipc t2, %%pcrel_hi(%s)", tlabel)
	g.E("addi t2, t2, %%pcrel_lo(%s)", hiLabel)
	if short {
		if g.zba {
			g.E("sh1add t3, %s, t2", idxReg)
		} else {
			g.E("add t3, t2, t0")
		}
		g.E("lh t3, 0(t3)")
		g.E("add t4, t4, t3")
		g.E("jr t4")
	} else {
		if g.zba {
			g.E("sh2add t3, %s, t2", idxReg)
		} else {
			g.E("add t3, t2, t0")
		}
		g.E("lw t3, 0(t3)")
		g.E("add t2, t2, t3")
		g.E("jr t2")
	}
	if short {
		g.tables.WriteString("\t.pushsection .rodata,\"a\",@progbits\n\t.balign 2\n")
	} else {
		g.tables.WriteString("\t.pushsection .rodata,\"a\",@progbits\n\t.balign 4\n")
	}
	g.tables.WriteString(tlabel + ":\n")
	for _, tg := range table {
		if short {
			fmt.Fprintf(&g.tables, "\t.short %s-%s\n", g.blockLabel(tg), anchorLabel)
		} else {
			fmt.Fprintf(&g.tables, "\t.word %s-%s\n", g.blockLabel(tg), tlabel)
		}
	}
	g.tables.WriteString("\t.popsection\n")
}

func (g *rvGen) emitLookup(in *Instr) {
	vals := in.LookupVals
	lo, hi := vals[0], vals[0]
	for _, v := range vals[1:] {
		if v < lo {
			lo = v
		}
		if v > hi {
			hi = v
		}
	}
	width := 1
	load := "lb"
	switch {
	case lo >= -128 && hi <= 127:
		width, load = 1, "lb"
	case lo >= 0 && hi <= 255:
		width, load = 1, "lbu"
	case lo >= -32768 && hi <= 32767:
		width, load = 2, "lh"
	default:
		width, load = 2, "lhu"
	}
	g.swSeq++
	tlabel := fmt.Sprintf(".L%s_lut%d", g.labelBase, g.swSeq)
	hiLabel := fmt.Sprintf(".L%s_luthi%d", g.labelBase, g.swSeq)
	defLabel := fmt.Sprintf(".L%s_lutdef%d", g.labelBase, g.swSeq)
	doneLabel := fmt.Sprintf(".L%s_lutdone%d", g.labelBase, g.swSeq)
	dreg, spilled := g.destTarget(in.Dst)
	rx := g.loadReg(in.X, "t0")
	idx := rx
	if in.LookupMin != 0 {
		neg := -int64(in.LookupMin)
		if rx == "t0" {
			if fits12(neg) {
				g.E("addi t0, t0, %d", neg)
			} else {
				g.li("t1", in.LookupMin)
				g.E("sub t0, t0, t1")
			}
		} else if fits12(neg) {
			g.E("addi t0, %s, %d", rx, neg)
			idx = "t0"
		} else {
			g.li("t1", in.LookupMin)
			g.E("sub t0, %s, t1", rx)
			idx = "t0"
		}
	}
	g.E("li t1, %d", len(vals))
	g.E("bgeu %s, t1, %s", idx, defLabel)
	g.L(hiLabel)
	g.E("auipc t4, %%pcrel_hi(%s)", tlabel)
	g.E("addi t4, t4, %%pcrel_lo(%s)", hiLabel)
	if width == 1 {
		g.E("add t4, t4, %s", idx)
	} else {
		g.E("slli t1, %s, 1", idx)
		g.E("add t4, t4, t1")
	}
	g.E("%s %s, 0(t4)", load, dreg)
	g.E("j %s", doneLabel)
	g.L(defLabel)
	g.E("li %s, %d", dreg, in.LookupDefault)
	g.L(doneLabel)
	g.finishDest(in.Dst, spilled)
	g.tables.WriteString("\t.pushsection .rodata,\"a\",@progbits\n")
	if width == 2 {
		g.tables.WriteString("\t.balign 2\n")
	}
	g.tables.WriteString(tlabel + ":\n")
	directive := ".byte"
	if width == 2 {
		directive = ".short"
	}
	for i := 0; i < len(vals); i += 16 {
		end := i + 16
		if end > len(vals) {
			end = len(vals)
		}
		g.tables.WriteString("\t" + directive + " ")
		for j := i; j < end; j++ {
			if j > i {
				g.tables.WriteString(", ")
			}
			fmt.Fprintf(&g.tables, "%d", vals[j])
		}
		g.tables.WriteString("\n")
	}
	g.tables.WriteString("\t.popsection\n")
}

func (g *rvGen) emitMemAbsFused(in *Instr, sym string) {
	symExpr := sym
	if in.Offset > 0 {
		symExpr = fmt.Sprintf("%s+%d", sym, in.Offset)
	} else if in.Offset < 0 {
		symExpr = fmt.Sprintf("%s%d", sym, in.Offset)
	}
	// In TinyOSPIE emit the paired AUIPC+load/store directly (the low
	// relocation lives in the memory instruction, not a separate ADDI).
	hi := ""
	if g.tinyosPIE {
		g.labelSeq++
		hi = fmt.Sprintf(".L%s_pca%d", g.labelBase, g.labelSeq)
		g.L(hi)
		g.E("auipc t3, %%pcrel_hi(%s)", symExpr)
	}
	if in.Op == OpLoad {
		dreg, spilled := g.destTarget(in.Dst)
		lo := symExpr
		if g.tinyosPIE {
			lo = "%pcrel_lo(" + hi + ")"
		} else {
			lo = "%lo(" + symExpr + ")"
		}
		if !g.tinyosPIE {
			g.E("lui t3, %%hi(%s)", symExpr)
		}
		switch in.Width {
		case 1:
			if in.Unsigned {
				g.E("lbu %s, %s(t3)", dreg, lo)
			} else {
				g.E("lb %s, %s(t3)", dreg, lo)
			}
		case 2:
			if in.Unsigned {
				g.E("lhu %s, %s(t3)", dreg, lo)
			} else {
				g.E("lh %s, %s(t3)", dreg, lo)
			}
		default:
			g.E("lw %s, %s(t3)", dreg, lo)
		}
		g.finishDest(in.Dst, spilled)
		return
	}
	ry := g.loadReg(in.Y, "t1")
	if !g.tinyosPIE {
		g.E("lui t3, %%hi(%s)", symExpr)
	}
	lo := symExpr
	if g.tinyosPIE {
		lo = "%pcrel_lo(" + hi + ")"
	} else {
		lo = "%lo(" + symExpr + ")"
	}
	switch in.Width {
	case 1:
		g.E("sb %s, %s(t3)", ry, lo)
	case 2:
		g.E("sh %s, %s(t3)", ry, lo)
	default:
		g.E("sw %s, %s(t3)", ry, lo)
	}
}

func (g *rvGen) emitMemAtTp(in *Instr, off int32) {
	g.emitMemAtBase(in, "tp", off)
}

func (g *rvGen) emitMemAtBase(in *Instr, base string, off int32) {
	if in.Op == OpLoad {
		dreg, spilled := g.destTarget(in.Dst)
		switch in.Width {
		case 1:
			if in.Unsigned {
				g.E("lbu %s, %d(%s)", dreg, off, base)
			} else {
				g.E("lb %s, %d(%s)", dreg, off, base)
			}
		case 2:
			if in.Unsigned {
				g.E("lhu %s, %d(%s)", dreg, off, base)
			} else {
				g.E("lh %s, %d(%s)", dreg, off, base)
			}
		default:
			g.E("lw %s, %d(%s)", dreg, off, base)
		}
		g.finishDest(in.Dst, spilled)
		return
	}
	ry := g.loadReg(in.Y, "t1")
	switch in.Width {
	case 1:
		g.E("sb %s, %d(%s)", ry, off, base)
	case 2:
		g.E("sh %s, %d(%s)", ry, off, base)
	default:
		g.E("sw %s, %d(%s)", ry, off, base)
	}
}

func (g *rvGen) emitAddrLocal(in *Instr) {
	dreg, spilled := g.destTarget(in.Dst)
	if in.Var < 0 || in.Var >= len(g.objOff) {
		g.errf("OpAddrLocal: unknown stack object %d", in.Var)
		return
	}
	off := g.objOff[in.Var]
	if fits12(int64(off)) {
		g.E("addi %s, sp, %d", dreg, off)
	} else {
		g.E("li t3, %d", off)
		g.E("add %s, sp, t3", dreg)
	}
	g.finishDest(in.Dst, spilled)
}

func (g *rvGen) loadInto(reg string, op Operand) {
	r := g.loadReg(op, reg)
	if r != reg {
		g.E("mv %s, %s", reg, r)
	}
}

func (g *rvGen) memBase(addr Operand, off int32, scratch string) string {
	r := g.loadReg(addr, scratch)
	if off == 0 {
		return r
	}
	if fits12(int64(off)) {
		return r
	}
	g.E("li t3, %d", off)
	g.E("add t3, %s, t3", r)
	return "t3"
}

func (g *rvGen) emitLoad(in *Instr) {
	if in.X.Kind == OpndReg {
		if fa, ok := g.fusedAddr[in.X.Reg]; ok {
			base, off := g.compBaseFor(fa.base, fa.off+in.Offset)
			g.emitMemAtBase(in, base, off)
			return
		}
	}
	dreg, spilled := g.destTarget(in.Dst)
	rx := g.loadReg(in.X, "t0")
	base := rx
	off := int64(in.Offset)
	if off != 0 {
		if fits12(off) {
			// use offset in the load itself
		} else {
			g.E("li t3, %d", off)
			g.E("add t3, %s, t3", rx)
			base = "t3"
			off = 0
		}
	}
	switch in.Width {
	case 1:
		if in.Unsigned {
			g.E("lbu %s, %d(%s)", dreg, off, base)
		} else {
			g.E("lb %s, %d(%s)", dreg, off, base)
		}
	case 2:
		if in.Unsigned {
			g.E("lhu %s, %d(%s)", dreg, off, base)
		} else {
			g.E("lh %s, %d(%s)", dreg, off, base)
		}
	default:
		g.E("lw %s, %d(%s)", dreg, off, base)
	}
	g.finishDest(in.Dst, spilled)
}

func (g *rvGen) emitStore(in *Instr) {
	if in.X.Kind == OpndReg {
		if fa, ok := g.fusedAddr[in.X.Reg]; ok {
			base, off := g.compBaseFor(fa.base, fa.off+in.Offset)
			g.emitMemAtBase(in, base, off)
			return
		}
	}
	ry := g.loadReg(in.Y, "t1")
	rx := g.loadReg(in.X, "t0")
	base := rx
	off := int64(in.Offset)
	if off != 0 && !fits12(off) {
		g.E("li t3, %d", off)
		g.E("add t3, %s, t3", rx)
		base = "t3"
		off = 0
	}
	switch in.Width {
	case 1:
		g.E("sb %s, %d(%s)", ry, off, base)
	case 2:
		g.E("sh %s, %d(%s)", ry, off, base)
	default:
		g.E("sw %s, %d(%s)", ry, off, base)
	}
}

func (g *rvGen) emitMemcpy(in *Instr) {
	g.loadInto("t0", in.X)
	g.loadInto("t1", in.Y)
	g.E("li t2, %d", in.Len)
	g.labelSeq++
	loop := fmt.Sprintf(".L%s_cp%d", g.labelBase, g.labelSeq)
	done := fmt.Sprintf(".L%s_cpd%d", g.labelBase, g.labelSeq)
	g.L(loop)
	g.E("beq t2, zero, %s", done)
	g.E("lbu t3, 0(t1)")
	g.E("sb t3, 0(t0)")
	g.E("addi t0, t0, 1")
	g.E("addi t1, t1, 1")
	g.E("addi t2, t2, -1")
	g.E("j %s", loop)
	g.L(done)
}

func (g *rvGen) emitMemset(in *Instr) {
	if in.Len <= 0 {
		return
	}
	g.loadInto("t0", in.X)
	// Tiny fixed-size memsets (local struct/array prefix initializers) are
	// both smaller and faster as a short run of byte stores than as a loop.
	if in.Len <= 4 {
		src := "t1"
		if in.Y.Kind == OpndImm && in.Y.Imm == 0 {
			src = "zero"
		} else {
			g.loadInto("t1", in.Y)
		}
		for i := 0; i < in.Len; i++ {
			g.E("sb %s, %d(t0)", src, i)
		}
		return
	}
	g.loadInto("t1", in.Y)
	g.E("li t2, %d", in.Len)
	g.labelSeq++
	loop := fmt.Sprintf(".L%s_ms%d", g.labelBase, g.labelSeq)
	done := fmt.Sprintf(".L%s_msd%d", g.labelBase, g.labelSeq)
	g.L(loop)
	g.E("beq t2, zero, %s", done)
	g.E("sb t1, 0(t0)")
	g.E("addi t0, t0, 1")
	g.E("addi t2, t2, -1")
	g.E("j %s", loop)
	g.L(done)
}

func (g *rvGen) emitMov(in *Instr) {
	if in.X.Kind == OpndImm {
		dreg, spilled := g.destTarget(in.Dst)
		g.li(dreg, in.X.Imm)
		g.finishDest(in.Dst, spilled)
		return
	}
	if in.X.Reg == in.Dst {
		return
	}
	dc, dok := g.alloc.Color[in.Dst]
	ds, sok := g.alloc.SpillSlot[in.Dst]
	sc, cok := g.alloc.Color[in.X.Reg]
	ss, rok := g.alloc.SpillSlot[in.X.Reg]
	if rd, rem := g.remat[in.X.Reg]; rem {
		if dok {
			g.emitRemat(g.regName(dc), rd)
		} else if sok {
			g.emitRemat("t0", rd)
			g.E("sw t0, %d(sp)", g.spillOff(ds))
		} else {
			g.errf("bad move operands in RV32 backend")
		}
		return
	}
	switch {
	case dok && cok:
		if dc != sc {
			g.E("mv %s, %s", g.regName(dc), g.regName(sc))
		}
	case dok && rok:
		g.E("lw %s, %d(sp)", g.regName(dc), g.spillOff(ss))
	case sok && cok:
		g.E("sw %s, %d(sp)", g.regName(sc), g.spillOff(ds))
	case sok && rok:
		g.E("lw t0, %d(sp)", g.spillOff(ss))
		g.E("sw t0, %d(sp)", g.spillOff(ds))
	default:
		g.errf("bad move operands in RV32 backend")
	}
}

// emitZbaShiftAdd lowers a fused (index << shift) + base into one Zba
// instruction. The Zba encoding computes rd = (rs1 << shift) + rs2 with the
// same low-32-bit wrap as slli+add.
func (g *rvGen) emitZbaShiftAdd(in *Instr, shift int, index, base Operand) {
	dreg, spilled := g.destTarget(in.Dst)
	ridx := g.loadReg(index, "t0")
	rbase := g.loadReg(base, "t1")
	g.E("sh%dadd %s, %s, %s", shift, dreg, ridx, rbase)
	g.finishDest(in.Dst, spilled)
}

func zcmpSIdx(reg string) (int, bool) {
	switch reg {
	case "s0":
		return 0, true
	case "s1":
		return 1, true
	case "s2":
		return 2, true
	case "s3":
		return 3, true
	case "s4":
		return 4, true
	case "s5":
		return 5, true
	case "s6":
		return 6, true
	case "s7":
		return 7, true
	}
	return 0, false
}

func parseMVLine(line string) (dst, src string, ok bool) {
	if !strings.HasPrefix(line, "\t") {
		return "", "", false
	}
	t := strings.TrimSpace(line)
	if !strings.HasPrefix(t, "mv") || len(t) < 4 || (t[2] != ' ' && t[2] != '\t') {
		return "", "", false
	}
	left, right, found := strings.Cut(t[3:], ",")
	if !found {
		return "", "", false
	}
	lf := strings.Fields(left)
	rf := strings.Fields(right)
	if len(lf) != 1 || len(rf) != 1 {
		return "", "", false
	}
	return lf[0], rf[0], true
}

func zcmpMovePair(d1, s1, d2, s2 string) (string, bool) {
	// cm.mva01s sA0, sA1: a0 = sA0, a1 = sA1
	if (d1 == "a0" || d1 == "a1") && (d2 == "a0" || d2 == "a1") && d1 != d2 {
		sA0, sA1 := s1, s2
		if d1 == "a1" {
			sA0, sA1 = s2, s1
		}
		_, ok0 := zcmpSIdx(sA0)
		_, ok1 := zcmpSIdx(sA1)
		if ok0 && ok1 && sA0 != sA1 {
			return fmt.Sprintf("cm.mva01s %s, %s", sA0, sA1), true
		}
	}
	// cm.mvsa01 sD0, sD1: sD0 = a0, sD1 = a1
	if (s1 == "a0" || s1 == "a1") && (s2 == "a0" || s2 == "a1") && s1 != s2 {
		dA0, dA1 := d1, d2
		if s1 == "a1" {
			dA0, dA1 = d2, d1
		}
		_, ok0 := zcmpSIdx(dA0)
		_, ok1 := zcmpSIdx(dA1)
		if ok0 && ok1 && dA0 != dA1 {
			return fmt.Sprintf("cm.mvsa01 %s, %s", dA0, dA1), true
		}
	}
	return "", false
}

// combineZcmpMoves folds adjacent a0/a1 <-> s0-s7 move pairs into Zcmp's
// two-register move instructions.
func combineZcmpMoves(code string) string {
	if !strings.Contains(code, "mv") {
		return code
	}
	lines := strings.Split(code, "\n")
	out := make([]string, 0, len(lines))
	for i := 0; i < len(lines); i++ {
		if i+1 < len(lines) {
			if d1, s1, ok1 := parseMVLine(lines[i]); ok1 {
				if d2, s2, ok2 := parseMVLine(lines[i+1]); ok2 {
					if merged, ok := zcmpMovePair(d1, s1, d2, s2); ok {
						out = append(out, "\t"+merged)
						i++
						continue
					}
				}
			}
		}
		out = append(out, lines[i])
	}
	return strings.Join(out, "\n")
}

func otherRegOperand(in *Instr, target int) (Operand, bool) {
	if in.X.Kind == OpndReg && in.X.Reg == target && in.Y.Kind == OpndReg {
		return in.Y, true
	}
	if in.Y.Kind == OpndReg && in.Y.Reg == target && in.X.Kind == OpndReg {
		return in.X, true
	}
	return Operand{}, false
}

func (g *rvGen) emitZbsRegBit(op string, in *Instr, base, shift Operand) {
	dreg, spilled := g.destTarget(in.Dst)
	rbase := g.loadReg(base, "t0")
	rshift := g.loadReg(shift, "t1")
	g.E("%s %s, %s, %s", op, dreg, rbase, rshift)
	g.finishDest(in.Dst, spilled)
}

func (g *rvGen) emitZbbExtend(in *Instr, op string, src Operand) {
	dreg, spilled := g.destTarget(in.Dst)
	rsrc := g.loadReg(src, "t0")
	g.E("%s %s, %s", op, dreg, rsrc)
	g.finishDest(in.Dst, spilled)
}

func (g *rvGen) emitZbsBext(in *Instr, src, shift Operand) {
	dreg, spilled := g.destTarget(in.Dst)
	rsrc := g.loadReg(src, "t0")
	if shift.Kind == OpndImm {
		g.E("bexti %s, %s, %d", dreg, rsrc, u32(shift.Imm)&31)
	} else {
		rsh := g.loadReg(shift, "t1")
		g.E("bext %s, %s, %s", dreg, rsrc, rsh)
	}
	g.finishDest(in.Dst, spilled)
}

func (g *rvGen) emitBin(in *Instr) {
	dreg, spilled := g.destTarget(in.Dst)
	// Immediate forms when the right operand is a constant and the left is a
	// register (the optimizer canonicalizes commutative ops to this form).
	if in.Y.Kind == OpndImm && in.X.Kind == OpndReg {
		rx := g.loadReg(in.X, "t0")
		imm := in.Y.Imm
		handled := true
		switch in.Op {
		case OpAdd:
			if fits12(int64(imm)) {
				g.E("addi %s, %s, %d", dreg, rx, imm)
			} else {
				g.li("t5", imm)
				g.E("add %s, %s, t5", dreg, rx)
			}
		case OpSub:
			neg := -int64(imm)
			if fits12(neg) {
				g.E("addi %s, %s, %d", dreg, rx, neg)
			} else {
				g.li("t5", imm)
				g.E("sub %s, %s, t5", dreg, rx)
			}
		case OpMul:
			g.li("t5", imm)
			g.E("mul %s, %s, t5", dreg, rx)
		case OpDiv:
			g.li("t5", imm)
			if in.Unsigned {
				g.E("divu %s, %s, t5", dreg, rx)
			} else {
				g.E("div %s, %s, t5", dreg, rx)
			}
		case OpMod:
			g.li("t5", imm)
			if in.Unsigned {
				g.E("remu %s, %s, t5", dreg, rx)
			} else {
				g.E("rem %s, %s, t5", dreg, rx)
			}
		case OpAnd:
			v := uint32(imm)
			clearBit := ^v
			if g.zbb && imm == 0xffff {
				g.E("zext.h %s, %s", dreg, rx)
			} else if g.zbs && clearBit != 0 && clearBit&(clearBit-1) == 0 &&
				(imm < -32 || imm > 31) {
				g.E("bclri %s, %s, %d", dreg, rx, bits.TrailingZeros32(clearBit))
			} else if fits12(int64(imm)) {
				g.E("andi %s, %s, %d", dreg, rx, imm)
			} else {
				g.li("t5", imm)
				g.E("and %s, %s, t5", dreg, rx)
			}
		case OpOr:
			v := uint32(imm)
			if g.zbs && v != 0 && v&(v-1) == 0 {
				g.E("bseti %s, %s, %d", dreg, rx, bits.TrailingZeros32(v))
			} else if fits12(int64(imm)) {
				g.E("ori %s, %s, %d", dreg, rx, imm)
			} else {
				g.li("t5", imm)
				g.E("or %s, %s, t5", dreg, rx)
			}
		case OpXor:
			v := uint32(imm)
			if g.zbs && v != 0 && v&(v-1) == 0 {
				g.E("binvi %s, %s, %d", dreg, rx, bits.TrailingZeros32(v))
			} else if fits12(int64(imm)) {
				g.E("xori %s, %s, %d", dreg, rx, imm)
			} else {
				g.li("t5", imm)
				g.E("xor %s, %s, t5", dreg, rx)
			}
		case OpShl:
			g.E("slli %s, %s, %d", dreg, rx, u32(imm)&31)
		case OpShr:
			g.E("srli %s, %s, %d", dreg, rx, u32(imm)&31)
		case OpAshr:
			g.E("srai %s, %s, %d", dreg, rx, u32(imm)&31)
		case OpRor:
			if g.zbb {
				g.E("rori %s, %s, %d", dreg, rx, u32(imm)&31)
			} else {
				handled = false
			}
		case OpRol:
			if g.zbb {
				g.E("rori %s, %s, %d", dreg, rx, (32-(u32(imm)&31))&31)
			} else {
				handled = false
			}
		default:
			handled = false
		}
		if handled {
			g.finishDest(in.Dst, spilled)
			return
		}
	}
	rx := g.loadReg(in.X, "t0")
	ry := g.loadReg(in.Y, "t1")
	switch in.Op {
	case OpAdd:
		g.E("add %s, %s, %s", dreg, rx, ry)
	case OpSub:
		g.E("sub %s, %s, %s", dreg, rx, ry)
	case OpMul:
		g.E("mul %s, %s, %s", dreg, rx, ry)
	case OpMulHigh:
		g.E("mulhu %s, %s, %s", dreg, rx, ry)
	case OpDiv:
		if in.Unsigned {
			g.E("divu %s, %s, %s", dreg, rx, ry)
		} else {
			g.E("div %s, %s, %s", dreg, rx, ry)
		}
	case OpMod:
		if in.Unsigned {
			g.E("remu %s, %s, %s", dreg, rx, ry)
		} else {
			g.E("rem %s, %s, %s", dreg, rx, ry)
		}
	case OpAnd:
		g.E("and %s, %s, %s", dreg, rx, ry)
	case OpOr:
		g.E("or %s, %s, %s", dreg, rx, ry)
	case OpXor:
		g.E("xor %s, %s, %s", dreg, rx, ry)
	case OpShl:
		g.E("sll %s, %s, %s", dreg, rx, ry)
	case OpShr:
		g.E("srl %s, %s, %s", dreg, rx, ry)
	case OpAshr:
		g.E("sra %s, %s, %s", dreg, rx, ry)
	case OpMin, OpMax:
		op := "min"
		if in.Op == OpMax {
			op = "max"
		}
		if in.Unsigned {
			op += "u"
		}
		g.E("%s %s, %s, %s", op, dreg, rx, ry)
	case OpRol, OpRor:
		if !g.zbb {
			g.errf("rotates require Zbb")
			return
		}
		op := "rol"
		if in.Op == OpRor {
			op = "ror"
		}
		g.E("%s %s, %s, %s", op, dreg, rx, ry)
	}
	g.finishDest(in.Dst, spilled)
}

func (g *rvGen) emitUnaryZbb(in *Instr) {
	if !g.zbb {
		g.errf("Zbb bit-manipulation instruction requires Zbb")
		return
	}
	dreg, spilled := g.destTarget(in.Dst)
	rx := g.loadReg(in.X, "t0")
	op := ""
	switch in.Op {
	case OpClz:
		op = "clz"
	case OpCtz:
		op = "ctz"
	case OpCpop:
		op = "cpop"
	case OpRev8:
		op = "rev8"
	case OpOrcB:
		op = "orc.b"
	}
	g.E("%s %s, %s", op, dreg, rx)
	g.finishDest(in.Dst, spilled)
}

func (g *rvGen) immediateCmpTarget(cond CmpCond, x, y Operand, needCompressed bool) (string, int32, bool) {
	if (cond != CmpEq && cond != CmpNe) || x.Kind != OpndReg || y.Kind != OpndImm || y.Imm == 0 {
		return "", 0, false
	}
	if g.rawUseCount[x.Reg] != 1 {
		return "", 0, false
	}
	if needCompressed && !g.vregCompressed(x.Reg) {
		return "", 0, false
	}
	neg := -int64(y.Imm)
	if !fits12(neg) {
		return "", 0, false
	}
	c, ok := g.alloc.Color[x.Reg]
	if !ok {
		return "", 0, false
	}
	return g.regName(c), int32(neg), true
}

func (g *rvGen) emitCmpValue(dreg string, cond CmpCond, unsigned bool, x, y Operand) {
	if x.Kind == OpndImm && y.Kind == OpndImm {
		v := int32(0)
		if foldCmpIR(cond, x.Imm, y.Imm, unsigned) {
			v = 1
		}
		g.li(dreg, v)
		return
	}
	if x.Kind == OpndImm && y.Kind != OpndImm {
		x, y = y, x
		cond = flipCmp(cond)
	}
	// x == imm / x != imm where x is dead: fold the constant subtraction
	// into x and test against zero (avoids li+xor when imm is large).
	if rx, neg, ok := g.immediateCmpTarget(cond, x, y, false); ok {
		g.E("addi %s, %s, %d", rx, rx, neg)
		if cond == CmpEq {
			g.E("seqz %s, %s", dreg, rx)
		} else {
			g.E("snez %s, %s", dreg, rx)
		}
		return
	}
	if y.Kind == OpndImm && y.Imm == 0 {
		rx := g.loadReg(x, "t0")
		switch cond {
		case CmpEq:
			g.E("seqz %s, %s", dreg, rx)
		case CmpNe:
			g.E("snez %s, %s", dreg, rx)
		default:
			if unsigned {
				switch cond {
				case CmpLt:
					g.li(dreg, 0)
				case CmpGe:
					g.li(dreg, 1)
				case CmpGt:
					g.E("snez %s, %s", dreg, rx)
				case CmpLe:
					g.E("seqz %s, %s", dreg, rx)
				}
			} else {
				switch cond {
				case CmpLt:
					g.E("slti %s, %s, 0", dreg, rx)
				case CmpGe:
					g.E("slti %s, %s, 0", dreg, rx)
					g.E("xori %s, %s, 1", dreg, dreg)
				case CmpGt:
					g.E("slt %s, zero, %s", dreg, rx)
				case CmpLe:
					g.E("slt %s, zero, %s", dreg, rx)
					g.E("xori %s, %s, 1", dreg, dreg)
				}
			}
		}
		return
	}
	// Materialized immediate comparisons: use the immediate forms directly
	// (slti/sltiu, or a scratch addi for eq/ne) instead of materializing the
	// constant into t1 first. Saves one instruction and the constant `li`.
	if y.Kind == OpndImm {
		rx := g.loadReg(x, "t0")
		imm := y.Imm
		if cond == CmpEq || cond == CmpNe {
			if fits12(-int64(imm)) {
				g.E("addi t0, %s, %d", rx, -int64(imm))
				if cond == CmpEq {
					g.E("seqz %s, t0", dreg)
				} else {
					g.E("snez %s, t0", dreg)
				}
				return
			}
		}
		cc := "slti"
		if unsigned {
			cc = "sltiu"
		}
		switch cond {
		case CmpLt:
			if fits12(int64(imm)) {
				g.E("%s %s, %s, %d", cc, dreg, rx, imm)
				return
			}
		case CmpGe:
			if fits12(int64(imm)) {
				g.E("%s %s, %s, %d", cc, dreg, rx, imm)
				g.E("xori %s, %s, 1", dreg, dreg)
				return
			}
		case CmpGt:
			next := int64(imm) + 1
			if (!unsigned || imm >= 0) && fits12(next) {
				g.E("%s %s, %s, %d", cc, dreg, rx, next)
				g.E("xori %s, %s, 1", dreg, dreg)
				return
			}
		case CmpLe:
			next := int64(imm) + 1
			if (!unsigned || imm >= 0) && fits12(next) {
				g.E("%s %s, %s, %d", cc, dreg, rx, next)
				return
			}
		}
	}
	rx := g.loadReg(x, "t0")
	ry := g.loadReg(y, "t1")
	slt := "slt"
	if unsigned {
		slt = "sltu"
	}
	switch cond {
	case CmpEq:
		g.E("xor %s, %s, %s", dreg, rx, ry)
		g.E("seqz %s, %s", dreg, dreg)
	case CmpNe:
		g.E("xor %s, %s, %s", dreg, rx, ry)
		g.E("snez %s, %s", dreg, dreg)
	case CmpLt:
		g.E("%s %s, %s, %s", slt, dreg, rx, ry)
	case CmpGt:
		g.E("%s %s, %s, %s", slt, dreg, ry, rx)
	case CmpLe:
		g.E("%s %s, %s, %s", slt, dreg, ry, rx)
		g.E("xori %s, %s, 1", dreg, dreg)
	case CmpGe:
		g.E("%s %s, %s, %s", slt, dreg, rx, ry)
		g.E("xori %s, %s, 1", dreg, dreg)
	}
}

func (g *rvGen) emitFusedCmpBranch(cond CmpCond, unsigned bool, x, y Operand, thenBlk, elseBlk, nextBlk int) {
	thenL := g.blockLabel(thenBlk)
	elseL := g.blockLabel(elseBlk)
	if x.Kind == OpndImm && y.Kind == OpndImm {
		v := foldCmpIR(cond, x.Imm, y.Imm, unsigned)
		dst := elseBlk
		if v {
			dst = thenBlk
		}
		if dst != nextBlk {
			g.E("j %s", g.blockLabel(dst))
		}
		return
	}
	if x.Kind == OpndImm && y.Kind != OpndImm {
		x, y = y, x
		cond = flipCmp(cond)
	}
	if thenBlk == elseBlk {
		if thenBlk != nextBlk {
			g.E("j %s", thenL)
		}
		return
	}
	if thenBlk == nextBlk {
		g.branchIf(negateCmp(cond), unsigned, x, y, elseL)
		return
	}
	if elseBlk == nextBlk {
		g.branchIf(cond, unsigned, x, y, thenL)
		return
	}
	g.branchIf(cond, unsigned, x, y, thenL)
	g.E("j %s", elseL)
}

func (g *rvGen) branchIf(cond CmpCond, unsigned bool, x, y Operand, target string) {
	if rx, neg, ok := g.immediateCmpTarget(cond, x, y, true); ok {
		g.E("addi %s, %s, %d", rx, rx, neg)
		if cond == CmpEq {
			g.E("beq %s, zero, %s", rx, target)
		} else {
			g.E("bne %s, zero, %s", rx, target)
		}
		return
	}
	// Canonical zero/one comparisons: use the compressed zero-register
	// branches and drop the materialized constant. In particular unsigned
	// x < 1 is x == 0 and x != 0 covers the common countdown loop test.
	if x.Kind == OpndReg && y.Kind == OpndImm {
		imm := y.Imm
		if imm == 0 {
			rx := g.loadReg(x, "t0")
			switch cond {
			case CmpEq:
				g.E("beq %s, zero, %s", rx, target)
			case CmpNe:
				g.E("bne %s, zero, %s", rx, target)
			case CmpLt:
				if !unsigned {
					g.E("blt %s, zero, %s", rx, target)
				}
			case CmpGe:
				if unsigned {
					g.E("j %s", target)
				} else {
					g.E("bge %s, zero, %s", rx, target)
				}
			case CmpGt:
				if unsigned {
					g.E("bne %s, zero, %s", rx, target)
				} else {
					g.E("blt zero, %s, %s", rx, target)
				}
			case CmpLe:
				if unsigned {
					g.E("beq %s, zero, %s", rx, target)
				} else {
					g.E("bge zero, %s, %s", rx, target)
				}
			}
			return
		}
		if unsigned && imm == 1 {
			rx := g.loadReg(x, "t0")
			switch cond {
			case CmpLt:
				g.E("beq %s, zero, %s", rx, target)
				return
			case CmpGe:
				g.E("bne %s, zero, %s", rx, target)
				return
			}
		}
	}
	rx := g.loadReg(x, "t0")
	ry := g.loadReg(y, "t1")
	slt := "blt"
	ge := "bge"
	if unsigned {
		slt = "bltu"
		ge = "bgeu"
	}
	switch cond {
	case CmpEq:
		g.E("beq %s, %s, %s", rx, ry, target)
	case CmpNe:
		g.E("bne %s, %s, %s", rx, ry, target)
	case CmpLt:
		g.E("%s %s, %s, %s", slt, rx, ry, target)
	case CmpGe:
		g.E("%s %s, %s, %s", ge, rx, ry, target)
	case CmpGt:
		g.E("%s %s, %s, %s", slt, ry, rx, target)
	case CmpLe:
		g.E("%s %s, %s, %s", ge, ry, rx, target)
	}
}

func (g *rvGen) emitValueBranch(cond Operand, thenBlk, elseBlk, nextBlk int) {
	thenL := g.blockLabel(thenBlk)
	elseL := g.blockLabel(elseBlk)
	if cond.Kind == OpndImm {
		dst := elseBlk
		if cond.Imm != 0 {
			dst = thenBlk
		}
		if dst != nextBlk {
			g.E("j %s", g.blockLabel(dst))
		}
		return
	}
	if thenBlk == elseBlk {
		if thenBlk != nextBlk {
			g.E("j %s", thenL)
		}
		return
	}
	rc := g.loadReg(cond, "t0")
	if thenBlk == nextBlk {
		g.E("beq %s, zero, %s", rc, elseL)
		return
	}
	if elseBlk == nextBlk {
		g.E("bne %s, zero, %s", rc, thenL)
		return
	}
	g.E("beq %s, zero, %s", rc, elseL)
	g.E("j %s", thenL)
}

func isArgRegName(name string) bool {
	return len(name) == 2 && name[0] == 'a' && name[1] >= '0' && name[1] <= '7'
}

// emitArgs loads call arguments into a0..a7. Direct moves from non-argument
// registers, immediates and spill slots cannot clobber an argument register
// source, so they are emitted in a deferred phase after all argument-register
// shifts are resolved as a parallel copy (using t0 to break cycles).
func (g *rvGen) emitArgs(args []Operand) {
	type copyPair struct{ dst, src string }
	var pending []copyPair
	type deferredArg struct {
		dst string
		op  Operand
	}
	var deferred []deferredArg
	for i, a := range args {
		if i >= 8 {
			g.errf("more than 8 call arguments")
			return
		}
		target := fmt.Sprintf("a%d", i)
		if a.Kind == OpndImm {
			deferred = append(deferred, deferredArg{dst: target, op: a})
			continue
		}
		if c, ok := g.alloc.Color[a.Reg]; ok {
			reg := g.regName(c)
			if isArgRegName(reg) {
				if reg != target {
					pending = append(pending, copyPair{dst: target, src: reg})
				}
				continue
			}
			deferred = append(deferred, deferredArg{dst: target, op: a})
			continue
		}
		if _, ok := g.alloc.SpillSlot[a.Reg]; ok {
			deferred = append(deferred, deferredArg{dst: target, op: a})
			continue
		}
		g.errf("call argument vreg %d unallocated", a.Reg)
		return
	}
	const tmp = "t0"
	for len(pending) > 0 {
		progress := false
		for i := 0; i < len(pending); i++ {
			c := pending[i]
			needed := false
			for j := range pending {
				if j != i && pending[j].src == c.dst {
					needed = true
					break
				}
			}
			if !needed {
				g.E("mv %s, %s", c.dst, c.src)
				pending = append(pending[:i], pending[i+1:]...)
				progress = true
				break
			}
		}
		if progress {
			continue
		}
		c := pending[0]
		g.E("mv %s, %s", tmp, c.dst)
		for j := range pending {
			if pending[j].src == c.dst {
				pending[j].src = tmp
			}
		}
	}
	for _, d := range deferred {
		if d.op.Kind == OpndImm {
			g.li(d.dst, d.op.Imm)
			continue
		}
		if c, ok := g.alloc.Color[d.op.Reg]; ok {
			reg := g.regName(c)
			if reg != d.dst {
				g.E("mv %s, %s", d.dst, reg)
			}
		} else if slot, ok := g.alloc.SpillSlot[d.op.Reg]; ok {
			if rd, rem := g.remat[d.op.Reg]; rem {
				g.emitRemat(d.dst, rd)
			} else {
				g.E("lw %s, %d(sp)", d.dst, g.spillOff(slot))
			}
		}
	}
}

// emitCallArgs stages up to 16 arguments: a0..a7 in registers, any remaining
// arguments in the standard RV32 outgoing stack area. It returns the temporary
// stack allocation that the caller must release after the call.
func (g *rvGen) emitCallArgs(args []Operand) int {
	if len(args) <= 8 {
		g.emitArgs(args)
		return 0
	}
	extra := len(args) - 8
	alloc := (extra*4 + 15) &^ 15
	g.E("addi sp, sp, -%d", alloc)
	g.spBias = alloc
	for i := 8; i < len(args); i++ {
		r := g.loadReg(args[i], "t0")
		g.E("sw %s, %d(sp)", r, (i-8)*4)
	}
	g.emitArgs(args[:8])
	return alloc
}

func (g *rvGen) emitCall(in *Instr) {
	alloc := g.emitCallArgs(in.Args)
	if g.err != nil {
		return
	}
	g.E("call %s", in.FuncName)
	if alloc != 0 {
		g.E("addi sp, sp, %d", alloc)
		g.spBias = 0
	}
	if in.Dst >= 0 {
		if c, ok := g.alloc.Color[in.Dst]; ok {
			if g.regName(c) != "a0" {
				g.E("mv %s, a0", g.regName(c))
			}
		} else if slot, ok := g.alloc.SpillSlot[in.Dst]; ok {
			g.E("sw a0, %d(sp)", g.spillOff(slot))
		} else {
			g.errf("call result vreg %d unallocated", in.Dst)
		}
	}
}

func (g *rvGen) emitCallIndirect(in *Instr) {
	// Prefer calling a callee already in a callee-saved s register directly:
	// argument setup only writes a0..a7 and t0, so s registers survive it and
	// the common function-pointer call avoids a copy into t3. Other locations
	// (including argument registers that setup may overwrite) still stage
	// the target in t3.
	target := "t3"
	if in.X.Kind == OpndReg {
		if c, ok := g.alloc.Color[in.X.Reg]; ok {
			rn := g.regName(c)
			if strings.HasPrefix(rn, "s") {
				target = rn
			}
		}
	}
	if target == "t3" {
		g.loadInto("t3", in.X)
	}
	alloc := g.emitCallArgs(in.Args)
	if g.err != nil {
		return
	}
	g.E("jalr ra, 0(%s)", target)
	if alloc != 0 {
		g.E("addi sp, sp, %d", alloc)
		g.spBias = 0
	}
	if in.Dst >= 0 {
		if c, ok := g.alloc.Color[in.Dst]; ok {
			if g.regName(c) != "a0" {
				g.E("mv %s, a0", g.regName(c))
			}
		} else if slot, ok := g.alloc.SpillSlot[in.Dst]; ok {
			g.E("sw a0, %d(sp)", g.spillOff(slot))
		} else {
			g.errf("call result vreg %d unallocated", in.Dst)
		}
	}
}

func (g *rvGen) emitAddrFunc(in *Instr) {
	dreg, spilled := g.destTarget(in.Dst)
	if g.tinyosPIE {
		g.emitPCAddr(dreg, in.SymName)
	} else {
		g.E("lui %s, %%hi(%s)", dreg, in.SymName)
		g.E("addi %s, %s, %%lo(%s)", dreg, dreg, in.SymName)
	}
	g.finishDest(in.Dst, spilled)
}

func symOff(name string, off int64) string {
	if off == 0 {
		return name
	}
	if off > 0 {
		return fmt.Sprintf("%s+%d", name, off)
	}
	return fmt.Sprintf("%s%d", name, off)
}

func (g *rvGen) emitLoadArray(dreg, name string, word int, index Operand) {
	baseOff := g.globalOff[word]
	base := g.baseReg()
	if index.Kind == OpndImm {
		total := int64(baseOff) + int64(index.Imm)*4
		if fits12(total) {
			g.E("lw %s, %d(%s)", dreg, total, base)
		} else {
			g.li("t3", int32(total))
			g.E("add t3, %s, t3", base)
			g.E("lw %s, 0(t3)", dreg)
		}
		return
	}
	ridx := g.loadReg(index, "t1")
	at := g.addrTmp()
	if fits12(int64(baseOff)) {
		g.emitScaled4Add(at, ridx, base)
		g.E("lw %s, %d(%s)", dreg, baseOff, at)
		return
	}
	g.li("t3", int32(baseOff))
	g.emitScaled4Add(at, ridx, base)
	g.E("add %s, %s, t3", at, at)
	g.E("lw %s, 0(%s)", dreg, at)
}

func (g *rvGen) emitStoreArray(name string, word int, index, val Operand) {
	rval := g.loadReg(val, "t0")
	baseOff := g.globalOff[word]
	base := g.baseReg()
	if index.Kind == OpndImm {
		total := int64(baseOff) + int64(index.Imm)*4
		if fits12(total) {
			g.E("sw %s, %d(%s)", rval, total, base)
		} else {
			g.li("t3", int32(total))
			g.E("add t3, %s, t3", base)
			g.E("sw %s, 0(t3)", rval)
		}
		return
	}
	ridx := g.loadReg(index, "t1")
	at := g.addrTmp()
	if fits12(int64(baseOff)) {
		g.emitScaled4Add(at, ridx, base)
		g.E("sw %s, %d(%s)", rval, baseOff, at)
		return
	}
	g.li("t3", int32(baseOff))
	g.emitScaled4Add(at, ridx, base)
	g.E("add %s, %s, t3", at, at)
	g.E("sw %s, 0(%s)", rval, at)
}

// emitScaled4Add computes dst = base + index*4 in at most two instructions.
func (g *rvGen) emitScaled4Add(dst, index, base string) {
	if g.zba {
		g.E("sh2add %s, %s, %s", dst, index, base)
		return
	}
	g.E("slli %s, %s, 2", dst, index)
	g.E("add %s, %s, %s", dst, dst, base)
}
