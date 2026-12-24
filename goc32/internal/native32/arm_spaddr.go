package native32

import (
	"strconv"
	"strings"
)

// armSpAddrFold collapses a stack-address temporary into the direct
// sp-relative load/store form:
//
//	add r0, sp, #16        add r0, sp, #16
//	ldr r2, [r0]      ->   ldr r2, [sp, #16]
//
// The emitter materialises `&slot` in a scratch register whenever it needs a
// slot address for something other than a plain access, and the very next
// instruction is then almost always a load or store through exactly that
// register.  Folding the pair halves the traffic on every spilled local,
// which is what keeps a call-free byte loop such as core_bench_state's at
// eleven instructions per element instead of eight.
//
// Folding is only safe when the address register is not needed again, so the
// register must be dead at the fold point (see armReadBeforeWrite), and the
// resulting sp offset must be encodable in the narrow Thumb form; anything
// else is left alone.
func armSpAddrFold(src string) string { return armSpAddrFoldMode(src, true) }

// armSpAddrFoldMode folds stack-address temporaries.  stores=false restricts it
// to loads, which is the safe subset while the store-side interaction with the
// slot forwarding passes is still being audited.
func armSpAddrFoldMode(src string, stores bool) string {
	lines := strings.Split(src, "\n")
	out := make([]string, 0, len(lines))
	for i := 0; i < len(lines); i++ {
		line := lines[i]
		if strings.HasPrefix(line, "\t") {
			if reg, off, ok := armSpAddrTemp(armStripComment(strings.TrimSpace(line))); ok {
				j := i + 1
				for j < len(lines) && strings.TrimSpace(lines[j]) == "" {
					j++
				}
				if j < len(lines) && strings.HasPrefix(lines[j], "\t") {
					body := armStripComment(strings.TrimSpace(lines[j]))
					if op, dst, ok2 := armLoadStoreThrough(body, reg); ok2 && armSpOffOK(op, off) &&
						(stores || strings.HasPrefix(op, "ldr")) {
						if !armReadBeforeWrite(lines[j+1:], reg) {
							out = append(out, "\t"+op+" "+dst+", [sp, #"+strconv.Itoa(off)+"]")
							i = j
							continue
						}
					}
				}
			}
		}
		out = append(out, line)
	}
	return strings.Join(out, "\n")
}

// armSpAddrTemp matches `add rX, sp, #K` and returns the register and offset.
func armSpAddrTemp(body string) (string, int, bool) {
	f := strings.Fields(body)
	// `adds` would be removing a flag-setting instruction; the emitter only uses
	// the non-flag form for address temporaries, so refuse anything else.
	if len(f) != 4 || f[0] != "add" {
		return "", 0, false
	}
	reg := strings.TrimSuffix(f[1], ",")
	// Only the volatile scratch registers are candidates: armReadBeforeWrite
	// treats a label or a call as the end of the value's life, which is exactly
	// the emitter's invariant for r0-r3/r12 and would be wrong for a
	// callee-saved register that carries a variable across a block boundary.
	if !armRegRe.MatchString(reg) || !armVolatile(reg) {
		return "", 0, false
	}
	if strings.TrimSuffix(f[2], ",") != "sp" {
		return "", 0, false
	}
	if !strings.HasPrefix(f[3], "#") {
		return "", 0, false
	}
	off, err := strconv.Atoi(strings.TrimPrefix(f[3], "#"))
	if err != nil || off < 0 {
		return "", 0, false
	}
	return reg, off, true
}

// armLoadStoreThrough matches `ldr rY, [rX]` (and the byte/half/signed forms,
// with or without a #0 offset) and returns the opcode and destination text.
func armLoadStoreThrough(body, reg string) (string, string, bool) {
	f := strings.Fields(body)
	if len(f) < 3 {
		return "", "", false
	}
	op := f[0]
	switch op {
	case "ldr", "str", "ldrb", "strb", "ldrh", "strh", "ldrsh", "ldrsb":
	default:
		return "", "", false
	}
	dst := strings.TrimSuffix(f[1], ",")
	if !armRegRe.MatchString(dst) {
		return "", "", false
	}
	rest := strings.Join(f[2:], " ")
	rest = strings.ReplaceAll(rest, " ", "")
	if rest != "["+reg+"]" && rest != "["+reg+",#0]" {
		return "", "", false
	}
	return op, dst, true
}

// armSpOffOK reports whether off is encodable as a narrow Thumb sp-relative
// offset for op.
func armSpOffOK(op string, off int) bool {
	switch op {
	case "ldr", "str":
		return off%4 == 0 && off <= 1020
	case "ldrb", "strb":
		return off <= 31
	case "ldrh", "strh", "ldrsh", "ldrsb":
		return off%2 == 0 && off <= 62
	}
	return false
}
