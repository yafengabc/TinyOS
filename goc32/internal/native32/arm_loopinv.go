package native32

import (
	"fmt"
	"os"
	"regexp"
	"strings"
)

// The matrix inner loop in CoreMark recomputes three loop-invariant values on
// every iteration because its registers are so tight that the normal register
// allocator reuses them as scratch:
//
//	mul  r2, r7, r6        ; i*N, constant across the k loop
//	adds r12, r2, r8       ; i*N + k
//	...
//	adds r12, r2, r5       ; i*N + j
//	adds r2, r9, r12, lsl #2 ; &C[i*N+j], constant across the k loop
//
// The earlier `armHoistLoopInvariants` pass only lifts an instruction when its
// destination has no other writer in the loop, so it cannot touch either of
// these.  The two passes here handle the shapes that remain:
//
//  1. `armHoistLoopMulScratch`: a repeated `mul rD, rA, rB` with invariant
//     sources is moved above the header in a volatile scratch register the
//     function does not otherwise use after its prologue.  Every read of rD
//     between the mul and the next write of rD is redirected to the scratch.
//
//  2. `armHoistLoopAddrSeq`: once the mul lives in a dedicated register, the
//     pair `adds rT, rA, rB` / `adds rD, rC, rT, lsl #S` computes a loop-
//     invariant address.  The destination rD itself becomes the carried value
//     and the pair moves above the header, removing two more instructions per
//     element from the loop body.
//
// Both passes are deliberately conservative text rewrites.  A scratch value is
// only used when it is absent from the rest of the function outside the
// function's prologue (before its first `.L` label), so an enclosing loop or
// the epilogue can never read it.  Every loop also has to have no external
// entry past its header and no calls/multi-register restores.
//
// Kill switches: TOSCC_NO_ARMLOOPMUL, TOSCC_NO_ARMLOOPADDR.

var (
	armInvMulRe    = regexp.MustCompile(`^mul (r(?:[0-9]|1[0-2])), (r(?:[0-9]|1[0-2])), (r(?:[0-9]|1[0-2]))$`)
	armInvAddsRe   = regexp.MustCompile(`^adds (r(?:[0-9]|1[0-2])), (r(?:[0-9]|1[0-2])), (r(?:[0-9]|1[0-2]))$`)
	armInvAddsShRe = regexp.MustCompile(`^adds (r(?:[0-9]|1[0-2])), (r(?:[0-9]|1[0-2])), (r(?:[0-9]|1[0-2])), lsl #([0-9]+)$`)
)

func armHoistLoopMulScratch(src string) string {
	return armHoistLoopMulScratchRet(src, false)
}

// armHoistLoopMulScratchRet is armHoistLoopMulScratch with the function's
// return width.  r1 is part of a 64-bit return pair, so it is not a free
// scratch in a function returning a wide value.
func armHoistLoopMulScratchRet(src string, retWide bool) string {
	if os.Getenv("TOSCC_NO_ARMLOOPMUL") != "" {
		return src
	}
	if !strings.Contains(src, "mul ") {
		return src
	}
	lines := strings.Split(src, "\n")
	out := make([]string, 0, len(lines))
	for i := 0; i < len(lines); {
		start, end, ok := rv32FuncRange(lines, i)
		if !ok {
			out = append(out, lines[i])
			i++
			continue
		}
		out = append(out, armHoistMulFunc(lines[start:end], retWide)...)
		i = end
	}
	return strings.Join(out, "\n")
}

func armHoistLoopAddrSeq(src string) string {
	if os.Getenv("TOSCC_NO_ARMLOOPADDR") != "" {
		return src
	}
	if !strings.Contains(src, "adds ") {
		return src
	}
	lines := strings.Split(src, "\n")
	out := make([]string, 0, len(lines))
	for i := 0; i < len(lines); {
		start, end, ok := rv32FuncRange(lines, i)
		if !ok {
			out = append(out, lines[i])
			i++
			continue
		}
		out = append(out, armHoistAddrFunc(lines[start:end])...)
		i = end
	}
	return strings.Join(out, "\n")
}

func armHoistMulFunc(body []string, retWide bool) []string {
	for round := 0; round < 4; round++ {
		next, ok := armHoistMulOnce(body, retWide)
		if !ok {
			break
		}
		body = next
	}
	return body
}

func armHoistAddrFunc(body []string) []string {
	for round := 0; round < 4; round++ {
		next, ok := armHoistAddrOnce(body)
		if !ok {
			break
		}
		body = next
	}
	return body
}

type armMulInv struct {
	d, a, c string
}

func armHoistMulOnce(body []string, retWide bool) ([]string, bool) {
	for _, r := range armLoopRegions(body) {
		start, end := r[0], r[1]
		if end <= start+2 || end-start > 200 || armLoopExternalEntry(body, start, end) ||
			armLoopUnsafeForHoist(body, start, end) {
			continue
		}
		groups := map[armMulInv][]int{}
		var order []armMulInv
		for i := start + 1; i < end; i++ {
			t, ok := armInsnText(body[i])
			if !ok {
				continue
			}
			m := armInvMulRe.FindStringSubmatch(armStripComment(t))
			if m == nil {
				continue
			}
			mi := armMulInv{m[1], m[2], m[3]}
			if mi.d == mi.a || mi.d == mi.c {
				continue
			}
			if _, ok := groups[mi]; !ok {
				order = append(order, mi)
			}
			groups[mi] = append(groups[mi], i)
		}
		for _, mi := range order {
			if armLoopWritesReg(body, start, end, mi.a) || armLoopWritesReg(body, start, end, mi.c) {
				continue
			}
			free := ""
			for _, cand := range []string{"r1", "r2", "r3", "r12"} {
				if retWide && cand == "r1" {
					continue
				}
				if cand == mi.d || cand == mi.a || cand == mi.c {
					continue
				}
				if armLoopMentionsReg(body, start, end, cand) ||
					!armRegOnlyInPrologue(body, cand, start, end) {
					continue
				}
				free = cand
				break
			}
			if free == "" {
				continue
			}
			repl := map[int]string{}
			drop := map[int]bool{}
			ok := true
			for _, j := range groups[mi] {
				endWrite := -1
				for k := j + 1; k <= end; k++ {
					t, tok := armInsnText(body[k])
					if !tok {
						ok = false
						break
					}
					b := armStripComment(t)
					if strings.TrimSpace(b) == "" {
						continue
					}
					if armHoistBarrier(b) {
						ok = false
						break
					}
					if armWrites(b) == mi.d {
						endWrite = k
						break
					}
				}
				if !ok || endWrite < 0 {
					ok = false
					break
				}
				for k := j + 1; k < endWrite; k++ {
					t, tok := armInsnText(body[k])
					if !tok {
						ok = false
						break
					}
					b := armStripComment(t)
					if armHasReg(b, mi.d) {
						repl[k] = "\t" + armRenameReg(b, mi.d, free)
					}
				}
				if !ok {
					break
				}
				drop[j] = true
			}
			if !ok || len(drop) == 0 {
				continue
			}
			out := make([]string, 0, len(body)+1)
			for i, line := range body {
				if i == start {
					out = append(out, "\tmul "+free+", "+mi.a+", "+mi.c)
				}
				if drop[i] {
					continue
				}
				if nl, ok := repl[i]; ok {
					out = append(out, nl)
					continue
				}
				out = append(out, line)
			}
			return out, true
		}
	}
	return body, false
}

type armAddrInv struct {
	t, a, b string
	d, c    string
	s       int
}

func armHoistAddrOnce(body []string) ([]string, bool) {
	for _, r := range armLoopRegions(body) {
		start, end := r[0], r[1]
		if end <= start+3 || end-start > 200 || armLoopExternalEntry(body, start, end) ||
			armLoopUnsafeForHoist(body, start, end) {
			continue
		}
		groups := map[armAddrInv][]int{}
		var order []armAddrInv
		for i := start + 1; i+1 < end; i++ {
			t1, ok1 := armInsnText(body[i])
			t2, ok2 := armInsnText(body[i+1])
			if !ok1 || !ok2 {
				continue
			}
			m1 := armInvAddsRe.FindStringSubmatch(armStripComment(t1))
			m2 := armInvAddsShRe.FindStringSubmatch(armStripComment(t2))
			if m1 == nil || m2 == nil || m1[1] != m2[3] {
				continue
			}
			s := 0
			if _, err := fmt.Sscanf(m2[4], "%d", &s); err != nil || s < 1 || s > 3 {
				continue
			}
			sq := armAddrInv{m1[1], m1[2], m1[3], m2[1], m2[2], s}
			if sq.t == "r0" || sq.t == "r1" || sq.d == "r0" || sq.d == "r1" {
				continue // return-value registers are never carried across a loop
			}
			if sq.t == sq.d || sq.a == sq.d || sq.b == sq.d || sq.c == sq.d ||
				sq.a == sq.t || sq.b == sq.t {
				continue
			}
			if _, ok := groups[sq]; !ok {
				order = append(order, sq)
			}
			groups[sq] = append(groups[sq], i)
		}
		for _, sq := range order {
			if !armVolatile(sq.d) || armLoopWritesReg(body, start, end, sq.a) ||
				armLoopWritesReg(body, start, end, sq.b) || armLoopWritesReg(body, start, end, sq.c) ||
				!armRegOnlyInPrologue(body, sq.d, start, end) {
				continue
			}
			drop := map[int]bool{}
			writesD := map[int]bool{}
			for _, i := range groups[sq] {
				drop[i] = true
				drop[i+1] = true
				writesD[i+1] = true
			}
			bad := false
			for i := start; i <= end; i++ {
				t, ok := armInsnText(body[i])
				if !ok {
					continue
				}
				if armWrites(armStripComment(t)) == sq.d && !writesD[i] {
					bad = true
					break
				}
			}
			if bad {
				continue
			}
			// After removing the pairs, the temporary must be written before
			// it is ever read on entry, and the carried destination must be
			// written before it is ever read on entry.
			sawT := false
			for i := start; i <= end && !sawT; i++ {
				if drop[i] {
					continue
				}
				t, ok := armInsnText(body[i])
				if !ok {
					continue
				}
				b := armStripComment(t)
				if f := strings.Fields(b); len(f) > 0 && armHoistBranchLike(f[0]) {
					bad = true
					break
				}
				if armHasReg(b, sq.t) {
					if armReadsReg(b, sq.t) || armWrites(b) != sq.t {
						bad = true
					}
					sawT = true
				}
			}
			if bad || !sawT {
				continue
			}
			firstD := -1
			for i := start; i <= end; i++ {
				t, ok := armInsnText(body[i])
				if !ok {
					continue
				}
				if armHasReg(armStripComment(t), sq.d) {
					firstD = i
					break
				}
			}
			if firstD < 0 || !writesD[firstD] {
				continue
			}
			// The moved adds set flags; the loop must overwrite them before
			// any branch, and the removed adds' flags must die before a reader.
			flagsSet := false
			for i := start; i <= end; i++ {
				if drop[i] {
					continue
				}
				t, ok := armInsnText(body[i])
				if !ok {
					continue
				}
				b := armStripComment(t)
				f := strings.Fields(b)
				if len(f) == 0 {
					continue
				}
				if armHoistBranchLike(f[0]) {
					bad = true
					break
				}
				if armSetsFlags(b) {
					flagsSet = true
					break
				}
			}
			if bad || !flagsSet {
				continue
			}
			for _, i := range groups[sq] {
				if !armLoopFlagsDie(body, i+2, end, drop) {
					bad = true
					break
				}
			}
			if bad {
				continue
			}
			out := make([]string, 0, len(body))
			for i, line := range body {
				if i == start {
					out = append(out, "\tadds "+sq.t+", "+sq.a+", "+sq.b)
					out = append(out, fmt.Sprintf("\tadds %s, %s, %s, lsl #%d", sq.d, sq.c, sq.t, sq.s))
				}
				if drop[i] {
					continue
				}
				out = append(out, line)
			}
			return out, true
		}
	}
	return body, false
}

// armHoistBarrier reports an instruction that ends a straight-line block or
// hides register reads (branches, calls, IT blocks, multi-register accesses).
func armHoistBarrier(body string) bool {
	f := strings.Fields(body)
	if len(f) == 0 {
		return true
	}
	op := f[0]
	if op == "b" || op == "bl" || op == "blx" || op == "bx" || op == "pop" || op == "push" ||
		op == "it" || op == "cbz" || op == "cbnz" || armCondMnemonics[op] {
		return true
	}
	return strings.HasPrefix(op, "ldm") || strings.HasPrefix(op, "stm") ||
		op == "ldrd" || op == "strd" || strings.HasPrefix(op, "ldrex") || strings.HasPrefix(op, "strex")
}

func armHoistBranchLike(op string) bool {
	return op == "b" || op == "bl" || op == "blx" || op == "bx" || op == "pop" ||
		op == "it" || op == "cbz" || op == "cbnz" || armCondMnemonics[op]
}

func armLoopUnsafeForHoist(body []string, start, end int) bool {
	for i := start; i <= end; i++ {
		t, ok := armInsnText(body[i])
		if !ok {
			continue
		}
		b := armStripComment(t)
		f := strings.Fields(b)
		if len(f) == 0 {
			continue
		}
		switch {
		case f[0] == "bl", f[0] == "blx", f[0] == "bx", f[0] == "pop", f[0] == "push", f[0] == "it":
			return true
		case strings.HasPrefix(f[0], "ldm"), strings.HasPrefix(f[0], "stm"),
			f[0] == "ldrd", f[0] == "strd", strings.HasPrefix(f[0], "ldrex"), strings.HasPrefix(f[0], "strex"):
			return true
		}
	}
	return false
}

func armLoopExternalEntry(body []string, start, end int) bool {
	labels := map[string][]int{}
	for i, line := range body {
		if name, ok := armIsLabelName(line); ok {
			labels[name] = append(labels[name], i)
		}
	}
	for i := 0; i < len(body); i++ {
		t, ok := armInsnText(body[i])
		if !ok {
			continue
		}
		f := strings.Fields(armStripComment(t))
		if len(f) < 2 {
			continue
		}
		if f[0] != "b" && f[0] != "cbz" && f[0] != "cbnz" && !armCondMnemonics[f[0]] {
			continue
		}
		target := f[len(f)-1]
		for _, li := range labels[target] {
			if li >= start && li <= end && (i < start || i > end) {
				return true
			}
		}
	}
	return false
}

func armLoopWritesReg(body []string, start, end int, reg string) bool {
	for i := start; i <= end; i++ {
		t, ok := armInsnText(body[i])
		if !ok {
			continue
		}
		if armWrites(armStripComment(t)) == reg {
			return true
		}
	}
	return false
}

func armLoopMentionsReg(body []string, start, end int, reg string) bool {
	for i := start; i <= end; i++ {
		t, ok := armInsnText(body[i])
		if !ok {
			continue
		}
		if armHasReg(armStripComment(t), reg) {
			return true
		}
	}
	return false
}

// armRegOnlyInPrologue reports that reg is not mentioned after the function's
// first local label except inside the loop.  Remaining mentions before that
// label are the entry prologue, which runs before any loop iteration.
func armRegOnlyInPrologue(body []string, reg string, start, end int) bool {
	firstLabel := len(body)
	for i, line := range body {
		if name, ok := armIsLabelName(line); ok && strings.HasPrefix(name, ".L") {
			firstLabel = i
			break
		}
	}
	for i, line := range body {
		if i >= start && i <= end {
			continue
		}
		t, ok := armInsnText(line)
		if !ok {
			continue
		}
		if armHasReg(armStripComment(t), reg) {
			if i < firstLabel {
				continue
			}
			return false
		}
	}
	return true
}

func armLoopFlagsDie(body []string, from, end int, drop map[int]bool) bool {
	for i := from; i <= end; i++ {
		if drop[i] {
			continue
		}
		t, ok := armInsnText(body[i])
		if !ok {
			return false
		}
		b := armStripComment(t)
		f := strings.Fields(b)
		if len(f) == 0 {
			continue
		}
		if armHoistBranchLike(f[0]) {
			return false
		}
		if armSetsFlags(b) {
			return true
		}
	}
	return false
}
