package native32

import (
	"strings"
	"testing"
)

// A store tagged goc32pool is dead at the end of its block, so it may go as
// soon as nothing later in the same block reloads the slot.  The generic
// "is this offset ever read" test cannot decide that: every block reuses the
// same pool offsets.
func TestPoolStoreDroppedWhenBlockDoesNotReload(t *testing.T) {
	out := rv32DropPoolStores([]string{
		"\tsw a4, 0(sp) # goc32pool",
		"\tbeqz a4, .Lexit",
		".Lexit:",
		"\tret",
	})
	if strings.Contains(out[0], "goc32pool") {
		t.Fatalf("dead pool store kept:\n%s", strings.Join(out, "\n"))
	}
}

func TestPoolStoreKeptWhenBlockReloads(t *testing.T) {
	out := rv32DropPoolStores([]string{
		"\tsw a5, 4(sp) # goc32pool",
		"\tlw a4, 4(sp)",
		"\tret",
	})
	if !strings.Contains(strings.Join(out, "\n"), "sw a5, 4(sp)") {
		t.Fatalf("live pool store removed:\n%s", strings.Join(out, "\n"))
	}
}

// The pool is per block: a load after a label belongs to another block whose
// slot reuse says nothing about this store.
func TestPoolStoreSurvivesCallInSameBlock(t *testing.T) {
	out := rv32DropPoolStores([]string{
		"\tsw a0, 8(sp) # goc32pool",
		"\tcall g",
		"\tlw a0, 8(sp)",
		"\tret",
	})
	if !strings.Contains(strings.Join(out, "\n"), "sw a0, 8(sp)") {
		t.Fatalf("store feeding a reload after a call removed:\n%s", strings.Join(out, "\n"))
	}
}

// A lowered 64-bit shift branches around synthetic labels and joins at
// .Ltmp3, where the reload of the saved call result sits.  The store before the
// branches feeds that reload and must not be dropped at the join.
func TestPoolStoreKeptAcrossShiftJoin(t *testing.T) {
	out := rv32DropPoolStores([]string{
		"\tsw a0, 8(sp) # goc32pool",
		"\tbeqz a5, .Ltmp1",
		"\tbge a5, t5, .Ltmp2",
		"\tj .Ltmp3",
		".Ltmp2:",
		"\tj .Ltmp3",
		".Ltmp1:",
		"\tmv t3, a4",
		".Ltmp3:",
		"\tlw a0, 8(sp)",
		"\tret",
	})
	if !strings.Contains(strings.Join(out, "\n"), "sw a0, 8(sp)") {
		t.Fatalf("store feeding reload after shift join removed:\n%s", strings.Join(out, "\n"))
	}
}

func TestFoldSelfUpdateKeepsSourceInPlace(t *testing.T) {
	out := rv32FoldSelfUpdate([]string{
		"\tmv s3, s4",
		"\tandi s3, s3, 255",
	})
	if len(out) != 1 || !strings.Contains(out[0], "andi s3, s4, 255") {
		t.Fatalf("copy not folded into the in-place update: %v", out)
	}
}

// Without the redefinition the copy still defines the register for later
// readers, so it must stay.
func TestFoldSelfUpdateKeepsCopyToAnotherDestination(t *testing.T) {
	out := rv32FoldSelfUpdate([]string{
		"\tmv s3, s4",
		"\tandi a4, s3, 255",
		"\tadd a0, s3, a4",
	})
	if len(out) != 3 {
		t.Fatalf("copy with live destination folded away: %v", out)
	}
}
