package native32

import (
	"strings"
	"testing"
)

func TestArmPoolDSE(t *testing.T) {
	src := strings.Join([]string{
		"\t.section .text.f,\"ax\",%progbits",
		"f:",
		// Block-end dead store: i+1 is consumed by the mov and never reloaded.
		".L1:",
		"\tadds r0, r5, #1",
		"\tstr r0, [sp, #16]",
		"\tmov r5, r0",
		"\tb .L1",
		// Store followed by a load is kept.
		".L2:",
		"\tstr r0, [sp, #20]",
		"\tadds r1, r1, #1",
		"\tldr r2, [sp, #20]",
		"\tb .L2",
		// Offset outside the pool (alloca/permanent area) is never touched.
		".L3:",
		"\tstr r0, [sp, #4]",
		"\tb .L3",
		// Annotated stores do not match the plain form and are never removed.
		".L4:",
		"\tstr r0, [sp, #24] @ goc32keep",
		"\tb .L4",
		// A byte store aliasing a pool offset pins the whole block.
		".L5:",
		"\tstr r0, [sp, #28]",
		"\tstrb r1, [sp, #28]",
		"\tb .L5",
		// Two writes with no read: both are dead (the second overwrites).
		".L6:",
		"\tstr r0, [sp, #32]",
		"\tmovs r0, #7",
		"\tstr r0, [sp, #32]",
		"\tb .L6",
		"\t.size f, .-f",
	}, "\n")

	got := armPoolDSE(src, 16, 36)

	mustRemove := []string{
		"\tstr r0, [sp, #16]",
		"\tstr r0, [sp, #32]",
	}
	mustKeep := []string{
		"\tstr r0, [sp, #20]",
		"\tldr r2, [sp, #20]",
		"\tstr r0, [sp, #4]",
		"\tstr r0, [sp, #24] @ goc32keep",
		"\tstr r0, [sp, #28]",
		"\tstrb r1, [sp, #28]",
	}
	for _, s := range mustRemove {
		if strings.Contains(got, s) {
			t.Errorf("expected dead store removed, still present:\n%s", s)
		}
	}
	for _, s := range mustKeep {
		if !strings.Contains(got, s) {
			t.Errorf("expected line kept, missing:\n%s\n--- output ---\n%s", s, got)
		}
	}
}

func TestArmPoolDSEEmptyRange(t *testing.T) {
	src := "f:\n\tstr r0, [sp, #16]\n"
	if got := armPoolDSE(src, 16, 16); got != src {
		t.Fatalf("empty pool range must be a no-op:\n%s", got)
	}
}

func TestArmPoolDSECrossBlockConservative(t *testing.T) {
	// A store at a conditional-block end followed by a label is removed only
	// because the caller proved the offset is a non-crossing pool slot; the
	// pass itself restarts liveness at labels and does not carry reads across.
	src := strings.Join([]string{
		"f:",
		".L1:",
		"\tstr r0, [sp, #16]",
		"\tbne .L2",
		"\tb .L3",
		".L2:",
		"\tnop",
		".L3:",
		"\tbx lr",
	}, "\n")
	got := armPoolDSE(src, 16, 20)
	if strings.Contains(got, "[sp, #16]") {
		t.Fatalf("block-end pool store with no in-block load should be removed:\n%s", got)
	}
}

func TestArmPoolDSEKeepsStoreReadAfterSyntheticLabel(t *testing.T) {
	// An inline icmp materialises a branch and labels inside one IR block.
	// A result stored before the labels can be read after them, so it must not
	// be treated as dead at the straight-line run boundary.
	src := strings.Join([]string{
		"f:",
		".Lcmp:",
		"\tcmp r5, r6",
		"\tbge .Lset1",
		"\tmovs r0, #0",
		"\tb .Ldone",
		".Lset1:",
		"\tmovs r0, #1",
		".Ldone:",
		"\tstr r0, [sp, #64]",
		"\tcmp r5, r6",
		"\tbge .Lset2",
		"\tmovs r2, #0",
		"\tb .Ldone2",
		".Lset2:",
		"\tmovs r2, #1",
		".Ldone2:",
		"\tlsls r0, r2, #1",
		"\tldr r1, [sp, #64]",
		"\tadds r0, r0, r1",
		"\tbx lr",
	}, "\n")
	got := armPoolDSE(src, 64, 68)
	if !strings.Contains(got, "\tstr r0, [sp, #64]") {
		t.Fatalf("store read after synthetic labels was dropped:\n%s", got)
	}
}

func TestArmPoolDSEKeepsCrossCallSpills(t *testing.T) {
	// fib(n-1)'s result is spilled across the second recursive call and loaded
	// after it. A call returns and the stack survives it, so a run containing
	// bl must not be rewritten even though the store's load sits past another
	// call.
	src := strings.Join([]string{
		"fib:",
		".Lfib_L2:",
		"\tsubs r0, r5, #1",
		"\tbl fib",
		"\tstr r0, [sp, #12]",
		"\tsubs r0, r5, #2",
		"\tbl fib",
		"\tstr r0, [sp, #16]",
		"\tldr r0, [sp, #12]",
		"\tldr r1, [sp, #16]",
		"\tadds r0, r0, r1",
		".Lret_fib:",
		"\tbx lr",
	}, "\n")

	got := armPoolDSE(src, 12, 20)
	for _, want := range []string{
		"\tstr r0, [sp, #12]",
		"\tstr r0, [sp, #16]",
		"\tldr r0, [sp, #12]",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("cross-call spill must be kept, missing %q:\n%s", want, got)
		}
	}
}

func TestArmPoolDSELoopStoreKilledByReusedSlot(t *testing.T) {
	// The loop block stores its increment temporary into slot 16, then falls
	// through to a block that overwrites slot 16 before its own load. The
	// loop store must be removed even though the offset is loaded later.
	src := strings.Join([]string{
		"f:",
		".L1:",
		"\tadds r0, r5, #1",
		"\tstr r0, [sp, #16]",
		"\tmov r5, r0",
		"\tcmp r5, r6",
		"\tblt .L1",
		"\tstr r0, [sp, #16]",
		"\tldr r1, [sp, #16]",
		"\tbx lr",
	}, "\n")
	got := armPoolDSE(src, 16, 20)
	if strings.Count(got, "\tstr r0, [sp, #16]") != 1 {
		t.Fatalf("want only the later store kept:\n%s", got)
	}
	if !strings.Contains(got, "\tldr r1, [sp, #16]") {
		t.Fatalf("load of later store was dropped:\n%s", got)
	}
}
