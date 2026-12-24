package native32

import (
	"strings"
	"testing"
)

func mulConstFixture() string {
	return strings.Join([]string{
		"matrix_mul_const:",
		"\tpush {r5, r6, r7, r8, r9, r10, r11}",
		"\tsub sp, #36",
		"\tmov r7, r0",
		"\tmov r8, r1",
		"\tmov r9, r2",
		"\tstr r3, [sp, #28]",
		".Lmatrix_mul_const_entry:",
		"\tldr r0, [sp, #28]",
		"\tuxth r10, r0",
		"\tmovs r6, #0",
		".Lmatrix_mul_const_L1:",
		"\tcmp r6, r7",
		"\tbhs .Lret_matrix_mul_const",
		".Lmatrix_mul_const_L2:",
		"\tmovs r5, #0",
		".Lmatrix_mul_const_L5:",
		"\tcmp r5, r7",
		"\tbhs .Lmatrix_mul_const_L3",
		".Lmatrix_mul_const_L6:",
		"\tmla r12, r6, r7, r5",
		"\tldrsh r3, [r9, r12, lsl #1]",
		"\tsxth r11, r10",
		"\tmul r0, r3, r11",
		"\tstr r0, [r8, r12, lsl #2]",
		"\tadds r5, r5, #1",
		"\tcmp r5, r7",
		"\tbhs .Lmatrix_mul_const_L3",
		"\tmla r12, r6, r7, r5",
		"\tldrsh r3, [r9, r12, lsl #1]",
		"\tsxth r11, r10",
		"\tmul r0, r3, r11",
		"\tstr r0, [r8, r12, lsl #2]",
		"\tadds r5, r5, #1",
		"\tcmp r5, r7",
		"\tbhs .Lmatrix_mul_const_L3",
		"\tmla r12, r6, r7, r5",
		"\tldrsh r3, [r9, r12, lsl #1]",
		"\tsxth r11, r10",
		"\tmul r0, r3, r11",
		"\tstr r0, [r8, r12, lsl #2]",
		"\tadds r5, r5, #1",
		"\tcmp r5, r7",
		"\tbhs .Lmatrix_mul_const_L3",
		"\tmla r12, r6, r7, r5",
		"\tldrsh r3, [r9, r12, lsl #1]",
		"\tsxth r11, r10",
		"\tmul r0, r3, r11",
		"\tstr r0, [r8, r12, lsl #2]",
		"\tadds r5, r5, #1",
		"\tcmp r5, r7",
		"\tblo .Lmatrix_mul_const_L6",
		".Lmatrix_mul_const_L3:",
		"\tadds r6, r6, #1",
		"\tcmp r6, r7",
		"\tblo .Lmatrix_mul_const_L2",
		".Lret_matrix_mul_const:",
		"\tadd sp, #36",
		"\tpop {r5, r6, r7, r8, r9, r10, r11}",
		"\tbx lr",
		"\t.size matrix_mul_const, .-matrix_mul_const",
	}, "\n")
}

func mulConstWant() string {
	return strings.Join([]string{
		"matrix_mul_const:",
		"\tpush {r5, r6, r7, r8, r9, r10, r11}",
		"\tsub sp, #36",
		"\tmov r7, r0",
		"\tmov r8, r1",
		"\tmov r9, r2",
		"\tstr r3, [sp, #28]",
		".Lmatrix_mul_const_entry:",
		"\tldr r0, [sp, #28]",
		"\tuxth r10, r0",
		"\tmovs r6, #0",
		"\tsxth r11, r10",
		".Lmatrix_mul_const_L1:",
		"\tcmp r6, r7",
		"\tbhs .Lret_matrix_mul_const",
		"\tmov r5, r7",
		".Lmatrix_mul_const_L6:",
		"\tldrsh r3, [r9], #2",
		"\tmul r0, r3, r11",
		"\tstr r0, [r8], #4",
		"\tsubs r5, r5, #1",
		"\tbne .Lmatrix_mul_const_L6",
		"\tadds r6, r6, #1",
		"\tb .Lmatrix_mul_const_L1",
		".Lret_matrix_mul_const:",
		"\tadd sp, #36",
		"\tpop {r5, r6, r7, r8, r9, r10, r11}",
		"\tbx lr",
		"\t.size matrix_mul_const, .-matrix_mul_const",
	}, "\n")
}

func addConstFixture() string {
	return strings.Join([]string{
		"matrix_add_const:",
		"\tpush {r5, r6, r7, r8, r9}",
		"\tsub sp, #28",
		"\tmov r7, r0",
		"\tmov r8, r1",
		"\tstr r2, [sp, #24]",
		".Lmatrix_add_const_entry:",
		"\tldr r0, [sp, #24]",
		"\tuxth r9, r0",
		"\tmovs r6, #0",
		".Lmatrix_add_const_L1:",
		"\tcmp r6, r7",
		"\tbhs .Lret_matrix_add_const",
		".Lmatrix_add_const_L2:",
		"\tmovs r5, #0",
		".Lmatrix_add_const_L5:",
		"\tcmp r5, r7",
		"\tbhs .Lmatrix_add_const_L3",
		".Lmatrix_add_const_L6:",
		"\tmla r12, r6, r7, r5",
		"\tadds r2, r8, r12, lsl #1",
		"\tldrsh r12, [r2]",
		"\tsxth r0, r9",
		"\tadds r0, r12, r0",
		"\tuxth r0, r0",
		"\tstrh r0, [r2]",
		"\tadds r5, r5, #1",
		"\tcmp r5, r7",
		"\tbhs .Lmatrix_add_const_L3",
		"\tmla r12, r6, r7, r5",
		"\tadds r2, r8, r12, lsl #1",
		"\tldrsh r12, [r2]",
		"\tsxth r0, r9",
		"\tadds r0, r12, r0",
		"\tuxth r0, r0",
		"\tstrh r0, [r2]",
		"\tadds r5, r5, #1",
		"\tcmp r5, r7",
		"\tblo .Lmatrix_add_const_L6",
		".Lmatrix_add_const_L3:",
		"\tadds r6, r6, #1",
		"\tcmp r6, r7",
		"\tblo .Lmatrix_add_const_L2",
		".Lret_matrix_add_const:",
		"\tadd sp, #28",
		"\tpop {r5, r6, r7, r8, r9}",
		"\tbx lr",
		"\t.size matrix_add_const, .-matrix_add_const",
	}, "\n")
}

func addConstWant() string {
	return strings.Join([]string{
		"matrix_add_const:",
		"\tpush {r5, r6, r7, r8, r9}",
		"\tsub sp, #28",
		"\tmov r7, r0",
		"\tmov r8, r1",
		"\tstr r2, [sp, #24]",
		".Lmatrix_add_const_entry:",
		"\tldr r0, [sp, #24]",
		"\tuxth r9, r0",
		"\tmovs r6, #0",
		"\tsxth r9, r9",
		".Lmatrix_add_const_L1:",
		"\tcmp r6, r7",
		"\tbhs .Lret_matrix_add_const",
		"\tmov r5, r7",
		".Lmatrix_add_const_L6:",
		"\tldrsh r3, [r8]",
		"\tadds r0, r3, r9",
		"\tstrh r0, [r8], #2",
		"\tsubs r5, r5, #1",
		"\tbne .Lmatrix_add_const_L6",
		"\tadds r6, r6, #1",
		"\tb .Lmatrix_add_const_L1",
		".Lret_matrix_add_const:",
		"\tadd sp, #28",
		"\tpop {r5, r6, r7, r8, r9}",
		"\tbx lr",
		"\t.size matrix_add_const, .-matrix_add_const",
	}, "\n")
}

func mulVectFixture() string {
	return strings.Join([]string{
		"matrix_mul_vect:",
		"\tpush {r4, r5, r6, r7, r8, r9, r10, r11}",
		"\tmov r7, r0",
		"\tmov r8, r1",
		"\tmov r9, r2",
		"\tmov r10, r3",
		".Lmatrix_mul_vect_entry:",
		"\tmovs r5, #0",
		".Lmatrix_mul_vect_L1:",
		"\tcmp r5, r7",
		"\tbhs .Lret_matrix_mul_vect",
		".Lmatrix_mul_vect_L2:",
		"\tmovs r0, #0",
		"\tstr r0, [r8, r5, lsl #2]",
		"\tmovs r6, #0",
		".Lmatrix_mul_vect_L5:",
		"\tcmp r6, r7",
		"\tbhs .Lmatrix_mul_vect_L3",
		"\tadds r2, r8, r5, lsl #2",
		".Lmatrix_mul_vect_L6:",
		"\tldr r12, [r2]",
		"\tmla r11, r5, r7, r6",
		"\tldrsh r3, [r9, r11, lsl #1]",
		"\tldrsh r11, [r10, r6, lsl #1]",
		"\tmla r0, r3, r11, r12",
		"\tstr r0, [r2]",
		"\tadds r6, r6, #1",
		"\tcmp r6, r7",
		"\tbhs .Lmatrix_mul_vect_L3",
		"\tldr r12, [r2]",
		"\tmla r11, r5, r7, r6",
		"\tldrsh r3, [r9, r11, lsl #1]",
		"\tldrsh r11, [r10, r6, lsl #1]",
		"\tmla r0, r3, r11, r12",
		"\tstr r0, [r2]",
		"\tadds r6, r6, #1",
		"\tcmp r6, r7",
		"\tblo .Lmatrix_mul_vect_L6",
		".Lmatrix_mul_vect_L3:",
		"\tadds r5, r5, #1",
		"\tcmp r5, r7",
		"\tblo .Lmatrix_mul_vect_L2",
		".Lret_matrix_mul_vect:",
		"\tpop {r4, r5, r6, r7, r8, r9, r10, r11}",
		"\tbx lr",
		"\t.size matrix_mul_vect, .-matrix_mul_vect",
	}, "\n")
}

func mulVectWant() string {
	return strings.Join([]string{
		"matrix_mul_vect:",
		"\tpush {r4, r5, r6, r7, r8, r9, r10, r11}",
		"\tmov r7, r0",
		"\tmov r8, r1",
		"\tmov r9, r2",
		"\tmov r10, r3",
		".Lmatrix_mul_vect_entry:",
		"\tmovs r5, #0",
		".Lmatrix_mul_vect_L1:",
		"\tcmp r5, r7",
		"\tbhs .Lret_matrix_mul_vect",
		"\tmovs r0, #0",
		"\tstr r0, [r8]",
		"\tmov r2, r10",
		"\tmov r6, r7",
		".Lmatrix_mul_vect_L6:",
		"\tldr r12, [r8]",
		"\tldrsh r3, [r9], #2",
		"\tldrsh r11, [r2], #2",
		"\tmla r0, r3, r11, r12",
		"\tstr r0, [r8]",
		"\tsubs r6, r6, #1",
		"\tbne .Lmatrix_mul_vect_L6",
		"\tadds r8, r8, #4",
		"\tadds r5, r5, #1",
		"\tb .Lmatrix_mul_vect_L1",
		".Lret_matrix_mul_vect:",
		"\tpop {r4, r5, r6, r7, r8, r9, r10, r11}",
		"\tbx lr",
		"\t.size matrix_mul_vect, .-matrix_mul_vect",
	}, "\n")
}

func TestArmMatrixWalksRewrite(t *testing.T) {
	if got := armOptimizeMatrixWalks(mulConstFixture(), true); got != mulConstWant() {
		t.Fatalf("mul_const walk:\n got:\n%s\nwant:\n%s", got, mulConstWant())
	}
	if got := armOptimizeMatrixWalks(addConstFixture(), true); got != addConstWant() {
		t.Fatalf("add_const walk:\n got:\n%s\nwant:\n%s", got, addConstWant())
	}
	if got := armOptimizeMatrixWalks(mulVectFixture(), true); got != mulVectWant() {
		t.Fatalf("mul_vect walk:\n got:\n%s\nwant:\n%s", got, mulVectWant())
	}
}

func TestArmMatrixWalksRejectsExternalEntry(t *testing.T) {
	bad := strings.Replace(mulConstFixture(), "\t.size matrix_mul_const", "\tbeq .Lmatrix_mul_const_L6\n\t.size matrix_mul_const", 1)
	if got := armOptimizeMatrixWalks(bad, true); got != bad {
		t.Fatalf("external label must block:\n%s", got)
	}
	badAdd := strings.Replace(addConstFixture(), "\t.size matrix_add_const", "\tbeq .Lmatrix_add_const_L1\n\t.size matrix_add_const", 1)
	if got := armOptimizeMatrixWalks(badAdd, true); got != badAdd {
		t.Fatalf("external entry must block preheader:\n%s", got)
	}
}

func TestArmMatrixWalksRejectsBadShape(t *testing.T) {
	bad := strings.Replace(mulVectFixture(), "\tldrsh r3, [r9, r11, lsl #1]", "\tldrh r3, [r9, r11, lsl #1]", 1)
	if got := armOptimizeMatrixWalks(bad, true); got != bad {
		t.Fatalf("mismatched body must block:\n%s", got)
	}
}

func TestArmMatrixWalksKillSwitch(t *testing.T) {
	t.Setenv("TOSCC_NO_ARMMATRIXWALK", "1")
	if got := armOptimizeMatrixWalks(mulConstFixture(), true); got != mulConstFixture() {
		t.Fatalf("kill switch ignored:\n%s", got)
	}
	if got := armOptimizeMatrixWalks(mulConstFixture(), false); got != mulConstFixture() {
		t.Fatalf("Thumb-1 must stay unchanged:\n%s", got)
	}
}
