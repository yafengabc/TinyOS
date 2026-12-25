package native32

// A small, conservative peephole pass over the RV32 assembly.  The emitter is
// a stack machine: every SSA value lives in a frame slot, so without this the
// output is dominated by `sw`/`lw` pairs.  The pass only rewrites one basic
// block at a time (all state is dropped at labels and calls), which makes it
// easy to reason about:
//
//   - a load of a slot that is already in the destination register is deleted;
//   - a load of a slot whose value is known to be in another register becomes
//     a register move (which then lets the store become dead);
//   - `addi r, r, 0` disappears;
//   - a store to a slot that no remaining load reads is deleted.
//
// Stores marked `# goc32keep` are never deleted: outgoing stack arguments and
// the vararg register save area are read by the callee, not by a local load.

import (
	"os"
	"regexp"
	"strconv"
	"strings"
)

var (
	rv32LwSp     = regexp.MustCompile(`^lw\s+([a-z0-9]+),\s*(-?\d+)\(sp\)$`)
	rv32SwSp     = regexp.MustCompile(`^sw\s+([a-z0-9]+),\s*(-?\d+)\(sp\)$`)
	rv32ZeroAddi = regexp.MustCompile(`^addi\s+([a-z0-9]+),\s*([a-z0-9]+),\s*0$`)
	rv32Reg      = regexp.MustCompile(`^(x\d+|zero|ra|sp|gp|tp|t[0-6]|q[01]|s\d+|a[0-7])$`)
)

// Instructions whose first operand is not a destination.
var rv32NoDest = map[string]bool{
	"sw": true, "sb": true, "sh": true,
	"beq": true, "bne": true, "blt": true, "bge": true,
	"bltu": true, "bgeu": true, "beqz": true, "bnez": true,
	"bgt": true, "ble": true, "bgtu": true, "bleu": true,
	"bgtz": true, "blez": true, "bgez": true, "bltz": true,
	"j": true, "jr": true, "ret": true, "call": true, "tail": true,
	"fence": true, "ecall": true, "ebreak": true, "nop": true,
	"mret": true, "wfi": true, "unimp": true,
}

func peepholeRV32(src string) string {
	return peepholeRV32Opt(src, EmitOptions{})
}

func peepholeRV32Opt(src string, opt EmitOptions) string {
	lines := strings.Split(src, "\n")
	var out []string
	for i := 0; i < len(lines); {
		if os.Getenv("TOSCC_DEBUG_ST") != "" && isFunctionStart(lines[i]) {
			j0 := i
			for j0 < len(lines) && !strings.HasPrefix(lines[j0], "\t.size ") {
				j0++
			}
			println("ST: func at", i, "size at", j0, "line", lines[i])
		}
		if isFunctionStart(lines[i]) {
			j := i + 1
			for j < len(lines) && !strings.HasPrefix(lines[j], "\t.size ") {
				j++
			}
			if j < len(lines) {
				j++
			}
			out = append(out, peepholeRV32FuncOpt(lines[i:j], opt)...)
			i = j
			continue
		}
		out = append(out, lines[i])
		i++
	}
	res := strings.Join(out, "\n")
	// A bit-serial CRC loop only has its final shape once the peepholes have run,
	// so the idiom is recognized on the optimised text.  The table it needs is
	// data and rides along after the code.
	if rewritten, ok := rv32CrcTableIdiom(strings.Split(res, "\n")); ok {
		// The wrappers of the new leaf are now straight-line byte steps.
		rewritten, _ = rv32CrcUnrollWrappers(rewritten)
		return strings.Join(append(rewritten, rv32EmitCrcTable()...), "\n")
	}
	return res
}

// rv32ZeroRegsAfterRename runs the size-mode zero-source and immediate folds
// on the final text after rv32RenameScratch has renamed scratch registers.
// The rename makes some previously live names dead and exposes single-reader
// `li r, 0` pairs and constant-into-ALU pairs that the passes inside
// peepholeRV32Opt could not see yet.  Only size modes fold a zero into an
// arbitrary source; default mode still limits this to branches and to the
// original temporary-register immediate pass.
func rv32ZeroRegsAfterRename(src string, sizeLevel int) string {
	if sizeLevel <= 0 {
		return src
	}
	prevLA := rv32SizePlainLA
	rv32SizePlainLA = true
	defer func() { rv32SizePlainLA = prevLA }()
	lines := strings.Split(src, "\n")
	out := make([]string, 0, len(lines))
	for i := 0; i < len(lines); {
		if isFunctionStart(lines[i]) {
			j := i + 1
			for j < len(lines) && !strings.HasPrefix(lines[j], "\t.size ") {
				j++
			}
			if j < len(lines) {
				j++
			}
			fn := rv32UseZeroRegSize(lines[i:j], sizeLevel)
			fn = rv32FoldImmediatesSize(fn, sizeLevel)
			fn = rv32FoldBoolCompareSize(fn)
			fn = rv32FoldPostInc(fn)
			fn = rv32FoldNeg(fn)
			fn = rv32DropDeadPureLive(fn)
			out = append(out, fn...)
			i = j
			continue
		}
		out = append(out, lines[i])
		i++
	}
	return strings.Join(out, "\n")
}

// rv32DropDeadPureLive removes side-effect-free instructions (`li`, `la`, and
// plain ALU ops) whose destination is dead on every path, using the CFG
// liveness of the final (renamed) assembly.  The older scan-based passes
// cannot cross a conditional branch, so constants and computations orphaned
// in front of a branch (common around i16 truncations) were left behind.
func rv32DropDeadPureLive(lines []string) []string {
	live := rv32LiveAfter(lines)
	out := make([]string, 0, len(lines))
	for i, line := range lines {
		op, ops, ok := rv32Instr(lines, i)
		if ok && len(ops) > 0 && !sameReg(ops[0], "sp") && !sameReg(ops[0], "ra") &&
			(rv32DeadAluOp(op) || op == "li" || op == "la") &&
			rv32RegDeadAt(live, i, ops[0]) {
			continue
		}
		out = append(out, line)
	}
	return out
}

func isFunctionStart(line string) bool {
	return strings.HasPrefix(line, "\t.type ") && strings.HasSuffix(strings.TrimSpace(line), ",@function")
}

// rv32Body strips the leading tab and a trailing comment.  ok is false for
// labels, directives and anything that is not a plain instruction.
func rv32Body(line string) (body, comment string, ok bool) {
	if !strings.HasPrefix(line, "\t") {
		return "", "", false
	}
	body = line[1:]
	if i := strings.IndexByte(body, '#'); i >= 0 {
		comment = body[i:]
		body = body[:i]
	}
	body = strings.TrimSpace(body)
	if body == "" || strings.HasPrefix(body, ".") {
		return "", "", false
	}
	return body, comment, true
}

func rv32Writes(line string) string {
	body, _, ok := rv32Body(line)
	if !ok {
		return ""
	}
	fields := strings.Fields(body)
	if len(fields) < 2 || rv32NoDest[fields[0]] {
		return ""
	}
	reg := strings.TrimSuffix(fields[1], ",")
	if !rv32Reg.MatchString(reg) {
		return ""
	}
	return reg
}

func peepholeRV32Func(lines []string) []string {
	return peepholeRV32FuncOpt(lines, EmitOptions{})
}

func peepholeRV32FuncOpt(lines []string, opt EmitOptions) []string {
	prevLA := rv32SizePlainLA
	rv32SizePlainLA = opt.SizeLevel > 0
	defer func() { rv32SizePlainLA = prevLA }()
	for _, line := range lines {
		if hasInlineAsmMarker(line) {
			// Keep user assembly byte-for-byte; a later pass can make this
			// operand-aware, but a basic template must not be folded or
			// re-ordered by peepholes that do not understand its semantics.
			return append([]string(nil), lines...)
		}
	}
	lines = rv32ThreadBlocksFunc(lines)
	largeFrame := false
	for _, line := range lines {
		if strings.HasPrefix(line, "\tli t5,") || strings.HasPrefix(line, "\tli t6,") {
			largeFrame = true
			break
		}
	}

	out := make([]string, 0, len(lines))
	slotReg := map[int]string{} // frame offset -> register that holds it
	regSlot := map[string]int{} // register -> frame offset
	used := map[int]bool{}      // offsets read by a surviving lw
	jumpTargets := map[string]bool{}
	for _, line := range lines {
		if body, _, ok := rv32Body(line); ok {
			if _, target, ok := rv32BranchTarget(body); ok {
				jumpTargets[target] = true
			}
			continue
		}
		if f := strings.Fields(line); len(f) == 2 && f[0] == ".word" {
			jumpTargets[f[1]] = true
		}
		if lab, _, ok := rv32TblTarget(line); ok {
			jumpTargets[lab] = true
		}
	}

	clear := func() {
		slotReg = map[int]string{}
		regSlot = map[string]int{}
	}
	kill := func(reg string) {
		// A register can be the cached value of more than one slot (the same
		// value stored twice), so drop every entry, not just regSlot[reg].
		// q0/q1 are assembler pseudo-names for a4/a5: the program itself also
		// writes those registers (call arguments), so identity is canonical.
		for off, q := range slotReg {
			if sameReg(q, reg) {
				delete(slotReg, off)
			}
		}
		for r := range regSlot {
			if sameReg(r, reg) {
				delete(regSlot, r)
			}
		}
	}

	for _, line := range lines {
		if !strings.HasPrefix(line, "\t") {
			// A branch target can be entered from another path, so forget
			// cached slots there.  An un-targeted label is only reached by
			// fallthrough and keeps the straight-line state.
			if name, ok := rv32BlockName(line); ok {
				if jumpTargets[name] {
					clear()
				}
				out = append(out, line)
				continue
			}
			clear()
			out = append(out, line)
			continue
		}
		body, _, ok := rv32Body(line)
		if !ok {
			out = append(out, line)
			continue
		}
		fields := strings.Fields(body)
		if len(fields) == 0 {
			out = append(out, line)
			continue
		}
		switch fields[0] {
		case "call", "jal", "jalr", "ret", "tail", "j", "jr", "unreachable":
			clear()
			out = append(out, line)
			continue
		}
		if m := rv32SwSp.FindStringSubmatch(body); m != nil {
			off, _ := strconv.Atoi(m[2])
			slotReg[off] = m[1]
			regSlot[m[1]] = off
			out = append(out, line)
			continue
		}
		if m := rv32LwSp.FindStringSubmatch(body); m != nil {
			reg := m[1]
			off, _ := strconv.Atoi(m[2])
			if q, ok := slotReg[off]; ok && sameReg(q, reg) {
				// Already in the destination: drop the load.
				continue
			}
			kill(reg)
			if q, ok := slotReg[off]; ok {
				// Keep the value in a register; the store may now be dead.
				line = "\tmv " + reg + ", " + q
				slotReg[off] = reg
				regSlot[reg] = off
				out = append(out, line)
				continue
			}
			used[off] = true
			slotReg[off] = reg
			regSlot[reg] = off
			out = append(out, line)
			continue
		}
		if m := rv32ZeroAddi.FindStringSubmatch(body); m != nil && m[1] == m[2] {
			// A GEP with a zero byte offset.
			continue
		}
		if reg := rv32Writes(line); reg != "" {
			kill(reg)
		}
		out = append(out, line)
	}

	if largeFrame && opt.SizeLevel == 0 {
		// Slots over 2 KiB are addressed through t5/t6, not lw/sw(off), so
		// this pass cannot see their reads.  Keep every store.  In size modes
		// the rest of the pipeline still applies; the loop-slot pass refuses
		// to treat a function-entry symbol as a loop head.
		return out
	}
	res := out[:0]
	for _, line := range out {
		body, comment, ok := rv32Body(line)
		if ok && strings.Contains(comment, "goc32keep") {
			res = append(res, line)
			continue
		}
		if ok {
			if m := rv32SwSp.FindStringSubmatch(body); m != nil {
				off, _ := strconv.Atoi(m[2])
				if !used[off] {
					continue
				}
			}
		}
		res = append(res, line)
	}
	// The filtered slice is what continues down the pipeline; passing `out`
	// here would hand the pool DSE the stale tail of the reused backing array,
	// and folding from `res` afterwards would throw the DSE result away.
	out = rv32DropPoolStores(res)
	out = rv32FuseSetcc(rv32FoldImmediates(rv32FoldSelfUpdate(rv32FoldCopies(out))))
	// A boolean that only feeds `beq/bne` against 0 or 1 is that branch's own
	// test, once the constant is gone.
	out = rv32FoldBoolCompareMode(out, opt.SizeLevel > 0)
	out = rv32FoldCopies(out)
	out = rv32FoldSingleUseCopies(out)
	if os.Getenv("TOSCC_NO_MULTICOPY") == "" {
		out = rv32FoldMultiUseCopies(out)
	}
	if os.Getenv("TOSCC_NO_EXT") == "" {
		out = rv32DropRedundantExtensions(out)
	}
	out = rv32DropRedundantAlu(out)
	out = rv32FoldAllocaAddrs(out, opt.SizeLevel > 0)
	out = rv32DropJumps(rv32InvertBranches(rv32ZeroStores(out)))
	out = rv32RotateLoops(out)
	out = rv32DropJumps(rv32InvertBranches(out))
	out = rv32TryPointerizeFunc(out)
	if os.Getenv("TOSCC_NO_PTRIDX") == "" {
		out = rv32PointerizeInducedLoops(out)
	}
	out = rv32HoistLoopConstants(out)
	out = rv32HoistLoopInvariants(out)
	out = rv32HoistInvariantLoads(out)
	// Hoisting removes the reload of a loop-invariant address, which can leave
	// two identical computations back to back; catch those.
	out = rv32DropRedundantAlu(out)
	out = rv32ScheduleLoadUse(out)
	// Keep a block-local value in a caller-saved register instead of the frame
	// pool when the whole function leaves that register alone.
	if os.Getenv("TOSCC_NO_POOLREG") == "" {
		out = rv32PromotePoolValues(out)
	}
	switch {
	case opt.SizeLevel >= 2:
		// Keep the loops rolled for minimum code size.
	case opt.SizeLevel == 1:
		out = rv32UnrollLoopsLimit(out, 4)
	default:
		out = rv32UnrollLoops(out)
	}
	if os.Getenv("TOSCC_NO_EXT") == "" {
		out = rv32DropRedundantExtensions(out)
	}
	// After unrolling, an accumulator is written back and reloaded once per
	// element; nothing between the two touches memory, so the reload goes.
	if os.Getenv("TOSCC_NO_FWDSL") == "" {
		out = rv32ForwardStoreLoads(out)
	}
	out = rv32FoldBlockDeltas(out)
	// The unrolled body is where the pool spills are actually created: the
	// accumulator and the loaded element are written back once per copy of the
	// element, so the promotion has to run again on the unrolled form.
	if os.Getenv("TOSCC_NO_POOLREG") == "" {
		out = rv32PromotePoolValues(out)
		// A promoted pair whose two halves lived in the same register leaves a
		// `mv x, x` behind once both are renamed to the spare register.
		out = rv32FoldCopies(out)
	}
	if os.Getenv("TOSCC_NO_LOOPACC") == "" {
		out = rv32PromoteLoopAccumulators(out)
	}
	if os.Getenv("TOSCC_NO_LOOPSLOT") == "" {
		out = rv32CacheLoopSlots(out)
	}
	// Whatever the pool passes could not lift out of a multi-block loop is a
	// store whose only reader is the reload right after it.
	if os.Getenv("TOSCC_NO_SPILLSLOT") == "" {
		out = rv32ForwardSpillSlots(out, opt.SizeLevel > 0)
	}
	if os.Getenv("TOSCC_NO_ZBITS") == "" {
		out = rv32DropRedundantByteMasks(out)
	}
	if os.Getenv("TOSCC_NO_ZEXTMASK") == "" {
		out = rv32FoldMaskBeforeZext(out)
	}
	// The pool, loop-slot and spill passes rewrite operands late in the
	// pipeline and re-expose `mv d, s` copies of a value that already lives in a
	// register, so fold copies once more on the final form.
	if os.Getenv("TOSCC_NO_MULTICOPY") == "" {
		out = rv32FoldCopies(out)
		out = rv32FoldSingleUseCopies(out)
		out = rv32FoldMultiUseCopies(out)
	}
	// The loop-slot and spill passes leave the induction register copied back
	// from a temporary at the bottom of every iteration, and they make the
	// branch tail read that temporary instead of the register.  Coalesce the
	// copy, then invert the branch (after the mask work below) so the loop ends
	// in a single taken branch and the exit block falls through.
	if os.Getenv("TOSCC_NO_LATCHCOPY") == "" {
		out = rv32FoldLatchCopies(out)
		out = rv32FoldCopies(out)
	}
	// Masks that a narrower mask already implies only appear once the pool
	// passes have moved the wide mask next to the narrow one.
	if os.Getenv("TOSCC_NO_MASKSUB") == "" {
		out = rv32FoldSubsumedMasks(out)
		out = rv32FoldCopies(out)
		out = rv32FoldSingleUseCopies(out)
		out = rv32FoldMultiUseCopies(out)
	}
	if os.Getenv("TOSCC_NO_DEADLI") == "" {
		out = rv32DropDeadLoadImms(out)
	}
	// A mask pair and a copy that only feeds the next branch are what the
	// allocator leaves behind around the boolean expressions of a state
	// machine; both fold on the final form.
	out = rv32FoldAndiChains(out)
	out = rv32FoldBranchCopies(out)
	out = rv32RematSpillLoads(out)
	out = rv32FoldSatisfiedAndis(out)
	out = rv32FoldBitXor(out)
	out = rv32CoalesceCopies(out)
	out = rv32ThreadBoolBranches(out)
	out = rv32FoldSubsumedMasks(out)
	out = rv32FoldBranchCopies(out)
	out = rv32FoldCopies(out)
	if os.Getenv("TOSCC_NO_LATCHINV") == "" {
		out = rv32DropJumps(rv32InvertBranchesLoose(out))
	}
	// The rotation preloads the next byte at the bottom of the loop; the body
	// then re-reads it.  Carry the preloaded byte in the register the body
	// scans and drop the second load.  Last, so it sees the shape the final
	// alignment step looks at.
	out = rv32FoldRotatedReloads(out)
	if os.Getenv("TOSCC_DEBUG_ST") != "" {
		println("ST: hook", len(out), "largeFrame", largeFrame)
	}
	// Rotated state machines jump back into the dispatcher with a literal
	// state, which re-derives the case that literal already names.  Thread the
	// edge into that case body and drop the test and the dispatch chain.
	// After the preload fold, so the byte already lives in the body's register.
	out = rv32ThreadStateEdges(out)
	// In the case bodies that remain, the hot range test sits behind an equality
	// test; promoting it to the front costs nothing when it is taken.
	out = rv32PromoteRangeTests(out)
	// A byte test that clobbers the byte it tests forces the emitter to reload
	// it on the arm behind the branch; compare into an unused register instead.
	out = rv32KeepTestValue(out)
	// A 16-bit field swapped through masked halves collapses to one load, two
	// shifts and a store; the mask-and-shift shape is the spill pool's doing.
	out = rv32RegenLowByteIdiom(out)
	// Two leftovers of the pool: a value recomputed after it was spilled and
	// then reloaded over itself, and a store whose slot is read straight back.
	out = rv32DropPoolDuplicates(out)
	out = rv32ForwardPoolLoads(out)
	// Same leftovers, but the value never left its register: the slot is read
	// back only to compare against a register that still holds it.
	out = rv32ForwardLiveSpills(out)
	// Argument setup for a call: the key need not be copied out of its scratch
	// register, and the call need not go through a copy either.
	out = rv32FoldCallArgsMode(out, opt.SizeLevel > 0)
	// `li r, 0` in front of a compare is a branch against `zero`.
	out = rv32UseZeroRegSize(out, opt.SizeLevel)
	// the branch reads the masked value.
	out = rv32ShrinkFrameSpace(out)
	// Last, so it sees every fold: a register the folds made dead is exactly a
	// register whose save and restore are the only two references left.
	out = rv32DropUnusedSaves(out)
	// A constant nothing reads any more is what one of the folds above left
	// behind, so this runs after all of them.
	out = rv32DropDeadLi(out)
	// The mask and extension passes above move masks and shifts around, so a
	// pair that only now became redundant has to be looked at again on this
	// final form.
	if os.Getenv("TOSCC_NO_EXT") == "" {
		out = rv32FoldCopies(rv32DropRedundantExtensions(out))
	}
	// A 16-bit value whose readers all truncate anyway does not have to be
	// truncated where it is produced.  Measured on the board once and dropped:
	// the counter stops being re-truncated, which is two instructions fewer per
	// iteration of core_bench_list but 26 ticks slower, because the update then
	// sits on the loop-carried path of the compare.  See docs/OPEN-ITEMS.md §77.
	// The branch copies the late passes leave behind (`mv a5, s6` in front of
	// `blt s7, a5, ...`) are copies like any other; they just appear after the
	// last fold above.
	if os.Getenv("TOSCC_NO_MULTICOPY") == "" {
		out = rv32FoldCopies(out)
		out = rv32FoldSingleUseCopies(out)
	}
	// Two u16 shapes that only appear once the masks and extensions above have
	// settled: a bit test that can lose its shift, and a truncation in front of a
	// halfword store.  Both leave dead constants behind, so they run before the
	// dead-ALU sweep.
	out = rv32FixU16Shapes(out)
	// A pure instruction nothing reads any more is the last thing the folds
	// above leave behind, so it is looked for on the final form.
	out = rv32DropDeadAlu(out)
	// A halfword written as `(v & 0xff00) | (v >> 8)` is one byte move; it is
	// looked for on the final form because the mask passes above are what turn
	// the source into this exact shape.
	out = rv32FoldHalfwordSwap(out)
	// A load repeated on the fallthrough side of a branch that only tested it
	// is a copy, when no branch targets that label.
	out = rv32FoldReloadAfterBranch(out)
	// `bCC r,L` + `j M` where M starts by testing r again: the second test is
	// decided by the first branch's fallthrough, so the jump can go straight to
	// M's target.  core_list_mergesort pays this per merged element.
	out = rv32ThreadCondJumps(out)
	// A branch over a tiny arm that jumps to the join anyway: sink the arm to the
	// end of the function so the common path stops paying the taken jump.
	out = rv32SinkColdArms(out)
	// A hot `j` that lands on one or two tests: copy the tests into the jump site
	// so the common path skips the redirect.
	out = rv32DupJumpTail(out)
	// A leaf function's `j .Lret_fn` costs a taken branch to reach a bare `ret`;
	// give the return site its own `ret` and drop the shared epilogue.
	out = rv32InlineLeafRet(out)
	// Leaf-register promotion moves callee-saved values into caller-saved
	// registers.  It runs last: every pass above uses the convention that a
	// caller-saved register is dead at a label, call or branch, while these
	// promoted values stay live across the function.
	out = rv32PromoteLeafSaved(out)
	if opt.SizeLevel > 0 {
		// Renaming a callee-saved register to a volatile one can make the
		// prologue copy that defined it single-use (or even dead), which the
		// earlier copy folds could not see yet.
		out = rv32FoldCopies(out)
		out = rv32FoldSingleUseCopies(out)
		if os.Getenv("TOSCC_NO_MULTICOPY") == "" {
			out = rv32FoldMultiUseCopies(out)
		}
	}
	targets := map[string]bool{}
	for _, line := range out {
		ib, _, ok := rv32Body(line)
		if !ok {
			continue
		}
		if strings.HasPrefix(ib, "j ") {
			targets[strings.TrimSpace(strings.TrimPrefix(ib, "j "))] = true
		} else if _, _, tgt, okc := rv32SplitCondBranch(ib); okc {
			targets[tgt] = true
		}
	}
	aligned := make([]string, 0, len(out)+32)
	lastInsn := ""
	for _, line := range out {
		if name, ok := armIsLabelName(line); ok {
			// Align branch/jump targets and labels after unconditional
			// transfers; un-targeted fallthrough labels would only execute
			// padding NOPs.  Size modes skip the padding: RVC branch targets
			// only need 2-byte alignment and the NOPs cost code bytes.
			if opt.SizeLevel == 0 && (targets[name] || strings.HasPrefix(lastInsn, "j ") || lastInsn == "ret" || strings.HasPrefix(lastInsn, "jr ")) {
				aligned = append(aligned, "\t.balign 4")
			}
			aligned = append(aligned, line)
			lastInsn = ""
			continue
		}
		if ib, _, ok := rv32Body(line); ok {
			lastInsn = ib
		} else if strings.TrimSpace(line) != "" && !strings.HasPrefix(strings.TrimSpace(line), ".") {
			lastInsn = ""
		}
		aligned = append(aligned, line)
	}
	return aligned
}

// rv32DropPoolStores deletes a store into the per-block temporary pool when
// nothing later in the same block loads that slot:
//
//	sw  a4, 0(sp) # goc32pool
//	beqz a4, .Lexit                ; now a candidate for a direct branch
//
// The emitter tags these stores because a pool offset is reused by every
// block: the function-wide "is this offset read anywhere" test in the main
// pass therefore keeps almost all of them, even when the value never leaves
// the block.  Only a backward scan of one block decides correctly, and a call
// does not end the block: the caller's frame keeps its contents across one, so
// a value saved before a call is still there after it.
func rv32DropPoolStores(lines []string) []string {
	if len(lines) == 0 {
		return lines
	}
	// Liveness stays conservative across labels: a synthetic label inside a
	// lowered 64-bit shift (or any branch target) can still be reached by a
	// path from an earlier store, so resetting the live set there would delete
	// a store whose reload sits after the join.
	drop := make([]bool, len(lines))
	dropped := 0
	live := map[int]bool{}
	for i := len(lines) - 1; i >= 0; i-- {
		body, comment, ok := rv32Body(lines[i])
		if !ok {
			continue
		}
		if m := rv32LwSp.FindStringSubmatch(body); m != nil {
			off, _ := strconv.Atoi(m[2])
			live[off] = true
			continue
		}
		if m := rv32SwSp.FindStringSubmatch(body); m != nil {
			off, _ := strconv.Atoi(m[2])
			if !live[off] && strings.Contains(comment, "goc32pool") {
				drop[i] = true
				dropped++
				continue
			}
			// This store is the definition the loads above it read.
			delete(live, off)
			continue
		}
	}
	if dropped == 0 {
		return lines
	}
	out := make([]string, 0, len(lines))
	for i, line := range lines {
		if drop[i] {
			continue
		}
		out = append(out, line)
	}
	return out
}

// rv32FoldSelfUpdate drops a copy that only feeds the next instruction's
// in-place update:
//
//	mv   s3, s4            ->   andi s3, s4, 255
//	andi s3, s3, 255
//
// The emitter materialises a cast, a comparison or a masked value in a home
// register this way whenever the source already lives in a register and the
// destination is not one of the q0/q1 scratch registers.  The copied register
// is redefined by the very next instruction, so nothing can observe the copy
// in between: dropping it stays valid even when the register is live out of
// the block, because the next instruction overwrites it on every path.
func rv32FoldSelfUpdate(lines []string) []string {
	out := make([]string, 0, len(lines))
	for i := 0; i < len(lines); i++ {
		if d, s, ok := rv32Move(lines[i]); ok && !sameReg(d, s) && i+1 < len(lines) {
			if nb, comment, ok := rv32Body(lines[i+1]); ok {
				if nl, ok := rv32SelfUpdate(nb, d, s); ok {
					if comment != "" {
						nl += " " + comment
					}
					out = append(out, "\t"+nl)
					i++
					continue
				}
			}
		}
		out = append(out, lines[i])
	}
	return out
}

// rv32SelfUpdate rewrites `op d, ..., d, ...` into `op d, ..., s, ...`: the
// instruction writes d and reads it at least once, so the copy that defined d
// is dead whatever follows.  A source that already mentions s is left alone;
// the two registers would then be interchangeable, and the rewrite would only
// obscure the dependency.
func rv32SelfUpdate(body, d, s string) (string, bool) {
	parts := strings.SplitN(body, ",", 2)
	head := strings.Fields(parts[0])
	if len(parts) != 2 || len(head) != 2 || !sameReg(head[1], d) {
		return "", false
	}
	if rv32NoDest[head[0]] {
		return "", false
	}
	src := parts[1]
	if rv32HasReg(src, s) || !rv32HasReg(src, d) {
		return "", false
	}
	return head[0] + " " + head[1] + "," + rv32SubstReg(src, d, s), true
}

// rv32SubstReg replaces every whole-token mention of register old with new,
// leaving identical substrings inside other tokens (offsets, symbol names)
// untouched.
func rv32SubstReg(src, old, new string) string {
	var b strings.Builder
	tok := make([]rune, 0, 8)
	flush := func() {
		if len(tok) == 0 {
			return
		}
		if sameReg(string(tok), old) {
			b.WriteString(new)
		} else {
			b.WriteString(string(tok))
		}
		tok = tok[:0]
	}
	for _, r := range src {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '_' {
			tok = append(tok, r)
			continue
		}
		flush()
		b.WriteRune(r)
	}
	flush()
	return b.String()
}

// rv32FuseSetcc removes the materialisation of a boolean that is only tested
// by the next branch, and folds the surrounding xori chains:
//
//	xori a, b, 0        ->  (no-op)
//	xori a, b, 0        ->  snez a, b
//	snez a, b           ->  ...
//	snez a, b           ->  beqz b, L
//	beqz a, L
//	slt a, b, c         ->  bge b, c, L
//	xori a, a, 1
//	beqz a, L
//
// The emitter lays out comparisons as setcc + xori + branch; a stack-machine
// code generator produces many of them and the intermediates are dead once
// the branch has read them.  A move immediately followed by a store of the
// same register is folded as well.
func rv32FuseSetcc(lines []string) []string {
	for pass := 0; pass < 4; pass++ {
		out := make([]string, 0, len(lines))
		changed := false
		for i := 0; i < len(lines); i++ {
			body, _, ok := rv32Body(lines[i])
			if !ok {
				out = append(out, lines[i])
				continue
			}
			// xori rd, rs, 0 is the front end's cast-to-bool no-op.
			if rd, rs, imm, ok := rv32ParseXori(body); ok && imm == 0 {
				if i+1 < len(lines) {
					if nb, _, ok := rv32Body(lines[i+1]); ok {
						if s, ok := rv32ParseSetcc(nb); ok &&
							(s.op == "snez" || s.op == "seqz") && s.rd == rd && s.ra == rd {
							out = append(out, "\t"+s.op+" "+rd+", "+rs)
							i++
							changed = true
							continue
						}
					}
				}
				changed = true
				if rd != rs {
					out = append(out, "\tmv "+rd+", "+rs)
				}
				continue
			}
			// A boolean NOT that only feeds a branch flips the branch.
			if rd, rs, imm, ok := rv32ParseXori(body); ok && imm == 1 && i+1 < len(lines) {
				if nb, _, ok := rv32Body(lines[i+1]); ok {
					if bop, breg, btgt, ok := rv32ParseBranch(nb); ok && breg == rd &&
						rv32VolatileReg(rd) && !rv32ReadBeforeWrite(lines[i+2:], rd) {
						inv := "beqz"
						if bop == "beqz" {
							inv = "bnez"
						}
						out = append(out, "\t"+inv+" "+rs+", "+btgt)
						i++
						changed = true
						continue
					}
				}
			}
			// xor of two registers tested by a branch is an equality test.
			if rd, ra, rb, ok := rv32ParseXor(body); ok && i+1 < len(lines) {
				if nb, _, ok := rv32Body(lines[i+1]); ok {
					if bop, breg, btgt, ok := rv32ParseBranch(nb); ok && breg == rd &&
						rv32VolatileReg(rd) && !rv32ReadBeforeWrite(lines[i+2:], rd) {
						br := "beq"
						if bop == "bnez" {
							br = "bne"
						}
						if rb == "zero" || rb == "x0" {
							if br == "beq" {
								out = append(out, "\tbeqz "+ra+", "+btgt)
							} else {
								out = append(out, "\tbnez "+ra+", "+btgt)
							}
						} else {
							out = append(out, "\t"+br+" "+ra+", "+rb+", "+btgt)
						}
						i++
						changed = true
						continue
					}
				}
			}
			// move followed by a branch on that register.
			if d, s, ok := rv32Move(lines[i]); ok && i+1 < len(lines) {
				if nb, _, ok := rv32Body(lines[i+1]); ok {
					if bop, breg, btgt, ok := rv32ParseBranch(nb); ok && breg == d &&
						rv32VolatileReg(d) && !rv32ReadBeforeWrite(lines[i+2:], d) {
						out = append(out, "\t"+bop+" "+s+", "+btgt)
						i++
						changed = true
						continue
					}
				}
			}
			// move followed by a store of that register.
			if d, s, ok := rv32Move(lines[i]); ok && i+1 < len(lines) {
				if nb, comment, ok := rv32Body(lines[i+1]); ok {
					if f := strings.Fields(strings.ReplaceAll(nb, ",", " ")); len(f) == 3 &&
						(f[0] == "sw" || f[0] == "sb" || f[0] == "sh") && f[1] == d &&
						rv32VolatileReg(d) && !rv32ReadBeforeWrite(lines[i+2:], d) {
						nl := "\t" + f[0] + " " + s + ", " + f[2]
						if comment != "" {
							nl += " " + comment
						}
						out = append(out, nl)
						i++
						changed = true
						continue
					}
				}
			}
			// compare + optional xori 1 + branch.
			if s, ok := rv32ParseSetcc(body); ok {
				fused := false
				for extra := 0; extra <= 1 && !fused; extra++ {
					if i+extra+1 >= len(lines) {
						break
					}
					nb, _, ok := rv32Body(lines[i+extra+1])
					if !ok {
						break
					}
					if extra == 1 {
						xr, xs, xi, ok := rv32ParseXori(nb)
						if !ok || xi != 1 || xr != s.rd || xs != s.rd {
							break
						}
						if i+extra+2 >= len(lines) {
							break
						}
						nb, _, ok = rv32Body(lines[i+extra+2])
						if !ok {
							break
						}
					}
					bop, breg, btgt, ok := rv32ParseBranch(nb)
					if !ok || breg != s.rd {
						break
					}
					after := i + extra + 2
					if !rv32VolatileReg(s.rd) || rv32ReadBeforeWrite(lines[after:], s.rd) {
						break
					}
					br, ok := rv32BranchFor(s, bop, extra == 1)
					if !ok {
						break
					}
					out = append(out, "\t"+br+", "+btgt)
					i += extra + 1
					changed = true
					fused = true
				}
				if fused {
					continue
				}
			}
			out = append(out, lines[i])
		}
		lines = out
		if !changed {
			break
		}
	}
	return lines
}

func rv32ParseAddi(body string) (dst, src string, off int, ok bool) {
	f := strings.Fields(strings.ReplaceAll(body, ",", " "))
	if len(f) != 4 || f[0] != "addi" {
		return "", "", 0, false
	}
	v, err := strconv.Atoi(f[3])
	if err != nil {
		return "", "", 0, false
	}
	return f[1], f[2], v, true
}

// rv32ParseAddiSelf parses "addi reg, reg, imm".
func rv32ParseAddiSelf(body, reg string) (int, bool) {
	f := strings.Fields(strings.ReplaceAll(body, ",", " "))
	if len(f) != 4 || f[0] != "addi" || f[1] != reg || f[2] != reg {
		return 0, false
	}
	v, err := strconv.Atoi(f[3])
	if err != nil {
		return 0, false
	}
	return v, true
}

// rv32FoldAddrAccess rewrites a load/store through a just-materialised
// sp+off pointer into a direct sp-relative access.
func rv32FoldAddrAccess(body, ptr, base string, off int, allowDisp bool) (string, bool) {
	op, val, memBase, disp, ok := rv32SplitMem(body)
	if !ok || !sameReg(memBase, ptr) || (disp != 0 && !allowDisp) {
		return "", false
	}
	off += disp
	switch op {
	case "lw", "sw":
		if off%4 != 0 {
			return "", false
		}
	case "lh", "lhu", "sh":
		if off%2 != 0 {
			return "", false
		}
	}
	if off < -2048 || off > 2047 {
		return "", false
	}
	if op == "sw" || op == "sh" || op == "sb" {
		if sameReg(val, ptr) {
			return "", false // the stored value is the pointer itself
		}
	}
	return "\t" + op + " " + val + ", " + strconv.Itoa(off) + "(" + base + ")", true
}

func rv32BranchOrCall(body string) bool {
	f := strings.Fields(body)
	if len(f) == 0 {
		return false
	}
	switch f[0] {
	case "j", "jr", "ret", "tail", "call", "jal", "jalr", "unreachable":
		return true
	}
	return rv32CondBranchOp(f[0])
}

// rv32FoldAllocaAddrs turns a materialised sp+off pointer and every access
// through it into direct sp-relative accesses:
//
//	addi q0, sp, OFF        OP   x, OFF(sp)
//	OP   x, 0(q0)           OP   y, OFF+ADD(sp)
//	addi q0, q0, ADD
//	OP   y, 0(q0)
//
// The run is abandoned if the pointer is read in any other way.  A load into
// the pointer or any other write ends the run; the pointer is then dead.
func rv32FoldAllocaAddrs(lines []string, allowDisp ...bool) []string {
	allowNonZero := len(allowDisp) > 0 && allowDisp[0]
	type fold struct {
		idx  int
		line string
	}
	replace := map[int]string{}
	drop := map[int]bool{}
	live := rv32LiveAfter(lines)
	for i := 0; i < len(lines); i++ {
		body, _, ok := rv32Body(lines[i])
		if !ok {
			continue
		}
		p, base, off, ok := rv32ParseAddi(body)
		if !ok || p == base || !rv32VolatileReg(p) {
			continue
		}
		var folds []fold
		var chain []int
		cur := off
		abort := false
		killed := false
		clobber := -1
		endAt := i
		for j := i + 1; j < len(lines); j++ {
			nb, _, ok := rv32Body(lines[j])
			if !ok || strings.HasPrefix(nb, ".") || rv32BranchOrCall(nb) {
				break
			}
			if n, ok := rv32ParseAddiSelf(nb, p); ok {
				cur += n
				chain = append(chain, j)
				endAt = j
				continue
			}
			if nl, ok := rv32FoldAddrAccess(nb, p, base, cur, allowNonZero); ok {
				folds = append(folds, fold{j, nl})
				w := rv32Writes(lines[j])
				if w == p {
					// The pointer itself is overwritten: its lifetime ends.
					killed = true
					endAt = j
					break
				}
				if w == base {
					// The folded instruction writes the base register; later
					// uses through the pointer cannot be folded and the pointer
					// must not stay live.
					clobber = j
					endAt = j
					break
				}
				endAt = j
				continue
			}
			if w := rv32Writes(lines[j]); w == p {
				if rv32ReadsReg(nb, p) {
					abort = true
				} else {
					killed = true
					endAt = j
				}
				break
			}
			if w := rv32Writes(lines[j]); w == base {
				if rv32ReadsReg(nb, p) {
					abort = true
				} else {
					clobber = j
					endAt = j
				}
				break
			}
			if rv32ReadsReg(nb, p) {
				abort = true
				break
			}
			endAt = j
		}
		if clobber >= 0 {
			// Dropping the addi leaves the pointer holding a stale value until
			// it is written again, so no read of it may follow the clobber
			// inside this straight-line run.
			for j := clobber + 1; j < len(lines); j++ {
				nb, _, ok := rv32Body(lines[j])
				if !ok || strings.HasPrefix(nb, ".") || rv32BranchOrCall(nb) {
					break
				}
				if w := rv32Writes(lines[j]); w == p {
					if rv32ReadsReg(nb, p) {
						abort = true
					} else {
						killed = true
						endAt = j
					}
					break
				}
				if rv32ReadsReg(nb, p) {
					abort = true
					break
				}
				endAt = j
			}
		}
		if abort || len(folds) == 0 {
			continue
		}
		// The old pointer value must be dead at the end of the scanned
		// region; a branch or label may still read it on another path.
		if !killed && !rv32RegDeadAt(live, endAt, p) {
			continue
		}
		for _, f := range folds {
			replace[f.idx] = f.line
		}
		drop[i] = true
		for _, c := range chain {
			drop[c] = true
		}
	}
	out := make([]string, 0, len(lines))
	for i, line := range lines {
		if drop[i] {
			continue
		}
		if nl, ok := replace[i]; ok {
			out = append(out, nl)
			continue
		}
		out = append(out, line)
	}
	return out
}

func rv32ParseXor(body string) (rd, ra, rb string, ok bool) {
	f := strings.Fields(strings.ReplaceAll(body, ",", " "))
	if len(f) != 4 || f[0] != "xor" {
		return "", "", "", false
	}
	return f[1], f[2], f[3], true
}

func rv32ParseXori(body string) (rd, rs string, imm int64, ok bool) {
	f := strings.Fields(strings.ReplaceAll(body, ",", " "))
	if len(f) != 4 || f[0] != "xori" {
		return "", "", 0, false
	}
	v, err := strconv.ParseInt(f[3], 10, 64)
	if err != nil {
		return "", "", 0, false
	}
	return f[1], f[2], v, true
}

func rv32ParseBranch(body string) (op, reg, target string, ok bool) {
	f := strings.Fields(strings.ReplaceAll(body, ",", " "))
	if len(f) != 3 || (f[0] != "beqz" && f[0] != "bnez") {
		return "", "", "", false
	}
	return f[0], f[1], f[2], true
}

type rv32Setcc struct {
	op     string
	rd     string
	ra     string
	rb     string
	hasImm bool
}

func rv32ParseSetcc(body string) (rv32Setcc, bool) {
	f := strings.Fields(strings.ReplaceAll(body, ",", " "))
	if len(f) < 3 {
		return rv32Setcc{}, false
	}
	s := rv32Setcc{op: f[0], rd: f[1], ra: f[2]}
	switch f[0] {
	case "snez", "seqz":
		return s, len(f) == 3
	case "slt", "sltu":
		if len(f) != 4 {
			return rv32Setcc{}, false
		}
		s.rb = f[3]
		return s, true
	case "slti", "sltiu":
		if len(f) != 4 {
			return rv32Setcc{}, false
		}
		s.hasImm = true
		return s, true
	}
	return rv32Setcc{}, false
}

// rv32BranchFor maps a setcc result tested by beqz/bnez to the direct
// branch.  negated selects the xori 1 (inverted comparison) form.
func rv32BranchFor(s rv32Setcc, branch string, negated bool) (string, bool) {
	if s.hasImm {
		return "", false
	}
	beqz := branch == "beqz"
	switch s.op {
	case "snez":
		if negated {
			beqz = !beqz
		}
		if beqz {
			return "beqz " + s.ra, true
		}
		return "bnez " + s.ra, true
	case "seqz":
		if negated {
			beqz = !beqz
		}
		if beqz {
			return "bnez " + s.ra, true
		}
		return "beqz " + s.ra, true
	case "slt", "sltu":
		if negated {
			beqz = !beqz
		}
		bge, blt := "bge", "blt"
		if s.op == "sltu" {
			bge, blt = "bgeu", "bltu"
		}
		if beqz {
			return bge + " " + s.ra + ", " + s.rb, true
		}
		return blt + " " + s.ra + ", " + s.rb, true
	}
	return "", false
}

// rv32FoldImmediates sinks a small constant into the ALU instruction that
// consumes it:
//
//	li t1, 4          ->   addi t0, t0, 4
//	add t0, t0, t1
//
// Only t0-t6 are folded: a0-a7 may be live across the following call, where
// the liveness scan treats a call as not reading a temporary.
func rv32FoldImmediates(lines []string) []string {
	out := make([]string, 0, len(lines))
	for i := 0; i < len(lines); i++ {
		if i+1 < len(lines) {
			if reg, val, ok := rv32ParseLi(lines[i]); ok && rv32TmpReg(reg) {
				if next, ok := rv32FoldImmInto(lines[i+1], reg, val); ok &&
					!rv32ReadBeforeWrite(lines[i+2:], reg) {
					out = append(out, next)
					i++ // drop the li
					continue
				}
			}
		}
		out = append(out, lines[i])
	}
	return out
}

// rv32FoldImmediatesSize is the size-mode version: it uses CFG liveness so a
// constant can be sunk into an arbitrary register (a-, s- or t-register), not
// only the t scratch registers the default pass limits itself to.  The default
// pipeline is unchanged.
func rv32FoldImmediatesSize(lines []string, sizeLevel int) []string {
	if sizeLevel <= 0 {
		return rv32FoldImmediates(lines)
	}
	live := rv32LiveAfter(lines)
	out := make([]string, 0, len(lines))
	for i := 0; i < len(lines); i++ {
		if i+1 < len(lines) {
			if reg, val, ok := rv32ParseLi(lines[i]); ok && reg != "zero" && reg != "sp" && reg != "ra" {
				if next, ok := rv32FoldImmInto(lines[i+1], reg, val); ok {
					op, ops := rv32Operands(rv32AsmBodyOf(lines[i+1]))
					sameDest := len(ops) > 0 && !rv32NoDest[op] && sameReg(ops[0], reg)
					if sameDest || rv32RegDeadAt(live, i+1, reg) {
						out = append(out, next)
						i++
						continue
					}
				}
			}
		}
		out = append(out, lines[i])
	}
	return out
}

func rv32ParseLi(line string) (reg string, val int64, ok bool) {
	body, _, ok := rv32Body(line)
	if !ok || !strings.HasPrefix(body, "li ") {
		return "", 0, false
	}
	parts := strings.SplitN(body, ",", 2)
	if len(parts) != 2 {
		return "", 0, false
	}
	reg = strings.TrimSpace(strings.TrimPrefix(parts[0], "li"))
	if !rv32Reg.MatchString(reg) {
		return "", 0, false
	}
	val, err := strconv.ParseInt(strings.TrimSpace(parts[1]), 10, 64)
	if err != nil {
		return "", 0, false
	}
	return reg, val, true
}

func rv32FoldImmInto(line, creg string, val int64) (string, bool) {
	body, comment, ok := rv32Body(line)
	if !ok {
		return "", false
	}
	op, ops := rv32Operands(body)
	if len(ops) != 3 {
		return "", false
	}
	rd := ops[0]
	if rd == "sp" || rd == "ra" || rd == "zero" {
		return "", false
	}
	at := -1
	for i := 1; i <= 2; i++ {
		if ops[i] == creg {
			at = i
		}
	}
	if at < 0 {
		return "", false
	}
	rs := ops[3-at]
	if rs == creg {
		return "", false // both operands are the same constant
	}
	newOp, imm := "", val
	checkRange := true
	switch op {
	case "add":
		newOp = "addi"
	case "sub":
		if at != 2 {
			return "", false
		}
		newOp, imm = "addi", -val
	case "and":
		newOp = "andi"
	case "or":
		newOp = "ori"
	case "xor":
		// Do not fold xor by 1 into xori: the peephole later treats a bare
		// `xori rd, rs, 1` as a boolean NOT (valid only when the operand is
		// 0/1). An arbitrary `x ^ 1` used as an equality test is not a
		// boolean NOT. Keeping li+xor lets the xor+branch rule compare the
		// two registers directly instead.
		if val == 1 {
			return "", false
		}
		newOp = "xori"
	case "slt":
		if at != 2 {
			return "", false
		}
		newOp = "slti"
	case "sltu":
		if at != 2 {
			return "", false
		}
		newOp = "sltiu"
	case "sll", "srl", "sra":
		if at != 2 || val < 0 || val > 31 {
			return "", false
		}
		newOp = map[string]string{"sll": "slli", "srl": "srli", "sra": "srai"}[op]
		imm = val
		checkRange = false
	case "mul":
		k, ok := rv32Pow2(val)
		if !ok {
			return "", false
		}
		newOp, imm, checkRange = "slli", int64(k), false
	case "divu":
		if at != 2 {
			return "", false
		}
		k, ok := rv32Pow2(val)
		if !ok {
			return "", false
		}
		newOp, imm, checkRange = "srli", int64(k), false
	case "remu":
		if at != 2 {
			return "", false
		}
		if _, ok := rv32Pow2(val); !ok {
			return "", false
		}
		newOp, imm = "andi", val-1
	default:
		return "", false
	}
	if checkRange && (imm < -2048 || imm > 2047) {
		return "", false
	}
	nb := "\t" + newOp + " " + rd + ", " + rs + ", " + strconv.FormatInt(imm, 10)
	if comment != "" {
		nb += " " + comment
	}
	return nb, true
}

func rv32Pow2(v int64) (int, bool) {
	if v <= 0 || v&(v-1) != 0 {
		return 0, false
	}
	k := 0
	for v > 1 {
		v >>= 1
		k++
	}
	return k, k <= 31
}

// rv32ZeroStores turns `li tX, 0; sw tX, ...` into `sw zero, ...`.
func rv32ZeroStores(lines []string) []string {
	out := make([]string, 0, len(lines))
	for i := 0; i < len(lines); i++ {
		if i+1 < len(lines) {
			if reg, ok := rv32LiZero(lines[i]); ok && rv32TmpReg(reg) {
				body, comment, ok := rv32Body(lines[i+1])
				if ok {
					op, ops := rv32Operands(body)
					if op == "sw" && len(ops) >= 2 && ops[0] == reg &&
						!rv32HasReg(ops[1], reg) &&
						!rv32ReadBeforeWrite(lines[i+2:], reg) {
						nb := strings.Replace(body, "sw "+reg+",", "sw zero,", 1)
						next := "\t" + nb
						if comment != "" {
							next += " " + comment
						}
						out = append(out, next)
						i++ // drop the li
						continue
					}
				}
			}
		}
		out = append(out, lines[i])
	}
	return out
}

func rv32LiZero(line string) (string, bool) {
	body, _, ok := rv32Body(line)
	if !ok || !strings.HasPrefix(body, "li ") {
		return "", false
	}
	parts := strings.SplitN(body, ",", 2)
	if len(parts) != 2 {
		return "", false
	}
	reg := strings.TrimSpace(strings.TrimPrefix(parts[0], "li"))
	if !rv32Reg.MatchString(reg) {
		return "", false
	}
	return reg, strings.TrimSpace(parts[1]) == "0"
}

// rv32DropJumps removes a jump whose target is the very next label.  The
// emitter lays blocks out in order, so roughly half of its branch tails end
// with such a jump.
// rv32InvertBranches turns
//
//	bnez r, L1
//	j    L2
//
// L1:
//
// into `beqz r, L2`, dropping the jump.  Conditional branches have a smaller
// range than `j`, so only nearby targets are inverted; large functions keep
// the long jump.
func rv32InvertBranches(lines []string) []string {
	labelPos := map[string]int{}
	for i, line := range lines {
		if !strings.HasPrefix(line, "\t") {
			s := strings.TrimSpace(line)
			if strings.HasSuffix(s, ":") {
				labelPos[strings.TrimSuffix(s, ":")] = i
			}
		}
	}
	out := make([]string, 0, len(lines))
	for i := 0; i < len(lines); i++ {
		body, _, ok := rv32Body(lines[i])
		if ok && i+2 < len(lines) {
			mn, args, l1, okb := rv32SplitCondBranch(body)
			if !okb {
				out = append(out, lines[i])
				continue
			}
			next, _, ok2 := rv32Body(lines[i+1])
			if ok2 && strings.HasPrefix(next, "j ") {
				l2 := strings.TrimSpace(strings.TrimPrefix(next, "j "))
				if strings.TrimSpace(lines[i+2]) == l1+":" {
					if pos, ok3 := labelPos[l2]; ok3 && absInt(pos-i) <= 300 {
						out = append(out, "\t"+rv32BranchInv[mn]+" "+args+", "+l2)
						i++ // drop the jump
						continue
					}
				}
			}
		}
		out = append(out, lines[i])
	}
	return out
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

// rv32DropJumps removes a jump whose target is the very next label.  The
// emitter lays blocks out in order, so roughly half of its branch tails end
// with such a jump.
func rv32DropJumps(lines []string) []string {
	out := make([]string, 0, len(lines))
	for i, line := range lines {
		body, _, ok := rv32Body(line)
		if ok && strings.HasPrefix(body, "j ") {
			target := strings.TrimSpace(strings.TrimPrefix(body, "j "))
			j := i + 1
			for j < len(lines) && strings.TrimSpace(lines[j]) == "" {
				j++
			}
			if j < len(lines) && strings.TrimSpace(lines[j]) == target+":" {
				continue
			}
		}
		out = append(out, line)
	}
	return out
}

// rv32FoldCopies retargets a producer whose result is immediately copied into
// another register, when the source is a temporary and is dead afterwards:
//
//	lw  t0, 12(sp)      ->   lw  a0, 12(sp)
//	mv  a0, t0
//
// This is the common shape of a call argument load.  Only t0-t6 are used as
// the source: the ABI argument registers may be live across the following
// call, while a temporary copied into one cannot be.
func rv32FoldCopies(lines []string) []string {
	live := rv32LiveAfter(lines)
	out := make([]string, 0, len(lines))
	for i := 0; i < len(lines); i++ {
		if d, s, ok := rv32Move(lines[i]); ok && d == s {
			continue
		}
		if i+1 < len(lines) {
			if d, s, ok := rv32Move(lines[i+1]); ok && rv32TmpReg(s) {
				if nd, ok := rv32Retarget(lines[i], s, d); ok && rv32RegDeadAt(live, i+1, s) {
					out = append(out, nd)
					i++ // drop the move
					continue
				}
			}
			// The mirrored shape: the move puts the source where the
			// two-address form of the next instruction expects its own
			// destination, so it can become that instruction's operand.
			if _, _, ok := rv32Move(lines[i]); ok {
				if nd, ok := rv32MoveIntoNext(lines[i], lines[i+1]); ok {
					out = append(out, nd)
					i++ // drop the move
					continue
				}
			}
		}
		out = append(out, lines[i])
	}
	return out
}

func rv32TmpReg(reg string) bool {
	return rv32VolatileReg(reg)
}

// rv32MoveIntoNext folds `mv d, s` into the immediately following instruction
// when that instruction writes d and also reads d exactly once as a source:
//
//	mv   a4, s0        slti a4, s0, 3
//	slti a4, a4, 3  ->  (in place of both lines)
//
// The move exists only because the emitter's two-address form takes its
// operand in the destination register; folding it back into the source keeps
// the same value flow while removing one instruction per occurrence.
func rv32MoveIntoNext(mv, next string) (string, bool) {
	d, s, ok := rv32Move(mv)
	if !ok || sameReg(d, s) {
		return "", false
	}
	if _, comment, ok := rv32Body(mv); !ok || comment != "" {
		return "", false
	}
	body, comment, ok := rv32Body(next)
	if !ok {
		return "", false
	}
	if !sameReg(rv32Writes(next), d) {
		return "", false
	}
	parts := strings.SplitN(body, ",", 2)
	if len(parts) != 2 {
		return "", false
	}
	head := strings.Fields(parts[0])
	if len(head) != 2 || !sameReg(head[1], d) {
		return "", false
	}
	switch head[0] {
	case "call", "jal", "jalr", "ret", "tail", "j",
		"beq", "bne", "blt", "bge", "bltu", "bgeu",
		"beqz", "bnez", "bgtz", "blez", "bgt", "ble", "bgtu", "bleu",
		"sw", "sh", "sb":
		return "", false
	}
	// Exactly one read of d in the operand list, and the emitted register
	// spelling may be either the scratch name or the physical one.
	if n := rv32CountReg(parts[1], d); n != 1 {
		return "", false
	}
	nb := head[0] + " " + head[1] + "," + rv32SubReg(parts[1], d, s)
	if comment != "" {
		nb += " " + comment
	}
	return "\t" + nb, true
}

// rv32RegAliases lists every spelling of the same physical register: the
// peephole runs both before and after q0/q1 are renamed to a4/a5.
func rv32RegAliases(reg string) []string {
	switch canonReg(reg) {
	case "a4":
		return []string{"a4", "q0"}
	case "a5":
		return []string{"a5", "q1"}
	}
	return []string{canonReg(reg)}
}

func rv32CountReg(body, reg string) int {
	n := 0
	for _, tok := range strings.FieldsFunc(body, func(r rune) bool {
		return !(r >= 'a' && r <= 'z') && !(r >= '0' && r <= '9') && r != '_'
	}) {
		if sameReg(tok, reg) {
			n++
		}
	}
	return n
}

func rv32SubReg(body, old, nu string) string {
	for _, alias := range rv32RegAliases(old) {
		re := regexp.MustCompile(`\b` + regexp.QuoteMeta(alias) + `\b`)
		body = re.ReplaceAllString(body, nu)
	}
	return body
}

// rv32FoldSingleUseCopies removes a `mv d, s` whose value is read exactly once
// in the rest of the function before d is rewritten, substituting s at that one
// read.  The emitter loads every operand of a memory or arithmetic operation
// into a fresh virtual register, so a value already sitting in a register still
// gets copied before use; when that copy has a single reader the copy is pure
// overhead.
//
// The pass is deliberately syntactic and conservative: it stops at the first
// write of s, at any call/jump/return, and at the second read of d, and it
// insists that d is rewritten (or never read again) before the function ends.
func rv32FoldSingleUseCopies(lines []string) []string {
	live := rv32LiveAfter(lines)
	out := make([]string, 0, len(lines))
	for i := 0; i < len(lines); i++ {
		d, s, ok := rv32Move(lines[i])
		if !ok || sameReg(d, s) {
			out = append(out, lines[i])
			continue
		}
		if _, comment, ok := rv32Body(lines[i]); !ok || comment != "" {
			out = append(out, lines[i])
			continue
		}
		switch canonReg(d) {
		case "sp", "ra", "zero":
			out = append(out, lines[i])
			continue
		}
		useIdx := -1
		abort := false
		for j := i + 1; j < len(lines); j++ {
			// A label can be reached from elsewhere with d live, so the copy is
			// only foldable inside the block that contains it.
			if _, ok := armIsLabelName(lines[j]); ok {
				break
			}
			b, _, ok := rv32Body(lines[j])
			if !ok {
				continue
			}
			mn := strings.Fields(b)[0]
			switch mn {
			case "call", "tail", "jal", "jalr", "ret", "j",
				"beq", "bne", "blt", "bge", "bltu", "bgeu",
				"beqz", "bnez", "bgt", "ble", "bgtz", "blez", "bgtu", "bleu":
				// Control flow leaves the straight line we can reason about,
				// and the copy's destination may be live on the other side.
				abort = true
			}
			if abort {
				break
			}
			w := rv32Writes(lines[j])
			if sameReg(w, s) {
				abort = true // s changes value before the single use
				break
			}
			reads := rv32CountReg(b, d)
			if sameReg(w, d) {
				reads-- // the destination operand is a write, not a read
			}
			if reads <= 0 {
				if sameReg(w, d) {
					break // d rewritten without being read: the move is dead
				}
				continue
			}
			if useIdx >= 0 || reads > 1 {
				abort = true
				break
			}
			useIdx = j
			if sameReg(w, d) {
				break // d rewritten right after its only read
			}
		}
		if abort || useIdx < 0 {
			out = append(out, lines[i])
			continue
		}
		if !sameReg(rv32Writes(lines[useIdx]), d) && !rv32RegDeadAt(live, useIdx, d) {
			out = append(out, lines[i])
			continue
		}
		nb, ok := rv32SubRegRead(lines[useIdx], d, s)
		if !ok {
			out = append(out, lines[i])
			continue
		}
		// Emit everything between the move and its use, then the rewritten use;
		// the move itself is dropped.
		for k := i + 1; k < useIdx; k++ {
			out = append(out, lines[k])
		}
		out = append(out, nb)
		i = useIdx
	}
	return out
}

// rv32FoldMultiUseCopies removes a `mv d, s` whose value is read more than once
// before d is rewritten, substituting s at every one of those reads:
//
//	mv  a0, a7          lbu a4, 0(a7)
//	lbu a4, 0(a0)  ->   xor a4, a4, s7
//	xor a4, a4, s7      sb  a4, 0(a7)
//	sb  a4, 0(a0)
//
// The emitter materialises every operand of a memory operation in its own
// register, so a pointer that already lives in one is copied before each use.
// The pass only renames reads inside one basic block: it stops at a label, a
// branch, a call or a write of s, and it requires d to be dead at that point.
// A register the ABI treats as block-local (t0-t6, a0-a7, q0/q1) is dead at a
// block boundary, which is what makes dropping the copy safe there.
func rv32FoldMultiUseCopies(lines []string) []string {
	var live []uint32
	out := make([]string, 0, len(lines))
	for i := 0; i < len(lines); i++ {
		d, s, ok := rv32Move(lines[i])
		if !ok || sameReg(d, s) {
			out = append(out, lines[i])
			continue
		}
		if _, comment, ok := rv32Body(lines[i]); !ok || comment != "" {
			out = append(out, lines[i])
			continue
		}
		switch canonReg(d) {
		case "sp", "ra", "zero":
			out = append(out, lines[i])
			continue
		}
		if live == nil {
			live = rv32LiveAfter(lines)
		}
		var uses []int
		dead := false
	scan:
		for j := i + 1; j < len(lines) && !dead; j++ {
			if _, ok := armIsLabelName(lines[j]); ok {
				// The label can be entered from elsewhere; only drop the
				// copy when liveness says the destination is dead here.
				dead = rv32RegDeadAt(live, j-1, d)
				break scan
			}
			b, _, ok := rv32Body(lines[j])
			if !ok {
				continue
			}
			mn := strings.Fields(b)[0]
			switch mn {
			case "call", "tail", "jal", "jalr", "ret", "j",
				"beq", "bne", "blt", "bge", "bltu", "bgeu",
				"beqz", "bnez", "bgt", "ble", "bgtz", "blez", "bgtu", "bleu":
				// Control flow ends the straight-line scan.  The branch,
				// call or return may read d itself (or a successor block may),
				// so use real liveness after the previous instruction.
				dead = rv32RegDeadAt(live, j-1, d)
				break scan
			}
			w := rv32Writes(lines[j])
			if sameReg(w, s) {
				break // s changes value: nothing after this can be renamed
			}
			reads := rv32CountReg(b, d)
			if sameReg(w, d) {
				reads-- // the destination slot is a write
			}
			if reads > 0 {
				if !rv32Renameable(b, d) {
					break
				}
				uses = append(uses, j)
			}
			if sameReg(w, d) {
				dead = true // d overwritten right after its last read
			}
		}
		if !dead || len(uses) < 2 {
			out = append(out, lines[i])
			continue
		}
		next := make(map[int]string, len(uses))
		bad := false
		for _, j := range uses {
			nb, ok := rv32SubRegRead(lines[j], d, s)
			if !ok {
				bad = true
				break
			}
			next[j] = nb
		}
		if bad {
			out = append(out, lines[i])
			continue
		}
		for j, nb := range next {
			lines[j] = nb
		}
		live = nil
		// Nothing to emit for the move itself; its readers were rewritten in
		// place and are emitted when the scan reaches them.
	}
	return out
}

// rv32Renameable reports an instruction whose reads of reg can be renamed: a
// load, store or ALU operation, not a control transfer.
func rv32Renameable(body, reg string) bool {
	mn := strings.Fields(body)[0]
	switch mn {
	case "call", "tail", "jal", "jalr", "ret", "j",
		"beq", "bne", "blt", "bge", "bltu", "bgeu",
		"beqz", "bnez", "bgt", "ble", "bgtz", "blez", "bgtu", "bleu":
		return false
	}
	return true
}

// rv32DropRedundantAlu deletes an arithmetic instruction that recomputes into
// the same register a value that register already holds, with no operand
// written in between: `mul a5, s0, t0` twice in a row (the emitter re-derives a
// GEP for both sides of an assignment) collapses to one instruction.
//
// Only pure register/immediate ALU operations are considered; loads, stores,
// branches, calls and anything carrying a marker comment are skipped.
func rv32DropRedundantAlu(lines []string) []string {
	out := make([]string, 0, len(lines))
	hold := map[string]string{} // register -> canonical text of the value it holds
	for _, line := range lines {
		if _, ok := armIsLabelName(line); ok {
			hold = map[string]string{}
			out = append(out, line)
			continue
		}
		body, comment, ok := rv32Body(line)
		if !ok {
			out = append(out, line)
			continue
		}
		mn := strings.Fields(body)[0]
		w := rv32Writes(line)
		pure := w != "" && rv32PureAlu(mn)
		canon := ""
		selfRef := false
		if pure {
			canon = rv32CanonExpr(body)
			selfRef = rv32HasReg(canon, w)
			// An expression that reads w computes a new value even when the text
			// is identical, so it can never be redundant.
			if prev, ok := hold[w]; ok && prev == canon && !selfRef && comment == "" {
				continue // same value, same register, nothing changed in between
			}
		}
		// Every write to a register makes the value it held stale, and so does
		// every value whose expression mentions it.  This has to happen for any
		// instruction with a destination -- a load or a move included -- or a
		// record survives an overwrite and a later duplicate is dropped.
		if w != "" {
			for r, k := range hold {
				if sameReg(r, w) || rv32HasReg(k, w) {
					delete(hold, r)
				}
			}
		}
		if mn == "call" || mn == "tail" || mn == "jal" || mn == "jalr" {
			hold = map[string]string{}
		}
		if pure && !selfRef {
			hold[w] = canon
		}
		out = append(out, line)
	}
	return out
}

func rv32PureAlu(mn string) bool {
	switch mn {
	case "add", "sub", "and", "or", "xor", "sll", "srl", "sra",
		"slt", "sltu", "div", "divu", "rem", "remu", "mul",
		"addi", "andi", "ori", "xori", "slli", "srli", "srai",
		"slti", "sltiu", "li", "lui":
		return true
	}
	return false
}

// rv32CanonExpr renders an instruction without its destination, with every
// register spelled canonically, so the same computation compares equal.
func rv32CanonExpr(body string) string {
	parts := strings.SplitN(body, ",", 2)
	if len(parts) != 2 {
		return body
	}
	mn := strings.Fields(parts[0])[0]
	var b strings.Builder
	b.WriteString(mn)
	for _, tok := range strings.Split(parts[1], ",") {
		b.WriteByte('|')
		b.WriteString(strings.Join(rv32CanonTokens(strings.TrimSpace(tok)), " "))
	}
	return b.String()
}

func rv32CanonTokens(s string) []string {
	var out []string
	cur := make([]rune, 0, 8)
	flush := func() {
		if len(cur) > 0 {
			out = append(out, canonReg(string(cur)))
			cur = cur[:0]
		}
	}
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '_' || r == '.' {
			cur = append(cur, r)
			continue
		}
		flush()
		out = append(out, string(r))
	}
	flush()
	return out
}

// rv32SubRegRead replaces the read of old in one instruction with nu.  When the
// instruction also writes old (the two-address form) only the operand list is
// rewritten, never the destination.
func rv32SubRegRead(line, old, nu string) (string, bool) {
	body, comment, ok := rv32Body(line)
	if !ok {
		return "", false
	}
	nb := body
	if sameReg(rv32Writes(line), old) {
		parts := strings.SplitN(body, ",", 2)
		if len(parts) != 2 {
			return "", false
		}
		// The destination is the same register, so only the source part has to
		// name it once: `lbu a4, 0(a4)` becomes `lbu a4, 0(<new>)`.
		if rv32CountReg(parts[1], old) != 1 {
			return "", false
		}
		nb = parts[0] + "," + rv32SubReg(parts[1], old, nu)
	} else {
		if rv32CountReg(body, old) != 1 {
			return "", false
		}
		nb = rv32SubReg(body, old, nu)
	}
	if comment != "" {
		nb += " " + comment
	}
	return "\t" + nb, true
}

// canonReg maps the assembler pseudo-temporaries q0/q1 to the physical
// registers they become.  They are a4/a5, which the emitter also uses for
// call arguments, so every peephole register-identity check must see through
// the alias; otherwise a cached value survives an argument write and the
// cache hands the wrong value to a later use.
func canonReg(reg string) string {
	switch reg {
	case "q0":
		return "a4"
	case "q1":
		return "a5"
	}
	return reg
}

func sameReg(a, b string) bool { return canonReg(a) == canonReg(b) }

// rv32VolatileReg reports a register that is dead at block boundaries and
// clobbered by calls: the scratch temporaries and the caller-saved a-regs.
// The fusion rules may only use it for liveness, because rv32ReadBeforeWrite
// treats a call as a kill and a label as a block end.
func rv32VolatileReg(reg string) bool {
	switch reg {
	case "q0", "q1":
		return true
	}
	if len(reg) == 2 {
		if reg[0] == 't' && reg[1] >= '0' && reg[1] <= '6' {
			return true
		}
		if reg[0] == 'a' && reg[1] >= '0' && reg[1] <= '7' {
			return true
		}
	}
	return false
}

var rv32QReg = regexp.MustCompile(`\bq[01]\b`)

// rv32RenameScratch maps the pseudo-temporaries to the compressed-capable
// argument registers.  The rename happens after the peephole so its temp
// classification stays unambiguous: a4/a5 are also call arguments, and the
// peephole must be able to tell the two roles apart.
func rv32RenameScratch(src string) string {
	lines := strings.Split(src, "\n")
	inAsm := false
	for i, line := range lines {
		if strings.Contains(line, inlineAsmBegin) {
			inAsm = true
			continue
		}
		if strings.Contains(line, inlineAsmEnd) {
			inAsm = false
			continue
		}
		if inAsm {
			continue
		}
		lines[i] = rv32QReg.ReplaceAllStringFunc(line, func(r string) string {
			if r == "q0" {
				return "a4"
			}
			return "a5"
		})
	}
	return strings.Join(lines, "\n")
}

func rv32Move(line string) (dst, src string, ok bool) {
	body, _, ok := rv32Body(line)
	if !ok || !strings.HasPrefix(body, "mv ") {
		return "", "", false
	}
	parts := strings.SplitN(body, ",", 2)
	if len(parts) != 2 {
		return "", "", false
	}
	dst = strings.TrimSpace(strings.TrimPrefix(parts[0], "mv"))
	src = strings.TrimSpace(parts[1])
	if !rv32Reg.MatchString(dst) || !rv32Reg.MatchString(src) {
		return "", "", false
	}
	return dst, src, true
}

// rv32Retarget rewrites the destination of line from old to dst.
func rv32Retarget(line, old, dst string) (string, bool) {
	body, comment, ok := rv32Body(line)
	if !ok {
		return "", false
	}
	if !sameReg(rv32Writes(line), old) {
		return "", false
	}
	switch dst {
	case "sp", "ra", "zero":
		return "", false
	}
	op := strings.Fields(body)[0]
	switch op {
	case "call", "jal", "jalr", "ret", "tail":
		return "", false
	}
	parts := strings.SplitN(body, ",", 2)
	head := strings.Fields(parts[0])
	if len(head) != 2 || !sameReg(head[1], old) {
		return "", false
	}
	head[1] = dst
	nb := head[0] + " " + head[1]
	if len(parts) == 2 {
		nb += "," + parts[1]
	}
	if comment != "" {
		nb += " " + comment
	}
	return "\t" + nb, true
}

// rv32ReadBeforeWrite reports whether reg is read before being redefined or
// before control leaves the block.  Calls do not read t0-t6, and a successor
// block reloads SSA values from their slots.
func rv32ReadBeforeWrite(lines []string, reg string) bool {
	// a0/a1 carry a function's return value across the epilogue label (ret
	// emits `j .Lret_fn` after loading a0), so they are live at a block
	// boundary or return branch even though the scratch registers are not.
	returnValReg := reg == "a0" || reg == "a1"
	for _, line := range lines {
		if !strings.HasPrefix(line, "\t") {
			return returnValReg
		}
		body, _, ok := rv32Body(line)
		if !ok {
			continue
		}
		fields := strings.Fields(body)
		if len(fields) == 0 {
			continue
		}
		if fields[0] == "call" || fields[0] == "tail" || fields[0] == "jal" || fields[0] == "jalr" {
			// A call reads the argument registers a0-a7 implicitly; the scratch
			// and temporary registers are not read, only clobbered.  q0/q1 are
			// assembler aliases for a4/a5, so test the canonical register.
			cr := canonReg(reg)
			return len(cr) == 2 && cr[0] == 'a' && cr[1] >= '0' && cr[1] <= '7'
		}
		// An instruction can read its own destination (mul t0, t0, t1),
		// so check sources before treating a write as a kill.
		if rv32ReadsReg(body, reg) {
			return true
		}
		if sameReg(rv32Writes(line), reg) {
			return false
		}
		switch fields[0] {
		case "j", "jr", "ret", "tail", "jal", "jalr":
			return returnValReg
		}
	}
	return false
}

// rv32ReadsReg reports whether any source operand of body mentions reg.
func rv32ReadsReg(body, reg string) bool {
	op, ops := rv32Operands(body)
	start := 0
	if !rv32NoDest[op] && len(ops) > 0 {
		start = 1
	}
	for i := start; i < len(ops); i++ {
		if rv32HasReg(ops[i], reg) {
			return true
		}
	}
	return false
}

func rv32Operands(body string) (op string, ops []string) {
	parts := strings.Split(body, ",")
	head := strings.Fields(parts[0])
	if len(head) == 0 {
		return "", nil
	}
	op = head[0]
	if len(head) > 1 {
		ops = append(ops, head[1])
	}
	for _, p := range parts[1:] {
		ops = append(ops, strings.TrimSpace(p))
	}
	return op, ops
}

func rv32HasReg(body, reg string) bool {
	for _, tok := range strings.FieldsFunc(body, func(r rune) bool {
		return !(r >= 'a' && r <= 'z') && !(r >= '0' && r <= '9') && r != '_'
	}) {
		if sameReg(tok, reg) {
			return true
		}
	}
	return false
}
