package native32

import (
	"strings"
	"testing"
)

func poolStoreCount(lines []string) int {
	n := 0
	for _, l := range lines {
		if strings.Contains(l, "goc32pool") {
			n++
		}
	}
	return n
}

// The spill of a freshly loaded element (`lh a5, ...; sw a5, 8(sp)`) and its
// single reload go away: the value stays in the spare register the function
// never touches.
func TestPromotePoolValueLoadedElement(t *testing.T) {
	in := []string{
		".Lf:",
		"\tlh a5, 0(t0)",
		"\tsw a5, 8(sp) # goc32pool",
		"\tlh a0, 0(t1)",
		"\tlw a4, 8(sp)",
		"\tmul a1, a4, a0",
		"\tlw a4, 0(sp)",
		"\tadd a4, a4, a1",
	}
	got := rv32PromotePoolValues(in)
	want := []string{
		".Lf:",
		"\tlh a2, 0(t0)",
		"\tlh a0, 0(t1)",
		"\tmul a1, a2, a0",
		"\tlw a4, 0(sp)",
		"\tadd a4, a4, a1",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("promotion mismatch:\ngot:\n%s\nwant:\n%s",
			strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// A loop-carried accumulator is stored back and reloaded once per unrolled
// copy.  Its chain is a self-update, so the root of the chain is the `lw` that
// starts it, and the whole chain has to move into the spare register.
func TestPromotePoolValueAccumulatorChain(t *testing.T) {
	in := []string{
		".Lf:",
		"\tlw a5, 0(s6)",
		"\tsw a5, 0(sp) # goc32pool",
		"\tlh a5, 2(t0)",
		"\tlw a4, 0(sp)",
		"\tadd a4, a4, a5",
		"\tsw a4, 0(s6)",
		"\tmv a6, a4",
		"\tlw a4, 8(sp)",
	}
	got := rv32PromotePoolValues(in)
	if poolStoreCount(got) != 0 {
		t.Fatalf("pool store survived:\n%s", strings.Join(got, "\n"))
	}
	if strings.Contains(strings.Join(got, "\n"), "lw a4, 0(sp)") {
		t.Fatalf("reload survived:\n%s", strings.Join(got, "\n"))
	}
	// The accumulator keeps flowing through one register only.
	if !strings.Contains(strings.Join(got, "\n"), "add a2, a2, a2") &&
		!strings.Contains(strings.Join(got, "\n"), "add a2, a2, a5") {
		t.Fatalf("accumulator not renamed:\n%s", strings.Join(got, "\n"))
	}
}

// Without a definition that kills the reloaded value inside the region the
// rewrite cannot prove the register is dead at the block end.
func TestPromotePoolValueNeedsKill(t *testing.T) {
	in := []string{
		".Lf:",
		"\tlh a5, 0(t0)",
		"\tsw a5, 8(sp) # goc32pool",
		"\tlw a4, 8(sp)",
		"\tadd a4, a4, a1",
		"\tsw a4, 0(s6)",
	}
	got := rv32PromotePoolValues(in)
	if strings.Join(got, "\n") != strings.Join(in, "\n") {
		t.Fatalf("expected no change, got:\n%s", strings.Join(got, "\n"))
	}
}

// A second load of the same slot would read the store that was dropped.
func TestPromotePoolValueKeepsSlotWithSecondReader(t *testing.T) {
	in := []string{
		".Lf:",
		"\tlh a5, 0(t0)",
		"\tsw a5, 8(sp) # goc32pool",
		"\tlw a4, 8(sp)",
		"\tlw a0, 8(sp)",
		"\tadd a1, a4, a0",
		"\tmv a4, zero",
		"\tsw a1, 0(s6)",
	}
	got := rv32PromotePoolValues(in)
	if poolStoreCount(got) != 1 {
		t.Fatalf("store dropped while the slot still has a reader:\n%s",
			strings.Join(got, "\n"))
	}
}

// A fresh definition of the spilled register starts an unrelated value: it must
// not be renamed into the same spare as the reloaded snapshot.
func TestPromotePoolValueStopsAtFreshRedefinition(t *testing.T) {
	in := []string{
		".Lf:",
		"\tlw a5, 12(sp)",
		"\tsw a5, 0(sp) # goc32pool",
		"\tsrli s3, a5, 16",
		"\tlw a4, 0(sp)",
		"\tli a5, 65535",
		"\tand a4, a4, a5",
		"\tsw a4, 4(sp) # goc32pool",
		"\tla a4, G_x",
		"\tret",
	}
	got := rv32PromotePoolValues(in)
	joined := strings.Join(got, "\n")
	if !strings.Contains(joined, "li a5, 65535") || !strings.Contains(joined, "and ") {
		t.Fatalf("fresh redefinition was conflated with the pool value:\n%s", joined)
	}
	for _, line := range got {
		f := strings.Fields(strings.ReplaceAll(line, ",", " "))
		if len(f) == 4 && f[0] == "and" && sameReg(f[1], f[2]) && sameReg(f[1], f[3]) {
			t.Fatalf("two distinct values share one spare register:\n%s", joined)
		}
	}
}

// A read-modify-write of the spilled register after the store needs both the
// snapshot and the updated value, which one spare register cannot hold.
func TestPromotePoolValueRejectsUpdateAfterStore(t *testing.T) {
	in := []string{
		".Lf:",
		"\tlw a5, 0(s6)",
		"\tsw a5, 0(sp) # goc32pool",
		"\taddi a5, a5, 1",
		"\tlw a4, 0(sp)",
		"\tsw a4, 0(s6)",
		"\tmv a4, zero",
		"\tret",
	}
	got := rv32PromotePoolValues(in)
	if poolStoreCount(got) != 1 {
		t.Fatalf("promoted across an update of the spilled value:\n%s", strings.Join(got, "\n"))
	}
}

// If the spilled register is not redefined, its value has to be dead at the
// region boundary or the next block would read the stale register.
func TestPromotePoolValueNeedsDeadSourceAtRegionEnd(t *testing.T) {
	in := []string{
		".Lf:",
		"\tlw a5, 0(s6)",
		"\tsw a5, 0(sp) # goc32pool",
		"\tlw a4, 0(sp)",
		"\tadd a0, a4, a4",
		"\tmv a4, zero",
		"\tbeq a0, zero, .Lg",
		".Lg:",
		"\tadd a1, a5, a5",
		"\tret",
	}
	got := rv32PromotePoolValues(in)
	if poolStoreCount(got) != 1 {
		t.Fatalf("promoted with the source live across the region boundary:\n%s", strings.Join(got, "\n"))
	}
}

// With no register left untouched by the function there is nowhere to park the
// value, and the frame pool has to stay.
func TestPromotePoolValueWithoutSpareRegister(t *testing.T) {
	in := []string{
		".Lf:",
		"\tlh a5, 0(t0)",
		"\tsw a5, 8(sp) # goc32pool",
		"\tlw a4, 8(sp)",
		"\tmul a1, a4, a2",
		"\tadd a3, a3, a1",
		"\tadd a6, a6, a7",
		"\tadd t3, t4, t5",
		"\tadd t6, t6, a0",
		"\tsw a1, 0(s6)",
	}
	got := rv32PromotePoolValues(in)
	if poolStoreCount(got) != 1 {
		t.Fatalf("promoted without a spare register:\n%s", strings.Join(got, "\n"))
	}
}
