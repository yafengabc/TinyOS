package native32

import (
	"os"
	"sort"
	"strconv"
	"strings"
)

// A leaf function pays for callee-saved registers it could not possibly need.
// core_list_find is the clearest case: a five-instruction search loop wrapped in
//
//
//	core_list_find:
//		addi sp, sp, -32
//		sw   s0, 16(sp)
//		sw   s1, 20(sp)
//		mv   s0, a0
//		mv   s1, a1
//		...
//		lw   s0, 16(sp)
//		lw   s1, 20(sp)
//		addi sp, sp, 32
//		ret
//
// clang keeps the same values in a0/a1 directly and needs none of that.  A
// function that never calls anything cannot have its s registers observed by a
// callee, so every s register it uses can move to a volatile register the body
// does not touch; the save, the restore and - when the frame has nothing else in
// it - the frame itself disappear.  Only `ret` ends such a function, so the
// renamed registers never have to survive a call.

// rv32LeafSavedRegs is the promotion order: caller-saved by the ABI, so a
// caller is never relying on them across the call it just made.
var rv32LeafSavedRegs = []string{"a2", "a3", "a4", "a5", "a6", "a7", "t0", "t1", "t2", "t3", "t4", "t5", "t6"}

func rv32PromoteLeafSaved(lines []string) []string {
	if os.Getenv("TOSCC_NO_LEAFREG") != "" {
		return lines
	}
	out := make([]string, 0, len(lines))
	for i := 0; i < len(lines); {
		start, end, ok := rv32FuncRange(lines, i)
		if !ok {
			out = append(out, lines[i])
			i++
			continue
		}
		out = append(out, rv32PromoteLeafBody(lines[start:end])...)
		i = end
	}
	return out
}

// rv32FuncRange returns the half-open range of the function whose label is at
// lines[i], or ok=false when lines[i] does not start a function.  A function
// label sits in column 0 and is not a local `.L` label; the body runs to the
// next such label (the emitter also writes `.size` before the body, so it
// cannot be used as the terminator).
func rv32FuncRange(lines []string, i int) (int, int, bool) {
	if _, ok := armIsLabelName(lines[i]); !ok {
		return 0, 0, false
	}
	name, _ := armIsLabelName(lines[i])
	if strings.HasPrefix(name, ".L") || name == "" {
		return 0, 0, false
	}
	end := len(lines)
	for j := i + 1; j < len(lines); j++ {
		if n, ok := armIsLabelName(lines[j]); ok && !strings.HasPrefix(n, ".L") {
			end = j
			break
		}
	}
	return i, end, true
}

func rv32PromoteLeafBody(body []string) []string {
	// A call would let a callee see (and clobber) whatever we rename.
	for _, line := range body {
		ib, _, ok := rv32Body(line)
		if !ok {
			continue
		}
		switch strings.Fields(ib)[0] {
		case "call", "jal", "jalr", "tail":
			return body
		}
	}
	// Which s registers does the body actually use, and is each one saved and
	// restored exactly once?
	saves := map[string]int{} // reg -> line index of its store
	restores := map[string]int{}
	used := map[string]bool{}
	for i, line := range body {
		ib, _, ok := rv32Body(line)
		if !ok {
			continue
		}
		op, ops := rv32Operands(ib)
		for _, o := range ops {
			if reg, ok := rv32OperandReg(o); ok {
				used[reg] = true
			}
		}
		if (op == "sw" || op == "lw") && len(ops) == 2 && strings.HasSuffix(ops[1], "(sp)") {
			reg := canonReg(ops[0])
			if !strings.HasPrefix(reg, "s") {
				continue
			}
			if op == "sw" {
				if _, dup := saves[reg]; dup {
					return body
				}
				saves[reg] = i
			} else {
				if _, dup := restores[reg]; dup {
					return body
				}
				restores[reg] = i
			}
		}
	}
	if len(saves) == 0 {
		return body
	}
	for reg := range saves {
		if _, ok := restores[reg]; !ok {
			return body
		}
	}
	// Assign each saved register a volatile one the body never mentions.  a0
	// and a1 carry the arguments and the return value, so they stay out of the
	// pool even when the body does not happen to name them.
	taken := map[string]bool{"a0": true, "a1": true, "ra": true, "sp": true, "zero": true}
	for r := range used {
		taken[r] = true
	}
	rename := map[string]string{}
	// Sorted, not map order: the same source has to name the same registers on
	// every build, or two builds of one image differ byte for byte.
	savedNames := make([]string, 0, len(saves))
	for reg := range saves {
		savedNames = append(savedNames, reg)
	}
	sort.Strings(savedNames)
	for _, reg := range savedNames {
		picked := ""
		for _, cand := range rv32LeafSavedRegs {
			if !taken[cand] {
				picked = cand
				break
			}
		}
		if picked == "" {
			return body
		}
		taken[picked] = true
		rename[reg] = picked
	}

	drop := map[int]bool{}
	for reg, i := range saves {
		drop[i] = true
		drop[restores[reg]] = true
	}
	out := make([]string, 0, len(body))
	for i, line := range body {
		if drop[i] {
			continue
		}
		ib, comment, ok := rv32Body(line)
		if !ok {
			out = append(out, line)
			continue
		}
		op, ops := rv32Operands(ib)
		changed := false
		for k, o := range ops {
			if nd, ok := rv32RenameOperandReg(o, rename); ok {
				ops[k] = nd
				changed = true
			}
		}
		if changed {
			out = append(out, "\t"+op+" "+strings.Join(ops, ", ")+comment)
			continue
		}
		out = append(out, line)
	}
	return rv32DropLeafFrame(out)
}

// rv32OperandReg returns the register an operand names, whether it is bare
// (`s0`) or the base of a memory operand (`16(s0)`).
func rv32OperandReg(o string) (string, bool) {
	o = strings.TrimSpace(o)
	if rv32IsReg(o) {
		return canonReg(o), true
	}
	if i := strings.Index(o, "("); i >= 0 && strings.HasSuffix(o, ")") {
		if base := strings.TrimSpace(o[i+1 : len(o)-1]); rv32IsReg(base) {
			return canonReg(base), true
		}
	}
	return "", false
}

func rv32RenameOperandReg(o string, rename map[string]string) (string, bool) {
	o = strings.TrimSpace(o)
	if rv32IsReg(o) {
		if to, ok := rename[canonReg(o)]; ok {
			return to, true
		}
		return o, false
	}
	if i := strings.Index(o, "("); i >= 0 && strings.HasSuffix(o, ")") {
		base := strings.TrimSpace(o[i+1 : len(o)-1])
		if to, ok := rename[canonReg(base)]; ok && rv32IsReg(base) {
			return o[:i+1] + to + ")", true
		}
	}
	return o, false
}

// rv32DropLeafFrame removes the frame setup of a function that no longer
// touches memory through sp: after the saves go, the only `(sp)` operands left
// are the frame adjust itself.
func rv32DropLeafFrame(body []string) []string {
	adjust := -1
	size := 0
	for i, line := range body {
		ib, _, ok := rv32Body(line)
		if !ok {
			continue
		}
		op, ops := rv32Operands(ib)
		if op == "addi" && len(ops) == 3 && sameReg(ops[0], "sp") && sameReg(ops[1], "sp") && adjust < 0 {
			n, err := strconv.Atoi(ops[2])
			if err != nil || n >= 0 {
				return body
			}
			adjust = i
			size = -n
			continue
		}
		if strings.Contains(ib, "(sp)") {
			return body // a real frame access: keep the frame
		}
	}
	if adjust < 0 {
		return body
	}
	out := make([]string, 0, len(body)-2)
	for i, line := range body {
		if i == adjust {
			continue
		}
		ib, _, ok := rv32Body(line)
		if ok {
			op, ops := rv32Operands(ib)
			if op == "addi" && len(ops) == 3 && sameReg(ops[0], "sp") && sameReg(ops[1], "sp") {
				if n, err := strconv.Atoi(ops[2]); err == nil && n == size {
					continue
				}
			}
		}
		out = append(out, line)
	}
	return out
}
