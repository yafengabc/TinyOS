package native32

import (
	"regexp"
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
// value across a real IR block boundary and a call cannot observe it.
//
// Liveness is computed over the assembly control-flow graph so that a slot
// reused by an unrelated value in a later block does not keep an earlier store
// alive, while a store read through an emitted synthetic label (for example an
// inline icmp branch) still sees its use. Unusual sp addressing, r4
// rematerialised frame addresses, and byte/halfword accesses touching the pool
// pin the affected block (or the function) instead of guessing aliases.
//
// The pass is deliberately conservative. It only understands plain
// `str/ldr rN, [sp, #off]` accesses inside the pool range. Stores carrying an
// annotation (for example @ goc32keep) are never removed. Offsets outside the
// pool (allocas, outgoing arguments, saved registers) are never modified.
func armPoolDSE(src string, lo, hi int) string {
	return armPoolDSEMode(src, lo, hi, false)
}

// armPoolDSESize is the -Os/-Oz variant with large-frame address tracking.
func armPoolDSESize(src string, lo, hi int) string {
	return armPoolDSEMode(src, lo, hi, true)
}

func armPoolDSEMode(src string, lo, hi int, size bool) string {
	if hi <= lo {
		return src
	}
	lines := strings.Split(src, "\n")

	type access struct {
		line int
		off  int
		load bool
		keep bool
	}
	type block struct {
		accesses []access
		pinned   bool
		end      string // "", "b", "cond", "ret"
		target   string
		succs    []int
	}
	blocks := []*block{{}}
	cur := 0
	ended := false
	labelBlock := map[string]int{}
	newBlock := func() int {
		blocks = append(blocks, &block{})
		return len(blocks) - 1
	}
	inPool := func(off int) bool {
		if off >= lo && off < hi {
			return true
		}
		base := off &^ 3
		return base >= lo && base < hi
	}

	// Track the emitter's large-frame address scratch r4:
	//   movw r4, #N ; add r4, sp    -> r4 = sp + N
	//   add r4, sp, #N              -> r4 = sp + N
	// Accesses through a known r4 offset outside the pool are safe to
	// ignore; if the offset can reach the pool, bail out conservatively.
	r4Known := false
	r4Off := 0
	for i, line := range lines {
		raw := strings.TrimSpace(line)
		body := armStripComment(raw)
		if !strings.HasPrefix(line, "\t") {
			t := strings.TrimSpace(body)
			if t != "" && strings.HasSuffix(t, ":") && len(t) > 1 &&
				!strings.ContainsAny(t[:len(t)-1], " \t") {
				name := t[:len(t)-1]
				cur = newBlock()
				labelBlock[name] = cur
				ended = false
				r4Known = false
			}
			continue
		}
		if body == "" || strings.HasPrefix(body, ".") {
			continue
		}
		if ended {
			cur = newBlock()
			ended = false
			r4Known = false
		}
		f := strings.Fields(body)
		if len(f) == 0 {
			continue
		}
		op := strings.TrimSuffix(f[0], ".w")

		if !size {
			// r4 can rematerialise a large sp offset; do not try to alias it.
			if armAddR4.MatchString(body) || strings.Contains(body, "r4, sp") ||
				strings.Contains(body, "r4,sp") {
				return src
			}
			// Materialising a stack address other than the plain sp adjust can
			// alias pool slots through pointer arithmetic the pass cannot see.
			if strings.Contains(body, "sp") && !strings.Contains(body, "[sp") {
				ok := (op == "add" || op == "adds" || op == "sub" || op == "subs") &&
					len(f) >= 2 && strings.TrimSuffix(f[1], ",") == "sp"
				if !ok {
					return src
				}
			}
		}
		// Any access through r4 at a known frame offset outside the pool is
		// harmless to the pool liveness pass.  If r4 can point into the pool
		// or its offset is unknown, fall back to the fully conservative path.
		if size && strings.Contains(body, "[r4") {
			if !r4Known {
				return src
			}
			inner := body[strings.Index(body, "[r4")+3:]
			k := strings.IndexByte(inner, ']')
			if k < 0 {
				return src
			}
			rest := strings.TrimSpace(inner[:k])
			if rest != "" && !strings.HasPrefix(rest, ",") {
				return src
			}
			off := 0
			if rest != "" {
				part := strings.TrimSpace(strings.TrimPrefix(rest, ","))
				if !strings.HasPrefix(part, "#") {
					return src
				}
				n, err := strconv.Atoi(strings.TrimPrefix(part, "#"))
				if err != nil {
					return src
				}
				off = n
			}
			if inPool(r4Off + off) {
				return src
			}
		}
		dest := armWrites(body)
		if size {
			switch {
			case op == "movw" && dest == "r4" && len(f) >= 3 && strings.HasPrefix(f[2], "#"):
				n, err := strconv.Atoi(strings.TrimPrefix(f[2], "#"))
				if err != nil {
					r4Known = false
				} else {
					r4Known, r4Off = true, n
				}
			case (op == "add" || op == "adds") && dest == "r4":
				switch {
				case len(f) == 3 && strings.TrimSuffix(f[2], ",") == "sp":
					if !r4Known || inPool(r4Off) {
						return src
					}
				case len(f) >= 4 && strings.TrimSuffix(f[2], ",") == "sp" && strings.HasPrefix(f[3], "#"):
					n, err := strconv.Atoi(strings.TrimPrefix(f[3], "#"))
					if err != nil || inPool(n) {
						return src
					}
					r4Known, r4Off = true, n
				default:
					r4Known = false
				}
			case dest == "r4":
				r4Known = false
			}
		}
		// Materialising a stack address other than the plain sp adjust can
		// alias pool slots through pointer arithmetic the pass cannot see.
		// `add rX, sp, #imm` is the emitter's alloca/large-array address
		// pattern: allow it only when the immediate itself stays outside the
		// pool range.
		if size && strings.Contains(body, "sp") && !strings.Contains(body, "[sp") {
			ok := (op == "add" || op == "adds" || op == "sub" || op == "subs") &&
				len(f) >= 2 && strings.TrimSuffix(f[1], ",") == "sp"
			if !ok && (op == "add" || op == "adds") && len(f) == 3 &&
				strings.TrimSuffix(f[2], ",") == "sp" && dest == "r4" && r4Known && !inPool(r4Off) {
				ok = true
			}
			// `movw rX, #N ; add rX, sp` materialises a large-frame address in
			// any register for the emitter's large arrays.  It is safe when
			// the constant itself lies outside the pool.
			if !ok && (op == "add" || op == "adds") && len(f) == 3 &&
				strings.TrimSuffix(f[2], ",") == "sp" && dest != "" {
				j := i - 1
				for j >= 0 && strings.TrimSpace(armStripComment(strings.TrimSpace(lines[j]))) == "" {
					j--
				}
				if j >= 0 {
					pf := strings.Fields(armStripComment(strings.TrimSpace(lines[j])))
					if len(pf) >= 3 && pf[0] == "movw" && strings.TrimSuffix(pf[1], ",") == dest && strings.HasPrefix(pf[2], "#") {
						if n, err := strconv.Atoi(strings.TrimPrefix(pf[2], "#")); err == nil && !inPool(n) {
							ok = true
						}
					}
				}
			}
			if !ok && (op == "add" || op == "adds") && len(f) >= 4 &&
				strings.TrimSuffix(f[2], ",") == "sp" && strings.HasPrefix(f[3], "#") {
				n, err := strconv.Atoi(strings.TrimPrefix(f[3], "#"))
				if err == nil && !inPool(n) {
					ok = true
				}
			}
			if !ok {
				return src
			}
		}
		if strings.Contains(body, "[sp") {
			if m := armWordSp.FindStringSubmatch(body); m != nil {
				off := armPoolOffset(m[3])
				if off >= lo && off < hi {
					blocks[cur].accesses = append(blocks[cur].accesses, access{
						line: i,
						off:  off,
						load: m[1] == "ldr",
						keep: strings.Contains(raw, "@"),
					})
				}
			} else {
				// Any other sp-relative access (byte/halfword, double,
				// indexed, ...) pins this block when it can touch the pool.
				m := armDseSpAnyRe.FindStringSubmatch(body)
				if m == nil {
					blocks[cur].pinned = true
				} else {
					off, err := strconv.Atoi(m[1])
					if err != nil {
						off = 0
					}
					if inPool(off) {
						blocks[cur].pinned = true
					}
				}
			}
		}

		switch {
		case op == "b" && len(f) >= 2:
			blocks[cur].end = "b"
			blocks[cur].target = f[1]
			ended = true
		case armCondMnemonics[op] && len(f) >= 2:
			blocks[cur].end = "cond"
			blocks[cur].target = f[1]
			ended = true
		case (op == "cbz" || op == "cbnz") && len(f) >= 3:
			blocks[cur].end = "cond"
			blocks[cur].target = f[2]
			ended = true
		case op == "bx" || op == "ret" || (op == "pop" && strings.Contains(body, "pc")):
			blocks[cur].end = "ret"
			ended = true
		}
	}

	// Resolve branch targets into successor block indices.
	for bi, b := range blocks {
		switch b.end {
		case "b":
			if ti, ok := labelBlock[b.target]; ok {
				b.succs = append(b.succs, ti)
			}
		case "cond":
			if ti, ok := labelBlock[b.target]; ok {
				b.succs = append(b.succs, ti)
			}
			if bi+1 < len(blocks) {
				b.succs = append(b.succs, bi+1)
			}
		case "ret":
		default:
			if bi+1 < len(blocks) {
				b.succs = append(b.succs, bi+1)
			}
		}
	}

	allPool := map[int]bool{}
	for off := lo; off < hi; off += 4 {
		allPool[off] = true
	}
	// transfer computes the live-in set of one block for a given live-out set.
	transfer := func(b *block, out map[int]bool) map[int]bool {
		in := make(map[int]bool, len(out))
		for off := range out {
			in[off] = true
		}
		if b.pinned {
			// Unknown accesses in this block are treated as reading every
			// pool word and writing none, keeping predecessors conservative.
			for off := range allPool {
				in[off] = true
			}
			return in
		}
		for i := len(b.accesses) - 1; i >= 0; i-- {
			a := b.accesses[i]
			if a.load {
				in[a.off] = true
			} else {
				delete(in, a.off)
			}
		}
		return in
	}
	unionLiveIn := func(b *block, liveIn []map[int]bool) map[int]bool {
		out := map[int]bool{}
		for _, si := range b.succs {
			if si < 0 || si >= len(liveIn) {
				continue
			}
			for off := range liveIn[si] {
				out[off] = true
			}
		}
		return out
	}
	sameSet := func(a, b map[int]bool) bool {
		if len(a) != len(b) {
			return false
		}
		for k := range a {
			if !b[k] {
				return false
			}
		}
		return true
	}

	liveIn := make([]map[int]bool, len(blocks))
	for {
		changed := false
		for bi := len(blocks) - 1; bi >= 0; bi-- {
			in := transfer(blocks[bi], unionLiveIn(blocks[bi], liveIn))
			if !sameSet(in, liveIn[bi]) {
				liveIn[bi] = in
				changed = true
			}
		}
		if !changed {
			break
		}
	}

	drop := map[int]bool{}
	for _, b := range blocks {
		if b.pinned {
			continue
		}
		live := make(map[int]bool)
		for off := range unionLiveIn(b, liveIn) {
			live[off] = true
		}
		for i := len(b.accesses) - 1; i >= 0; i-- {
			a := b.accesses[i]
			if a.load {
				live[a.off] = true
				continue
			}
			if !a.keep && !live[a.off] {
				drop[a.line] = true
			}
			delete(live, a.off)
		}
	}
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

// armDseSpAnyRe extracts a constant sp-relative offset when possible.
var armDseSpAnyRe = regexp.MustCompile(`\[sp(?:, #(-?[0-9]+))?\]`)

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
