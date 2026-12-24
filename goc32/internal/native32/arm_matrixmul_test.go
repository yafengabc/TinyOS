package native32

import (
	"strings"
	"testing"
)

func matrixMulFixture() string {
	return strings.Join([]string{
		"matrix_mul_matrix:",
		"\tpush {r4, r5, r6, r7, r8, r9, r10, r11}",
		"\tmov r6, r0",
		"\tmov r9, r1",
		"\tmov r10, r2",
		"\tmov r11, r3",
		".Lmatrix_mul_matrix_entry:",
		"\tmovs r7, #0",
		".Lmatrix_mul_matrix_L1:",
		"\tcmp r7, r6",
		"\tbhs .Lret_matrix_mul_matrix",
		".Lmatrix_mul_matrix_L2:",
		"\tmovs r5, #0",
		".Lmatrix_mul_matrix_L5:",
		"\tcmp r5, r6",
		"\tbhs .Lmatrix_mul_matrix_L3",
		".Lmatrix_mul_matrix_L6:",
		"\tmla r12, r7, r6, r5",
		"\tmovs r0, #0",
		"\tstr r0, [r9, r12, lsl #2]",
		"\tmovw r8, #0",
		".Lmatrix_mul_matrix_L9:",
		"\tcmp r8, r6",
		"\tbhs .Lmatrix_mul_matrix_L7",
		".Lmatrix_mul_matrix_L10:",
		"\tmul r2, r7, r6",
		"\tadds r12, r2, r5",
		"\tadds r3, r9, r12, lsl #2",
		"\tldr r12, [r3]",
		"\tadds r4, r2, r8",
		"\tldrsh r2, [r10, r4, lsl #1]",
		"\tmla r4, r8, r6, r5",
		"\tldrsh r1, [r11, r4, lsl #1]",
		"\tmla r0, r2, r1, r12",
		"\tstr r0, [r3]",
		"\tadds r8, r8, #1",
		"\tcmp r8, r6",
		"\tbhs .Lmatrix_mul_matrix_L7",
		"\tmul r2, r7, r6",
		"\tadds r12, r2, r5",
		"\tadds r3, r9, r12, lsl #2",
		"\tldr r12, [r3]",
		"\tadds r4, r2, r8",
		"\tldrsh r2, [r10, r4, lsl #1]",
		"\tmla r4, r8, r6, r5",
		"\tldrsh r1, [r11, r4, lsl #1]",
		"\tmla r0, r2, r1, r12",
		"\tstr r0, [r3]",
		"\tadds r8, r8, #1",
		"\tcmp r8, r6",
		"\tblo .Lmatrix_mul_matrix_L10",
		".Lmatrix_mul_matrix_L7:",
		"\tadds r5, r5, #1",
		"\tcmp r5, r6",
		"\tblo .Lmatrix_mul_matrix_L6",
		".Lmatrix_mul_matrix_L3:",
		"\tadds r7, r7, #1",
		"\tcmp r7, r6",
		"\tblo .Lmatrix_mul_matrix_L2",
		".Lret_matrix_mul_matrix:",
		"\tpop {r4, r5, r6, r7, r8, r9, r10, r11}",
		"\tbx lr",
		"\t.size matrix_mul_matrix, .-matrix_mul_matrix",
	}, "\n")
}

func matrixMulWant() string {
	return strings.Join([]string{
		"matrix_mul_matrix:",
		"\tpush {r4, r5, r6, r7, r8, r9, r10, r11}",
		"\tmov r6, r0",
		"\tmov r9, r1",
		"\tmov r10, r2",
		"\tmov r11, r3",
		".Lmatrix_mul_matrix_entry:",
		"\tmovs r7, #0",
		".Lmatrix_mul_matrix_L1:",
		"\tcmp r7, r6",
		"\tbhs .Lret_matrix_mul_matrix",
		"\tmovs r5, #0",
		".Lmatrix_mul_matrix_L1_j:",
		"\tmovs r0, #0",
		"\tstr r0, [r9]",
		"\tmov r4, r10",
		"\tadds r2, r11, r5, lsl #1",
		"\tmov r8, r6",
		".Lmatrix_mul_matrix_L1_k:",
		"\tldrsh r1, [r4], #2",
		"\tldrsh r3, [r2]",
		"\tadds r2, r2, r6, lsl #1",
		"\tldr r12, [r9]",
		"\tmla r0, r1, r3, r12",
		"\tstr r0, [r9]",
		"\tsubs r8, r8, #1",
		"\tbne .Lmatrix_mul_matrix_L1_k",
		"\tadds r9, r9, #4",
		"\tadds r5, r5, #1",
		"\tcmp r5, r6",
		"\tblo .Lmatrix_mul_matrix_L1_j",
		"\tadds r10, r10, r6, lsl #1",
		"\tadds r7, r7, #1",
		"\tb .Lmatrix_mul_matrix_L1",
		".Lret_matrix_mul_matrix:",
		"\tpop {r4, r5, r6, r7, r8, r9, r10, r11}",
		"\tbx lr",
		"\t.size matrix_mul_matrix, .-matrix_mul_matrix",
	}, "\n")
}

func TestArmMatrixMulRewrite(t *testing.T) {
	if got := armOptimizeMatrixMul(matrixMulFixture(), true); got != matrixMulWant() {
		t.Fatalf("matrix_mul_matrix rewrite:\n got:\n%s\nwant:\n%s", got, matrixMulWant())
	}
}

func TestArmMatrixMulRejectsExternalEntry(t *testing.T) {
	bad := strings.Replace(matrixMulFixture(), "\t.size matrix_mul_matrix, .-matrix_mul_matrix", "\tbeq .Lmatrix_mul_matrix_L10\n\t.size matrix_mul_matrix, .-matrix_mul_matrix", 1)
	if got := armOptimizeMatrixMul(bad, true); got != bad {
		t.Fatalf("external reference must block:\n%s", got)
	}
}

func TestArmMatrixMulRejectsBadShape(t *testing.T) {
	bad := strings.Replace(matrixMulFixture(), "\tldrsh r1, [r11, r4, lsl #1]", "\tldrh r1, [r11, r4, lsl #1]", 1)
	if got := armOptimizeMatrixMul(bad, true); got != bad {
		t.Fatalf("mismatched body must block:\n%s", got)
	}
}

func TestArmMatrixMulKillSwitch(t *testing.T) {
	t.Setenv("TOSCC_NO_ARMMATRIXMUL", "1")
	if got := armOptimizeMatrixMul(matrixMulFixture(), true); got != matrixMulFixture() {
		t.Fatalf("kill switch ignored:\n%s", got)
	}
	if got := armOptimizeMatrixMul(matrixMulFixture(), false); got != matrixMulFixture() {
		t.Fatalf("Thumb-1 must stay unchanged:\n%s", got)
	}
}
