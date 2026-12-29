package tinyos

import (
	"debug/dwarf"
	"debug/elf"
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
)

type codePageStraddle struct {
	Addr uint32
	Size int
	Hit  bool
}

// findCodePageStraddle scans executable PT_LOAD segments of an ELF32 little
// endian RV32 image and returns the first instruction that crosses a 4 KiB
// boundary. Hazard3 (RP2350 RV32) and ESP32-C6 map an executable window with
// page-granular PMP entries, so a single fetch covering two entries faults
// even when both grant execute. With RVC a 32-bit instruction can start two
// bytes before a page boundary; without RVC all instructions are 4-byte
// aligned and cannot straddle.
func findCodePageStraddle(image []byte) codePageStraddle {
	if len(image) < 52 || string(image[:4]) != "\x7fELF" || image[4] != 1 || image[5] != 1 {
		return codePageStraddle{}
	}
	phoff := uint64(binary.LittleEndian.Uint32(image[28:]))
	phentsize := uint64(binary.LittleEndian.Uint16(image[42:]))
	phnum := uint64(binary.LittleEndian.Uint16(image[44:]))
	if phentsize < 32 || phnum == 0 {
		return codePageStraddle{}
	}
	for i := uint64(0); i < phnum; i++ {
		off := phoff + i*phentsize
		if off+32 > uint64(len(image)) {
			break
		}
		h := image[off:]
		if binary.LittleEndian.Uint32(h[0:]) != 1 { // PT_LOAD
			continue
		}
		poff := uint64(binary.LittleEndian.Uint32(h[4:]))
		va := binary.LittleEndian.Uint32(h[8:])
		filesz := uint64(binary.LittleEndian.Uint32(h[16:]))
		flags := binary.LittleEndian.Uint32(h[24:])
		if flags&1 == 0 || filesz == 0 || poff+filesz > uint64(len(image)) {
			continue
		}
		if addr, size, ok := instructionStraddle(image[poff:poff+filesz], va); ok {
			return codePageStraddle{Addr: addr, Size: size, Hit: true}
		}
	}
	return codePageStraddle{}
}

// instructionStraddle walks an instruction stream of mixed 16/32-bit RV32
// instructions. The low two bits of the first halfword give the length:
// 0b11 means 32-bit, anything else 16-bit.
func instructionStraddle(code []byte, base uint32) (addr uint32, size int, ok bool) {
	const page = 4096
	for off := 0; off+2 <= len(code); {
		hw := uint32(code[off]) | uint32(code[off+1])<<8
		sz := 2
		if hw&3 == 3 {
			sz = 4
		}
		if off+sz > len(code) {
			return 0, 0, false
		}
		va := base + uint32(off)
		if va/page != (va+uint32(sz)-1)/page {
			return va, sz, true
		}
		off += sz
	}
	return 0, 0, false
}

// prevCodeInstruction walks the executable segment containing addr and
// returns the start and size of the instruction immediately before it.
func prevCodeInstruction(image []byte, addr uint32) (uint32, int, bool) {
	if len(image) < 52 || string(image[:4]) != "\x7fELF" || image[4] != 1 || image[5] != 1 {
		return 0, 0, false
	}
	phoff := uint64(binary.LittleEndian.Uint32(image[28:]))
	phentsize := uint64(binary.LittleEndian.Uint16(image[42:]))
	phnum := uint64(binary.LittleEndian.Uint16(image[44:]))
	if phentsize < 32 || phnum == 0 {
		return 0, 0, false
	}
	for i := uint64(0); i < phnum; i++ {
		off := phoff + i*phentsize
		if off+32 > uint64(len(image)) {
			break
		}
		h := image[off:]
		if binary.LittleEndian.Uint32(h[0:]) != 1 {
			continue
		}
		poff := uint64(binary.LittleEndian.Uint32(h[4:]))
		va := binary.LittleEndian.Uint32(h[8:])
		filesz := uint64(binary.LittleEndian.Uint32(h[16:]))
		flags := binary.LittleEndian.Uint32(h[24:])
		if flags&1 == 0 || filesz == 0 || poff+filesz > uint64(len(image)) {
			continue
		}
		if addr <= va || uint64(addr-va) >= filesz {
			continue
		}
		code := image[poff : poff+filesz]
		prevAddr, prevSize := uint32(0), 0
		have := false
		for off := 0; off+2 <= len(code); {
			hw := uint32(code[off]) | uint32(code[off+1])<<8
			sz := 2
			if hw&3 == 3 {
				sz = 4
			}
			if off+sz > len(code) {
				break
			}
			vaAt := va + uint32(off)
			if vaAt == addr {
				if have {
					return prevAddr, prevSize, true
				}
				return 0, 0, false
			}
			if vaAt > addr {
				break
			}
			prevAddr, prevSize, have = vaAt, sz, true
			off += sz
		}
		return 0, 0, false
	}
	return 0, 0, false
}

func readCodeWord(image []byte, addr uint32) (uint32, bool) {
	if len(image) < 52 || string(image[:4]) != "\x7fELF" || image[4] != 1 || image[5] != 1 {
		return 0, false
	}
	phoff := uint64(binary.LittleEndian.Uint32(image[28:]))
	phentsize := uint64(binary.LittleEndian.Uint16(image[42:]))
	phnum := uint64(binary.LittleEndian.Uint16(image[44:]))
	if phentsize < 32 || phnum == 0 {
		return 0, false
	}
	for i := uint64(0); i < phnum; i++ {
		off := phoff + i*phentsize
		if off+32 > uint64(len(image)) {
			break
		}
		h := image[off:]
		if binary.LittleEndian.Uint32(h[0:]) != 1 {
			continue
		}
		poff := uint64(binary.LittleEndian.Uint32(h[4:]))
		va := binary.LittleEndian.Uint32(h[8:])
		filesz := uint64(binary.LittleEndian.Uint32(h[16:]))
		flags := binary.LittleEndian.Uint32(h[24:])
		if flags&1 == 0 || filesz == 0 || poff+filesz > uint64(len(image)) {
			continue
		}
		if addr < va || uint64(addr-va)+4 > filesz {
			continue
		}
		start := poff + uint64(addr-va)
		if start+4 > uint64(len(image)) {
			continue
		}
		return binary.LittleEndian.Uint32(image[start : start+4]), true
	}
	return 0, false
}

// sourceLineForAddress resolves a linked code address to the assembly source
// line recorded by the clang integrated assembler with -g.  TinyOS PIE emits
// one input .s/.S file per translation unit/shim; debug line tables let us
// patch the exact instruction that shifts a later fetch across a page.
func sourceLineForAddress(elfPath string, addr uint32) (name string, line int, ok bool) {
	f, err := elf.Open(elfPath)
	if err != nil {
		return "", 0, false
	}
	defer f.Close()
	d, err := f.DWARF()
	if err != nil {
		return "", 0, false
	}
	r := d.Reader()
	for {
		e, err := r.Next()
		if err != nil || e == nil {
			break
		}
		if e.Tag != dwarf.TagCompileUnit {
			continue
		}
		lr, err := d.LineReader(e)
		if err != nil || lr == nil {
			continue
		}
		var le dwarf.LineEntry
		if err := lr.SeekPC(uint64(addr), &le); err != nil {
			continue
		}
		if le.File == nil || le.Line <= 0 || le.EndSequence || le.Address > uint64(addr) {
			continue
		}
		return le.File.Name, le.Line, true
	}
	return "", 0, false
}

func resolveTinyOSAsmPath(workDir, debugName string) (string, bool) {
	name := strings.ReplaceAll(debugName, "\\", "/")
	if i := strings.LastIndexByte(name, '/'); i >= 0 {
		name = name[i+1:]
	}
	name = strings.ReplaceAll(name, "\\", "/")
	if i := strings.LastIndexByte(name, '/'); i >= 0 {
		name = name[i+1:]
	}
	name = filepath.Base(name)
	if name == "" || name == "." {
		return "", false
	}
	candidates := []string{
		filepath.Join(workDir, name),
		filepath.Join(workDir, "shim", name),
	}
	for _, p := range candidates {
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p, true
		}
	}
	return "", false
}

func reassembleTinyOSAsm(clang, asmPath, workDir, march string) error {
	base := filepath.Base(asmPath)
	stem := strings.TrimSuffix(base, filepath.Ext(base))
	return clangAssemble(clang, asmPath, filepath.Join(workDir, stem+".o"), march, true)
}

// insertAsmNopBefore inserts a 2-byte c.nop before the 1-based source line.
func insertAsmNopBefore(path string, line int) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	lines := strings.Split(string(data), "\n")
	if line < 1 || line > len(lines) {
		return os.ErrInvalid
	}
	lines = append(lines[:line-1], append([]string{"\t.2byte 0x0001"}, lines[line-1:]...)...)
	return os.WriteFile(path, []byte(strings.Join(lines, "\n")), 0o644)
}

// expandAsmLineToNC wraps one assembly instruction line in .option norvc so
// its compressed 16-bit encoding becomes the 32-bit non-compressed form,
// shifting following instructions by two bytes while preserving semantics.
// Returns the original file contents and whether the line was a plain
// instruction.
func expandAsmLineToNC(path string, line int) ([]byte, bool, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, false, err
	}
	lines := strings.Split(string(data), "\n")
	if line < 1 || line > len(lines) {
		return data, false, nil
	}
	text := lines[line-1]
	trimmed := strings.TrimSpace(text)
	if trimmed == "" || strings.HasPrefix(trimmed, ".") || strings.HasPrefix(trimmed, "#") || strings.HasSuffix(trimmed, ":") {
		return data, false, nil
	}
	lines[line-1] = "\t.option push\n\t.option norvc\n" + text + "\n\t.option pop"
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")), 0o644); err != nil {
		return data, false, err
	}
	return data, true, nil
}

// repairCodePageStraddles keeps RVC and fixes each 32-bit fetch that would
// cross a 4 KiB page by expanding the preceding 16-bit instruction to its
// 32-bit NC form (shifting the crossing instruction to the next page), or by
// inserting a 2-byte c.nop if NC expansion makes no progress.  It returns the
// number of fixups and true when the linked image no longer straddles.
func repairCodePageStraddles(elfPath, workDir, clang, march string, relink func() error) (int, bool) {
	const maxRepairs = 64
	pads := 0
	for pads < maxRepairs {
		data, err := os.ReadFile(elfPath)
		if err != nil {
			return pads, false
		}
		st := findCodePageStraddle(data)
		if !st.Hit {
			return pads, true
		}
		if st.Size != 4 || st.Addr < 2 || st.Addr%4 != 2 {
			return pads, false
		}
		curName, curLine, curOK := sourceLineForAddress(elfPath, st.Addr)
		origWord, haveOrigWord := readCodeWord(data, st.Addr)
		// True if the edit moved/fixed the crossing instruction or replaced
		// the instruction at the same address with a different one (linker
		// branch relaxation can keep an address while a neighbouring JAL/J
		// shrinks or grows, exposing another instruction at the boundary).
		progressed := func() bool {
			afterData, err := os.ReadFile(elfPath)
			if err != nil {
				return false
			}
			after := findCodePageStraddle(afterData)
			if !after.Hit || after.Addr != st.Addr || after.Size != st.Size {
				return true
			}
			if !haveOrigWord {
				return false
			}
			word, ok := readCodeWord(afterData, after.Addr)
			return ok && word != origWord
		}
		// Prefer replacing the preceding compressed instruction with its NC
		// encoding: same size delta as c.nop, no extra instruction executed.
		// Only do this when the immediately preceding instruction really is
		// 16-bit; st.Addr-2 can also fall inside a preceding 32-bit
		// instruction, in which case there is nothing to expand.
		prevAddr, prevSize, hasPrev := prevCodeInstruction(data, st.Addr)
		if hasPrev && prevSize == 2 {
			prevName, prevLine, prevOK := sourceLineForAddress(elfPath, prevAddr)
			if prevOK {
				if prevPath, ok := resolveTinyOSAsmPath(workDir, prevName); ok {
					backup, changed, perr := expandAsmLineToNC(prevPath, prevLine)
					if perr == nil && changed {
						relinked := false
						if rerr := reassembleTinyOSAsm(clang, prevPath, workDir, march); rerr == nil {
							if rerr = relink(); rerr == nil {
								relinked = true
								if progressed() {
									pads++
									continue
								}
							}
						}
						// Restore and try the c.nop fallback below.
						_ = os.WriteFile(prevPath, backup, 0o644)
						_ = reassembleTinyOSAsm(clang, prevPath, workDir, march)
						if relinked {
							_ = relink()
						}
					}
				}
			}
		}
		if !curOK {
			return pads, false
		}
		curPath, ok := resolveTinyOSAsmPath(workDir, curName)
		if !ok {
			return pads, false
		}
		backup, err := os.ReadFile(curPath)
		if err != nil {
			return pads, false
		}
		// Insert c.nop at the crossing instruction's source line, or at an
		// earlier safe line in the same text section. A line carrying
		// %pcrel_lo must stay adjacent to its %pcrel_hi (to toscc's TinyOSPIE
		// gp base, for example), so inserting immediately before it can make
		// the assembler reject the file. Walking backwards finds the matching
		// %pcrel_hi line or another safe insertion point while keeping the
		// two-byte shift before the straddling instruction.
		lines := strings.Split(string(backup), "\n")
		minLine := textInsertFloor(lines, curLine)
		fixed := false
		maxTries := 32
		for pos, tries := curLine, 0; pos >= minLine && tries < maxTries; pos, tries = pos-1, tries+1 {
			next, ok := asmWithNopBefore(backup, pos)
			if !ok {
				continue
			}
			if err := os.WriteFile(curPath, next, 0o644); err != nil {
				break
			}
			reassembleErr := reassembleTinyOSAsm(clang, curPath, workDir, march)
			if reassembleErr == nil {
				if linkErr := relink(); linkErr == nil {
					if progressed() {
						pads++
						fixed = true
						break
					}
				}
			}
			// Restore the file and ELF before trying an earlier line.
			_ = os.WriteFile(curPath, backup, 0o644)
			_ = reassembleTinyOSAsm(clang, curPath, workDir, march)
			_ = relink()
		}
		if !fixed {
			return pads, false
		}
	}
	return pads, false
}

// textInsertFloor returns the first 1-based line in the same section as line
// that can receive an inserted c.nop without landing before a section switch.
func textInsertFloor(lines []string, line int) int {
	if line < 1 {
		return 1
	}
	floor := 1
	for i := line - 2; i >= 0; i-- {
		t := strings.TrimSpace(lines[i])
		if t == "" || strings.HasPrefix(t, "#") || strings.HasPrefix(t, "//") {
			continue
		}
		if t == ".text" || t == ".data" || t == ".rodata" || t == ".bss" ||
			strings.HasPrefix(t, ".section ") || strings.HasPrefix(t, ".pushsection ") ||
			strings.HasPrefix(t, ".popsection") {
			floor = i + 2 // 1-based line after the section directive
			break
		}
	}
	return floor
}

func asmWithNopBefore(data []byte, line int) ([]byte, bool) {
	lines := strings.Split(string(data), "\n")
	if line < 1 || line > len(lines) {
		return nil, false
	}
	lines = append(lines[:line-1], append([]string{"\t.2byte 0x0001"}, lines[line-1:]...)...)
	return []byte(strings.Join(lines, "\n")), true
}
