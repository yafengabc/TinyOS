package native32

import (
	"strings"
	"testing"
)

// A mask that only sets a high bit does not preserve every value of that bit
// width: 0x80 is not an identity mask for an 8-bit value.
func TestSatisfiedAndiKeepsNonContiguousMask(t *testing.T) {
	in := []string{
		"f:",
		"\tandi a4, s4, 127",
		"\tandi a4, a4, 128",
		"\tret",
	}
	out := rv32FoldSatisfiedAndis(in)
	if len(out) != 4 || out[2] != "\tandi a4, a4, 128" {
		t.Fatalf("dropped a non-contiguous mask: %v", out)
	}
}

// slli/srai is a sign extension, not a zero extension: its result is not a
// 16-bit unsigned value, so a 0xffff mask cannot be removed from it.
func TestSatisfiedAndMaskKeepsSignExtendedValue(t *testing.T) {
	in := []string{
		"f:",
		"\tli a5, 65535",
		"\tslli s0, a0, 16",
		"\tsrai s0, s0, 16",
		"\tand a0, s0, a5",
		"\tret",
	}
	out := rv32FoldSatisfiedAndis(in)
	found := false
	for _, line := range out {
		if strings.Contains(line, "and a0, s0, a5") {
			found = true
		}
	}
	if !found {
		t.Fatalf("dropped the mask on a sign-extended value: %v", out)
	}
}

// A conditional branch can skip the fall-through redefinition, so a constant
// live on the taken arm must not be dropped.
func TestDropDeadLiKeepsBranchPathValue(t *testing.T) {
	in := []string{
		"f:",
		"\tli a5, 7",
		"\tbeqz a0, .L9",
		"\tli a5, 9",
		"\tret",
		".L9:",
		"\tadd a0, a5, a0",
		"\tret",
	}
	out := rv32DropDeadLi(in)
	joined := strings.Join(out, "\n")
	if !strings.Contains(joined, "li a5, 7") {
		t.Fatalf("dropped a constant used on the branch path: %v", out)
	}
}

// A call clobbers volatile registers but preserves callee-saved ones.
func TestDropDeadLoadImmsKeepsCalleeSavedAcrossCall(t *testing.T) {
	in := []string{
		"f:",
		"\tli s0, 5",
		"\tcall foo",
		"\tadd a0, s0, a0",
		"\tret",
	}
	out := rv32DropDeadLoadImms(in)
	if len(out) != len(in) {
		t.Fatalf("dropped a callee-saved constant live across the call: %v", out)
	}
}

// A reload reached around a loop back edge after the source was modified does
// not see the value that was stored.
func TestForwardLiveSpillRejectsLoopModifiedSource(t *testing.T) {
	in := []string{
		"\tsw s6, 24(sp)",
		".L8:",
		"\tlw a5, 24(sp)",
		"\taddi s6, s6, 1",
		"\tblt s7, a5, .L8",
		"\tret",
	}
	out := rv32ForwardLiveSpills(in)
	if len(out) != len(in) || !strings.Contains(strings.Join(out, "\n"), "lw a5, 24(sp)") {
		t.Fatalf("forwarded a reload whose source changes in the loop: %v", out)
	}
}

// Removing a single-use copy still needs the destination dead after that use;
// a label before the next read does not make it dead.
func TestFoldSingleUseCopiesKeepsDestLiveAcrossLabel(t *testing.T) {
	in := []string{
		"f:",
		"\tmv s3, s6",
		"\tmv s8, s3",
		".L1:",
		"\tadd a0, s3, a0",
		"\tret",
	}
	out := rv32FoldSingleUseCopies(in)
	if strings.Join(out, "\n") != strings.Join(in, "\n") {
		t.Fatalf("dropped a copy whose destination is read after a label: %v", out)
	}
}

// Retargeting a producer across a move drops the producer's old destination; a
// value still live after a label must keep the move.
func TestFoldCopiesKeepsLongLivedVolatileSource(t *testing.T) {
	in := []string{
		"f:",
		"\tandi t1, a1, 255",
		"\tmv t3, t1",
		".L1:",
		"\tadd a0, t1, zero",
		"\tret",
	}
	out := rv32FoldCopies(in)
	if strings.Join(out, "\n") != strings.Join(in, "\n") {
		t.Fatalf("retargeted a source that stays live across the label: %v", out)
	}
}

// Collapsing a bit test changes the register's value; a later read on the
// branch target still needs the original 0/1 result.
func TestFixU16KeepsBitTestUsedOnBranchTarget(t *testing.T) {
	in := []string{
		"f:",
		"\tsrai t0, a0, 3",
		"\tandi t0, t0, 1",
		"\tbeqz t0, .L1",
		"\tli t0, 5",
		"\tret",
		".L1:",
		"\tadd a0, a0, t0",
		"\tret",
	}
	out := rv32FixU16Shapes(in)
	if strings.Join(out, "\n") != strings.Join(in, "\n") {
		t.Fatalf("rewrote a bit test whose result is used on the branch target: %v", out)
	}
}

// Dropping the mask is only valid when the store uses the same register that
// was masked in place.
func TestFixU16KeepsMaskWhenStoreUsesAnotherRegister(t *testing.T) {
	in := []string{
		"f:",
		"\tli a5, 65535",
		"\tand a4, a3, a5",
		"\tsh a4, 0(a0)",
		"\tret",
	}
	out := rv32FixU16Shapes(in)
	if strings.Join(out, "\n") != strings.Join(in, "\n") {
		t.Fatalf("dropped a mask that fed a different destination: %v", out)
	}
}

// A directive or label before any store ends the shape; the mask must stay.
func TestFixU16KeepsMaskWithoutHalfStore(t *testing.T) {
	in := []string{
		"f:",
		"\tli a5, 65535",
		"\tand a4, a4, a5",
		".L1:",
		"\tsh a4, 0(a0)",
		"\tret",
	}
	out := rv32FixU16Shapes(in)
	if strings.Join(out, "\n") != strings.Join(in, "\n") {
		t.Fatalf("dropped a mask with no adjacent halfword store: %v", out)
	}
}

// A mask collapse may forward the source into one store only if the masked
// destination is dead after that store.
func TestFoldSubsumedMasksKeepsLiveDestination(t *testing.T) {
	in := []string{
		"f:",
		"\tandi a3, a0, 8191",
		"\tli a5, 65535",
		"\tand a4, a3, a5",
		"\tsw a4, 192(sp)",
		"\tsh a4, 20(sp)",
		"\tret",
	}
	out := rv32FoldSubsumedMasks(in)
	joined := strings.Join(out, "\n")
	if !strings.Contains(joined, "\tmv a4, a3") || !strings.Contains(joined, "\tsh a4, 20(sp)") {
		t.Fatalf("store rewrite left a live destination undefined:\n%s", joined)
	}
}

// A call clobbers a mask register loaded before it; the constant must not be
// assumed to survive into a later mask.
func TestFoldSubsumedMasksForgetsConstantsAcrossCall(t *testing.T) {
	in := []string{
		"f:",
		"\tandi s1, s0, 255",
		"\tli a5, 65535",
		"\tcall foo",
		"\tand a2, s1, a5",
		"\tret",
	}
	out := rv32FoldSubsumedMasks(in)
	joined := strings.Join(out, "\n")
	if !strings.Contains(joined, "\tand a2, s1, a5") {
		t.Fatalf("folded a mask whose constant was clobbered by the call:\n%s", joined)
	}
}

// The sext-load rewrite loads into the shift destination before the store; the
// store address may not depend on that destination.
func TestFixU16KeepsSextLoadWhoseStoreUsesDestination(t *testing.T) {
	in := []string{
		"f:",
		"\tlhu a4, 0(a0)",
		"\tsw a4, 0(a5)",
		"\tslli a5, a4, 16",
		"\tsrai a5, a5, 16",
		"\tret",
	}
	out := rv32FixU16Shapes(in)
	if strings.Join(out, "\n") != strings.Join(in, "\n") {
		t.Fatalf("rewrote a sext load whose store address uses the destination: %v", out)
	}
}

// A base-register write that still reads the pointer (e.g. addi base,p,4)
// uses the pointer before the clobber; the pointer addi cannot be dropped.
func TestFoldAllocaAddrsKeepsPointerReadByBaseClobber(t *testing.T) {
	in := []string{
		"f:",
		"\taddi a6, a2, 8",
		"\tsw a4, 0(a6)",
		"\taddi a2, a6, 4",
		"\tsw a4, 0(a2)",
		"\tret",
	}
	out := rv32FoldAllocaAddrs(in)
	if !strings.Contains(strings.Join(out, "\n"), "\taddi a6, a2, 8") {
		t.Fatalf("dropped a pointer read by the base clobber: %v", out)
	}
}

// Dropping the pointer addi is unsafe when the pointer is still live after a
// branch or label that ends the straight-line region.
func TestFoldAllocaAddrsKeepsPointerLiveAcrossBranch(t *testing.T) {
	in := []string{
		"f:",
		"\taddi a5, a0, 16",
		"\tlw a4, 0(a5)",
		"\tbeqz a4, .L1",
		"\tret",
		".L1:",
		"\tsw a5, 0(a0)",
		"\tret",
	}
	out := rv32FoldAllocaAddrs(in)
	if !strings.Contains(strings.Join(out, "\n"), "\taddi a5, a0, 16") {
		t.Fatalf("dropped a pointer still live across the branch: %v", out)
	}
}
