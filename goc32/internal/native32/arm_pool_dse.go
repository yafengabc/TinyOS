package native32

import (
	"strconv"
	"strings"
)

// armPoolDSE removes dead word stores from the emitter's block-local temporary
// pool for one function.
//
// layoutSlots puts only values whose whole life is inside one basic block in
// the pool range [lo, hi): cross-block values, phi destinations, parameters
// and scalar allocas all have permanent slots outside it, and pool slots are
// never address-taken (only allocas are). A pool word therefore carries no
// value across a block boundary and a call cannot observe it. Within a block a
// store is dead when no load of the same offset follows it before the slot is
// overwritten or the block ends.
//
// The pass is deliberately conservative. It only understands plain
// `str/ldr rN, [sp, #off]` accesses inside the pool range. A run that contains
// a call (bl/blx) is skipped entirely: the stack survives the call and a store
// can be reloaded only after a later call (the classic two-call expression
// spill), and outgoing argument stores sit next to the call. A run that
// touches a pool offset through a byte/halfword access, an r4-rematerialised
// address, a double/multi-word op or any other sp addressing form is also left
// untouched, as are stores carrying an annotation (for example @ goc32keep).
// Offsets outside the pool (allocas, outgoing arguments, saved registers) are
// never modified.
func armPoolDSE(src string, lo, hi int) string {
	if hi <= lo {
		return src
	}
	lines := strings.Split(src, "\n")
	drop := map[int]bool{}

	// analyzeBlock marks dead pool stores in one run of straight-line
	// instructions. Labels, directives and control transfers end a run because
	// pool values do not survive them.
	analyzeBlock := func(idxs []int) {
		if len(idxs) == 0 {
			return
		}
		pinned := false
		type wordAccess struct {
			line int
			off  int
			load bool
		}
		var accesses []wordAccess

		for _, idx := range idxs {
			raw := strings.TrimSpace(lines[idx])
			body := armStripComment(raw)
			if body == "" {
				continue
			}
			// A call returns and the caller's stack slots persist across it.
			// Liveness would have to follow the call chain to tell a cross-call
			// spill from a dead temporary, so do not rewrite such a run at all.
			if fs := strings.Fields(body); len(fs) > 0 {
				switch strings.TrimSuffix(fs[0], ".w") {
				case "bl", "blx":
					return
				}
			}
			// Annotated accesses (e.g. @ goc32keep outgoing arguments) are read
			// by the callee or through a pointer the scan cannot see; leave the
			// whole block alone.
			if strings.Contains(raw, "@") && strings.Contains(raw, "[sp") {
				pinned = true
			}
			// r4 can rematerialise a large sp offset; do not try to alias it.
			if armAddR4.MatchString(body) || strings.Contains(body, "[r4") {
				pinned = true
			}
			if !strings.Contains(body, "[sp") {
				continue
			}
			if m := armWordSp.FindStringSubmatch(body); m != nil {
				off := armPoolOffset(m[3])
				if off >= lo && off < hi {
					accesses = append(accesses, wordAccess{
						line: idx,
						off:  off,
						load: m[1] == "ldr",
					})
				}
				continue
			}
			// A byte/halfword or otherwise unparsed sp access. It only aliases
			// a pool word when its offset lands in the pool range; such a block
			// is left alone entirely.
			if m := armSizeSp.FindStringSubmatch(body); m != nil {
				off := armPoolOffset(m[3])
				if off >= lo && off < hi {
					pinned = true
				}
				continue
			}
			pinned = true
		}
		if pinned {
			return
		}

		// Backward liveness over pool offsets. A load keeps the nearest earlier
		// store; a store clears the demand because it overwrites the cell; a
		// store with no pending load is dead.
		live := map[int]bool{}
		for i := len(accesses) - 1; i >= 0; i-- {
			a := accesses[i]
			if a.load {
				live[a.off] = true
				continue
			}
			if live[a.off] {
				live[a.off] = false
			} else {
				drop[a.line] = true
			}
		}
	}

	var block []int
	flush := func() {
		analyzeBlock(block)
		block = nil
	}
	for i, line := range lines {
		if armPoolBoundary(line) {
			flush()
			continue
		}
		block = append(block, i)
		if armPoolControl(strings.TrimSpace(line)) {
			flush()
		}
	}
	flush()

	if len(drop) == 0 {
		return src
	}
	out := make([]string, 0, len(lines))
	for i, line := range lines {
		if drop[i] {
			continue
		}
		out = append(out, line)
	}
	return strings.Join(out, "\n")
}

func armPoolOffset(s string) int {
	if s == "" {
		return 0
	}
	n, err := strconv.Atoi(s)
	if err != nil {
		return 0
	}
	return n
}

// armPoolBoundary reports a line that cannot be part of a straight-line block:
// labels, directives, sections and blank lines.
func armPoolBoundary(line string) bool {
	if !strings.HasPrefix(line, "\t") {
		return true
	}
	t := strings.TrimSpace(line)
	if t == "" || strings.HasPrefix(t, ".") {
		return true
	}
	return false
}

// armPoolControl reports a terminator that leaves the straight-line run
// without returning (branch, indirect jump, return). A linked call (bl/blx) is
// deliberately not one: execution comes back and stack slots stay live across
// it. Runs containing a call are skipped wholesale in analyzeBlock instead.
func armPoolControl(body string) bool {
	f := strings.Fields(body)
	if len(f) == 0 {
		return false
	}
	op := strings.TrimSuffix(f[0], ".w")
	switch op {
	case "b", "bx", "bxj", "cbz", "cbnz", "ret", "pop":
		return true
	}
	return armInvert[op] != ""
}
