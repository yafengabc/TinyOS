package native32

import "strings"

// Register promotion for the per-block temporary pool.
//
// The emitter is a stack machine: a value that has to survive another
// definition goes to a pool slot in the frame, and the block-local allocator
// only rescues values whose whole live range stays inside one basic block.
// A loop body is one block, but the accumulator of the loop lives across the
// back edge, so it is spilled and reloaded once per iteration even though a
// caller-saved register would do: the body contains no call and the function
// never touches that register anywhere.
//
//   lw  a5, 0(s9)                # accumulator
//   sw  a5, 0(sp) # goc32pool
//   lh  a5, 0(t0)                # the reload-a5 definition that forces the spill
//   sw  a5, 8(sp) # goc32pool
//   ...
//   lw  a4, 8(sp) # goc32pool
//   mul a0, a4, a1
//   lw  a4, 0(sp) # goc32pool
//   add a4, a4, a0
//   sw  a4, 0(s9)
//
// becomes
//
//   lw  a2, 0(s9)
//   lh  a3, 0(t0)
//   ...
//   mul a0, a3, a1
//   add a2, a2, a0
//   sw  a2, 0(s9)
//
// The rewrite is per pair: the producer of the spilled value is renamed to a
// spare register, the store and the reload are deleted, and the uses of the
// reloaded value are renamed to the same register.  It is only valid inside a
// straight-line, call-free region of one block, and only with a register that
// the whole function never mentions otherwise.

func rv32PromotePoolValues(lines []string) []string {
	for pass := 0; pass < 64; pass++ {
		next, ok := rv32PromoteOnePoolValue(lines)
		if !ok {
			return lines
		}
		lines = next
	}
	return lines
}

func rv32PromoteOnePoolValue(lines []string) ([]string, bool) {
	spare := rv32SparePoolRegs(lines)
	if len(spare) == 0 {
		return lines, false
	}
	for _, reg := range rv32StraightRegions(lines, 0, len(lines)) {
		if out, ok := rv32PromoteInRegion(lines, reg[0], reg[1], spare); ok {
			return out, true
		}
	}
	return lines, false
}

// rv32StraightRegions splits [a, b) into runs that no control transfer enters
// or leaves in the middle: a run starts after a branch, after a call, or after
// a label that something jumps to, and ends at the next such point.  A label
// no branch targets is only a syntactic marker inside one path and does not
// split the run, which is why the pool store and its reload may sit on either
// side of one.
func rv32StraightRegions(lines []string, a, b int) [][2]int {
	targets := map[string]bool{}
	for _, line := range lines {
		if body, _, ok := rv32Body(line); ok {
			if _, target, ok := rv32BranchTarget(body); ok {
				targets[target] = true
			}
			continue
		}
		if f := strings.Fields(line); len(f) == 2 && f[0] == ".word" {
			targets[f[1]] = true
		}
	}
	var out [][2]int
	start := -1
	flush := func(end int) {
		if start >= 0 && start < end {
			out = append(out, [2]int{start, end})
		}
		start = -1
	}
	for i := a; i < b; i++ {
		if name, ok := rv32BlockName(lines[i]); ok {
			if targets[name] {
				flush(i)
				start = i + 1
			} else if start < 0 {
				start = i + 1
			}
			continue
		}
		body, _, ok := rv32Body(lines[i])
		if !ok {
			continue
		}
		if start < 0 {
			start = i
		}
		if _, _, ok := rv32BranchTarget(body); ok || rv32IsCallBody(body) {
			flush(i + 1)
		}
	}
	flush(b)
	return out
}

func rv32IsCallBody(body string) bool {
	f := strings.Fields(body)
	if len(f) == 0 {
		return false
	}
	switch f[0] {
	case "call", "jal", "jalr", "tail", "callreg":
		return true
	}
	return false
}

// rv32SparePoolRegs lists caller-saved registers this function never mentions.
func rv32SparePoolRegs(lines []string) []string {
	var out []string
	for _, cand := range []string{"a2", "a3", "a6", "a7", "t3", "t4", "t5", "t6"} {
		used := false
		for _, line := range lines {
			if body, _, ok := rv32Body(line); ok && rv32HasReg(body, cand) {
				used = true
				break
			}
		}
		if !used {
			out = append(out, cand)
		}
	}
	return out
}

// rv32PromoteInRegion promotes the first pool pair it can prove inside the
// straight-line region [a, b) that starts at a block label.
func rv32PromoteInRegion(lines []string, a, b int, spare []string) ([]string, bool) {
	for i := a; i < b; i++ {
		bi, cmt, ok := rv32Body(lines[i])
		if !ok || !strings.Contains(cmt, "goc32pool") {
			continue
		}
		op, x, base, k, okm := rv32SplitMem(bi)
		if !okm || op != "sw" || base != "sp" || sameReg(x, "sp") {
			continue
		}
		// Root of the spilled value: walk back over the chain of definitions of
		// x to the one that does not read x (a self-updating `add a5, a5, a1`
		// reads what x held before, so it continues the chain).  The rename
		// below covers the whole chain, so the root has to be inside the region.
		p := -1
		for q := i - 1; q >= a; q-- {
			bq, _, okq := rv32Body(lines[q])
			if !okq {
				continue
			}
			if !sameReg(rv32Writes("\t"+bq), x) {
				continue
			}
			p = q
			if !rv32ReadsReg(bq, x) {
				break
			}
		}
		if p < 0 {
			continue
		}
		if pb, _, okp := rv32Body(lines[p]); !okp || rv32ReadsReg(pb, x) {
			// The chain runs into the top of the region or into a value that
			// comes from another path: it cannot be renamed.
			continue
		}
		// The matching reload, with no other access to that slot in between.
		// Only stores carry the pool tag, so the tag is checked on the store
		// above and the reload is identified by its offset alone.
		j := -1
		y := ""
		for q := i + 1; q < b; q++ {
			bq, _, okq := rv32Body(lines[q])
			if !okq {
				continue
			}
			opq, vq, baseq, kq, okm2 := rv32SplitMem(bq)
			if !okm2 || baseq != "sp" || kq != k {
				continue
			}
			if opq != "lw" {
				break
			}
			j = q
			y = vq
			break
		}
		if j < 0 || sameReg(y, x) {
			continue
		}
		// The reloaded value has to die inside the region: the first later
		// definition of y that does not read y kills it, and the rename stops
		// there.  If y is still live at the end of the region it could be read
		// by a block the region falls into, which this rewrite does not cover.
		kill := -1
		for q := j + 1; q < b; q++ {
			bq, _, okq := rv32Body(lines[q])
			if !okq {
				continue
			}
			if !sameReg(rv32Writes("\t"+bq), y) || rv32ReadsReg(bq, y) {
				continue
			}
			kill = q
			break
		}
		if kill < 0 {
			continue
		}
		// Nothing else can read the slot before it is stored again: the store
		// is dropped, so a second load of it would see a stale value.
		deadSlot := true
		for q := j + 1; q < b; q++ {
			bq, _, okq := rv32Body(lines[q])
			if !okq {
				continue
			}
			opq, _, baseq, kq, okm2 := rv32SplitMem(bq)
			if !okm2 || baseq != "sp" || kq != k {
				continue
			}
			if opq == "lw" {
				deadSlot = false
			}
			break
		}
		if !deadSlot {
			continue
		}
		// Rename every mention of x from its definition to the end of the
		// region (the slot's later stores of x move with it), and every read of
		// the reloaded value up to its kill.  The spare register holds nothing
		// else in this function, so a value parked in it cannot be clobbered.
		r := spare[0]
		out := make([]string, 0, len(lines))
		for q, line := range lines {
			if q == i || q == j {
				continue
			}
			if q >= p && q < b {
				line = rv32ReplaceRegInLine(line, x, r)
			}
			if q > j && q < kill {
				line = rv32ReplaceRegInLine(line, y, r)
			}
			out = append(out, line)
		}
		return out, true
	}
	return nil, false
}

// rv32ReplaceRegInLine renames one register inside an instruction line,
// matching whole words only so that "a2" does not match inside a symbol or a
// label and base registers written as "0(a2)" are still rewritten.  The
// emitter still uses the q0/q1 pseudo-names for a4/a5 at this point in the
// pipeline, so a name matches when sameReg says it is the same register.
func rv32ReplaceRegInLine(line, from, to string) string {
	body, cmt, ok := rv32Body(line)
	if !ok {
		return line
	}
	var b strings.Builder
	for i := 0; i < len(body); {
		c := body[i]
		if c == '_' || c == '.' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' {
			j := i
			for j < len(body) {
				d := body[j]
				if d == '_' || d == '.' || d >= 'a' && d <= 'z' || d >= 'A' && d <= 'Z' || d >= '0' && d <= '9' {
					j++
					continue
				}
				break
			}
			if sameReg(body[i:j], from) {
				b.WriteString(to)
			} else {
				b.WriteString(body[i:j])
			}
			i = j
			continue
		}
		b.WriteByte(c)
		i++
	}
	s := "\t" + b.String()
	if cmt != "" {
		s += " " + cmt
	}
	return s
}
