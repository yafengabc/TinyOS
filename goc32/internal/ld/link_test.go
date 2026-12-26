package ld

import (
	"bytes"
	"debug/elf"
	"encoding/binary"
	"testing"

	"goc32/internal/obj"
)

// TestBSSIsInsideTheLoadSegment is the regression test for a link whose
// .bss started past the end of the writable PT_LOAD: the kernel only zeroes
// [p_vaddr+p_filesz, p_vaddr+p_memsz), so any byte of .bss outside that range
// kept whatever the window held before and every static variable started life
// with a random value.
// TestRV32CallRelaxation checks that a cross-section call is rewritten from an
// auipc+jalr pair to a single JAL when its target is in range, and that the
// following bytes, symbols and an internal jump crossing the call move with it.
func TestRV32CallRelaxation(t *testing.T) {
	o := obj.New("test")
	entry := o.Sec(".text.entry", obj.SHF_ALLOC|obj.SHF_EXECINSTR, obj.SHT_PROGBITS, 4)
	entry.Add([]byte{
		0x13, 0x00, 0x00, 0x00, // target: nop
		0x17, 0x01, 0x00, 0x00, // off 4: auipc ra, 0
		0x67, 0x80, 0x00, 0x00, // off 8: jalr ra, 0(ra)
		0x6f, 0x00, 0x00, 0x00, // off 12: j target
		0x11, 0x22, 0x33, 0x44, // off 16: bytes after the jump
	})
	o.Define("_start", entry, 0, true, true)
	o.Define("target", entry, 0, false, false)
	o.Define("after", entry, 16, false, false)
	entry.Relocs = append(entry.Relocs,
		obj.Reloc{Off: 4, Kind: obj.RVCall, Sym: "foo"},
		obj.Reloc{Off: 12, Kind: obj.RVJal, Sym: "target"},
	)

	foo := o.Sec(".text.foo", obj.SHF_ALLOC|obj.SHF_EXECINSTR, obj.SHT_PROGBITS, 4)
	foo.Add(make([]byte, 8))
	o.Define("foo", foo, 0, true, true)

	image, err := Link([]*obj.Object{o}, Options{Machine: EM_RISCV, Entry: "_start"})
	if err != nil {
		t.Fatal(err)
	}
	f, err := elf.NewFile(bytes.NewReader(image))
	if err != nil {
		t.Fatal(err)
	}
	data, err := f.Section(".text").Data()
	if err != nil {
		t.Fatal(err)
	}
	if len(data) != 24 {
		t.Fatalf(".text size = %d, want 24 after relaxation", len(data))
	}
	if got, want := binary.LittleEndian.Uint32(data[4:]), encJ(12, 1); got != want {
		t.Fatalf("relaxed call = %#x, want %#x", got, want)
	}
	if got, want := binary.LittleEndian.Uint32(data[8:]), encJ(-8, 0); got != want {
		t.Fatalf("internal jump = %#x, want %#x", got, want)
	}
	if got := data[12:16]; !bytes.Equal(got, []byte{0x11, 0x22, 0x33, 0x44}) {
		t.Fatalf("bytes after jump = %x, want 11223344", got)
	}
	if entry.Size != 16 || len(entry.Relocs) != 2 || entry.Relocs[0].Kind != obj.RVJal || entry.Relocs[0].Off != 4 || entry.Relocs[1].Off != 8 {
		t.Fatalf("entry after relax: size=%d relocs=%+v", entry.Size, entry.Relocs)
	}
	if o.Syms["after"].Value != 12 || o.Syms["after"].Addr != 12 {
		t.Fatalf("after symbol = value %d addr %d, want 12/12", o.Syms["after"].Value, o.Syms["after"].Addr)
	}
	if o.Syms["foo"].Addr != 16 {
		t.Fatalf("foo addr = %d, want 16", o.Syms["foo"].Addr)
	}
}

// TestRV32RVCBranchRelaxation checks that compressed jumps and branches are
// re-encoded with their final offsets after a call shrinks the section.
func TestRV32RVCBranchRelaxation(t *testing.T) {
	o := obj.New("test")
	entry := o.Sec(".text.entry", obj.SHF_ALLOC|obj.SHF_EXECINSTR, obj.SHT_PROGBITS, 4)
	entry.Add([]byte{
		0x01, 0x00, // off 0: target c.nop
		0x17, 0x01, 0x00, 0x00, // off 2: auipc ra, 0
		0x67, 0x80, 0x00, 0x00, // off 6: jalr ra, 0(ra)
		0x01, 0xa0, // off 10: c.j target
		0x01, 0xc1, // off 12: c.beqz a0, target
		0x34, 0x12, // off 14: sentinel
	})
	o.Define("_start", entry, 0, true, true)
	o.Define("target", entry, 0, false, false)
	entry.Relocs = append(entry.Relocs,
		obj.Reloc{Off: 2, Kind: obj.RVCall, Sym: "foo"},
		obj.Reloc{Off: 10, Kind: obj.RVCJ, Sym: "target"},
		obj.Reloc{Off: 12, Kind: obj.RVCB, Sym: "target"},
	)

	foo := o.Sec(".text.foo", obj.SHF_ALLOC|obj.SHF_EXECINSTR, obj.SHT_PROGBITS, 4)
	foo.Add(make([]byte, 8))
	o.Define("foo", foo, 0, true, true)

	image, err := Link([]*obj.Object{o}, Options{Machine: EM_RISCV, Entry: "_start"})
	if err != nil {
		t.Fatal(err)
	}
	f, err := elf.NewFile(bytes.NewReader(image))
	if err != nil {
		t.Fatal(err)
	}
	data, err := f.Section(".text").Data()
	if err != nil {
		t.Fatal(err)
	}
	if len(data) != 20 {
		t.Fatalf(".text size = %d, want 20 after relaxation", len(data))
	}
	if got, want := binary.LittleEndian.Uint16(data[6:]), encCJ(-6, 5); got != want {
		t.Fatalf("c.j = %#x, want %#x", got, want)
	}
	if got, want := binary.LittleEndian.Uint16(data[8:]), encCB(-8, 2, 6); got != want {
		t.Fatalf("c.beqz = %#x, want %#x", got, want)
	}
	if got := data[10:12]; !bytes.Equal(got, []byte{0x34, 0x12}) {
		t.Fatalf("sentinel = %x, want 3412", got)
	}
}

func TestRVCElfFlag(t *testing.T) {
	o := obj.New("test")
	text := o.Sec(".text.entry", obj.SHF_ALLOC|obj.SHF_EXECINSTR, obj.SHT_PROGBITS, 4)
	text.Add(make([]byte, 4))
	o.Define("_start", text, 0, true, true)
	for _, c := range []struct {
		rvc  bool
		want uint32
	}{{true, 1}, {false, 0}} {
		image, err := Link([]*obj.Object{o}, Options{Machine: EM_RISCV, RVC: c.rvc, Entry: "_start"})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := elf.NewFile(bytes.NewReader(image)); err != nil {
			t.Fatal(err)
		}
		if got := binary.LittleEndian.Uint32(image[36:40]); got != c.want {
			t.Fatalf("RVC=%v: ELF flags = %#x, want %#x", c.rvc, got, c.want)
		}
	}
}

func TestRV32CallRelaxToCJal(t *testing.T) {
	o := obj.New("test")
	entry := o.Sec(".text.entry", obj.SHF_ALLOC|obj.SHF_EXECINSTR, obj.SHT_PROGBITS, 4)
	entry.Add([]byte{
		0x17, 0x01, 0x00, 0x00, // off 0: auipc ra, 0
		0x67, 0x80, 0x00, 0x00, // off 4: jalr ra, 0(ra)
		0x6f, 0x00, 0x00, 0x00, // off 8: j foo
		0x34, 0x12, // off 12: sentinel
	})
	o.Define("_start", entry, 0, true, true)
	o.Define("after", entry, 12, false, false)
	entry.Relocs = append(entry.Relocs,
		obj.Reloc{Off: 0, Kind: obj.RVCall, Sym: "foo"},
		obj.Reloc{Off: 8, Kind: obj.RVJal, Sym: "foo"},
	)

	foo := o.Sec(".text.foo", obj.SHF_ALLOC|obj.SHF_EXECINSTR, obj.SHT_PROGBITS, 4)
	foo.Add(make([]byte, 4))
	o.Define("foo", foo, 0, true, true)

	image, err := Link([]*obj.Object{o}, Options{Machine: EM_RISCV, RVC: true, Entry: "_start"})
	if err != nil {
		t.Fatal(err)
	}
	f, err := elf.NewFile(bytes.NewReader(image))
	if err != nil {
		t.Fatal(err)
	}
	data, err := f.Section(".text").Data()
	if err != nil {
		t.Fatal(err)
	}
	if len(data) != 12 {
		t.Fatalf(".text size = %d, want 12 after c.jal/c.j relaxation", len(data))
	}
	if got, want := binary.LittleEndian.Uint16(data[0:]), encCJ(8, 1); got != want {
		t.Fatalf("relaxed call = %#x, want %#x", got, want)
	}
	if got, want := binary.LittleEndian.Uint16(data[2:]), encCJ(6, 5); got != want {
		t.Fatalf("relaxed jump = %#x, want %#x", got, want)
	}
	if got := data[4:6]; !bytes.Equal(got, []byte{0x34, 0x12}) {
		t.Fatalf("sentinel = %x, want 3412", got)
	}
	if entry.Size != 6 || len(entry.Relocs) != 2 ||
		entry.Relocs[0].Kind != obj.RVCJ || entry.Relocs[0].Off != 0 ||
		entry.Relocs[1].Kind != obj.RVCJ || entry.Relocs[1].Off != 2 {
		t.Fatalf("entry after relax: size=%d relocs=%+v", entry.Size, entry.Relocs)
	}
	if o.Syms["after"].Value != 4 || o.Syms["after"].Addr != 4 {
		t.Fatalf("after symbol = value %d addr %d, want 4/4", o.Syms["after"].Value, o.Syms["after"].Addr)
	}
	if o.Syms["foo"].Addr != 8 {
		t.Fatalf("foo addr = %d, want 8", o.Syms["foo"].Addr)
	}
}

func TestRV32CJalKeepsAlignedBranchTarget(t *testing.T) {
	o := obj.New("test")
	entry := o.Sec(".text.entry", obj.SHF_ALLOC|obj.SHF_EXECINSTR, obj.SHT_PROGBITS, 4)
	entry.Add([]byte{
		0x17, 0x01, 0x00, 0x00, 0x67, 0x80, 0x00, 0x00, // off 0: call foo
		0x13, 0x00, 0x00, 0x00, // off 8: target nop
		0x63, 0x00, 0x00, 0x00, // off 12: beqz a0, target
		0x00, 0x00, 0x00, 0x00, // off 16: padding/end
	})
	o.Define("_start", entry, 0, true, true)
	o.Define("target", entry, 8, false, false)
	entry.Relocs = append(entry.Relocs,
		obj.Reloc{Off: 0, Kind: obj.RVCall, Sym: "foo"},
		obj.Reloc{Off: 12, Kind: obj.RVBranch, Sym: "target"},
	)
	foo := o.Sec(".text.foo", obj.SHF_ALLOC|obj.SHF_EXECINSTR, obj.SHT_PROGBITS, 4)
	foo.Add(make([]byte, 4))
	o.Define("foo", foo, 0, true, true)

	if _, err := Link([]*obj.Object{o}, Options{Machine: EM_RISCV, RVC: true, Entry: "_start"}); err != nil {
		t.Fatal(err)
	}
	if entry.Relocs[0].Kind != obj.RVJal {
		t.Fatalf("single call before aligned target was compressed to %v", entry.Relocs[0].Kind)
	}
	if o.Syms["target"].Value%4 != 0 {
		t.Fatalf("branch target moved to unaligned offset %d", o.Syms["target"].Value)
	}
}

func TestRV32CJalPairsBeforeAlignedTarget(t *testing.T) {
	o := obj.New("test")
	entry := o.Sec(".text.entry", obj.SHF_ALLOC|obj.SHF_EXECINSTR, obj.SHT_PROGBITS, 4)
	entry.Add(make([]byte, 24))
	o.Define("_start", entry, 0, true, true)
	o.Define("target", entry, 16, false, false)
	entry.Relocs = append(entry.Relocs,
		obj.Reloc{Off: 0, Kind: obj.RVCall, Sym: "foo"},
		obj.Reloc{Off: 8, Kind: obj.RVCall, Sym: "foo"},
		obj.Reloc{Off: 20, Kind: obj.RVBranch, Sym: "target"},
	)
	foo := o.Sec(".text.foo", obj.SHF_ALLOC|obj.SHF_EXECINSTR, obj.SHT_PROGBITS, 4)
	foo.Add(make([]byte, 4))
	o.Define("foo", foo, 0, true, true)

	if _, err := Link([]*obj.Object{o}, Options{Machine: EM_RISCV, RVC: true, Entry: "_start"}); err != nil {
		t.Fatal(err)
	}
	if entry.Relocs[0].Kind != obj.RVCJ || entry.Relocs[1].Kind != obj.RVCJ {
		t.Fatalf("paired calls before aligned target were not compressed: %+v", entry.Relocs)
	}
	if o.Syms["target"].Value%4 != 0 {
		t.Fatalf("branch target moved to unaligned offset %d", o.Syms["target"].Value)
	}
}

func TestTrimSections(t *testing.T) {
	o := obj.New("test")
	text := o.Sec(".text.entry", obj.SHF_ALLOC|obj.SHF_EXECINSTR, obj.SHT_PROGBITS, 4)
	text.Add(make([]byte, 16))
	o.Define("_start", text, 0, true, true)
	full, err := Link([]*obj.Object{o}, Options{Machine: EM_RISCV, Entry: "_start"})
	if err != nil {
		t.Fatal(err)
	}
	trimmed, err := Link([]*obj.Object{o}, Options{Machine: EM_RISCV, Trim: true, Entry: "_start"})
	if err != nil {
		t.Fatal(err)
	}
	if len(trimmed) >= len(full) {
		t.Fatalf("trimmed size %d >= full size %d", len(trimmed), len(full))
	}
	if got := binary.LittleEndian.Uint32(trimmed[32:]); got != 0 {
		t.Fatalf("e_shoff = %#x after trim", got)
	}
	if _, err := elf.NewFile(bytes.NewReader(trimmed)); err != nil {
		t.Fatalf("trimmed ELF no longer parses: %v", err)
	}
}

func TestBSSIsInsideTheLoadSegment(t *testing.T) {
	o := obj.New("test")
	text := o.Sec(".text.entry", obj.SHF_ALLOC|obj.SHF_EXECINSTR, obj.SHT_PROGBITS, 4)
	text.Add(make([]byte, 8))
	o.Define("_start", text, 0, true, true)
	// Two absolute words keep the data and bss sections reachable.
	text.Relocs = append(text.Relocs,
		obj.Reloc{Off: 0, Kind: obj.Abs32, Sym: "d"},
		obj.Reloc{Off: 4, Kind: obj.Abs32, Sym: "b"},
	)
	data := o.Sec(".data.d", obj.SHF_ALLOC|obj.SHF_WRITE, obj.SHT_PROGBITS, 8)
	data.Add([]byte{1, 2, 3, 4, 5, 6, 7, 8})
	o.Define("d", data, 0, true, false)
	bss := o.Sec(".bss.b", obj.SHF_ALLOC|obj.SHF_WRITE, obj.SHT_NOBITS, 16)
	bss.AddZero(32)
	o.Define("b", bss, 0, true, false)

	image, err := Link([]*obj.Object{o}, Options{Machine: EM_RISCV, Entry: "_start"})
	if err != nil {
		t.Fatal(err)
	}
	f, err := elf.NewFile(bytes.NewReader(image))
	if err != nil {
		t.Fatalf("debug/elf cannot read the image: %v", err)
	}
	var writable *elf.Prog
	for _, p := range f.Progs {
		if p.Type == elf.PT_LOAD && p.Flags&elf.PF_W != 0 {
			writable = p
		}
	}
	if writable == nil {
		t.Fatal("no writable PT_LOAD")
	}
	end := writable.Vaddr + writable.Memsz
	bssStart, bssEnd := uint64(bss.OutAddr), uint64(bss.OutAddr)+uint64(bss.Size)
	if end < bssEnd {
		t.Fatalf("bss [%#x,%#x) is outside the load [%#x,%#x)",
			bssStart, bssEnd, writable.Vaddr, end)
	}
	if writable.Filesz > writable.Memsz {
		t.Fatalf("filesz %d > memsz %d", writable.Filesz, writable.Memsz)
	}
	if writable.Vaddr+writable.Filesz > bssStart {
		t.Fatalf("bss starts inside the file-backed part (%#x < %#x)",
			bssStart, writable.Vaddr+writable.Filesz)
	}
}

// TestRV32PagePadding inserts a c.nop before a 32-bit instruction that would
// cross a 4 KiB page, shifting symbols/relocations in the section with it.
func TestRV32PagePadding(t *testing.T) {
	o := obj.New("test")
	entry := o.Sec(".text.entry", obj.SHF_ALLOC|obj.SHF_EXECINSTR, obj.SHT_PROGBITS, 4)
	// 2047 c.nop = 4094 bytes (0xffe), then a 32-bit addi at 0xffe crosses.
	code := make([]byte, 0, 0xffe+4)
	for i := 0; i < 2047; i++ {
		code = append(code, 0x01, 0x00)
	}
	code = append(code, 0x13, 0x00, 0x00, 0x00)
	entry.Add(code)
	o.Define("_start", entry, 0, true, true)
	o.Define("cross", entry, 0xffe, false, false)
	o.Define("after", entry, 0xffe+4, false, false)

	image, err := Link([]*obj.Object{o}, Options{
		Machine: EM_RISCV, RVC: true, PadPages: true, Entry: "_start",
	})
	if err != nil {
		t.Fatal(err)
	}
	if entry.Size != 0xffe+6 {
		t.Fatalf(".text size = %d, want %d", entry.Size, 0xffe+6)
	}
	if got := entry.Data[0xffe:0x1000]; !bytes.Equal(got, []byte{0x01, 0x00}) {
		t.Fatalf("pad bytes = %x, want c.nop", got)
	}
	if got := entry.Data[0x1000:0x1004]; !bytes.Equal(got, []byte{0x13, 0x00, 0x00, 0x00}) {
		t.Fatalf("shifted instruction = %x, want 13000000", got)
	}
	if o.Syms["cross"].Value != 0x1000 || o.Syms["after"].Value != 0x1004 {
		t.Fatalf("symbol shift: cross=%#x after=%#x", o.Syms["cross"].Value, o.Syms["after"].Value)
	}
	f, err := elf.NewFile(bytes.NewReader(image))
	if err != nil {
		t.Fatal(err)
	}
	text, err := f.Section(".text").Data()
	if err != nil {
		t.Fatal(err)
	}
	if len(text) != int(entry.Size) || len(text) < 0x1004 {
		t.Fatalf("output .text len = %d", len(text))
	}
	if got := text[0xffe:0x1000]; !bytes.Equal(got, []byte{0x01, 0x00}) {
		t.Fatalf("output pad bytes = %x", got)
	}
}

func TestARMUsesCompactRel(t *testing.T) {
	o := obj.New("test")
	text := o.Sec(".text.entry", obj.SHF_ALLOC|obj.SHF_EXECINSTR, obj.SHT_PROGBITS, 4)
	text.Add(make([]byte, 8))
	o.Define("_start", text, 0, true, true)
	data := o.Sec(".data.d", obj.SHF_ALLOC|obj.SHF_WRITE, obj.SHT_PROGBITS, 4)
	data.Add(make([]byte, 8))
	o.Define("d", data, 0, true, false)
	text.Relocs = append(text.Relocs, obj.Reloc{Off: 0, Kind: obj.Abs32, Sym: "d"})

	image, err := Link([]*obj.Object{o}, Options{Machine: EM_ARM, Entry: "_start"})
	if err != nil {
		t.Fatal(err)
	}
	f, err := elf.NewFile(bytes.NewReader(image))
	if err != nil {
		t.Fatal(err)
	}
	rel := f.Section(".rel.dyn")
	if rel == nil {
		t.Fatal("ARM ELF has no .rel.dyn section")
	}
	if rel.Type != elf.SHT_REL || rel.Size != 8 || rel.Entsize != 8 {
		t.Fatalf(".rel.dyn type=%v size=%d entsize=%d, want SHT_REL/8/8", rel.Type, rel.Size, rel.Entsize)
	}
	if f.Section(".rela.dyn") != nil {
		t.Fatal("ARM ELF unexpectedly has .rela.dyn")
	}
	rb, err := rel.Data()
	if err != nil {
		t.Fatal(err)
	}
	if off := binary.LittleEndian.Uint32(rb[0:]); off != 0 {
		t.Fatalf("relocation offset = %#x, want text address 0", off)
	}
	if info := binary.LittleEndian.Uint32(rb[4:]); info != R_ARM_RELATIVE {
		t.Fatalf("relocation info = %#x, want R_ARM_RELATIVE (%d)", info, R_ARM_RELATIVE)
	}
	textData, err := f.Section(".text").Data()
	if err != nil {
		t.Fatal(err)
	}
	if got := binary.LittleEndian.Uint32(textData[:4]); got != data.OutAddr {
		t.Fatalf("target word = %#x, want link address %#x", got, data.OutAddr)
	}
	dynamic, err := f.Section(".dynamic").Data()
	if err != nil {
		t.Fatal(err)
	}
	tags := map[uint32]uint32{}
	for len(dynamic) >= 8 {
		tag := binary.LittleEndian.Uint32(dynamic[:4])
		val := binary.LittleEndian.Uint32(dynamic[4:8])
		dynamic = dynamic[8:]
		if tag == 0 {
			break
		}
		tags[tag] = val
	}
	if tags[17] == 0 || tags[18] != 8 {
		t.Fatalf("dynamic tags = %v, want DT_REL and DT_RELSZ=8", tags)
	}
	if _, ok := tags[7]; ok {
		t.Fatalf("ARM dynamic table still carries DT_RELA: %v", tags)
	}
}

func TestARMPCRelWordResolvesWithoutDynamicReloc(t *testing.T) {
	o := obj.New("test")
	text := o.Sec(".text.entry", obj.SHF_ALLOC|obj.SHF_EXECINSTR, obj.SHT_PROGBITS, 4)
	text.Add(make([]byte, 4))
	o.Define("_start", text, 0, true, true)
	data := o.Sec(".data.d", obj.SHF_ALLOC|obj.SHF_WRITE, obj.SHT_PROGBITS, 4)
	data.Add([]byte{1, 2, 3, 4})
	o.Define("d", data, 0, true, false)
	text.Relocs = append(text.Relocs, obj.Reloc{Off: 0, Kind: obj.ARMPCRelWord, Sym: "d", Addend: 2})

	image, err := Link([]*obj.Object{o}, Options{Machine: EM_ARM, Entry: "_start"})
	if err != nil {
		t.Fatal(err)
	}
	f, err := elf.NewFile(bytes.NewReader(image))
	if err != nil {
		t.Fatal(err)
	}
	got := binary.LittleEndian.Uint32(mustSection(t, f, ".text")[:4])
	want := data.OutAddr + 2 - text.OutAddr
	if got != want {
		t.Fatalf("pc-rel word = %#x, want %#x", got, want)
	}
	if f.Section(".dynamic") != nil || f.Section(".rel.dyn") != nil {
		t.Fatalf("PC-relative-only image still has relocation metadata")
	}
}

func mustSection(t *testing.T, f *elf.File, name string) []byte {
	t.Helper()
	s := f.Section(name)
	if s == nil {
		t.Fatalf("missing section %s", name)
	}
	b, err := s.Data()
	if err != nil {
		t.Fatal(err)
	}
	return b
}
