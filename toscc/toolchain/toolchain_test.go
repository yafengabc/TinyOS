package toolchain

import (
	"bytes"
	"debug/elf"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
)

func TestParseMarchFlags(t *testing.T) {
	f := parseMarch("rv32imac_zba_zbb_zbs_zcb_zcmp")
	for name, got := range map[string]bool{
		"rvc": f.rvc, "zba": f.zba, "zbb": f.zbb,
		"zbs": f.zbs, "zcb": f.zcb, "zcmp": f.zcmp,
	} {
		if !got {
			t.Errorf("parseMarch full: %s = false", name)
		}
	}
	f = parseMarch("rv32ima_zba")
	if f.rvc || !f.zba || f.zbb || f.zbs || f.zcb || f.zcmp {
		t.Fatalf("parseMarch rv32ima_zba flags = %+v", f)
	}
	f = parseMarch("rv32ima_zcb")
	if !f.rvc || !f.zcb {
		t.Fatalf("parseMarch Zcb should imply compressed encodings: %+v", f)
	}
}

func TestObjectSaveLoadRoundTrip(t *testing.T) {
	src := "\t.section .text.entry,\"ax\",@progbits\n" +
		".globl _start\n_start:\n" +
		".Lhi:\n\tauipc a0, %pcrel_hi(.Ldata)\n\taddi a0, a0, %pcrel_lo(.Lhi)\n" +
		"\tret\n" +
		"\t.pushsection .rodata,\"a\",@progbits\n.Ltbl:\n\t.short _start-.Ltbl\n" +
		"\t.popsection\n" +
		"\t.pushsection .rvdata,\"aw\",@progbits\n.Ldata:\n\t.word 7\n\t.popsection\n"
	o, err := AssembleRV32([]byte(src), "roundtrip.s", "rv32im")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "roundtrip.o")
	if err := SaveObject(path, o); err != nil {
		t.Fatal(err)
	}
	got, err := LoadObject(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Secs) != len(o.Secs) {
		t.Fatalf("sections = %d, want %d", len(got.Secs), len(o.Secs))
	}
	for i := range o.Secs {
		a, b := o.Secs[i], got.Secs[i]
		if a.Name != b.Name || a.Flags != b.Flags || a.Type != b.Type ||
			a.Align != b.Align || a.Size != b.Size || !bytes.Equal(a.Data, b.Data) {
			t.Errorf("section %d mismatch: %+v vs %+v", i, a, b)
		}
		if len(a.Relocs) != len(b.Relocs) {
			t.Fatalf("section %s relocs = %d, want %d", a.Name, len(b.Relocs), len(a.Relocs))
		}
		for j := range a.Relocs {
			if a.Relocs[j] != b.Relocs[j] {
				t.Errorf("section %s reloc %d: %+v vs %+v", a.Name, j, a.Relocs[j], b.Relocs[j])
			}
		}
	}
	for name, a := range o.Syms {
		b, ok := got.Syms[name]
		if !ok {
			t.Fatalf("missing symbol %q", name)
		}
		if (a.Sec == nil) != (b.Sec == nil) ||
			a.Value != b.Value || a.Global != b.Global || a.Func != b.Func {
			t.Errorf("symbol %q mismatch: %+v vs %+v", name, a, b)
		}
	}
	// A non-object file must fail cleanly.
	if err := os.WriteFile(path, []byte("\x7fELF\x01\x01\x01"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadObject(path); err == nil {
		t.Fatal("LoadObject accepted an ELF file")
	}
}

func TestAssembleLinkPCRelAndTableDiffs(t *testing.T) {
	src := `	.section .text.entry,"ax",@progbits
	.globl _start
_start:
.Lanchor:
.Lhi:
	auipc a0, %pcrel_hi(.Lval)
	addi a0, a0, %pcrel_lo(.Lhi)
.Lhi2:
	auipc a2, %pcrel_hi(.Ltbl)
	lw a1, %pcrel_lo(.Lhi2)(a2)
.Lhi3:
	auipc a3, %pcrel_hi(.Lval)
	sw a0, %pcrel_lo(.Lhi3)(a3)
.Lend:
	ret
	.pushsection .rodata,"a",@progbits
.Ltbl:
	.short .Lend-.Lanchor
	.word .Lend-.Ltbl
	.popsection
	.pushsection .rvdata,"aw",@progbits
.Lval:
	.word 0x11223344
	.popsection
`
	// RVC is off so every instruction is 4 bytes: 7 instructions = 28.
	o, err := AssembleRV32([]byte(src), "link.s", "rv32im")
	if err != nil {
		t.Fatal(err)
	}
	image, err := LinkRV32([]*Object{o}, LinkOptions{Entry: "_start"})
	if err != nil {
		t.Fatal(err)
	}
	f, err := elf.NewFile(bytes.NewReader(image))
	if err != nil {
		t.Fatal(err)
	}
	var text, ro, data []byte
	for _, p := range f.Progs {
		if p.Type != elf.PT_LOAD || p.Filesz == 0 {
			continue
		}
		buf := make([]byte, p.Filesz)
		if _, err := p.ReadAt(buf, 0); err != nil {
			t.Fatal(err)
		}
		switch p.Vaddr {
		case 0:
			text = buf
		case 32:
			ro = buf
		case 64:
			data = buf
		}
	}
	wantText := []uint32{
		0x00000517, // auipc a0, %pcrel_hi(.Lval)  delta 64 -> hi 0
		0x04050513, // addi a0, a0, 64
		0x00000617, // auipc a2, %pcrel_hi(.Ltbl) delta 24 -> hi 0
		0x01862583, // lw a1, 24(a2)
		0x00000697, // auipc a3, %pcrel_hi(.Lval) delta 48 from pc16 -> hi 0
		0x02a6a823, // sw a0, 48(a3)
		0x00008067, // ret
	}
	if len(text) != len(wantText)*4 {
		t.Fatalf("text size = %d, want %d", len(text), len(wantText)*4)
	}
	for i, w := range wantText {
		if got := binary.LittleEndian.Uint32(text[i*4:]); got != w {
			t.Errorf("text[%d] = %#08x, want %#08x", i, got, w)
		}
	}
	if len(ro) < 6 {
		t.Fatalf("rodata = %x", ro)
	}
	if got := binary.LittleEndian.Uint16(ro); got != 24 {
		t.Errorf("short diff = %d, want 24", got)
	}
	if got := int32(binary.LittleEndian.Uint32(ro[2:])); got != -8 {
		t.Errorf("word diff = %d, want -8", got)
	}
	if len(data) < 4 || binary.LittleEndian.Uint32(data) != 0x11223344 {
		t.Errorf("rvdata = %x, want 44332211", data)
	}
}
