package toolchain

import (
	"strings"

	"toscc/internal/as"
	"toscc/internal/ld"
	"toscc/internal/obj"
)

// Object is one in-memory assembled translation unit shared with goc32's
// internal assembler/linker.
type Object = obj.Object

// LinkOptions configures the in-process TinyOS ELF linker.
type LinkOptions struct {
	Machine        uint16
	Thumb          bool
	RVC            bool
	PadPages       bool
	Trim           bool
	Entry          string
	PadCount       *int
	RelaxUnaligned bool
	RelaxJalToCJ   *bool
}

type marchFlags struct {
	rvc, zba, zbb, zbs, zcb, zcmp bool
}

// parseMarch extracts the RV32 extensions the assembler needs from a
// -march= string (without the -march= prefix), for example
// "rv32imac_zba_zbb_zbs_zcb_zcmp".
func parseMarch(march string) marchFlags {
	march = strings.ToLower(strings.TrimSpace(march))
	var f marchFlags
	if march == "" {
		return f
	}
	base, ext, _ := strings.Cut(march, "_")
	if strings.ContainsRune(base, 'c') {
		f.rvc = true
	}
	for _, tok := range strings.Split(ext, "_") {
		switch tok {
		case "":
		case "zba":
			f.zba = true
		case "zbb":
			f.zbb = true
		case "zbs":
			f.zbs = true
		case "zcb":
			f.zcb = true
		case "zcmp":
			f.zcmp = true
		}
		if strings.HasPrefix(tok, "zc") {
			f.rvc = true
		}
	}
	return f
}

// AssembleRV32 assembles toscc-style RV32 assembly with goc32's in-process
// assembler. The march string controls RVC and the Zba/Zbb/Zbs/Zcb/Zcmp
// encodings.
func AssembleRV32(src []byte, file, march string) (*Object, error) {
	f := parseMarch(march)
	return as.Assemble(src, as.Opt{
		Arch: as.RV32, File: file, RVC: f.rvc,
		Zba: f.zba, Zbb: f.zbb, Zbs: f.zbs, Zcb: f.zcb, Zcmp: f.zcmp,
	})
}

// AssembleARM assembles Thumb-1/Thumb-2 assembly with the in-process
// assembler.
func AssembleARM(src []byte, file string, thumb1 bool) (*Object, error) {
	arch := as.Thumb2
	if thumb1 {
		arch = as.Thumb1
	}
	return as.Assemble(src, as.Opt{Arch: arch, File: file})
}

// Link links in-memory objects into a position-independent TinyOS ELF image.
func Link(objs []*Object, opt LinkOptions) ([]byte, error) {
	machine := opt.Machine
	if machine == 0 {
		machine = ld.EM_RISCV
	}
	return ld.Link(objs, ld.Options{
		Machine:        machine,
		Thumb:          opt.Thumb,
		RVC:            opt.RVC,
		PadPages:       opt.PadPages,
		Trim:           true,
		Entry:          opt.Entry,
		PadCount:       opt.PadCount,
		RelaxUnaligned: opt.RelaxUnaligned,
		RelaxJalToCJ:   opt.RelaxJalToCJ,
	})
}

// LinkRV32 links goc32 in-memory objects into a position-independent TinyOS
// ELF image.
func LinkRV32(objs []*Object, opt LinkOptions) ([]byte, error) {
	if opt.Machine == 0 {
		opt.Machine = ld.EM_RISCV
	}
	return Link(objs, opt)
}
