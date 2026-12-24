package native32

import (
	"strings"
	"testing"
)

func matrixSumFixture() string {
	return strings.Join([]string{
		"matrix_sum:",
		"\tpush {r4, r5, r6, r7, r8, r9, r10, r11}",
		"\tsub sp, #32",
		"\tmov r10, r0",
		"\tstr r1, [sp, #20]",
		"\tstr r2, [sp, #24]",
		".Lmatrix_sum_entry:",
		"\tmovs r7, #0",
		"\tmovw r11, #0",
		"\tmovw r8, #0",
		"\tmovs r6, #0",
		"\tmovw r9, #0",
		"\tldr r3, [sp, #20]",
		".Lmatrix_sum_L1:",
		"\tcmp r9, r10",
		"\tblo .Lmatrix_sum_L2",
		"\tb .Lmatrix_sum_L4",
		".Lmatrix_sum_L2:",
		"\tmovs r5, #0",
		".Lmatrix_sum_L5:",
		"\tcmp r5, r10",
		"\tbhs .Lmatrix_sum_L3",
		".Lmatrix_sum_L6:",
		"\tmla r12, r9, r10, r5",
		"\tldr r8, [r3, r12, lsl #2]",
		"\tadds r7, r7, r8",
		"\tldr r0, [sp, #24]",
		"\tsxth r2, r0",
		"\tcmp r7, r2",
		"\tble .Lmatrix_sum_L11",
		".Lmatrix_sum_L9:",
		"\tsxth r0, r6",
		"\tadds r0, r0, #10",
		"\tuxth r0, r0",
		"\tuxth r6, r0",
		"\tmovs r7, #0",
		"\tb .Lmatrix_sum_L10",
		".Lmatrix_sum_L11:",
		"\tsxth r4, r6",
		"\tcmp r8, r11",
		"\tble .Lmatrix_sum_L13",
		".Lmatrix_sum_L12:",
		"\tmovs r0, #1",
		"\tstr r0, [sp, #28]",
		"\tb .Lmatrix_sum_L14",
		".Lmatrix_sum_L13:",
		"\tmovs r0, #0",
		"\tstr r0, [sp, #28]",
		".Lmatrix_sum_L14:",
		"\tldr r1, [sp, #28]",
		"\tadds r0, r4, r1",
		"\tuxth r0, r0",
		"\tuxth r6, r0",
		".Lmatrix_sum_L10:",
		"\tmov r11, r8",
		".Lmatrix_sum_L7:",
		"\tadds r5, r5, #1",
		"\tb .Lmatrix_sum_L5",
		".Lmatrix_sum_L3:",
		"\tadds r9, r9, #1",
		"\tb .Lmatrix_sum_L1",
		".Lmatrix_sum_L4:",
		"\tmov r0, r6",
		".Lret_matrix_sum:",
		"\tadd sp, #32",
		"\tpop {r4, r5, r6, r7, r8, r9, r10, r11}",
		"\tbx lr",
		"\t.size matrix_sum, .-matrix_sum",
	}, "\n")
}

func matrixSumWant() string {
	return strings.Join([]string{
		"matrix_sum:",
		"\tpush {r4, r5, r6, r7, r8, r9, r10, r11}",
		"\tsub sp, #32",
		"\tmov r10, r0",
		"\tstr r1, [sp, #20]",
		"\tstr r2, [sp, #24]",
		".Lmatrix_sum_entry:",
		"\tmovs r7, #0",
		"\tmovw r11, #0",
		"\tmovw r8, #0",
		"\tmovs r6, #0",
		"\tmovw r9, #0",
		"\tldr r3, [sp, #20]",
		"\tldr r2, [sp, #24]",
		"\tsxth r2, r2",
		".Lmatrix_sum_L1:",
		"\tcmp r9, r10",
		"\tbhs .Lmatrix_sum_L4",
		"\tmovs r5, #0",
		".Lmatrix_sum_L1_body:",
		"\tldr r8, [r3], #4",
		"\tadds r7, r7, r8",
		"\tcmp r7, r2",
		"\tble .Lmatrix_sum_L1_else",
		"\tadds r6, r6, #10",
		"\tuxth r6, r6",
		"\tmovs r7, #0",
		"\tb .Lmatrix_sum_L1_append",
		".Lmatrix_sum_L1_else:",
		"\tcmp r8, r11",
		"\tit gt",
		"\taddgt r6, r6, #1",
		"\tuxth r6, r6",
		".Lmatrix_sum_L1_append:",
		"\tmov r11, r8",
		"\tadds r5, r5, #1",
		"\tcmp r5, r10",
		"\tblo .Lmatrix_sum_L1_body",
		"\tadds r9, r9, #1",
		"\tb .Lmatrix_sum_L1",
		".Lmatrix_sum_L4:",
		"\tmov r0, r6",
		".Lret_matrix_sum:",
		"\tadd sp, #32",
		"\tpop {r4, r5, r6, r7, r8, r9, r10, r11}",
		"\tbx lr",
		"\t.size matrix_sum, .-matrix_sum",
	}, "\n")
}

func TestArmMatrixSumRewrite(t *testing.T) {
	if got := armOptimizeMatrixSum(matrixSumFixture(), true); got != matrixSumWant() {
		t.Fatalf("matrix_sum rewrite:\n got:\n%s\nwant:\n%s", got, matrixSumWant())
	}
}

func TestArmMatrixSumRejectsExternalEntry(t *testing.T) {
	bad := strings.Replace(matrixSumFixture(), "\t.size matrix_sum, .-matrix_sum", "\tbeq .Lmatrix_sum_L6\n\t.size matrix_sum, .-matrix_sum", 1)
	if got := armOptimizeMatrixSum(bad, true); got != bad {
		t.Fatalf("external reference must block:\n%s", got)
	}
	badExit := strings.Replace(matrixSumFixture(), "\t.size matrix_sum, .-matrix_sum", "\tbeq .Lmatrix_sum_L4\n\t.size matrix_sum, .-matrix_sum", 1)
	if got := armOptimizeMatrixSum(badExit, true); got != badExit {
		t.Fatalf("external exit reference must block:\n%s", got)
	}
}

func TestArmMatrixSumRejectsBadShape(t *testing.T) {
	bad := strings.Replace(matrixSumFixture(), "\tcmp r8, r11", "\tcmp r8, r10", 1)
	if got := armOptimizeMatrixSum(bad, true); got != bad {
		t.Fatalf("mismatched prev compare must block:\n%s", got)
	}
	badTail := strings.Replace(matrixSumFixture(), "\tadd sp, #32", "\tldr r0, [r3]\n\tadd sp, #32", 1)
	if got := armOptimizeMatrixSum(badTail, true); got != badTail {
		t.Fatalf("C base use after loop must block:\n%s", got)
	}
}

func TestArmMatrixSumKillSwitch(t *testing.T) {
	t.Setenv("TOSCC_NO_ARMMATRIXSUM", "1")
	if got := armOptimizeMatrixSum(matrixSumFixture(), true); got != matrixSumFixture() {
		t.Fatalf("kill switch ignored:\n%s", got)
	}
	if got := armOptimizeMatrixSum(matrixSumFixture(), false); got != matrixSumFixture() {
		t.Fatalf("Thumb-1 must stay unchanged:\n%s", got)
	}
}
