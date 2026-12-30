package tinyos

import (
	"encoding/binary"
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
