package main

import "testing"

func TestInstructionStraddle(t *testing.T) {
	// 0xffc: c.nop (2), 0xffe: 32-bit instruction (crosses), 0x1002: c.nop
	code := []byte{
		0x01, 0x00, // c.nop at 0xffc
		0x13, 0x00, 0x00, 0x00, // 32-bit at 0xffe..0x1001
		0x01, 0x00,
	}
	addr, size, ok := instructionStraddle(code, 0xffc)
	if !ok || addr != 0xffe || size != 4 {
		t.Fatalf("straddle = %#x %d %v, want 0xffe 4 true", addr, size, ok)
	}
	// Same byte count but all compressed: c.nop at 0xffe, c.nop at 0x1000
	code2 := []byte{
		0x01, 0x00, // 0xffc
		0x01, 0x00, // 0xffe
		0x01, 0x00, // 0x1000
		0x01, 0x00, // 0x1002
	}
	if _, _, ok := instructionStraddle(code2, 0xffc); ok {
		t.Fatal("compressed instructions falsely straddling")
	}
}

func TestRVCFallbackTargets(t *testing.T) {
	for _, name := range []string{"esp32c6", "rp2350rv"} {
		if !rvcPageFallbackTarget(targets[name]) {
			t.Fatalf("%s should enable 4 KiB page fallback", name)
		}
	}
	for _, name := range []string{"rv32", "rv32nc", "esp32c3", "arm", "rp2350"} {
		if rvcPageFallbackTarget(targets[name]) {
			t.Fatalf("%s should not force the 4 KiB page fallback", name)
		}
	}
}
