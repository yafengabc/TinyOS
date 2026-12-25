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

// armSpAddrFoldModeSize folds stack-address temporaries.  In size modes a
// nonzero inner offset also folds for loads; stores keep their inner offset
// because a rewritten `str rX, [sp, #N]` is mistaken for a dead local-slot
// write by the later pool DSE passes.  stores=false restricts the pass to
// loads, which is the safe subset while the store-side interaction with the
// slot forwarding passes is still being audited.
func armSpAddrFoldMode(src string, stores bool) string {
	return armSpAddrFoldModeSize(src, stores, 0)
}

func armSpAddrFoldModeSize(src string, stores bool, sizeLevel int) string {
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
					if op, dst, inner, ok2 := armLoadStoreThrough(body, reg); ok2 &&
						(inner == 0 || (sizeLevel > 0 && strings.HasPrefix(op, "ldr"))) &&
						armSpOffOK(op, off+inner) &&
						(stores || strings.HasPrefix(op, "ldr")) {
						if !armReadBeforeWrite(lines[j+1:], reg) {
							total := off + inner
							out = append(out, "\t"+op+" "+dst+", [sp, #"+strconv.Itoa(total)+"]")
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
// with or without a #offset) and returns the opcode, destination text and
// inner offset.
func armLoadStoreThrough(body, reg string) (string, string, int, bool) {
	f := strings.Fields(body)
	if len(f) < 3 {
		return "", "", 0, false
	}
	op := f[0]
	switch op {
	case "ldr", "str", "ldrb", "strb", "ldrh", "strh", "ldrsh", "ldrsb":
	default:
		return "", "", 0, false
	}
	dst := strings.TrimSuffix(f[1], ",")
	if !armRegRe.MatchString(dst) {
		return "", "", 0, false
	}
	rest := strings.Join(f[2:], " ")
	rest = strings.ReplaceAll(rest, " ", "")
	if !strings.HasPrefix(rest, "["+reg+"]") &&
		!(strings.HasPrefix(rest, "["+reg+",#") && strings.HasSuffix(rest, "]")) {
		return "", "", 0, false
	}
	inner := rest[len("["+reg) : len(rest)-1]
	if inner == "" {
		return op, dst, 0, true
	}
	if !strings.HasPrefix(inner, ",#") {
		return "", "", 0, false
	}
	off, err := strconv.Atoi(strings.TrimPrefix(inner, ",#"))
	if err != nil || off < 0 {
		return "", "", 0, false
	}
	return op, dst, off, true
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

// armFoldAddrRegions folds a late straight-line region that materialises
// `add rX, sp, #off` once and then accesses it several times, including stores
// with an inner displacement:
//
//	add r1, sp, #76
//	str r0, [r1, #4]
//	str r0, [r1, #8]
//
// becomes
//
//	str r0, [sp, #80]
//	str r0, [sp, #84]
//
// It runs at the end of the size-mode ARM pipeline, after slot forwarding and
// pool DSE, so the rewritten sp-relative stores cannot be mistaken for local
// slot writes by those passes.
func armFoldAddrRegions(src string) string {
	lines := strings.Split(src, "\n")
	out := make([]string, 0, len(lines))
	for i := 0; i < len(lines); {
		if !strings.HasPrefix(lines[i], "\t") {
			out = append(out, lines[i])
			i++
			continue
		}
		body := armStripComment(strings.TrimSpace(lines[i]))
		reg, off, ok := armSpAddrTemp(body)
		if !ok {
			out = append(out, lines[i])
			i++
			continue
		}
		replace := map[int]string{}
		lastFold := -1
		scanEnd := i
		killed := false
		abort := false
		for j := i + 1; j < len(lines); j++ {
			line := lines[j]
			if !strings.HasPrefix(line, "\t") {
				break
			}
			nb := armStripComment(strings.TrimSpace(line))
			if nb == "" {
				scanEnd = j
				continue
			}
			if strings.HasPrefix(nb, ".") {
				break
			}
			f := strings.Fields(nb)
			if len(f) == 0 {
				scanEnd = j
				continue
			}
			op := f[0]
			if op == "push" || op == "pop" || op == "b" || op == "bl" || op == "blx" ||
				op == "bx" || op == "ret" || op == "cbz" || op == "cbnz" || op == "it" ||
				strings.HasPrefix(op, "it") || armCondMnemonics[op] {
				break
			}
			if armWrites(nb) == "sp" {
				break
			}
			scanEnd = j
			if !armHasReg(nb, reg) {
				continue
			}
			if mop, dst, inner, ok2 := armLoadStoreThrough(nb, reg); ok2 {
				if !strings.HasPrefix(mop, "ld") && dst == reg {
					abort = true
					break
				}
				total := off + inner
				if !armSpOffOK(mop, total) {
					abort = true
					break
				}
				replace[j] = "\t" + mop + " " + dst + ", [sp, #" + strconv.Itoa(total) + "]"
				lastFold = j
				if strings.HasPrefix(mop, "ld") && dst == reg {
					killed = true
					break
				}
				continue
			}
			if armWrites(nb) == reg && !armReadsReg(nb, reg) {
				killed = true
				break
			}
			abort = true
			break
		}
		if abort || len(replace) == 0 {
			out = append(out, lines[i])
			i++
			continue
		}
		if !killed {
			after := lines[lastFold+1:]
			if armReadBeforeWrite(after, reg) || armReturnValueLive(after, reg) {
				out = append(out, lines[i])
				i++
				continue
			}
		}
		for j := i + 1; j <= scanEnd; j++ {
			if nl, ok := replace[j]; ok {
				out = append(out, nl)
			} else {
				out = append(out, lines[j])
			}
		}
		i = scanEnd + 1
	}
	return strings.Join(out, "\n")
}
