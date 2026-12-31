// Package ld links goc32 objects into the position-independent ELF TinyOS
// loads.  It implements the part of user/user.ld that the build depends on
// (.text, .rodata, .note.tos, .data, .dynamic, .rel/.rela.dyn, .bss), drops
// unreachable sections the way --gc-sections does, and writes an ET_DYN image
// linked at 0.
//
// The kernel relocates the image by adding the load bias to every entry in
// .rel/.rela.dyn, so absolute addresses (ARM literal words, pointer
// initialisers) are emitted as R_ARM_RELATIVE / R_RISCV_RELATIVE.  ARM uses
// the compact 8-byte .rel.dyn form with the addend stored in the target word;
// RISC-V keeps .rela.dyn.
package ld

import (
	"encoding/binary"
	"fmt"
	"os"
	"sort"
	"strings"

	"toscc/internal/obj"
)

const (
	EM_ARM   = 40
	EM_RISCV = 243

	R_RISCV_RELATIVE = 3
	R_ARM_RELATIVE   = 23

	ptLoad    = 1
	ptDynamic = 2
	ptNote    = 4

	pfX = 1
	pfW = 2
	pfR = 4
)

// Options describes the image to produce.
type Options struct {
	Machine  uint16
	Thumb    bool
	RVC      bool
	PadPages bool
	Trim     bool
	Entry    string
	// PadCount, when non-nil, receives the number of 2-byte c.nop page
	// padding instructions inserted by this link (0 when PadPages is off).
	PadCount *int
	// RelaxUnaligned lets call relaxation shrink a call to c.jal/c.j even
	// when that changes the 4-byte alignment of branch targets.  goc32's own
	// native32 output leaves this false; toscc code only needs 2-byte code
	// alignment and matches clang/lld sizes with it true.
	RelaxUnaligned bool
	// RelaxJalToCJ allows an explicit jump relocation (R_RISCV_JAL form, j/jal)
	// to shrink to c.j/c.jal.  lld does not shrink these explicit jumps, while
	// goc32's linker historically has; native32 keeps the default true.
	RelaxJalToCJ *bool
}

type symRef struct {
	obj *obj.Object
	sym *obj.Sym
}

type piece struct {
	o   *obj.Object
	sec *obj.Sec
	grp group
}

type group int

const (
	gText group = iota
	gRo
	gNote
	gData
	gBss
	gDiscard
)

func classify(name string) group {
	switch {
	case name == ".text" || strings.HasPrefix(name, ".text."):
		return gText
	case strings.HasPrefix(name, ".rodata"):
		return gRo
	case name == ".note.tos":
		return gNote
	case name == ".data" || strings.HasPrefix(name, ".data.") ||
		strings.HasPrefix(name, ".got") ||
		name == ".rvdata" || strings.HasPrefix(name, ".rvdata") ||
		name == ".rvneg" || strings.HasPrefix(name, ".rvneg"):
		return gData
	case name == ".bss" || strings.HasPrefix(name, ".bss.") ||
		name == ".rvbss2" || strings.HasPrefix(name, ".rvbss2"):
		return gBss
	}
	return gDiscard
}

// Link performs the whole link in one call.  It returns the ELF file bytes.
func Link(objs []*obj.Object, opt Options) ([]byte, error) {
	globals := map[string]*obj.Sym{}
	for _, o := range objs {
		for _, s := range o.Syms {
			if s.Global && s.Sec != nil {
				globals[s.Name] = s
			}
		}
	}
	resolve := func(o *obj.Object, name string) (*obj.Sym, error) {
		if s, ok := o.Syms[name]; ok && s.Sec != nil {
			return s, nil
		}
		if s, ok := globals[name]; ok {
			return s, nil
		}
		return nil, fmt.Errorf("%s: undefined symbol %q", o.Path, name)
	}

	// ---- reachability, the --gc-sections equivalent -----------------------
	live := map[*obj.Sec]bool{}
	var mark func(p *piece)
	var pieces []piece
	for _, o := range objs {
		for _, s := range o.Secs {
			g := classify(s.Name)
			if g == gDiscard {
				continue
			}
			pieces = append(pieces, piece{o: o, sec: s, grp: g})
		}
	}
	owner := map[*obj.Sec]*obj.Object{}
	for _, p := range pieces {
		owner[p.sec] = p.o
	}
	mark = func(p *piece) {
		if p == nil || p.grp == gDiscard || live[p.sec] {
			return
		}
		live[p.sec] = true
		for _, r := range p.sec.Relocs {
			s, err := resolve(p.o, r.Sym)
			if err == nil && s.Sec != nil {
				mark(&piece{o: owner[s.Sec], sec: s.Sec, grp: classify(s.Sec.Name)})
			}
			if r.Sym2 != "" {
				s2, err2 := resolve(p.o, r.Sym2)
				if err2 == nil && s2.Sec != nil {
					mark(&piece{o: owner[s2.Sec], sec: s2.Sec, grp: classify(s2.Sec.Name)})
				}
			}
		}
	}
	if es, ok := globals[opt.Entry]; ok {
		mark(&piece{o: owner[es.Sec], sec: es.Sec, grp: classify(es.Sec.Name)})
	} else {
		return nil, fmt.Errorf("entry symbol %q is not defined", opt.Entry)
	}
	for _, p := range pieces {
		if p.grp == gNote {
			mark(&p)
		}
	}
	if !live[globals[opt.Entry].Sec] {
		return nil, fmt.Errorf("entry section was collected")
	}

	// ---- order the pieces the way user.ld does ----------------------------
	var text, ro, note, data, bss []piece
	for _, p := range pieces {
		if !live[p.sec] {
			continue
		}
		switch p.grp {
		case gText:
			text = append(text, p)
		case gRo:
			ro = append(ro, p)
		case gNote:
			note = append(note, p)
		case gData:
			data = append(data, p)
		case gBss:
			bss = append(bss, p)
		}
	}
	// *(.text.entry) comes first; the rest keep their input order.
	sort.SliceStable(text, func(i, j int) bool {
		return text[i].sec.Name == ".text.entry" && text[j].sec.Name != ".text.entry"
	})
	// *(.data.rel.ro*) before *(.data*) before *(.got*).  Within each
	// group (and in read-only data and .bss) place the most-aligned objects
	// first so padding between differently aligned globals is only incurred
	// once at the end of the group.  This reduces the load span and therefore
	// the task window without changing any symbol's semantics.
	rank := func(name string) int {
		if strings.HasPrefix(name, ".data.rel.ro") {
			return 0
		}
		if strings.HasPrefix(name, ".got") {
			return 2
		}
		return 1
	}
	sort.SliceStable(data, func(i, j int) bool {
		ri, rj := rank(data[i].sec.Name), rank(data[j].sec.Name)
		if ri != rj {
			return ri < rj
		}
		return max1(data[i].sec.Align) > max1(data[j].sec.Align)
	})
	sort.SliceStable(ro, func(i, j int) bool {
		return max1(ro[i].sec.Align) > max1(ro[j].sec.Align)
	})
	sort.SliceStable(bss, func(i, j int) bool {
		return max1(bss[i].sec.Align) > max1(bss[j].sec.Align)
	})

	align := func(v, a uint32) uint32 {
		if a <= 1 {
			return v
		}
		return (v + a - 1) / a * a
	}

	// RV32 calls start as an auipc+jalr pair (8 bytes) because the assembler
	// cannot know a cross-section target.  Once the sections are placed, any
	// call whose target fits in the 21-bit JAL range is rewritten to a single
	// 4-byte jal.  Shrinking by 4 bytes preserves all instruction alignment;
	// repeat the layout until no more calls become reachable.
	textEnd := uint32(0)
	padTotal := 0
	for attempt := 0; ; attempt++ {
		addr := uint32(0)
		for i := range text {
			addr = align(addr, uint32(max1(text[i].sec.Align)))
			text[i].sec.OutAddr = addr
			addr += uint32(text[i].sec.Size)
		}
		textEnd = addr
		if opt.Machine != EM_RISCV {
			break
		}
		for _, o := range objs {
			for _, s := range o.Syms {
				if s.Sec != nil {
					s.Addr = s.Sec.OutAddr + uint32(s.Value)
				}
			}
		}
		relaxJal := true
		if opt.RelaxJalToCJ != nil {
			relaxJal = *opt.RelaxJalToCJ
		}
		changed, err := relaxRV32Calls(text, resolve, opt.RVC, opt.RelaxUnaligned, relaxJal)
		if err != nil {
			return nil, err
		}
		if !changed && opt.PadPages && opt.RVC {
			padded, pads, err := padRV32Pages(text, resolve)
			if err != nil {
				return nil, err
			}
			changed = padded
			padTotal += pads
		}
		if !changed {
			break
		}
		if attempt >= 256 {
			return nil, fmt.Errorf("RV32 call relaxation/page padding did not converge")
		}
	}

	if opt.PadCount != nil {
		*opt.PadCount = padTotal
	}
	addr := align(textEnd, 16)
	roStart := addr
	for i := range ro {
		addr = align(addr, uint32(max1(ro[i].sec.Align)))
		ro[i].sec.OutAddr = addr
		addr += uint32(ro[i].sec.Size)
	}
	for i := range note {
		addr = align(addr, 4)
		note[i].sec.OutAddr = addr
		addr += uint32(note[i].sec.Size)
	}
	roEnd := addr

	addr = align(addr, 32)
	dataStart := addr
	for i := range data {
		addr = align(addr, uint32(max1(data[i].sec.Align)))
		data[i].sec.OutAddr = addr
		addr += uint32(data[i].sec.Size)
	}
	dataEnd := addr

	// Count the absolute words first: their number decides the size of
	// .rel/.rela.dyn, and .bss starts after it.
	ndyn := 0
	for _, p := range pieces {
		if !live[p.sec] {
			continue
		}
		for _, r := range p.sec.Relocs {
			if r.Kind == obj.Abs32 {
				ndyn++
			}
		}
	}
	useRel := opt.Machine == EM_ARM
	relEntSize := uint32(12)
	if useRel {
		relEntSize = 8
	}
	dynSize := uint32(0)
	relaSize := uint32(0)
	if ndyn > 0 {
		if useRel {
			// DT_REL, DT_RELSZ, DT_NULL.  The kernel defaults RELENT to 8.
			dynSize = 3 * 8
		} else {
			dynSize = 4 * 8
		}
		relaSize = uint32(ndyn) * relEntSize
	}
	addr = align(addr, 4)
	dynAddr := addr
	addr += dynSize
	addr = align(addr, 4)
	relaAddr := addr
	addr += relaSize
	addr = align(addr, 16)
	bssAddr := addr
	for i := range bss {
		addr = align(addr, uint32(max1(bss[i].sec.Align)))
		bss[i].sec.OutAddr = addr
		addr += uint32(bss[i].sec.Size)
	}
	bssEnd := addr

	// ---- symbol addresses -------------------------------------------------
	if os.Getenv("GOC32_MAP") != "" {
		for _, p := range pieces {
			if !live[p.sec] {
				continue
			}
			fmt.Printf("map %-28s %06x %5d  %s\n", p.sec.Name, p.sec.OutAddr, p.sec.Size, p.o.Path)
		}
	}
	for _, o := range objs {
		for _, s := range o.Syms {
			if s.Sec == nil {
				continue
			}
			s.Addr = s.Sec.OutAddr + uint32(s.Value)
			if opt.Thumb && s.Func && s.Sec.Flags&obj.SHF_EXECINSTR != 0 {
				s.Addr |= 1
			}
		}
	}

	// ---- relocations ------------------------------------------------------
	var dyn []struct {
		off    uint32
		typ    uint32
		addend uint32
	}
	rel := uint32(R_RISCV_RELATIVE)
	if opt.Machine == EM_ARM {
		rel = R_ARM_RELATIVE
	}
	for _, p := range pieces {
		if !live[p.sec] || p.sec.Type == obj.SHT_NOBITS {
			continue
		}
		for _, r := range p.sec.Relocs {
			s, err := resolve(p.o, r.Sym)
			if err != nil {
				return nil, err
			}
			S := int64(s.Addr)
			P := int64(p.sec.OutAddr) + int64(r.Off)
			switch r.Kind {
			case obj.Abs32:
				val := uint32(S + r.Addend)
				if err := put32(p.sec, r.Off, val); err != nil {
					return nil, fmt.Errorf("%s: %v", p.o.Path, err)
				}
				dyn = append(dyn, struct {
					off    uint32
					typ    uint32
					addend uint32
				}{uint32(P), rel, val})
			case obj.ARMPCRelWord:
				// P is the address of the literal word, which equals the PC
				// value read by the paired `add rX, pc` instruction.
				val := uint32(S + r.Addend - P)
				if err := put32(p.sec, r.Off, val); err != nil {
					return nil, fmt.Errorf("%s: %v", p.o.Path, err)
				}
			case obj.RVPCRel, obj.RVCall:
				delta := S + r.Addend - P
				hi := (delta + 0x800) >> 12
				lo := delta - hi<<12
				i0, err := get32(p.sec, r.Off)
				if err != nil {
					return nil, err
				}
				i1, err := get32(p.sec, r.Off+4)
				if err != nil {
					return nil, err
				}
				i0 = i0&0x00000fff | uint32(hi&0xfffff)<<12
				i1 = i1&0x000fffff | uint32(lo&0xfff)<<20
				if err := put32(p.sec, r.Off, i0); err != nil {
					return nil, err
				}
				if err := put32(p.sec, r.Off+4, i1); err != nil {
					return nil, err
				}
			case obj.RVJal:
				i0, err := get32(p.sec, r.Off)
				if err != nil {
					return nil, err
				}
				rd := (i0 >> 7) & 0x1f
				off := S + r.Addend - P
				if err := put32(p.sec, r.Off, encJ(off, rd)); err != nil {
					return nil, err
				}
			case obj.RVBranch:
				i0, err := get32(p.sec, r.Off)
				if err != nil {
					return nil, err
				}
				rs1 := (i0 >> 15) & 0x1f
				rs2 := (i0 >> 20) & 0x1f
				f3 := (i0 >> 12) & 7
				off := S + r.Addend - P
				if err := put32(p.sec, r.Off, encB(off, rs2, rs1, f3)); err != nil {
					return nil, err
				}
			case obj.RVCJ:
				i0, err := get16(p.sec, r.Off)
				if err != nil {
					return nil, err
				}
				f3 := uint16(i0>>13) & 7
				off := S + r.Addend - P
				if off < -2048 || off > 2046 || off%2 != 0 {
					return nil, fmt.Errorf("%s: RVC jump to %s out of range", p.o.Path, r.Sym)
				}
				if err := put16(p.sec, r.Off, encCJ(off, f3)); err != nil {
					return nil, err
				}
			case obj.RVCB:
				i0, err := get16(p.sec, r.Off)
				if err != nil {
					return nil, err
				}
				f3 := uint32((i0 >> 13) & 7)
				rs1 := uint32((i0 >> 7) & 7)
				off := S + r.Addend - P
				if off < -256 || off > 254 || off%2 != 0 {
					return nil, fmt.Errorf("%s: RVC branch to %s out of range", p.o.Path, r.Sym)
				}
				if err := put16(p.sec, r.Off, encCB(off, rs1, f3)); err != nil {
					return nil, err
				}
			case obj.RVPCRelHi:
				if r.Off2 < 0 {
					return nil, fmt.Errorf("%s: %%pcrel_hi at %d has no matching %%pcrel_lo", p.o.Path, r.Off)
				}
				delta := S + r.Addend - P
				hi := (delta + 0x800) >> 12
				lo := delta - hi<<12
				i0, err := get32(p.sec, r.Off)
				if err != nil {
					return nil, err
				}
				if err := put32(p.sec, r.Off, i0&0x00000fff|uint32(hi&0xfffff)<<12); err != nil {
					return nil, err
				}
				i1, err := get32(p.sec, r.Off2)
				if err != nil {
					return nil, err
				}
				switch i1 & 0x7f {
				case 0x23: // S-type store
					i1 = i1&0x01fff07f | uint32(lo&0xfe0)<<20 | uint32(lo&0x1f)<<7
				default: // I-type addi / load
					i1 = i1&0x000fffff | uint32(lo&0xfff)<<20
				}
				if err := put32(p.sec, r.Off2, i1); err != nil {
					return nil, err
				}
			case obj.RV16Diff:
				s2, err := resolve(p.o, r.Sym2)
				if err != nil {
					return nil, err
				}
				off := S - int64(s2.Addr) + r.Addend
				if off < -32768 || off > 32767 {
					return nil, fmt.Errorf("%s: 16-bit symbol difference %s-%s out of range", p.o.Path, r.Sym, r.Sym2)
				}
				if err := put16(p.sec, r.Off, uint16(int16(off))); err != nil {
					return nil, err
				}
			case obj.RV32Diff:
				s2, err := resolve(p.o, r.Sym2)
				if err != nil {
					return nil, err
				}
				val := uint32(S - int64(s2.Addr) + r.Addend)
				if err := put32(p.sec, r.Off, val); err != nil {
					return nil, err
				}
			case obj.RVTblOff:
				off := S + r.Addend - P
				if off < -32768 || off > 32767 || off%2 != 0 {
					return nil, fmt.Errorf("%s: rv32 jump table target %s out of range", p.o.Path, r.Sym)
				}
				if err := put16(p.sec, r.Off, uint16(int16(off))); err != nil {
					return nil, err
				}
			case obj.ARMTBH:
				off := S + r.Addend - P
				if off < 0 || off > 0x1fffe || off%2 != 0 {
					return nil, fmt.Errorf("%s: tbh table target %s out of range", p.o.Path, r.Sym)
				}
				if err := put16(p.sec, r.Off, uint16(off/2)); err != nil {
					return nil, err
				}
			case obj.ARMBl, obj.ARMB:
				off := (S &^ 1) + r.Addend - (P + 4)
				a, b, err := encThumbBL(off)
				if err != nil {
					return nil, fmt.Errorf("%s: %v", p.o.Path, err)
				}
				if r.Kind == obj.ARMB {
					// B.W T4 has the same immediate split as BL, but its
					// second halfword base is 10 J1 1 J2 instead of 11 J1 1 J2.
					b &^= 0x4000
				}
				if err := put16(p.sec, r.Off, a); err != nil {
					return nil, err
				}
				if err := put16(p.sec, r.Off+2, b); err != nil {
					return nil, err
				}
			}
		}
	}

	// ---- .dynamic and .rel/.rela.dyn ------------------------------------
	var dynBytes, relaBytes []byte
	if ndyn > 0 {
		var dyntab []struct{ tag, val uint32 }
		if useRel {
			dyntab = []struct{ tag, val uint32 }{
				{17, relaAddr}, // DT_REL
				{18, relaSize}, // DT_RELSZ
				{0, 0},         // DT_NULL
			}
		} else {
			dyntab = []struct{ tag, val uint32 }{
				{7, relaAddr}, // DT_RELA
				{8, relaSize}, // DT_RELASZ
				{9, 12},       // DT_RELAENT
				{0, 0},        // DT_NULL
			}
		}
		for _, e := range dyntab {
			dynBytes = append(dynBytes, u32(e.tag)...)
			dynBytes = append(dynBytes, u32(e.val)...)
		}
		if len(dyn) != ndyn {
			return nil, fmt.Errorf("internal: %d relocations, expected %d", len(dyn), ndyn)
		}
		for _, e := range dyn {
			relaBytes = append(relaBytes, u32(e.off)...)
			relaBytes = append(relaBytes, u32(e.typ)...)
			if !useRel {
				relaBytes = append(relaBytes, u32(e.addend)...)
			}
		}
	}

	// ---- build section blobs ---------------------------------------------
	roBytes := make([]byte, roEnd-roStart)
	for _, p := range ro {
		off := p.sec.OutAddr - roStart
		copy(roBytes[off:], p.sec.Data)
	}
	for _, p := range note {
		off := p.sec.OutAddr - roStart
		copy(roBytes[off:], p.sec.Data)
	}
	dataLast := relaAddr + relaSize
	if dataLast < dynAddr+dynSize {
		dataLast = dynAddr + dynSize
	}
	if dataLast < dataEnd {
		dataLast = dataEnd
	}
	dataBytes := make([]byte, dataLast-dataStart)
	for _, p := range data {
		off := p.sec.OutAddr - dataStart
		copy(dataBytes[off:], p.sec.Data)
	}
	if dynSize > 0 {
		copy(dataBytes[dynAddr-dataStart:], dynBytes)
		copy(dataBytes[relaAddr-dataStart:], relaBytes)
	}
	bssSize := bssEnd - bssAddr

	// ---- ELF writing ------------------------------------------------------
	machine := opt.Machine
	var flags uint32
	if machine == EM_ARM {
		flags = 0x05000200 // EABI version 5, soft-float ABI
	} else if machine == EM_RISCV && opt.RVC {
		flags = 1 // EF_RISCV_RVC
	}
	entry := globals[opt.Entry].Addr

	phnum := 1
	hasRo := roEnd > roStart
	hasData := dataLast > dataStart || bssSize > 0
	hasNote := len(note) > 0
	hasDyn := ndyn > 0
	if hasRo {
		phnum++
	}
	if hasData {
		phnum++
	}
	if hasNote {
		phnum++
	}
	if hasDyn {
		phnum++
	}

	hdrsize := uint32(52 + phnum*32)
	textSize := textEnd
	offText := align(hdrsize, 16)
	offRo := align(max32(offText+textSize, roStart), 16)
	offData := align(max32(offRo+uint32(len(roBytes)), dataStart), 16)

	// Place .shstrtab and the section headers after everything else.
	fileEnd := offData + uint32(len(dataBytes))

	// The note blob is whatever .note.tos sections the link kept; they are
	// contiguous at the end of the read-only band.
	noteStart, noteSize := uint32(0), uint32(0)
	if len(note) > 0 {
		noteStart = note[0].sec.OutAddr
		noteSize = roEnd - noteStart
	}
	noteFileOff := offRo + (noteStart - roStart)
	roDataEnd := roStart
	if len(ro) > 0 {
		last := ro[len(ro)-1].sec
		roDataEnd = last.OutAddr + uint32(last.Size)
	}

	// Section header indices for the sections that exist.
	type shdr struct {
		name            string
		typ, flags      uint32
		addr, off, size uint32
		entsize         uint32
	}
	var shdrs []shdr
	add := func(s shdr) {
		if s.typ == 0 {
			s.typ = 1
		}
		shdrs = append(shdrs, s)
	}
	if textSize > 0 {
		add(shdr{name: ".text", typ: 1, flags: 2 | 4, addr: 0, off: offText, size: textSize})
	}
	if len(ro) > 0 {
		add(shdr{name: ".rodata", typ: 1, flags: 2, addr: roStart, off: offRo, size: roDataEnd - roStart})
	}
	if hasNote {
		// The note lives inside the read-only blob; its own header is only
		// for tools.
		add(shdr{name: ".note.tos", typ: 7, flags: 2, addr: noteStart, off: noteFileOff, size: noteSize})
	}
	if dataEnd > dataStart {
		add(shdr{name: ".data", typ: 1, flags: 3, addr: dataStart, off: offData, size: dataEnd - dataStart})
	}
	relSecName := ".rela.dyn"
	relSecType := uint32(4)
	if useRel {
		relSecName = ".rel.dyn"
		relSecType = 9
	}
	if hasDyn {
		add(shdr{name: ".dynamic", typ: 6, flags: 3, addr: dynAddr, off: offData + (dynAddr - dataStart), size: dynSize, entsize: 8})
		add(shdr{name: relSecName, typ: relSecType, flags: 2, addr: relaAddr, off: offData + (relaAddr - dataStart), size: relaSize, entsize: relEntSize})
	}
	if bssSize > 0 {
		add(shdr{name: ".bss", typ: 8, flags: 3, addr: bssAddr, size: bssSize})
	}

	shnames := []string{"", ".text", ".rodata", ".note.tos", ".data", ".dynamic", relSecName, ".bss", ".shstrtab"}
	var shstr []byte
	shoff := make([]uint32, len(shnames))
	for i, n := range shnames {
		shoff[i] = uint32(len(shstr))
		shstr = append(shstr, []byte(n)...)
		shstr = append(shstr, 0)
	}
	shTableOff := align(fileEnd, 4)
	shstrIdx := len(shdrs) + 1
	shnum := shstrIdx + 1
	shstrFileOff := shTableOff + uint32(shnum*40)
	total := shstrFileOff + uint32(len(shstr))

	// The section header table order: null, then the sections we added, then
	// .shstrtab.  index(shdrs[i]) = i+1.
	nameOff := func(n string) uint32 {
		for i, s := range shnames {
			if s == n {
				return shoff[i]
			}
		}
		return 0
	}

	buf := make([]byte, total)

	// ELF header.
	copy(buf[0:], []byte{0x7f, 'E', 'L', 'F', 1, 1, 1})
	binary.LittleEndian.PutUint16(buf[16:], 3) // ET_DYN
	binary.LittleEndian.PutUint16(buf[18:], machine)
	binary.LittleEndian.PutUint32(buf[20:], 1)
	binary.LittleEndian.PutUint32(buf[24:], entry)
	binary.LittleEndian.PutUint32(buf[28:], 52)
	binary.LittleEndian.PutUint32(buf[32:], shTableOff)
	binary.LittleEndian.PutUint32(buf[36:], flags)
	binary.LittleEndian.PutUint16(buf[40:], 52)
	binary.LittleEndian.PutUint16(buf[42:], 32)
	binary.LittleEndian.PutUint16(buf[44:], uint16(phnum))
	binary.LittleEndian.PutUint16(buf[46:], 40)
	binary.LittleEndian.PutUint16(buf[48:], uint16(shnum))
	binary.LittleEndian.PutUint16(buf[50:], uint16(shstrIdx))

	ph := func(i int, typ, off, vaddr, filesz, memsz, fl, al uint32) {
		b := buf[52+i*32:]
		binary.LittleEndian.PutUint32(b[0:], typ)
		binary.LittleEndian.PutUint32(b[4:], off)
		binary.LittleEndian.PutUint32(b[8:], vaddr)
		binary.LittleEndian.PutUint32(b[12:], vaddr)
		binary.LittleEndian.PutUint32(b[16:], filesz)
		binary.LittleEndian.PutUint32(b[20:], memsz)
		binary.LittleEndian.PutUint32(b[24:], fl)
		binary.LittleEndian.PutUint32(b[28:], al)
	}
	n := 0
	ph(n, ptLoad, offText, 0, textSize, textSize, pfR|pfX, 16)
	n++
	if hasRo {
		ph(n, ptLoad, offRo, roStart, roEnd-roStart, roEnd-roStart, pfR, 16)
		n++
	}
	if hasData {
		// memsz runs from the first data byte to the end of .bss, including
		// the alignment gap between them: the kernel zeroes [vaddr+filesz,
		// vaddr+memsz) and that includes the gap and every .bss byte.
		dataMem := bssEnd - dataStart
		ph(n, ptLoad, offData, dataStart, dataLast-dataStart, dataMem, pfR|pfW, 16)
		n++
	}
	if hasNote {
		ph(n, ptNote, noteFileOff, noteStart, noteSize, noteSize, pfR, 4)
		n++
	}
	if hasDyn {
		ph(n, ptDynamic, offData+(dynAddr-dataStart), dynAddr, dynSize, dynSize, pfR|pfW, 4)
		n++
	}

	// Segment contents.
	for _, p := range text {
		copy(buf[offText+p.sec.OutAddr:], p.sec.Data)
	}
	copy(buf[offRo:], roBytes)
	copy(buf[offData:], dataBytes)

	// Section headers.
	sh := func(i int, nameOff, typ, flags, addr, off, size, link, info, align, entsize uint32) {
		b := buf[shTableOff+uint32(i)*40:]
		binary.LittleEndian.PutUint32(b[0:], nameOff)
		binary.LittleEndian.PutUint32(b[4:], typ)
		binary.LittleEndian.PutUint32(b[8:], flags)
		binary.LittleEndian.PutUint32(b[12:], addr)
		binary.LittleEndian.PutUint32(b[16:], off)
		binary.LittleEndian.PutUint32(b[20:], size)
		binary.LittleEndian.PutUint32(b[24:], link)
		binary.LittleEndian.PutUint32(b[28:], info)
		binary.LittleEndian.PutUint32(b[32:], align)
		binary.LittleEndian.PutUint32(b[36:], entsize)
	}
	for i, s := range shdrs {
		sh(i+1, nameOff(s.name), s.typ, s.flags, s.addr, s.off, s.size, 0, 0, 4, s.entsize)
	}
	sh(shstrIdx, nameOff(".shstrtab"), 3, 0, 0, shstrFileOff, uint32(len(shstr)), 0, 0, 1, 0)
	copy(buf[shstrFileOff:], shstr)
	if opt.Trim {
		buf = trimELF(buf)
	}
	return buf, nil
}

// trimELF drops the section header table and everything after the last file
// backed PT_LOAD byte.  The TinyOS loader uses program headers only; this
// saves the per-program section table and shstrtab bytes from every .tos.
func trimELF(buf []byte) []byte {
	if len(buf) < 52 || string(buf[:4]) != "\x7fELF" || buf[4] != 1 || buf[5] != 1 {
		return buf
	}
	shoff := uint64(binary.LittleEndian.Uint32(buf[32:]))
	shentsize := uint64(binary.LittleEndian.Uint16(buf[46:]))
	shnum := uint64(binary.LittleEndian.Uint16(buf[48:]))
	if shoff == 0 || shnum == 0 || shentsize == 0 || shoff > uint64(len(buf)) {
		return buf
	}
	phoff := uint64(binary.LittleEndian.Uint32(buf[28:]))
	phentsize := uint64(binary.LittleEndian.Uint16(buf[42:]))
	phnum := uint64(binary.LittleEndian.Uint16(buf[44:]))
	if phentsize < 32 || phnum == 0 || phoff+phentsize*phnum > uint64(len(buf)) {
		return buf
	}
	keep := uint64(0)
	for i := uint64(0); i < phnum; i++ {
		o := phoff + i*phentsize
		poff := uint64(binary.LittleEndian.Uint32(buf[o+4:]))
		filesz := uint64(binary.LittleEndian.Uint32(buf[o+16:]))
		if poff > uint64(len(buf)) || poff+filesz > uint64(len(buf)) {
			return buf
		}
		if poff+filesz > keep {
			keep = poff + filesz
		}
	}
	if keep == 0 || keep > shoff || keep < 52 {
		return buf
	}
	binary.LittleEndian.PutUint32(buf[32:], 0) // e_shoff
	binary.LittleEndian.PutUint16(buf[46:], 0) // e_shentsize
	binary.LittleEndian.PutUint16(buf[48:], 0) // e_shnum
	binary.LittleEndian.PutUint16(buf[50:], 0) // e_shstrndx
	return buf[:keep]
}

type rvRelaxDec struct {
	kind     obj.RelKind
	fromCall bool
	oldSize  int
	newBytes []byte
}

// relaxRV32Calls shrinks RV32 calls/jumps as far as the target range allows:
// auipc+jalr pairs become 4-byte jal, and with RVC enabled 4-byte jal/jal ra
// or in-range pairs become 2-byte c.jal/c.j.  It updates section data,
// relocations and symbol offsets in place and reports whether anything shrank.
func relaxRV32Calls(text []piece, resolve func(*obj.Object, string) (*obj.Sym, error), rvc, relaxUnaligned, relaxJal bool) (bool, error) {
	changed := false
	for _, p := range text {
		sec := p.sec
		if len(sec.Relocs) == 0 {
			continue
		}
		// Keep branch targets that were 4-byte aligned aligned: two-byte
		// shrinks change alignment by 2, so within each region between
		// aligned targets only an even number of them is allowed.
		anchorSet := map[int]bool{}
		for _, s2 := range p.o.Secs {
			for _, r2 := range s2.Relocs {
				if r2.Kind != obj.RVCall && r2.Kind != obj.RVJal &&
					r2.Kind != obj.RVBranch && r2.Kind != obj.RVCJ && r2.Kind != obj.RVCB {
					continue
				}
				sym, err := resolve(p.o, r2.Sym)
				if err == nil && sym.Sec == sec && sym.Value > 0 && sym.Value%4 == 0 {
					anchorSet[sym.Value] = true
				}
			}
		}
		anchors := make([]int, 0, len(anchorSet))
		for off := range anchorSet {
			anchors = append(anchors, off)
		}
		sort.Ints(anchors)

		relax := map[int]rvRelaxDec{}
		type cand struct {
			off    int
			shrink int
			dec    rvRelaxDec
			region int
		}
		var cjs []cand
		for _, r := range sec.Relocs {
			if r.Kind != obj.RVCall && r.Kind != obj.RVJal {
				continue
			}
			s, err := resolve(p.o, r.Sym)
			if err != nil {
				return false, err
			}
			delta := int64(s.Addr) + r.Addend - (int64(sec.OutAddr) + int64(r.Off))
			inCJ := delta >= -2048 && delta <= 2046 && delta%2 == 0
			region := sort.Search(len(anchors), func(i int) bool { return anchors[i] > r.Off })
			if r.Kind == obj.RVCall {
				if delta >= -(1<<20) && delta < 1<<20 && delta%2 == 0 {
					relax[r.Off] = rvRelaxDec{kind: obj.RVJal, fromCall: true, oldSize: 8, newBytes: u32(encJ(0, 1))}
				}
				if rvc && inCJ {
					cjs = append(cjs, cand{
						off: r.Off, shrink: 6, region: region,
						dec: rvRelaxDec{kind: obj.RVCJ, fromCall: true, oldSize: 8, newBytes: u16b(encCJ(0, 1))},
					})
				}
				continue
			}
			if !rvc || !inCJ || r.Off+4 > len(sec.Data) {
				continue
			}
			if !relaxJal && !r.FromCall {
				continue
			}
			i0, err := get32(sec, r.Off)
			if err != nil {
				return false, err
			}
			rd := (i0 >> 7) & 0x1f
			f3 := uint16(0)
			switch rd {
			case 0:
				f3 = 5 // c.j
			case 1:
				f3 = 1 // c.jal
			default:
				continue
			}
			cjs = append(cjs, cand{
				off: r.Off, shrink: 2, region: region,
				dec: rvRelaxDec{kind: obj.RVCJ, fromCall: r.FromCall, oldSize: 4, newBytes: u16b(encCJ(0, f3))},
			})
		}
		// Calls after the last anchor cannot move any aligned target; all
		// other regions must use an even number of 2-byte shrinks.
		byRegion := map[int][]cand{}
		for _, c := range cjs {
			if relaxUnaligned || c.region >= len(anchors) {
				relax[c.off] = c.dec
				continue
			}
			byRegion[c.region] = append(byRegion[c.region], c)
		}
		for _, cs := range byRegion {
			n := len(cs)
			if n%2 == 1 {
				n-- // leave one in JAL/4-byte form for alignment
			}
			for i := 0; i < n; i++ {
				relax[cs[i].off] = cs[i].dec
			}
		}
		if len(relax) == 0 {
			continue
		}
		type act struct{ off, shrink int }
		var acts []act
		for off, dec := range relax {
			oldSize := dec.oldSize
			newSize := len(dec.newBytes)
			acts = append(acts, act{off, oldSize - newSize})
		}
		changed = true
		relocs := append([]obj.Reloc(nil), sec.Relocs...)
		sort.SliceStable(relocs, func(i, j int) bool { return relocs[i].Off < relocs[j].Off })
		var data []byte
		newRelocs := make([]obj.Reloc, 0, len(relocs))
		oldPos := 0
		for _, r := range relocs {
			if r.Off < oldPos || r.Off > len(sec.Data) {
				return false, fmt.Errorf("%s: overlapping relocation at %d in %s", p.o.Path, r.Off, sec.Name)
			}
			if r.Off2 >= 0 {
				shift := 0
				for _, a := range acts {
					if a.off < r.Off2 {
						shift += a.shrink
					}
				}
				r.Off2 -= shift
			}
			data = append(data, sec.Data[oldPos:r.Off]...)
			newOff := len(data)
			if dec, ok := relax[r.Off]; ok {
				if r.Off+dec.oldSize > len(sec.Data) {
					return false, fmt.Errorf("%s: call relocation at %d outside %s", p.o.Path, r.Off, sec.Name)
				}
				data = append(data, dec.newBytes...)
				oldPos = r.Off + dec.oldSize
				r.Kind = dec.kind
				r.FromCall = dec.fromCall
			} else {
				oldPos = r.Off
			}
			r.Off = newOff
			newRelocs = append(newRelocs, r)
		}
		data = append(data, sec.Data[oldPos:]...)
		sec.Data = data
		sec.Size = len(data)
		sec.Relocs = newRelocs
		for _, sym := range p.o.Syms {
			if sym.Sec != sec {
				continue
			}
			shift := 0
			for _, a := range acts {
				if a.off < sym.Value {
					shift += a.shrink
				}
			}
			sym.Value -= shift
		}
	}
	return changed, nil
}

// padRV32Pages inserts a 2-byte c.nop before any 32-bit instruction (or
// auipc/jalr PC-rel pair) that would otherwise cross a 4 KiB page boundary.
// The board PMP mappings on Hazard3/ESP32-C6 split RX runs at page
// granularity, so such a fetch would fault.  Padding only grows code by two
// bytes at the boundary, preserving RVC nearly everywhere; symbols and
// relocation offsets in the same section shift with the inserted bytes.
func padRV32Pages(text []piece, resolve func(*obj.Object, string) (*obj.Sym, error)) (bool, int, error) {
	changed := false
	pads := 0
	var addr uint32
	for _, p := range text {
		sec := p.sec
		al := uint32(max1(sec.Align))
		addr = (addr + al - 1) / al * al
		if sec.Flags&obj.SHF_EXECINSTR == 0 || len(sec.Data) == 0 {
			addr += uint32(sec.Size)
			continue
		}
		if sec.OutAddr != addr {
			// OutAddr was laid out before an earlier section grew; the next
			// layout pass will move it, so use the simulated address now.
		}
		sizes := map[int]int{}
		for _, r := range sec.Relocs {
			switch r.Kind {
			case obj.RVPCRel, obj.RVCall:
				sizes[r.Off] = 8
			case obj.Abs32, obj.RVJal, obj.RVBranch, obj.ARMBl:
				if sizes[r.Off] != 8 {
					sizes[r.Off] = 4
				}
			case obj.RVCJ, obj.RVCB:
				if sizes[r.Off] != 8 {
					sizes[r.Off] = 2
				}
			}
		}
		data := make([]byte, 0, len(sec.Data)+8)
		var ins []int
		shift := 0
		for off := 0; off < len(sec.Data); {
			sz := 0
			if v, ok := sizes[off]; ok {
				sz = v
			} else if off+2 <= len(sec.Data) {
				hw := uint16(sec.Data[off]) | uint16(sec.Data[off+1])<<8
				sz = 2
				if hw&3 == 3 {
					sz = 4
				}
			}
			if sz == 0 || off+sz > len(sec.Data) {
				data = append(data, sec.Data[off:]...)
				break
			}
			for {
				va := addr + uint32(off+shift)
				if va/4096 == (va+uint32(sz)-1)/4096 {
					break
				}
				data = append(data, 0x01, 0x00) // c.nop
				ins = append(ins, off)
				shift += 2
			}
			data = append(data, sec.Data[off:off+sz]...)
			off += sz
		}
		if len(ins) == 0 {
			addr += uint32(sec.Size)
			continue
		}
		changed = true
		pads += len(ins)
		for i := range sec.Relocs {
			d := 0
			for _, at := range ins {
				if sec.Relocs[i].Off >= at {
					d += 2
				}
			}
			sec.Relocs[i].Off += d
			if sec.Relocs[i].Off2 >= 0 {
				d2 := 0
				for _, at := range ins {
					if sec.Relocs[i].Off2 >= at {
						d2 += 2
					}
				}
				sec.Relocs[i].Off2 += d2
			}
		}
		for _, sym := range p.o.Syms {
			if sym.Sec != sec {
				continue
			}
			d := 0
			for _, at := range ins {
				if sym.Value >= at {
					d += 2
				}
			}
			sym.Value += d
		}
		sec.Data = data
		sec.Size = len(data)
		addr += uint32(sec.Size)
	}
	return changed, pads, nil
}

func u16b(v uint16) []byte {
	return []byte{byte(v), byte(v >> 8)}
}

func max1(n int) int {
	if n < 1 {
		return 1
	}
	return n
}

func u32(v uint32) []byte {
	return []byte{byte(v), byte(v >> 8), byte(v >> 16), byte(v >> 24)}
}

func max32(a, b uint32) uint32 {
	if a > b {
		return a
	}
	return b
}

func get32(s *obj.Sec, off int) (uint32, error) {
	if off < 0 || off+4 > len(s.Data) {
		return 0, fmt.Errorf("relocation at %d outside %s", off, s.Name)
	}
	return binary.LittleEndian.Uint32(s.Data[off:]), nil
}

func get16(s *obj.Sec, off int) (uint16, error) {
	if off < 0 || off+2 > len(s.Data) {
		return 0, fmt.Errorf("relocation at %d outside %s", off, s.Name)
	}
	return binary.LittleEndian.Uint16(s.Data[off:]), nil
}

func put32(s *obj.Sec, off int, v uint32) error {
	if off < 0 || off+4 > len(s.Data) {
		return fmt.Errorf("relocation at %d outside %s", off, s.Name)
	}
	binary.LittleEndian.PutUint32(s.Data[off:], v)
	return nil
}

func put16(s *obj.Sec, off int, v uint16) error {
	if off < 0 || off+2 > len(s.Data) {
		return fmt.Errorf("relocation at %d outside %s", off, s.Name)
	}
	binary.LittleEndian.PutUint16(s.Data[off:], v)
	return nil
}

func encJ(off int64, rd uint32) uint32 {
	u := uint32(off)
	return (u>>20&1)<<31 | (u>>1&0x3ff)<<21 | (u>>11&1)<<20 | (u>>12&0xff)<<12 | rd<<7 | 0x6f
}

func encB(off int64, rs2, rs1, f3 uint32) uint32 {
	u := uint32(off)
	return (u>>12&1)<<31 | (u>>5&0x3f)<<25 | rs2<<20 | rs1<<15 | f3<<12 |
		(u>>1&0xf)<<8 | (u>>11&1)<<7 | 0x63
}

func encCJ(off int64, f3 uint16) uint16 {
	u := uint32(off) & 0xfff
	return f3<<13 | uint16((u>>11&1)<<12|(u>>4&1)<<11|(u>>8&3)<<9|
		(u>>10&1)<<8|(u>>6&1)<<7|(u>>7&1)<<6|(u>>1&7)<<3|(u>>5&1)<<2) | 1
}

func encCB(off int64, rs1, f3 uint32) uint16 {
	u := uint32(off) & 0x1ff
	return uint16(f3<<13 | (u>>8&1)<<12 | (u>>3&3)<<10 | rs1<<7 |
		(u>>6&3)<<5 | (u>>1&3)<<3 | (u>>5&1)<<2 | 1)
}

func encThumbBL(off int64) (uint16, uint16, error) {
	if off < -(1<<24) || off >= 1<<24 || off%2 != 0 {
		return 0, 0, fmt.Errorf("bl target out of range")
	}
	u := uint32(off)
	s := (u >> 24) & 1
	i1 := (u >> 23) & 1
	i2 := (u >> 22) & 1
	j1 := (^(i1 ^ s)) & 1
	j2 := (^(i2 ^ s)) & 1
	hw1 := uint16(0xF000) | uint16(s)<<10 | uint16(u>>12&0x3ff)
	hw2 := uint16(0xD000) | uint16(j1)<<13 | uint16(j2)<<11 | uint16(u>>1&0x7ff)
	return hw1, hw2, nil
}
