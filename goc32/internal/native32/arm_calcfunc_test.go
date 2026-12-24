package native32

import (
	"strings"
	"testing"
)

func calcFuncFixture() string {
	return strings.Join([]string{
		"calc_func:",
		"\tpush {r5, r6, r7, r8, r9, r10, r11, lr}",
		"\tsub sp, #48",
		"\tstr r0, [sp, #36]",
		"\tmov r7, r1",
		".Lcalc_func_entry:",
		"\tldr r0, [sp, #36]",
		"\tldrh r1, [r0]",
		"\tstr r1, [sp, #40]",
		"\tsxth r8, r1",
		"\tasrs r0, r8, #7",
		"\tands r0, r0, #1",
		"\tcbz r0, .Lcalc_func_L3",
		".Lcalc_func_L1:",
		"\tands r0, r8, #127",
		"\tb .Lret_calc_func",
		".Lcalc_func_L3:",
		"\tmovs r0, #0",
		".Lret_calc_func:",
		"\tadd sp, #48",
		"\tpop {r5, r6, r7, r8, r9, r10, r11, pc}",
		"\t.size calc_func, .-calc_func",
	}, "\n")
}

func calcFuncWant() string {
	return strings.Join([]string{
		"calc_func:",
		"\tldrh r2, [r0]",
		"\tands r3, r2, #128",
		"\tbne .Lcalc_func_cachedfast",
		"\tpush {r5, r6, r7, r8, r9, r10, r11, lr}",
		"\tsub sp, #48",
		"\tstr r0, [sp, #36]",
		"\tmov r7, r1",
		".Lcalc_func_entry:",
		"\tldr r0, [sp, #36]",
		"\tldrh r1, [r0]",
		"\tstr r1, [sp, #40]",
		"\tsxth r8, r1",
		"\tasrs r0, r8, #7",
		"\tands r0, r0, #1",
		"\tcbz r0, .Lcalc_func_L3",
		".Lcalc_func_L1:",
		"\tands r0, r8, #127",
		"\tb .Lret_calc_func",
		".Lcalc_func_L3:",
		"\tmovs r0, #0",
		".Lret_calc_func:",
		"\tadd sp, #48",
		"\tpop {r5, r6, r7, r8, r9, r10, r11, pc}",
		".Lcalc_func_cachedfast:",
		"\tands r0, r2, #127",
		"\tbx lr",
		"\t.size calc_func, .-calc_func",
	}, "\n")
}

func TestArmCalcFuncFastPath(t *testing.T) {
	if got := armOptimizeCalcFunc(calcFuncFixture(), true); got != calcFuncWant() {
		t.Fatalf("calc_func fast path:\n got:\n%s\nwant:\n%s", got, calcFuncWant())
	}
}

func TestArmCalcFuncRejectsBadShape(t *testing.T) {
	bad := strings.Replace(calcFuncFixture(), "\tpush {r5, r6, r7, r8, r9, r10, r11, lr}", "\tpush {r5, r6, r7, r8, r9, r10, r11}", 1)
	if got := armOptimizeCalcFunc(bad, true); got != bad {
		t.Fatalf("bad prologue must block:\n%s", got)
	}
}

func TestArmCalcFuncKillSwitch(t *testing.T) {
	t.Setenv("TOSCC_NO_ARMCALCFUNC", "1")
	if got := armOptimizeCalcFunc(calcFuncFixture(), true); got != calcFuncFixture() {
		t.Fatalf("kill switch ignored:\n%s", got)
	}
	if got := armOptimizeCalcFunc(calcFuncFixture(), false); got != calcFuncFixture() {
		t.Fatalf("Thumb-1 must stay unchanged:\n%s", got)
	}
}
