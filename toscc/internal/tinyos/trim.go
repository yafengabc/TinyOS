package tinyos

import (
	"encoding/binary"
	"os"
)

// trimELFSections drops the section header table and section-name string table
// from a linked ELF32 little-endian user program. The TinyOS loader only uses
// program headers (PT_LOAD/PT_NOTE/PT_DYNAMIC); this mirrors
// internal/build.TrimELFSections and avoids carrying section headers through
// LZ4TOS compression and into the task heap allocation.
func trimELFSections(path string) (int, error) {
	st, err := os.Stat(path)
	if err != nil {
		return 0, err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return 0, err
	}
	if len(data) < 52 || string(data[:4]) != "\x7fELF" || data[4] != 1 || data[5] != 1 {
		return 0, nil
	}
	shoff := uint64(binary.LittleEndian.Uint32(data[32:]))
	shentsize := uint64(binary.LittleEndian.Uint16(data[46:]))
	shnum := uint64(binary.LittleEndian.Uint16(data[48:]))
	if shoff == 0 || shnum == 0 || shentsize == 0 {
		return 0, nil
	}
	if shoff+shentsize*shnum != uint64(len(data)) {
		return 0, nil
	}
	phoff := uint64(binary.LittleEndian.Uint32(data[28:]))
	phentsize := uint64(binary.LittleEndian.Uint16(data[42:]))
	phnum := uint64(binary.LittleEndian.Uint16(data[44:]))
	if phentsize < 32 || phnum == 0 || phoff+phentsize*phnum > uint64(len(data)) {
		return 0, nil
	}
	var keep uint64
	for i := uint64(0); i < phnum; i++ {
		o := phoff + i*phentsize
		poff := uint64(binary.LittleEndian.Uint32(data[o+4:]))
		filesz := uint64(binary.LittleEndian.Uint32(data[o+16:]))
		if poff > uint64(len(data)) || poff+filesz > uint64(len(data)) {
			return 0, nil
		}
		if poff+filesz > keep {
			keep = poff + filesz
		}
	}
	if keep == 0 || keep > shoff || keep < 52 {
		return 0, nil
	}
	binary.LittleEndian.PutUint32(data[32:], 0)
	binary.LittleEndian.PutUint16(data[46:], 0)
	binary.LittleEndian.PutUint16(data[48:], 0)
	binary.LittleEndian.PutUint16(data[50:], 0)
	trimmed := data[:keep]
	if err := os.WriteFile(path, trimmed, st.Mode().Perm()); err != nil {
		return 0, err
	}
	return len(data) - len(trimmed), nil
}
