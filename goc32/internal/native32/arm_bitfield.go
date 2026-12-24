package native32

import (
	"os"
	"regexp"
	"strconv"
	"strings"
)

// `(x >> k) & mask` with a contiguous mask is a bitfield extract, and ARMv7-M
// has an instruction for it.  The emitter builds the pair out of a shift and an
// AND because that is the IR shape it sees before the mask is known:
//
//	asrs r0, r10, #2
//	ands r4, r0, #15        ; -> ubfx r4, r10, #2, #4
//
// CoreMark's matrix benchmark does this twice per multiply-add
// (`matrix_mul_matrix_bitextract`), and one instruction inside that loop is
// worth about eleven ticks.
//
// UBFX is a single 32-bit Thumb-2 instruction, exactly the size of the two
// 16-bit instructions it replaces, so the rewrite never grows the text; it only
// removes a dependent shift from the critical path.  Because UBFX does not set
// the condition flags, the fold is only taken when no reader of the AND's flags
// comes before the next flag-setting instruction.
//
// Kill switch: TOSCC_NO_ARMBITFIELD.

var (
	armShiftImmRe = regexp.MustCompile(`^(?:asrs|lsrs) (r(?:[0-9]|1[0-2])), (r(?:[0-9]|1[0-2])), #([0-9]+)$`)
	armAndMaskRe  = regexp.MustCompile(`^ands (r(?:[0-9]|1[0-2])), (r(?:[0-9]|1[0-2])), #([0-9]+)$`)
)

func armShrinkBitfields(src string) string {
	if os.Getenv("TOSCC_NO_ARMBITFIELD") != "" {
		return src
	}
	if !strings.Contains(src, "ands ") {
		return src
	}
	lines := strings.Split(src, "\n")
	out := make([]string, 0, len(lines))
	for i := 0; i < len(lines); i++ {
		if !strings.HasPrefix(lines[i], "\t") {
			out = append(out, lines[i])
			continue
		}
		body := armStripComment(strings.TrimSpace(lines[i]))
		ms := armShiftImmRe.FindStringSubmatch(body)
		if ms == nil || i+1 >= len(lines) || !strings.HasPrefix(lines[i+1], "\t") {
			out = append(out, lines[i])
			continue
		}
		mb := armAndMaskRe.FindStringSubmatch(armStripComment(strings.TrimSpace(lines[i+1])))
		if mb == nil || mb[2] != ms[1] {
			out = append(out, lines[i])
			continue
		}
		shift, _ := strconv.Atoi(ms[3])
		mask, _ := strconv.Atoi(mb[3])
		width := armMaskWidth(mask)
		if width <= 0 || shift+width > 32 {
			out = append(out, lines[i])
			continue
		}
		// Dropping the shift also drops its only writer of the shifted register.
		if mb[1] != ms[1] && !armDeadAfter(lines, i+2, ms[1]) {
			out = append(out, lines[i])
			continue
		}
		if !armFlagsUnusedAfter(lines, i+1) {
			out = append(out, lines[i])
			continue
		}
		out = append(out, "\tubfx "+mb[1]+", "+ms[2]+", #"+strconv.Itoa(shift)+", #"+strconv.Itoa(width))
		i++
	}
	return strings.Join(out, "\n")
}

// armMaskWidth returns log2(mask+1) when mask is a contiguous low-bit mask.
func armMaskWidth(mask int) int {
	if mask <= 0 || mask > 0xFFFFFFFF {
		return 0
	}
	w := 0
	for v := mask; v > 0; v >>= 1 {
		if v&1 == 0 {
			return 0
		}
		w++
	}
	return w
}

// armFlagsUnusedAfter reports that the flags written by lines[i] are dead: the
// next flag-setting instruction comes before any consumer of them.
func armFlagsUnusedAfter(lines []string, i int) bool {
	for j := i + 1; j < len(lines) && j < i+8; j++ {
		line := lines[j]
		if !strings.HasPrefix(line, "\t") {
			return false
		}
		b := armStripComment(strings.TrimSpace(line))
		if b == "" {
			continue
		}
		f := strings.Fields(b)
		if len(f) == 0 {
			return false
		}
		if f[0] == "cbz" || f[0] == "cbnz" || armCondMnemonics[f[0]] {
			return false
		}
		switch f[0] {
		case "b", "bx", "pop", "it":
			return false
		}
		if armSetsFlags(b) {
			return true
		}
	}
	return false
}
