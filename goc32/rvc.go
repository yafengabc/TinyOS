package main

import (
	"bytes"
	"debug/elf"
	"io"
)

// rv32CodeStraddle reports the first executable instruction that crosses a
// 4 KiB page boundary.  Hazard3 (RP2350 RV32) and the ESP32-C6 PMP map split
// an RX window at page granularity, so a fetch covering two entries faults
// even when both grant execute; 32-bit instructions can only straddle such a
// boundary when RVC compressed instructions are enabled.  The check mirrors
// internal/build/codepage.go for the standalone toscc linker output.
func rv32CodeStraddle(image []byte) (addr uint32, size int, ok bool) {
	f, err := elf.NewFile(bytes.NewReader(image))
	if err != nil {
		return 0, 0, false
	}
	for _, p := range f.Progs {
		if p.Type != elf.PT_LOAD || p.Flags&elf.PF_X == 0 || p.Filesz == 0 {
			continue
		}
		code, err := io.ReadAll(io.LimitReader(p.Open(), int64(p.Filesz)))
		if err != nil {
			return 0, 0, false
		}
		if a, sz, hit := instructionStraddle(code, uint32(p.Vaddr)); hit {
			return a, sz, true
		}
	}
	return 0, 0, false
}

func instructionStraddle(code []byte, base uint32) (addr uint32, size int, ok bool) {
	for off := 0; off+2 <= len(code); {
		hw := uint32(code[off]) | uint32(code[off+1])<<8
		size = 2
		if hw&3 == 3 {
			size = 4
		}
		if off+size > len(code) {
			return 0, 0, false
		}
		va := base + uint32(off)
		if va/4096 != (va+uint32(size)-1)/4096 {
			return va, size, true
		}
		off += size
	}
	return 0, 0, false
}
