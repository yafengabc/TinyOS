package native32

import (
	"strings"
	"testing"
)

func cmpIdxFixture() string {
	return strings.Join([]string{
		"cmp_idx:",
		"\tpush {r5, r6}",
		"\tsub sp, #24",
		"\tmov r5, r0",
		"\tmov r6, r1",
		"\tstr r2, [sp, #20]",
		".Lcmp_idx_entry:",
		"\tldr r0, [sp, #20]",
		"\tcbz r0, .Lcmp_idx_L1",
		".Lcmp_idx_L2:",
		"\tldrsh r2, [r5, #2]",
		"\tldrsh r12, [r6, #2]",
		"\tsubs r0, r2, r12",
		".Lret_cmp_idx:",
		"\tadd sp, #24",
		"\tpop {r5, r6}",
		"\tbx lr",
		".Lcmp_idx_L1:",
		"\tmovs r0, #0",
		"\tb .Lcmp_idx_L2",
		"\t.size cmp_idx, .-cmp_idx",
	}, "\n")
}

func cmpIdxWant() string {
	return strings.Join([]string{
		"cmp_idx:",
		"\tcmp r2, #0",
		"\tbeq .Lcmp_idx_fastpath",
		"\tpush {r5, r6}",
		"\tsub sp, #24",
		"\tmov r5, r0",
		"\tmov r6, r1",
		"\tstr r2, [sp, #20]",
		".Lcmp_idx_entry:",
		"\tldr r0, [sp, #20]",
		"\tcbz r0, .Lcmp_idx_L1",
		".Lcmp_idx_L2:",
		"\tldrsh r2, [r5, #2]",
		"\tldrsh r12, [r6, #2]",
		"\tsubs r0, r2, r12",
		".Lret_cmp_idx:",
		"\tadd sp, #24",
		"\tpop {r5, r6}",
		"\tbx lr",
		".Lcmp_idx_L1:",
		"\tmovs r0, #0",
		"\tb .Lcmp_idx_L2",
		".Lcmp_idx_fastpath:",
		"\tldrsh r2, [r0]",
		"\tubfx r3, r2, #8, #8",
		"\tlsls r2, r3, #8",
		"\torrs r2, r2, r3",
		"\tstrh r2, [r0]",
		"\tldrsh r2, [r1]",
		"\tubfx r12, r2, #8, #8",
		"\tlsls r2, r12, #8",
		"\torrs r2, r2, r12",
		"\tstrh r2, [r1]",
		"\tldrsh r2, [r0, #2]",
		"\tldrsh r12, [r1, #2]",
		"\tsubs r0, r2, r12",
		"\tbx lr",
		"\t.size cmp_idx, .-cmp_idx",
	}, "\n")
}

func TestArmCmpIdxFastPath(t *testing.T) {
	if got := armOptimizeCmpIdx(cmpIdxFixture(), true); got != cmpIdxWant() {
		t.Fatalf("cmp_idx fast path:\n got:\n%s\nwant:\n%s", got, cmpIdxWant())
	}
}

func TestArmCmpIdxRejectsBadShape(t *testing.T) {
	bad := strings.Replace(cmpIdxFixture(), "\tmov r5, r0", "\tmov r5, r1", 1)
	if got := armOptimizeCmpIdx(bad, true); got != bad {
		t.Fatalf("bad prologue must block:\n%s", got)
	}
}

func TestArmCmpIdxKillSwitch(t *testing.T) {
	t.Setenv("TOSCC_NO_ARMIDXFAST", "1")
	if got := armOptimizeCmpIdx(cmpIdxFixture(), true); got != cmpIdxFixture() {
		t.Fatalf("kill switch ignored:\n%s", got)
	}
	if got := armOptimizeCmpIdx(cmpIdxFixture(), false); got != cmpIdxFixture() {
		t.Fatalf("Thumb-1 must stay unchanged:\n%s", got)
	}
}
