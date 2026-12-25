package native32

import (
	"strings"
	"testing"
)

// The emitter materialises &slot in a scratch register and then accesses it,
// which is the shape core_bench_state's byte loop is built out of.
func TestArmSpAddrFoldFoldsDeadTemp(t *testing.T) {
	src := "\tf:\n" +
		"\tadd r0, sp, #4\n" +
		"\tldr r2, [r0]\n" +
		"\tldrb r0, [r2]\n" +
		"\tcmp r0, #44\n" +
		"\tbne g\n" +
		"g:\n"
	got := armSpAddrFold(src)
	want := "\tf:\n" +
		"\tldr r2, [sp, #4]\n" +
		"\tldrb r0, [r2]\n" +
		"\tcmp r0, #44\n" +
		"\tbne g\n" +
		"g:\n"
	if got != want {
		t.Fatalf("fold:\ngot  %q\nwant %q", got, want)
	}
}

// A store through the temp folds the same way, and the store's value register
// is untouched.
func TestArmSpAddrFoldStore(t *testing.T) {
	src := "\tadd r1, sp, #4\n\tstr r7, [r1]\n\tmov r0, r7\n"
	got := armSpAddrFold(src)
	want := "\tstr r7, [sp, #4]\n\tmov r0, r7\n"
	if got != want {
		t.Fatalf("store fold:\ngot  %q\nwant %q", got, want)
	}
}

// The address register must not be dropped when it is still needed.
func TestArmSpAddrFoldKeepsLiveTemp(t *testing.T) {
	src := "\tadd r0, sp, #4\n\tldr r2, [r0]\n\tmov r1, r0\n\tbl core_state_transition\n"
	got := armSpAddrFold(src)
	if got != src {
		t.Fatalf("live temp folded:\ngot  %q\nwant %q", got, src)
	}
}

// In size modes a nonzero inner offset folds for loads as well: the emitter
// forms `add r0, sp, #304; ldr r2, [r0, #16]` for a stack array, and the
// combined sp offset still fits the narrow form.  Stores with a nonzero inner
// offset are deliberately left alone: once rewritten to `str rX, [sp, #N]`
// the later slot DSE passes see a plain stack-slot store with no constant
// reader and delete it, losing writes to an array that is read through a
// computed index.
func TestArmSpAddrFoldSizeInnerOffset(t *testing.T) {
	src := "\tadd r0, sp, #304\n\tldr r2, [r0, #16]\n\tadd r0, sp, #304\n\tstr r2, [r0, #4]\n\tadd r0, sp, #304\n\tldr r1, [r0]\n"
	got := armSpAddrFoldModeSize(src, true, 2)
	want := "\tldr r2, [sp, #320]\n\tadd r0, sp, #304\n\tstr r2, [r0, #4]\n\tldr r1, [sp, #304]\n"
	if got != want {
		t.Fatalf("size inner-offset fold:\ngot  %q\nwant %q", got, want)
	}
	wantDefault := "\tadd r0, sp, #304\n\tldr r2, [r0, #16]\n\tadd r0, sp, #304\n\tstr r2, [r0, #4]\n\tldr r1, [sp, #304]\n"
	if defaultFold := armSpAddrFoldMode(src, true); defaultFold != wantDefault {
		t.Fatalf("default pipeline folded inner offsets:\n got %q\nwant %q", defaultFold, wantDefault)
	}
}

// A byte access cannot take an offset beyond 31 in the narrow form.
func TestArmSpAddrFoldSkipsWideByteOffset(t *testing.T) {
	src := "\tadd r0, sp, #64\n\tldrb r2, [r0]\n\tcmp r2, #0\n"
	got := armSpAddrFold(src)
	if got != src {
		t.Fatalf("wide byte offset folded:\ngot  %q\nwant %q", got, src)
	}
}

// Word offsets must stay 4-byte aligned for the narrow sp-relative form.
func TestArmSpAddrFoldSkipsUnalignedWord(t *testing.T) {
	src := "\tadd r0, sp, #6\n\tldr r2, [r0]\n\tcmp r2, #0\n"
	got := armSpAddrFold(src)
	if got != src {
		t.Fatalf("unaligned word fold:\ngot  %q\nwant %q", got, src)
	}
}

// A flag-setting add is left alone: removing it would change a later branch.
func TestArmSpAddrFoldSkipsAdds(t *testing.T) {
	src := "\tadds r0, sp, #4\n\tldr r2, [r0]\n\tbeq g\n"
	got := armSpAddrFold(src)
	if got != src {
		t.Fatalf("adds folded:\ngot  %q\nwant %q", got, src)
	}
}

// A callee-saved register may carry a variable across a label, so a fold on it
// is never taken even when the block itself looks dead.
func TestArmSpAddrFoldSkipsCalleeSaved(t *testing.T) {
	src := "\tadd r6, sp, #4\n\tldr r2, [r6]\n\tcmp r2, #0\n"
	got := armSpAddrFold(src)
	if got != src {
		t.Fatalf("callee-saved temp folded:\ngot  %q\nwant %q", got, src)
	}
}

// The fold must stop at a label: the temp's value may be needed by a later
// block.
func TestArmSpAddrFoldStopsAtLabel(t *testing.T) {
	src := "\tadd r0, sp, #4\n\tldr r2, [r0]\n" +
		"h:\n\tldr r3, [r0]\n"
	got := armSpAddrFold(src)
	if got == src {
		t.Fatalf("expected the first pair to fold")
	}
	if got != "\tldr r2, [sp, #4]\n"+"h:\n\tldr r3, [r0]\n" {
		t.Fatalf("unexpected result %q", got)
	}
}

func TestArmFoldAddrRegionsMultipleStores(t *testing.T) {
	src := "\tadd r1, sp, #76\n\tstr r0, [r1, #4]\n\tstr r0, [r1, #8]\n\tmovs r0, #0\n\tbx lr\n"
	want := "\tstr r0, [sp, #80]\n\tstr r0, [sp, #84]\n\tmovs r0, #0\n\tbx lr\n"
	if got := armFoldAddrRegions(src); got != want {
		t.Fatalf("multi-store fold:\n got %q\nwant %q", got, want)
	}
}

func TestArmFoldAddrRegionsLoadOverwritesReg(t *testing.T) {
	src := "\tadd r1, sp, #76\n\tldr r1, [r1, #4]\n\tmovs r0, #0\n"
	want := "\tldr r1, [sp, #80]\n\tmovs r0, #0\n"
	if got := armFoldAddrRegions(src); got != want {
		t.Fatalf("load overwrite fold:\n got %q\nwant %q", got, want)
	}
}

func TestArmFoldAddrRegionsKeepsLivePointer(t *testing.T) {
	src := "\tadd r1, sp, #76\n\tstr r0, [r1, #4]\n\tmov r2, r1\n\tbl g\n"
	if got := armFoldAddrRegions(src); got != src {
		t.Fatalf("live pointer folded:\n got %q\nwant %q", got, src)
	}
}

func TestArmFoldAddrRegionsStopsAtSPChange(t *testing.T) {
	src := "\tadd r1, sp, #76\n\tstr r0, [r1, #4]\n\tadd sp, #8\n\tstr r0, [sp, #4]\n"
	got := armFoldAddrRegions(src)
	if !strings.Contains(got, "\tstr r0, [sp, #80]\n") || strings.Contains(got, "\tadd r1, sp, #76\n") {
		t.Fatalf("pre-sp-change access not folded:\n%s", got)
	}
}
