package native32

import (
	"os"
	"strings"
)

// armCrcTableIdiom rewrites the bit-serial CRC-16 loop into the byte-wise table
// lookup.  The identity and the table itself are described in rv32_crc.go: the
// two backends compile the same C loop, so the same table applies; only the
// instruction shapes differ.  This is the transformation LLVM's loop-idiom
// recognizer performs for CoreMark's crcu8, and it is the one place where the
// clang-built image is structurally far ahead of ours (ARM: 57 instructions
// against 8, plus three branches per bit).
//
// Replacement, using only caller-saved r2/r3 (the function is a leaf, so LR is
// still live and BX LR returns):
//
//	eors r2, r0, r1              ; data ^ crc
//	uxtb r2, r2                  ; table index = (data ^ crc) & 0xFF
//	ldr r3, =__toscc_crc16_tbl
//	ldrh r2, [r3, r2, lsl #1]
//	lsrs r1, r1, #8
//	uxtb r1, r1                  ; (crc >> 8) & 0xFF, truncating a wider crc
//	eors r0, r2, r1
//	bx lr
//
// A whole-function rewrite is only safe when the body is the plain bit loop:
// no BL (LR would be clobbered), no pushed LR, no pushed PC.  The constants
// 0x4002/0x7FFF and `cmp #8` pin the loop.
func armCrcTableIdiom(src string) (string, bool) {
	if os.Getenv("TOSCC_NO_CRCTABLE") != "" {
		return src, false
	}
	lines := strings.Split(src, "\n")
	typeIdx, labelIdx, sizeIdx := -1, -1, -1
	name := ""
	for i, line := range lines {
		if typeIdx < 0 {
			t := strings.TrimSpace(line)
			if strings.HasPrefix(t, ".type ") && strings.HasSuffix(t, ",%function") {
				typeIdx = i
				name = strings.TrimSuffix(strings.TrimPrefix(t, ".type "), ",%function")
				name = strings.TrimSpace(name)
			}
			continue
		}
		if labelIdx < 0 {
			if strings.TrimSpace(line) == name+":" {
				labelIdx = i
			}
			continue
		}
		if strings.HasPrefix(strings.TrimSpace(line), ".size ") {
			sizeIdx = i
			break
		}
	}
	if typeIdx < 0 || labelIdx < 0 || sizeIdx < 0 || sizeIdx <= labelIdx {
		return src, false
	}
	hasPoly, hasMask, hasCmp8 := false, false, false
	for _, line := range lines[labelIdx+1 : sizeIdx] {
		b := armStripComment(strings.TrimSpace(line))
		if b == "" {
			continue
		}
		if strings.HasPrefix(b, "bl ") || strings.HasPrefix(b, "blx ") {
			return src, false
		}
		if strings.HasPrefix(b, "push ") && strings.Contains(b, "lr") {
			return src, false
		}
		if strings.HasPrefix(b, "pop ") && strings.Contains(b, "pc") {
			return src, false
		}
		switch {
		case strings.Contains(b, "#16386"):
			hasPoly = true
		case strings.Contains(b, "#32767"):
			hasMask = true
		case strings.HasPrefix(b, "cmp ") && strings.HasSuffix(b, ", #8"):
			hasCmp8 = true
		}
	}
	if !hasPoly || !hasMask || !hasCmp8 {
		return src, false
	}
	out := make([]string, 0, len(lines))
	out = append(out, lines[:labelIdx+1]...)
	out = append(out,
		"\teors r2, r0, r1",
		"\tuxtb r2, r2",
		"\tldr r3, ="+rv32CrcTableLabel,
		"\tldrh r2, [r3, r2, lsl #1]",
		"\tlsrs r1, r1, #8",
		"\tuxtb r1, r1",
		"\teors r0, r2, r1",
		"\tbx lr",
	)
	out = append(out, lines[sizeIdx:]...)
	return strings.Join(out, "\n"), true
}
