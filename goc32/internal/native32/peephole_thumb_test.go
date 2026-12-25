package native32

import (
	"reflect"
	"strings"
	"testing"
)

func TestArmSlotForward(t *testing.T) {
	in := []string{
		"f:",
		"\tstr r1, [sp, #8]",
		"\tldr r0, [sp, #8]",
		"\tstr r0, [sp, #16]",
		// A load of an unknown slot into r0 kills the cached value of slot 16.
		"\tldr r0, [sp, #24]",
		"\tldr r2, [sp, #16]",
		"\tstr r3, [sp, #8]",
		// Same register as the store: the load disappears.
		"\tldr r3, [sp, #8]",
		"\tldrb r1, [sp, #8]",
		"\tret",
	}
	want := []string{
		"f:",
		"\tstr r1, [sp, #8]",
		"\tmov r0, r1",
		"\tstr r0, [sp, #16]",
		"\tldr r0, [sp, #24]",
		"\tldr r2, [sp, #16]",
		"\tstr r3, [sp, #8]",
		"\tldrb r1, [sp, #8]",
		"\tret",
	}
	if got := strings.Split(armSlotForward(strings.Join(in, "\n")), "\n"); !reflect.DeepEqual(got, want) {
		t.Fatalf("armSlotForward:\n got %q\nwant %q", got, want)
	}
}

func TestArmSlotForwardUnreferencedLabel(t *testing.T) {
	in := []string{
		"f:",
		".Lf_entry:",
		"\tstr r1, [sp, #8]",
		"\tldr r0, [sp, #8]",
		"\tldrb r2, [sp, #8]",
		"\tret",
	}
	want := []string{
		"f:",
		".Lf_entry:",
		"\tstr r1, [sp, #8]",
		"\tmov r0, r1",
		"\tldrb r2, [sp, #8]",
		"\tret",
	}
	if got := strings.Split(armSlotForwardMode(strings.Join(in, "\n"), true), "\n"); !reflect.DeepEqual(got, want) {
		t.Fatalf("unreferenced label must not clear forwarding:\n got %q\nwant %q", got, want)
	}
}

func TestArmSlotForwardReferencedLabelClears(t *testing.T) {
	in := []string{
		"f:",
		"\tstr r1, [sp, #8]",
		"\tb .L1",
		".L1:",
		"\tldr r0, [sp, #8]",
		"\tret",
	}
	want := []string{
		"f:",
		"\tstr r1, [sp, #8]",
		"\tb .L1",
		".L1:",
		"\tldr r0, [sp, #8]",
		"\tret",
	}
	if got := strings.Split(armSlotForwardMode(strings.Join(in, "\n"), true), "\n"); !reflect.DeepEqual(got, want) {
		t.Fatalf("referenced label must clear forwarding:\n got %q\nwant %q", got, want)
	}
}

func TestArmDeadStoreDelete(t *testing.T) {
	in := []string{
		"\t.section .text.f,\"ax\",%progbits",
		"f:",
		"\tstr r0, [sp, #4]",
		"\tstr r1, [sp, #8]",
		"\tstr r2, [sp, #12] @ goc32keep",
		"\tldr r3, [sp, #8]",
		"\tret",
		"\t.size f, .-f",
	}
	want := []string{
		"\t.section .text.f,\"ax\",%progbits",
		"f:",
		// slot 4 is written and never read; slot 8's only read is forwarded
		// to r1, so its store is dead too.
		"\tstr r2, [sp, #12] @ goc32keep",
		"\tmov r3, r1",
		"\tret",
		"\t.size f, .-f",
	}
	if got := strings.Split(armSlotForward(strings.Join(in, "\n")), "\n"); !reflect.DeepEqual(got, want) {
		t.Fatalf("armSlotForward dead stores:\n got %q\nwant %q", got, want)
	}
}

func TestArmFoldMovesKeepsCallArgumentLive(t *testing.T) {
	in := []string{
		"f:",
		"\tmov r0, r11",
		"\tstr r0, [sp, #8]",
		"\tbl puts",
		"\tbx lr",
	}
	out := armFoldMoves(strings.Join(in, "\n"), true)
	if !strings.Contains(out, "\tmov r0, r11\n") {
		t.Fatalf("call argument setup folded into dead store:\n%s", out)
	}
	if strings.Contains(out, "str r11,") {
		t.Fatalf("store absorbed the live r0 argument:\n%s", out)
	}
}

func TestArmFoldMoves(t *testing.T) {
	in := []string{
		"f:",
		"\tmov r0, r4",
		"\tcmp r0, #0",
		"\tbne L",
		"\tmov r1, r5",
		"\tstr r1, [sp, #8]",
		"\tmov r2, r2",
		"\tret",
	}
	want := []string{
		"f:",
		"\tcmp r4, #0",
		"\tbne L",
		"\tstr r5, [sp, #8]",
		"\tret",
	}
	if got := strings.Split(armFoldMoves(strings.Join(in, "\n"), true), "\n"); !reflect.DeepEqual(got, want) {
		t.Fatalf("armFoldMoves:\n got %q\nwant %q", got, want)
	}
	// A copy whose destination is still read after the store must stay.
	keep := []string{"\tmov r1, r5", "\tstr r1, [sp, #8]", "\tmov r0, r1", "\tret"}
	if got := strings.Split(armFoldMoves(strings.Join(keep, "\n"), true), "\n"); len(got) != 4 {
		t.Fatalf("live copy folded: %q", got)
	}
}

func TestArmSlotForwardR4(t *testing.T) {
	in := []string{
		"\t.section .text.f,\"ax\",%progbits",
		"f:",
		"\tadd r4, sp, #252",
		"\tstr r0, [r4]",
		"\tadd r4, sp, #252",
		"\tldr r1, [r4]",
		"\tstr r0, [r4]",
		"\tadd r4, sp, #252",
		"\tldr r2, [r4]",
		"\tadds r4, #4",
		"\tstr r3, [r4]",
		"\tret",
		"\t.size f, .-f",
	}
	want := []string{
		"\t.section .text.f,\"ax\",%progbits",
		"f:",
		"\tmov r1, r0",
		"\tmov r2, r0",
		"\tadds r4, #4",
		"\tstr r3, [r4]",
		"\tret",
		"\t.size f, .-f",
	}
	if got := strings.Split(armSlotForward(strings.Join(in, "\n")), "\n"); !reflect.DeepEqual(got, want) {
		t.Fatalf("armSlotForward r4:\n got %q\nwant %q", got, want)
	}
}

func TestArmFoldMovesKeepsValueLiveAcrossSyntheticBranch(t *testing.T) {
	// condBranch lowers to "b<inv> skip; b target; skip:", after which the
	// fall-through code continues reading the volatile register.  The copy
	// into r0 must not be deleted merely because the immediate next use is a
	// comparison followed by that synthetic branch.
	in := []string{
		"f:",
		"\tmov r0, r1",
		"\tmovs r1, #0",
		"\tcmp r0, r1",
		"\tbne .Lskip",
		"\tb .Ltarget",
		".Lskip:",
		"\tcmp r0, #1",
		"\tret",
	}
	got := armFoldMoves(strings.Join(in, "\n"), true)
	if !strings.Contains(got, "\tmov r0, r1") {
		t.Fatalf("live r0 copy across synthetic branch was deleted:\n%s", got)
	}
	if strings.Contains(got, "\tcmp r1, #0") {
		t.Fatalf("comparison was retargeted to r1 while r0 is still live:\n%s", got)
	}
}

func TestArmFoldImmediates(t *testing.T) {
	in := []string{
		"f:",
		"\tmovs r1, #7",
		"\tadds r0, r5, r1",
		"\tmovs r1, #0",
		"\tcmp r7, r1",
		"\tmovs r1, #9",
		"\tcmp r7, r1",
		"\tmovs r1, #300",
		"\tcmp r8, r1",
		"\tret",
	}
	want := []string{
		"f:",
		"\tadds r0, r5, #7",
		"\tcmp r7, #0",
		"\tcmp r7, #9",
		"\tmovs r1, #300",
		"\tcmp r8, r1",
		"\tret",
	}
	if got := strings.Split(armFoldMoves(strings.Join(in, "\n"), true), "\n"); !reflect.DeepEqual(got, want) {
		t.Fatalf("armFoldMoves immediates:\n got %q\nwant %q", got, want)
	}
}

func TestArmFoldMovesConsumers(t *testing.T) {
	in := []string{
		"f:",
		"\tmov r0, r4",
		"\tldr r1, [r0]",
		"\tmov r1, r5",
		"\tldrb r2, [r1, #3]",
		"\tmov r2, r6",
		"\tsxtb r3, r2",
		"\tmov r3, r7",
		"\tmov r0, r3",
		"\tret",
	}
	want := []string{
		"f:",
		"\tldr r1, [r4]",
		"\tldrb r2, [r5, #3]",
		"\tsxtb r3, r6",
		"\tmov r0, r7",
		"\tret",
	}
	if got := strings.Split(armFoldMoves(strings.Join(in, "\n"), true), "\n"); !reflect.DeepEqual(got, want) {
		t.Fatalf("armFoldMoves consumers:\n got %q\nwant %q", got, want)
	}
}

func TestArmReadsRegSeesMemoryOperands(t *testing.T) {
	cases := []struct {
		body string
		reg  string
		want bool
	}{
		{"strb r0, [r1]", "r1", true},
		{"str r0, [r1, #4]", "r1", true},
		{"ldrb r0, [r1, #3]", "r1", true},
		{"ldr r1, [r0]", "r1", false},
		{"ldr r1, [sp, #8]", "r1", false},
		{"movs r0, #0", "r0", false},
	}
	for _, c := range cases {
		if got := armReadsReg(c.body, c.reg); got != c.want {
			t.Errorf("armReadsReg(%q, %q) = %v, want %v", c.body, c.reg, got, c.want)
		}
	}
}

// A move folded into a store must stay if the source register is still the
// store address later.  This is the msh split() shape: the old string pointer
// is copied to r1, stored to a slot, and read back for `*s++ = 0`; rewriting
// `str r1, [sp,#68]` to `str r5, [sp,#68]` and deleting `mov r1, r5` leaves
// `strb r0, [r1]` pointing at a stale character.
// Pattern 2 swaps which of rA/rT holds the load and the old rA. That is only
// valid when the non-destination register is dead after the adds; otherwise
// e.g. slot forwarding or a later use still expects the old value in rT.
func TestArmFoldReloadKeepsLiveSwappedRegister(t *testing.T) {
	in := []string{
		"f:",
		"\tmov r1, r0",
		"\tldr r0, [sp, #16]",
		"\tadds r0, r0, r1",
		"\tmov r2, r1",
		"\tret",
	}
	src := strings.Join(in, "\n")
	if got := armFoldReload(src); got != src {
		t.Fatalf("armFoldReload rewrote while r1 is still live:\n%s", got)
	}
	dead := []string{
		"f:",
		"\tmov r1, r0",
		"\tldr r0, [sp, #16]",
		"\tadds r0, r0, r1",
		"\tstr r0, [sp, #8]",
		"\tret",
	}
	want := []string{
		"f:",
		"\tldr r1, [sp, #16]",
		"\tadds r0, r0, r1",
		"\tstr r0, [sp, #8]",
		"\tret",
	}
	if got := strings.Split(armFoldReload(strings.Join(dead, "\n")), "\n"); !reflect.DeepEqual(got, want) {
		t.Fatalf("armFoldReload dead swap:\n got %q\nwant %q", got, want)
	}
}

func TestArmFoldMovesKeepsAddressUsedLater(t *testing.T) {
	in := []string{
		"f:",
		"	mov r1, r5",
		"	str r1, [sp, #68]",
		"	ldr r0, [sp, #72]",
		"	movs r0, #0",
		"	strb r0, [r1]",
		"	ret",
	}
	want := []string{
		"f:",
		"	mov r1, r5",
		"	str r1, [sp, #68]",
		"	ldr r0, [sp, #72]",
		"	movs r0, #0",
		"	strb r0, [r1]",
		"	ret",
	}
	if got := strings.Split(armFoldMoves(strings.Join(in, "\n"), true), "\n"); !reflect.DeepEqual(got, want) {
		t.Fatalf("armFoldMoves address:\n got %q\nwant %q", got, want)
	}
}

func TestArmFoldAddrBasesMultiUse(t *testing.T) {
	cases := []struct{ name, in, want string }{
		{
			"add immediate across load/add/store",
			"f:\n\tadds r2, r7, #4\n\tldr r0, [r2]\n\tadds r0, r0, #1\n\tstr r0, [r2]\n\tret",
			"f:\n\tldr r0, [r7, #4]\n\tadds r0, r0, #1\n\tstr r0, [r7, #4]\n\tret",
		},
		{
			"mov base across uses",
			"f:\n\tmov r2, r7\n\tldr r0, [r2]\n\tadds r0, r0, #1\n\tstr r0, [r2]\n\tret",
			"f:\n\tldr r0, [r7]\n\tadds r0, r0, #1\n\tstr r0, [r7]\n\tret",
		},
		{
			"keep address value used as store data",
			"f:\n\tadds r2, r7, #4\n\tstr r2, [r2]\n\tret",
			"f:\n\tadds r2, r7, #4\n\tstr r2, [r2]\n\tret",
		},
		{
			"keep when base is overwritten",
			"f:\n\tadds r2, r7, #4\n\tldr r0, [r2]\n\tmov r7, r0\n\tstr r0, [r2]\n\tret",
			"f:\n\tadds r2, r7, #4\n\tldr r0, [r2]\n\tmov r7, r0\n\tstr r0, [r2]\n\tret",
		},
		{
			"keep adds when conditional branch may read flags",
			"f:\n\tadds r2, r7, #4\n\tldr r3, [r2]\n\tstr r3, [r2]\n\tbne target",
			"f:\n\tadds r2, r7, #4\n\tldr r3, [r2]\n\tstr r3, [r2]\n\tbne target",
		},
		{
			"keep when cbz reads address register",
			"f:\n\tadds r2, r7, #4\n\tldr r3, [r2]\n\tcbz r2, target",
			"f:\n\tadds r2, r7, #4\n\tldr r3, [r2]\n\tcbz r2, target",
		},
		{
			"flags rewritten before branch",
			"f:\n\tadds r2, r7, #4\n\tldr r3, [r2]\n\tadds r0, r0, #1\n\tstr r3, [r2]\n\tbne target",
			"f:\n\tldr r3, [r7, #4]\n\tadds r0, r0, #1\n\tstr r3, [r7, #4]\n\tbne target",
		},
	}
	for _, c := range cases {
		if got := armFoldAddrBases(c.in, true); got != c.want {
			t.Errorf("%s:\n got %q\nwant %q", c.name, got, c.want)
		}
	}
}

func TestArmFoldMovesPeepholes(t *testing.T) {
	cases := []struct{ name, in, want string }{
		{
			"pointer decrement triple",
			"f:\n\tmovs r0, r7\n\tsubs r0, #16\n\tmov r7, r0\n\tret",
			"f:\n\tsubs r7, r7, #16\n\tret",
		},
		{
			"pointer increment triple",
			"f:\n\tmovs r0, r8\n\tadds r0, #4\n\tmov r8, r0\n\tret",
			"f:\n\tadds r8, r8, #4\n\tret",
		},
		{
			"load and redundant uxtb",
			"f:\n\tldrb r0, [r8]\n\tuxtb r6, r0\n\tcmp r6, #44\n\tret",
			"f:\n\tldrb r6, [r8]\n\tcmp r6, #44\n\tret",
		},
		{
			"load and uxtb same register",
			"f:\n\tldrb r0, [r8]\n\tuxtb r0, r0\n\tret",
			"f:\n\tldrb r0, [r8]\n\tret",
		},
	}
	for _, c := range cases {
		if got := armFoldMoves(c.in, true); got != c.want {
			t.Errorf("%s:\n got %q\nwant %q", c.name, got, c.want)
		}
	}
}

func TestArmFoldMemcpyBlocks(t *testing.T) {
	loop := "f:\n\tldr r0, [r9]\n\tstr r0, [r8]\n\tldr r0, [r9, #4]\n\tstr r0, [r8, #4]\n" +
		"\tldr r0, [r9, #8]\n\tstr r0, [r8, #8]\n\tldr r0, [r9, #12]\n\tstr r0, [r8, #12]\n" +
		"\tadds r8, r8, #16\n\tadds r9, r9, #16\n\tsubs r5, r5, #16\n\tcmp r5, #16\n\tbhs f\n\tret"
	want := "f:\n\tldmia r9!, {r0, r1, r2, r3}\n\tstmia r8!, {r0, r1, r2, r3}\n" +
		"\tsubs r5, r5, #16\n\tcmp r5, #16\n\tbhs f\n\tret"
	if got := armFoldMemcpyBlocks(loop); got != want {
		t.Fatalf("folded block:\n got %q\nwant %q", got, want)
	}
	// No writeback when the pointer updates are absent.
	plain := "f:\n\tldr r0, [r9]\n\tstr r0, [r8]\n\tldr r0, [r9, #4]\n\tstr r0, [r8, #4]\n" +
		"\tldr r0, [r9, #8]\n\tstr r0, [r8, #8]\n\tldr r0, [r9, #12]\n\tstr r0, [r8, #12]\n\tret"
	wantPlain := "f:\n\tldmia r9, {r0, r1, r2, r3}\n\tstmia r8, {r0, r1, r2, r3}\n\tret"
	if got := armFoldMemcpyBlocks(plain); got != wantPlain {
		t.Fatalf("plain block:\n got %q\nwant %q", got, wantPlain)
	}
	// Refuse when one of the value registers is still live afterwards.
	live := "f:\n\tldr r0, [r9]\n\tstr r0, [r8]\n\tldr r0, [r9, #4]\n\tstr r0, [r8, #4]\n" +
		"\tldr r0, [r9, #8]\n\tstr r0, [r8, #8]\n\tldr r0, [r9, #12]\n\tstr r0, [r8, #12]\n\tadds r0, r1, #0\n\tret"
	if got := armFoldMemcpyBlocks(live); got != live {
		t.Fatalf("live value register was clobbered:\n%s", got)
	}
	// Descending block (memmove backward copy): loads are still grouped
	// without writeback; the subs instructions stay in place.
	desc := "f:\n\tsubs r7, r7, #16\n\tsubs r8, r8, #16\n" +
		"\tldr r0, [r8, #12]\n\tstr r0, [r7, #12]\n\tldr r0, [r8, #8]\n\tstr r0, [r7, #8]\n" +
		"\tldr r0, [r8, #4]\n\tstr r0, [r7, #4]\n\tldr r0, [r8]\n\tstr r0, [r7]\n\tret"
	wantDesc := "f:\n\tsubs r7, r7, #16\n\tsubs r8, r8, #16\n" +
		"\tldmia r8, {r0, r1, r2, r3}\n\tstmia r7, {r0, r1, r2, r3}\n\tret"
	if got := armFoldMemcpyBlocks(desc); got != wantDesc {
		t.Fatalf("descending block:\n got %q\nwant %q", got, wantDesc)
	}
}

func TestArmFoldMemsetBlocks(t *testing.T) {
	in := "f:\n\tmovw r8, #0\n" +
		".Lmemset_L11:\n\tcmp r5, #16\n\tblo .Lmemset_L14\n.Lmemset_L12:\n" +
		"\tstr r8, [r7]\n\tstr r8, [r7, #4]\n\tstr r8, [r7, #8]\n\tstr r8, [r7, #12]\n" +
		"\tadds r7, r7, #16\n\tsubs r5, r5, #16\n\tb .Lmemset_L11\n.Lmemset_L14:\n\tret"
	want := "f:\n\tmovw r8, #0\n" +
		".Lmemset_L11:\n\tcmp r5, #16\n\tblo .Lmemset_L14\n" +
		"\tmov r0, r8\n\tmov r1, r8\n\tmov r2, r8\n\tmov r3, r8\n" +
		".Lmemset_L12:\n\tstmia r7!, {r0, r1, r2, r3}\n" +
		"\tsubs r5, r5, #16\n\tcmp r5, #16\n\tbhs .Lmemset_L12\n.Lmemset_L14:\n\tret"
	if got := armFoldMemsetBlocks(in); got != want {
		t.Fatalf("memset block:\n got %q\nwant %q", got, want)
	}
}

func TestArmCondSetPseudoSurvivesPeepholeAndExpands(t *testing.T) {
	// armFoldToFixpoint used to fold `mov r1, r0` back into the `movs r0,#1`
	// of an IT block, turning it into a conditional write to r1 while leaving
	// r1 uninitialised when the condition was false.  The whole compare/set is
	// kept opaque until every peephole pass has finished.
	src := "f:\n\tgoc32itset r0 r1 r2 lt\n\tmov r1, r0\n\tret"
	got := armExpandCondSet(armPeepholeRet(src, true, false))
	want := "f:\n\tcmp r1, r2\n\tmovw r0, #0\n\tit lt\n\tmovs r0, #1\n\tmov r1, r0\n\tret"
	if got != want {
		t.Fatalf("conditional set was rewritten by peepholes:\n got %q\nwant %q", got, want)
	}
	hi := armExpandCondSet("\tgoc32itset r9 r1 r2 eq\n")
	wantHi := "\tcmp r1, r2\n\tmovw r9, #0\n\tit eq\n\tmovw r9, #1"
	if strings.TrimRight(hi, "\n") != wantHi {
		t.Fatalf("high-register conditional set:\n got %q\nwant %q", hi, wantHi)
	}
}

func TestArmFoldMovesRound3Peepholes(t *testing.T) {
	cases := []struct{ name, in, want string }{
		{"load home copy", "f:\n\tldr r0, [sp, #8]\n\tmov r5, r0\n\tret", "f:\n\tldr r5, [sp, #8]\n\tret"},
		{"copy into alu", "f:\n\tmov r0, r5\n\tadds r0, r0, #1\n\tret", "f:\n\tadds r0, r5, #1\n\tret"},
		{"subst copy", "f:\n\tmov r1, r0\n\tadds r0, r12, r1\n\tstr r0, [r3]\n\tret",
			"f:\n\tadds r0, r12, r0\n\tstr r0, [r3]\n\tret"},
		{"addr fold", "f:\n\tadds r2, r7, #4\n\tstr r8, [r2]\n\tret", "f:\n\tstr r8, [r7, #4]\n\tret"},
		{"mla fold", "f:\n\tmul r0, r8, r6\n\tadds r0, r0, r5\n\tret", "f:\n\tmla r0, r8, r6, r5\n\tret"},
	}
	for _, c := range cases {
		got := armFoldMoves(c.in, true)
		if got != c.want {
			t.Errorf("%s:\n got %q\nwant %q", c.name, got, c.want)
		}
	}
}
