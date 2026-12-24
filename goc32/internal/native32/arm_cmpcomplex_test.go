package native32

import (
	"strings"
	"testing"
)

func cmpComplexFixture() string {
	return strings.Join([]string{
		"cmp_complex:",
		"\tpush {r5, r6, lr}",
		"\tsub sp, #28",
		"\tstr r1, [sp, #20]",
		"\tstr r2, [sp, #12]",
		".Lcmp_complex_entry:",
		"\tmovs r0, #0",
		"\t.size cmp_complex, .-cmp_complex",
	}, "\n")
}

func cmpComplexWant() string {
	return strings.Join([]string{
		"cmp_complex:",
		"\tldrh r3, [r0]",
		"\tldrh r12, [r1]",
		"\tands r3, r3, #128",
		"\tands r12, r12, #128",
		"\tands r3, r3, r12",
		"\tbeq .Lcmp_complex_slowpath",
		"\tldrh r0, [r0]",
		"\tldrh r12, [r1]",
		"\tands r0, r0, #127",
		"\tands r12, r12, #127",
		"\tsubs r0, r0, r12",
		"\tbx lr",
		".Lcmp_complex_slowpath:",
		"\tpush {r5, r6, lr}",
		"\tsub sp, #28",
		"\tstr r1, [sp, #20]",
		"\tstr r2, [sp, #12]",
		".Lcmp_complex_entry:",
		"\tmovs r0, #0",
		"\t.size cmp_complex, .-cmp_complex",
	}, "\n")
}

func TestArmCmpComplexFastPath(t *testing.T) {
	if got := armOptimizeCmpComplex(cmpComplexFixture(), true); got != cmpComplexWant() {
		t.Fatalf("cmp_complex fast path:\n got:\n%s\nwant:\n%s", got, cmpComplexWant())
	}
}

func TestArmCmpComplexRejectsBadShape(t *testing.T) {
	bad := strings.Replace(cmpComplexFixture(), "\tpush {r5, r6, lr}", "\tpush {r5, r6}", 1)
	if got := armOptimizeCmpComplex(bad, true); got != bad {
		t.Fatalf("bad prologue must block:\n%s", got)
	}
}

func TestArmCmpComplexKillSwitch(t *testing.T) {
	t.Setenv("TOSCC_NO_ARMCOMPLEXCACHE", "1")
	if got := armOptimizeCmpComplex(cmpComplexFixture(), true); got != cmpComplexFixture() {
		t.Fatalf("kill switch ignored:\n%s", got)
	}
	if got := armOptimizeCmpComplex(cmpComplexFixture(), false); got != cmpComplexFixture() {
		t.Fatalf("Thumb-1 must stay unchanged:\n%s", got)
	}
}
