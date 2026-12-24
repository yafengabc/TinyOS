package native32

import (
	"os"
	"regexp"
	"strconv"
	"strings"
)

// armCrcUnrollWrappers expands wrappers around the byte-wise CRC-16 table
// leaf into straight-line table steps.
//
// Once armCrcTableIdiom has turned the bit-serial crcu8 into the table leaf,
// CoreMark's crcu16/crcu32 are still ordinary callers:
//
//	crcu16:
//		push {lr}
//		sub sp, #20
//		str r0, [sp, #16]
//		...
//		bl crcu8
//		...
//		bl crcu8
//		add sp, #20
//		pop {pc}
//
// The wrapper is only shuffling the argument bytes, the running CRC and its
// own frame slots around those calls.  Two or four byte steps are sixteen or
// twenty-eight instructions with no call, branch or stack frame, so the
// wrapper's whole body is replaced by the unrolled sequence.  The leaf and any
// bare forwarder (`goc32jmp crcu16`) are left alone.
//
// The rewrite is guarded by a small abstract interpreter over the wrapper
// body.  A call is accepted only when r0 is the next contiguous byte window
// of the original new value and r1 is the running table result, so a wrapper
// that reorders bytes or performs some other computation is not rewritten.
// Only volatile registers, word accesses to the function's own [sp, #N] frame,
// the simple push {lr}/sub sp/pop {pc} prologue and epilogue, and byte
// extract/copy instructions are understood.
//
// Kill switches: TOSCC_NO_CRCTABLE or TOSCC_NO_CRCUNROLL.

const armCrcLeafSteps = 1

var (
	armCrcPushLRRe = regexp.MustCompile(`^push(?:\.w)? \{\s*lr\s*\}$`)
	armCrcPopPCRe  = regexp.MustCompile(`^pop(?:\.w)? \{\s*pc\s*\}$`)
	armCrcSubSpRe  = regexp.MustCompile(`^sub sp, #([0-9]+)$`)
	armCrcAddSpRe  = regexp.MustCompile(`^add sp, #([0-9]+)$`)
	armCrcStkRe    = regexp.MustCompile(`^(str|ldr) (r0|r1|r2|r3|r12), \[sp(?:, #(-?[0-9]+))?\]$`)
	armCrcMoveRe   = regexp.MustCompile(`^movs? (r0|r1|r2|r3|r12), (r0|r1|r2|r3|r12)$`)
	armCrcMaskRe   = regexp.MustCompile(`^(uxtb|uxth) (r0|r1|r2|r3|r12), (r0|r1|r2|r3|r12)$`)
	armCrcShiftRe  = regexp.MustCompile(`^(asrs?|lsrs?) (r0|r1|r2|r3|r12), (r0|r1|r2|r3|r12), #([0-9]+)$`)
	armCrcCallRe   = regexp.MustCompile(`^bl ([A-Za-z_.$][A-Za-z0-9_.$]*)$`)
)

type armCrcValKind uint8

const (
	armCrcUnknown armCrcValKind = iota
	armCrcArg
	armCrcResult
)

// armCrcVal is either a window of bytes [start, start+n) of the original r0
// argument, or the table result after step bytes of the running CRC.  A crc
// argument starts as step 0.
type armCrcVal struct {
	kind     armCrcValKind
	start, n int
	step     int
}

func armCrcKnownArg(start, n int) armCrcVal {
	return armCrcVal{kind: armCrcArg, start: start, n: n}
}

func armCrcKnownResult(step int) armCrcVal {
	return armCrcVal{kind: armCrcResult, step: step}
}

type armCrcFunc struct {
	name        string
	label, size int
}

func armCrcFuncs(lines []string) []armCrcFunc {
	var out []armCrcFunc
	for i, line := range lines {
		t := strings.TrimSpace(line)
		if !strings.HasPrefix(t, ".type ") || !strings.HasSuffix(t, ",%function") {
			continue
		}
		name := strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(t, ".type "), ",%function"))
		if name == "" {
			continue
		}
		label, size := -1, -1
		for j := i + 1; j < len(lines); j++ {
			if strings.TrimSpace(lines[j]) == name+":" {
				label = j
				break
			}
		}
		if label < 0 {
			continue
		}
		for j := label + 1; j < len(lines); j++ {
			if strings.HasPrefix(lines[j], "\t.size ") {
				size = j
				break
			}
		}
		if size < 0 {
			continue
		}
		out = append(out, armCrcFunc{name: name, label: label, size: size})
	}
	return out
}

func armCrcBodyInsns(lines []string) ([]string, bool) {
	var out []string
	for _, line := range lines {
		if strings.TrimSpace(line) == "" {
			continue
		}
		if name, ok := armIsLabelName(line); ok {
			if strings.HasPrefix(name, ".L") {
				continue
			}
			return nil, false
		}
		ib, ok := armInsnText(line)
		if !ok {
			return nil, false
		}
		ib = armStripComment(ib)
		if ib == "" {
			continue
		}
		out = append(out, ib)
	}
	return out, true
}

// armCrcBareForwarder matches a function body that is only a tail branch to
// another function, such as crc16 -> crcu16 after armForwardTailCalls.
func armCrcBareForwarder(body []string) (string, bool) {
	ins, ok := armCrcBodyInsns(body)
	if !ok || len(ins) != 1 {
		return "", false
	}
	f := strings.Fields(ins[0])
	if len(f) != 2 {
		return "", false
	}
	if f[0] == "goc32jmp" || f[0] == "b" {
		return f[1], true
	}
	return "", false
}

func armCrcUsesTable(body []string) bool {
	for _, line := range body {
		ib, ok := armInsnText(line)
		if !ok {
			continue
		}
		if strings.Contains(armStripComment(ib), rv32CrcTableLabel) {
			return true
		}
	}
	return false
}

func armCrcLeaf(body []string) bool {
	if !armCrcUsesTable(body) {
		return false
	}
	for _, line := range body {
		ib, ok := armInsnText(line)
		if !ok {
			continue
		}
		f := strings.Fields(armStripComment(ib))
		if len(f) == 0 {
			continue
		}
		switch f[0] {
		case "bl", "blx", "goc32jmp", "b":
			return false
		}
		switch f[0] {
		case "bx":
			if len(f) == 2 && f[1] != "lr" {
				return false
			}
		default:
			if armCondMnemonics[f[0]] || f[0] == "cbz" || f[0] == "cbnz" {
				return false
			}
		}
	}
	return true
}

// armCrcWrapperSteps verifies wrapper body and returns the number of leaf
// byte steps it performs.
func armCrcWrapperSteps(body []string, steps map[string]int) (int, bool) {
	ins, ok := armCrcBodyInsns(body)
	if !ok || len(ins) < 4 {
		return 0, false
	}
	// Prologue: push {lr}; sub sp, #N.  Epilogue: add sp, #N; pop {pc}.
	if !armCrcPushLRRe.MatchString(ins[0]) {
		return 0, false
	}
	sub := armCrcSubSpRe.FindStringSubmatch(ins[1])
	if sub == nil {
		return 0, false
	}
	frame, err := strconv.Atoi(sub[1])
	if err != nil || frame <= 0 || frame%4 != 0 {
		return 0, false
	}
	last := len(ins) - 1
	if last < 3 || !armCrcPopPCRe.MatchString(ins[last]) {
		return 0, false
	}
	add := armCrcAddSpRe.FindStringSubmatch(ins[last-1])
	if add == nil || add[1] != sub[1] {
		return 0, false
	}
	middle := ins[2 : last-1]

	reg := map[string]armCrcVal{
		"r0": armCrcKnownArg(0, 4),
		"r1": armCrcKnownResult(0),
	}
	slot := map[int]armCrcVal{}
	total := 0
	for _, in := range middle {
		if armCrcPushLRRe.MatchString(in) || armCrcPopPCRe.MatchString(in) ||
			armCrcSubSpRe.MatchString(in) || armCrcAddSpRe.MatchString(in) {
			return 0, false
		}
		if m := armCrcMoveRe.FindStringSubmatch(in); m != nil {
			reg[m[1]] = reg[m[2]]
			continue
		}
		if m := armCrcMaskRe.FindStringSubmatch(in); m != nil {
			v := reg[m[3]]
			switch m[1] {
			case "uxtb":
				if v.kind == armCrcArg && v.n > 1 {
					v.n = 1
				} else if v.kind == armCrcResult {
					v = armCrcUnknownVal()
				}
			case "uxth":
				if v.kind == armCrcArg && v.n > 2 {
					v.n = 2
				}
			}
			reg[m[2]] = v
			continue
		}
		if m := armCrcShiftRe.FindStringSubmatch(in); m != nil {
			k, err := strconv.Atoi(m[4])
			if err != nil || k%8 != 0 {
				return 0, false
			}
			v := reg[m[3]]
			if v.kind == armCrcArg {
				bytes := k / 8
				v.start += bytes
				v.n -= bytes
				if v.n <= 0 || v.start < 0 || v.start >= 4 {
					v = armCrcUnknownVal()
				}
			} else if v.kind == armCrcResult {
				v = armCrcUnknownVal()
			}
			reg[m[2]] = v
			continue
		}
		if m := armCrcStkRe.FindStringSubmatch(in); m != nil {
			off := 0
			if m[3] != "" {
				off, err = strconv.Atoi(m[3])
				if err != nil {
					return 0, false
				}
			}
			if off < 0 || off+4 > frame || off%4 != 0 {
				return 0, false
			}
			if m[1] == "str" {
				slot[off] = reg[m[2]]
			} else {
				if v, ok := slot[off]; ok {
					reg[m[2]] = v
				} else {
					reg[m[2]] = armCrcUnknownVal()
				}
			}
			continue
		}
		if m := armCrcCallRe.FindStringSubmatch(in); m != nil {
			n, ok := steps[m[1]]
			if !ok || n <= 0 {
				return 0, false
			}
			data := reg["r0"]
			crc := reg["r1"]
			if data.kind != armCrcArg || data.start != total || data.n < n {
				return 0, false
			}
			if crc.kind != armCrcResult || crc.step != total {
				return 0, false
			}
			total += n
			reg = map[string]armCrcVal{
				"r0": armCrcKnownResult(total),
				"r1": armCrcUnknownVal(), "r2": armCrcUnknownVal(),
				"r3": armCrcUnknownVal(), "r12": armCrcUnknownVal(),
			}
			continue
		}
		return 0, false
	}
	if total < 2 || total > 4 {
		return 0, false
	}
	out := reg["r0"]
	if out.kind != armCrcResult || out.step != total {
		return 0, false
	}
	return total, true
}

func armCrcUnknownVal() armCrcVal { return armCrcVal{kind: armCrcUnknown} }

// armCrcUnrolledBody renders N byte steps over the 32-bit argument in r0 with
// the running CRC in r1.  Only caller-saved r0-r3 are touched and no frame is
// needed.
func armCrcUnrolledBody(steps int) []string {
	out := []string{
		"\tmov r2, r0",
		// The callers pass the crc as an unsigned short; the table leaf only
		// ever looked at its low 16 bits.
		"\tuxth r1, r1",
		"\tldr r3, =" + rv32CrcTableLabel,
	}
	for i := 0; i < steps; i++ {
		if i == 0 {
			out = append(out, "\teors r0, r2, r1")
		} else {
			out = append(out, "\tlsrs r0, r2, #"+strconv.Itoa(8*i))
			out = append(out, "\teors r0, r0, r1")
		}
		out = append(out,
			"\tuxtb r0, r0",
			"\tldrh r0, [r3, r0, lsl #1]",
			"\tlsrs r1, r1, #8",
			"\teors r1, r0, r1",
		)
	}
	out = append(out, "\tmov r0, r1", "\tbx lr")
	return out
}

// armCrcUnrollWrappers rewrites every understood wrapper of the table leaf.
func armCrcUnrollWrappers(lines []string) ([]string, bool) {
	if os.Getenv("TOSCC_NO_CRCTABLE") != "" || os.Getenv("TOSCC_NO_CRCUNROLL") != "" {
		return lines, false
	}
	fns := armCrcFuncs(lines)
	if len(fns) < 2 {
		return lines, false
	}
	steps := map[string]int{}
	bare := map[string]bool{}
	for _, f := range fns {
		if armCrcLeaf(lines[f.label+1 : f.size]) {
			steps[f.name] = armCrcLeafSteps
		}
	}
	if len(steps) == 0 {
		return lines, false
	}
	for pass := 0; pass < len(fns); pass++ {
		grew := false
		for _, f := range fns {
			if _, done := steps[f.name]; done {
				continue
			}
			body := lines[f.label+1 : f.size]
			if target, ok := armCrcBareForwarder(body); ok {
				if n, ok := steps[target]; ok {
					steps[f.name] = n
					bare[f.name] = true
					grew = true
				}
				continue
			}
			if n, ok := armCrcWrapperSteps(body, steps); ok {
				steps[f.name] = n
				grew = true
			}
		}
		if !grew {
			break
		}
	}
	changed := false
	for i := len(fns) - 1; i >= 0; i-- {
		f := fns[i]
		n, ok := steps[f.name]
		if !ok || n < 2 || n > 4 || bare[f.name] {
			continue
		}
		body := lines[f.label+1 : f.size]
		if _, ok := armCrcWrapperSteps(body, steps); !ok {
			continue
		}
		rep := armCrcUnrolledBody(n)
		out := make([]string, 0, len(lines)+len(rep))
		out = append(out, lines[:f.label+1]...)
		out = append(out, rep...)
		out = append(out, lines[f.size:]...)
		lines = out
		changed = true
	}
	return lines, changed
}
