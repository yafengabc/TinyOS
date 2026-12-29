package compiler

import (
	"fmt"
	"sort"
	"strings"
)

const (
	armGlobalBaseData = "__arm_gbase_data"
	armGlobalBaseBss  = "__arm_gbase_bss"
)

type armGlobalLayout struct {
	mergedData, mergedBss []*GlobalVar
	offData, offBss       map[string]int
	otherData, otherBss   []*GlobalVar
	otherRO               []*GlobalVar
	baseBySym             map[string]string
	offBySym              map[string]int
	maxAlignData          int
	maxAlignBss           int
}

func armPackGlobals(list []*GlobalVar, refs map[string]int, base string,
	baseBySym map[string]string, offBySym map[string]int) (merged, rest []*GlobalVar, offs map[string]int, maxAlign int) {
	offs = map[string]int{}
	var cand []*GlobalVar
	for _, gl := range list {
		sz := gl.Size
		if len(gl.Init) > sz {
			sz = len(gl.Init)
		}
		al := gl.Align
		if al < 1 {
			al = 1
		}
		if sz > 0 && sz <= 512 && al <= 256 && refs[gl.Name] > 0 {
			cand = append(cand, gl)
		} else {
			rest = append(rest, gl)
		}
	}
	sort.SliceStable(cand, func(i, j int) bool {
		if refs[cand[i].Name] != refs[cand[j].Name] {
			return refs[cand[i].Name] > refs[cand[j].Name]
		}
		ai, aj := maxInt(cand[i].Align, 1), maxInt(cand[j].Align, 1)
		if ai != aj {
			return ai > aj
		}
		return cand[i].Name < cand[j].Name
	})
	off := 0
	for _, gl := range cand {
		al := maxInt(gl.Align, 1)
		sz := gl.Size
		if len(gl.Init) > sz {
			sz = len(gl.Init)
		}
		noff := (off + al - 1) &^ (al - 1)
		if noff+sz > 4096 {
			rest = append(rest, gl)
			continue
		}
		offs[gl.Name] = noff
		off = noff + sz
		merged = append(merged, gl)
		baseBySym[gl.Name] = base
		offBySym[gl.Name] = noff
		if al > maxAlign {
			maxAlign = al
		}
	}
	if maxAlign < 4 {
		maxAlign = 4
	}
	return
}

func layoutARMGlobals(m *Module) *armGlobalLayout {
	lay := &armGlobalLayout{
		offData: map[string]int{}, offBss: map[string]int{},
		baseBySym: map[string]string{}, offBySym: map[string]int{},
	}
	refs := map[string]int{}
	for _, fn := range m.Funcs {
		for _, blk := range fn.Blocks {
			for i := range blk.Instrs {
				in := &blk.Instrs[i]
				if in.Op == OpAddrGlobal {
					refs[in.SymName]++
				}
			}
		}
	}
	var data, bss []*GlobalVar
	for _, gl := range m.Globals {
		if gl.Extern {
			continue
		}
		switch {
		case gl.ReadOnly:
			lay.otherRO = append(lay.otherRO, gl)
		case len(gl.Init) == 0:
			bss = append(bss, gl)
		default:
			data = append(data, gl)
		}
	}
	lay.mergedData, lay.otherData, lay.offData, lay.maxAlignData =
		armPackGlobals(data, refs, armGlobalBaseData, lay.baseBySym, lay.offBySym)
	lay.mergedBss, lay.otherBss, lay.offBss, lay.maxAlignBss =
		armPackGlobals(bss, refs, armGlobalBaseBss, lay.baseBySym, lay.offBySym)
	return lay
}

// fuseARMFlatGlobals rewrites address-taken-but-only-directly-dereferenced
// merged globals into base-register + offset loads/stores. The base address is
// materialized once in the entry block so the allocator can keep it in a
// callee-saved register (or one spill slot) across the whole function.
func armFlatOffsetFits(off int64, width int, thumb1 bool) bool {
	if off < 0 {
		return false
	}
	if !thumb1 {
		return off <= 4095
	}
	switch width {
	case 1:
		return off <= 31
	case 2:
		return off <= 62 && off%2 == 0
	case 4:
		return off <= 124 && off%4 == 0
	}
	return false
}

func fuseARMFlatGlobals(fn *Func, baseBySym map[string]string, offBySym map[string]int, minUses int, thumb1 bool) {
	if len(baseBySym) == 0 {
		return
	}
	type cand struct {
		base string
		off  int
	}
	candMap := map[int]cand{}
	for _, blk := range fn.Blocks {
		for i := range blk.Instrs {
			in := &blk.Instrs[i]
			if in.Op != OpAddrGlobal || in.Dst < 0 {
				continue
			}
			base, ok := baseBySym[in.SymName]
			if !ok {
				continue
			}
			candMap[in.Dst] = cand{base: base, off: offBySym[in.SymName]}
		}
	}
	if len(candMap) == 0 {
		return
	}
	unsafe := map[int]bool{}
	xuses := map[int]int{}
	for _, blk := range fn.Blocks {
		for i := range blk.Instrs {
			in := &blk.Instrs[i]
			if in.Op == OpAddrGlobal {
				continue
			}
			directLoadStore := false
			if (in.Op == OpLoad || in.Op == OpStore) && in.X.Kind == OpndReg {
				if c, ok := candMap[in.X.Reg]; ok && c.base != "" {
					total := int64(in.Offset) + int64(c.off)
					if armFlatOffsetFits(total, in.Width, thumb1) {
						directLoadStore = true
						xuses[in.X.Reg]++
					}
				}
			}
			in.eachUseRO(func(op Operand) {
				if op.Kind != OpndReg {
					return
				}
				if _, ok := candMap[op.Reg]; !ok {
					return
				}
				if directLoadStore && op == in.X {
					return
				}
				unsafe[op.Reg] = true
			})
		}
	}
	used := map[int]cand{}
	baseUses := map[string]int{}
	for v, c := range candMap {
		if unsafe[v] {
			continue
		}
		used[v] = c
		baseUses[c.base] += xuses[v]
	}
	needBase := map[string]bool{}
	for v, c := range used {
		if xuses[v] > 0 && baseUses[c.base] < minUses {
			delete(used, v)
			continue
		}
		if xuses[v] > 0 {
			needBase[c.base] = true
		}
	}
	if len(used) == 0 {
		return
	}
	baseVreg := map[string]int{}
	var bases []string
	for b := range needBase {
		bases = append(bases, b)
	}
	sort.Strings(bases)
	var head []Instr
	for _, b := range bases {
		bv := fn.newVReg(Type{Kind: TypeInt})
		baseVreg[b] = bv
		head = append(head, Instr{Op: OpAddrGlobal, Dst: bv, SymName: b})
	}
	entry := fn.Blocks[fn.Entry]
	for _, blk := range fn.Blocks {
		out := make([]Instr, 0, len(blk.Instrs))
		for _, in := range blk.Instrs {
			if in.Op == OpAddrGlobal {
				if _, ok := used[in.Dst]; ok {
					continue
				}
			}
			if (in.Op == OpLoad || in.Op == OpStore) && in.X.Kind == OpndReg {
				if c, ok := used[in.X.Reg]; ok {
					in.X = regOp(baseVreg[c.base])
					in.Offset += int32(c.off)
				}
			}
			out = append(out, in)
		}
		blk.Instrs = out
	}
	if len(head) > 0 {
		entry.Instrs = append(head, entry.Instrs...)
	}
}

func emitARMMergedSection(sb *strings.Builder, sec, flags, kind, base string,
	list []*GlobalVar, offs map[string]int, maxAlign int, nobits bool) {
	if len(list) == 0 {
		return
	}
	fmt.Fprintf(sb, "\n\t.section %s,\"%s\",%s\n", sec, flags, kind)
	if maxAlign > 0 {
		fmt.Fprintf(sb, "\t.balign %d\n", maxAlign)
	}
	fmt.Fprintf(sb, "%s:\n", base)
	cur := 0
	for _, gl := range list {
		off := offs[gl.Name]
		if off > cur {
			fmt.Fprintf(sb, "\t.zero %d\n", off-cur)
			cur = off
		}
		sz := gl.Size
		if len(gl.Init) > sz {
			sz = len(gl.Init)
		}
		fmt.Fprintf(sb, "\t.globl %s\n", gl.Name)
		fmt.Fprintf(sb, "\t.type %s, %%object\n", gl.Name)
		fmt.Fprintf(sb, "\t.size %s, %d\n", gl.Name, sz)
		fmt.Fprintf(sb, "%s:\n", gl.Name)
		if nobits {
			fmt.Fprintf(sb, "\t.zero %d\n", sz)
		} else {
			emitARMGlobalInit(sb, gl, sz)
		}
		cur = off + sz
	}
}

func emitARMGlobalInit(sb *strings.Builder, gl *GlobalVar, sz int) {
	buf := make([]byte, sz)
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

func emitARMGlobalsLayout(sb *strings.Builder, m *Module, lay *armGlobalLayout) {
	if lay == nil {
		return
	}
	emitARMMergedSection(sb, ".data", "aw", "%progbits", armGlobalBaseData,
		lay.mergedData, lay.offData, lay.maxAlignData, false)
	emitARMSection(sb, ".data", "aw", "%progbits", lay.otherData, false)
	emitARMSection(sb, ".rodata", "a", "%progbits", lay.otherRO, false)
	emitARMMergedSection(sb, ".bss", "aw", "%nobits", armGlobalBaseBss,
		lay.mergedBss, lay.offBss, lay.maxAlignBss, true)
	emitARMSection(sb, ".bss", "aw", "%nobits", lay.otherBss, true)
}
