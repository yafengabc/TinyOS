package native32

import (
	"os"
	"regexp"
	"strconv"
	"strings"
)

// The emitter lowers every `trunc` to i16/i8 and every sign extension with an
// explicit instruction, so a value that is already known to be in range gets
// widened a second time:
//
//	ands r0, r0, #127
//	uxth r0, r0        @ 0..127 already fits a halfword
//
// That shape is common in the per-node helpers of CoreMark's list benchmark
// (calc_func extends the same register chain four times on the hot path).
//
// The 16-bit UXTB/UXTH/SXTB/SXTH encodings do not set the condition flags, and
// ARMv7-M has no flag-setting variant of them at all, so dropping an extension
// can never disturb a later conditional branch; and when the value is already
// inside the destination width the drop is invisible to every reader.
//
// The pass is text level and local: it looks back at most armExtendWindow
// instructions inside one straight-line block and stops at the first line it
// cannot reason about (label, branch, call, flag writer, or any other write of
// the register).

const armExtendWindow = 8

var (
	armExtendRe  = regexp.MustCompile(`^(uxtb|uxth|sxtb|sxth) (r(?:[0-9]|1[0-2])), (r(?:[0-9]|1[0-2]))$`)
	armAndImmRe  = regexp.MustCompile(`^ands (r(?:[0-9]|1[0-2])), (r(?:[0-9]|1[0-2])), #([0-9]+)$`)
	armExtLoadRe = regexp.MustCompile(`^(ldrb|ldrh|ldrsb|ldrsh) (r(?:[0-9]|1[0-2])),`)
)

// armExtendBoundary lists instructions that end a straight-line block for the
// scan: control flow leaves, flags are consumed, or the register file is
// restored wholesale.
var armExtendBoundary = map[string]bool{
	"b": true, "bl": true, "bx": true, "blx": true,
	"cbz": true, "cbnz": true,
	"cmp": true, "cmn": true, "tst": true, "teq": true,
	"it": true, "pop": true, "push": true,
	"add sp": true, "sub sp": true,
}

func armDropRedundantExtend(src string) string {
	if os.Getenv("TOSCC_NO_ARMEXTEND") != "" {
		return src
	}
	if !strings.Contains(src, "uxth") && !strings.Contains(src, "uxtb") &&
		!strings.Contains(src, "sxth") && !strings.Contains(src, "sxtb") {
		return src
	}
	lines := strings.Split(src, "\n")
	out := make([]string, 0, len(lines))
	for i, line := range lines {
		if strings.HasPrefix(line, "\t") {
			body := armStripComment(strings.TrimSpace(line))
			if m := armExtendRe.FindStringSubmatch(body); m != nil && m[2] == m[3] &&
				armExtendKnown(lines, i, m[1], m[2]) {
				continue
			}
		}
		out = append(out, line)
	}
	return strings.Join(out, "\n")
}

// armExtendKnown reports that the value in reg was already produced in a width
// that makes the extension at lines[i] a no-op.
func armExtendKnown(lines []string, i int, op, reg string) bool {
	for j := i - 1; j >= 0 && j >= i-armExtendWindow; j-- {
		line := lines[j]
		if !strings.HasPrefix(line, "\t") {
			return false // label or directive: block boundary
		}
		body := armStripComment(strings.TrimSpace(line))
		if body == "" || strings.HasPrefix(body, ".") {
			return false
		}
		f := strings.Fields(body)
		if armExtendBoundary[f[0]] || armInvert[f[0]] != "" {
			return false
		}
		if f[0] == "add" || f[0] == "sub" {
			if len(f) > 1 && strings.TrimSuffix(f[1], ",") == "sp" {
				return false
			}
		}
		if m := armExtendRe.FindStringSubmatch(body); m != nil && m[2] == reg {
			return armExtendCovers(op, m[1])
		}
		if m := armAndImmRe.FindStringSubmatch(body); m != nil && m[1] == reg {
			imm, err := strconv.Atoi(m[3])
			if err != nil {
				return false
			}
			return armExtendCoversImm(op, imm)
		}
		if m := armExtLoadRe.FindStringSubmatch(body); m != nil && m[2] == reg {
			return armExtendCoversLoad(op, m[1])
		}
		if armWrites(body) == reg {
			return false
		}
	}
	return false
}

// armExtendCovers reports whether widen (the earlier extension) already leaves
// the value inside the range that op would produce.
func armExtendCovers(op, widen string) bool {
	switch op {
	case "uxtb":
		return widen == "uxtb"
	case "uxth":
		return widen == "uxtb" || widen == "uxth"
	case "sxtb":
		return widen == "sxtb"
	case "sxth":
		return widen == "sxtb" || widen == "sxth"
	}
	return false
}

func armExtendCoversImm(op string, imm int) bool {
	switch op {
	case "uxtb":
		return imm >= 0 && imm <= 0xFF
	case "uxth":
		return imm >= 0 && imm <= 0xFFFF
	case "sxtb":
		return imm >= 0 && imm <= 0x7F
	case "sxth":
		return imm >= 0 && imm <= 0x7FFF
	}
	return false
}

func armExtendCoversLoad(op, load string) bool {
	switch op {
	case "uxtb":
		return load == "ldrb"
	case "uxth":
		return load == "ldrb" || load == "ldrh"
	case "sxtb":
		return load == "ldrsb"
	case "sxth":
		return load == "ldrsb" || load == "ldrsh"
	}
	return false
}
