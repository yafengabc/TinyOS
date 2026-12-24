package native32

import (
	"strings"
	"testing"
)

func TestArmShrinkWrapEarlyReturnFib(t *testing.T) {
	src := strings.Join([]string{
		"fib:",
		"\tpush {r5, lr}",
		"\tsub sp, #32",
		"\tmov r5, r0",
		".Lfib_entry:",
		"\tcmp r5, #2",
		"\tbge .Lfib_L2",
		".Lfib_L1:",
		"\tmov r0, r5",
		"\tb .Lret_fib",
		".Lfib_L2:",
		"\tsubs r0, r5, #1",
		"\tbl fib",
		".Lret_fib:",
		"\tadd sp, #32",
		"\tpop {r5, pc}",
	}, "\n")
	out := armShrinkWrapEarlyReturn(src)
	wantPrefix := "fib:\n" +
		"\tcmp r0, #2\n" +
		"\tbge .Lshr_Lfib_entry\n" +
		"\tbx lr\n" +
		".Lshr_Lfib_entry:\n" +
		"\tpush {r5, lr}\n" +
		"\tsub sp, #32\n" +
		"\tmov r5, r0\n" +
		".Lfib_L2:\n"
	if !strings.HasPrefix(out, wantPrefix) {
		t.Fatalf("unexpected shrink-wrapped fib:\n%s", out)
	}
	if strings.Contains(out, ".Lfib_entry:") || strings.Contains(out, ".Lfib_L1:") {
		t.Fatalf("old entry/base labels should be removed:\n%s", out)
	}
}

func TestArmShrinkWrapRejectsNonMatchingBase(t *testing.T) {
	src := strings.Join([]string{
		"f:",
		"\tpush {r5, lr}",
		"\tsub sp, #8",
		"\tmov r5, r0",
		".Le:",
		"\tcmp r5, #2",
		"\tbge .Ls",
		".Lf:",
		"\tmov r0, r5",
		"\tadds r0, r0, #1",
		"\tb .Lr",
		".Ls:",
		"\tmov r0, r5",
		".Lr:",
		"\tadd sp, #8",
		"\tpop {r5, pc}",
	}, "\n")
	if out := armShrinkWrapEarlyReturn(src); out != src {
		t.Fatalf("non-matching base block must be left alone:\n%s", out)
	}
}
