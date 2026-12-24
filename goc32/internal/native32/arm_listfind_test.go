package native32

import (
	"strings"
	"testing"
)

func listFindFixture() string {
	return strings.Join([]string{
		"core_list_find:",
		"\tpush {r5, r6}",
		"\tmov r5, r0",
		"\tmov r6, r1",
		".Lcore_list_find_entry:",
		"\tldrsh r0, [r6, #2]",
		"\tcmp r0, #0",
		"\tblt .Lcore_list_find_L10",
		".Lcore_list_find_L4:",
		"\tcbz r5, .Lcore_list_find_L6",
		".Lcore_list_find_L7:",
		"\tldr r2, [r5, #4]",
		"\tldrsh r12, [r2, #2]",
		"\tldrsh r2, [r6, #2]",
		"\tcmp r12, r2",
		"\tbeq .Lcore_list_find_L6",
		".Lcore_list_find_L5:",
		"\tldr r5, [r5]",
		"\tb .Lcore_list_find_L4",
		".Lcore_list_find_L6:",
		"\tmov r0, r5",
		"\tb .Lret_core_list_find",
		".Lcore_list_find_L10:",
		"\tcbz r5, .Lcore_list_find_L12",
		".Lcore_list_find_L13:",
		"\tldr r0, [r5, #4]",
		"\tldrsh r0, [r0]",
		"\tands r2, r0, #255",
		"\tldrsh r12, [r6]",
		"\tcmp r2, r12",
		"\tbeq .Lcore_list_find_L12",
		".Lcore_list_find_L11:",
		"\tldr r5, [r5]",
		"\tb .Lcore_list_find_L10",
		".Lcore_list_find_L12:",
		"\tmov r0, r5",
		"\tb .Lret_core_list_find",
		".Lcore_list_find_L2:",
		"\tmovs r0, #0",
		".Lret_core_list_find:",
		"\tpop {r5, r6}",
		"\tbx lr",
		"\t.size core_list_find, .-core_list_find",
	}, "\n")
}

func listFindWant() string {
	return strings.Join([]string{
		"core_list_find:",
		"\tpush {r5, r6}",
		"\tmov r5, r0",
		"\tmov r6, r1",
		".Lcore_list_find_entry:",
		"\tldrsh r0, [r6, #2]",
		"\tcmp r0, #0",
		"\tblt .Lcore_list_find_L10",
		"\tldrsh r12, [r6, #2]",
		".Lcore_list_find_L4:",
		"\tcbz r5, .Lcore_list_find_L6",
		".Lcore_list_find_L7:",
		"\tldr r2, [r5, #4]",
		"\tldrsh r2, [r2, #2]",
		"\tcmp r2, r12",
		"\tbeq .Lcore_list_find_L6",
		"\tldr r5, [r5]",
		"\tcmp r5, #0",
		"\tbne .Lcore_list_find_L7",
		".Lcore_list_find_L6:",
		"\tmov r0, r5",
		"\tb .Lret_core_list_find",
		".Lcore_list_find_L10:",
		"\tldrsh r12, [r6]",
		"\tcbz r5, .Lcore_list_find_L12",
		".Lcore_list_find_L13:",
		"\tldr r0, [r5, #4]",
		"\tldrsh r0, [r0]",
		"\tands r2, r0, #255",
		"\tcmp r2, r12",
		"\tbeq .Lcore_list_find_L12",
		"\tldr r5, [r5]",
		"\tcmp r5, #0",
		"\tbne .Lcore_list_find_L13",
		".Lcore_list_find_L12:",
		"\tmov r0, r5",
		"\tb .Lret_core_list_find",
		".Lcore_list_find_L2:",
		"\tmovs r0, #0",
		".Lret_core_list_find:",
		"\tpop {r5, r6}",
		"\tbx lr",
		"\t.size core_list_find, .-core_list_find",
	}, "\n")
}

func TestArmListFindRewrite(t *testing.T) {
	if got := armOptimizeListFind(listFindFixture(), true); got != listFindWant() {
		t.Fatalf("list_find:\n got:\n%s\nwant:\n%s", got, listFindWant())
	}
}

func TestArmListFindRejectsBadShape(t *testing.T) {
	bad := strings.Replace(listFindFixture(), "\tldrsh r12, [r6]", "\tldrsh r12, [r7]", 1)
	if got := armOptimizeListFind(bad, true); got != bad {
		t.Fatalf("bad shape must block:\n%s", got)
	}
}

func TestArmListFindKillSwitch(t *testing.T) {
	t.Setenv("TOSCC_NO_ARMLISTFIND", "1")
	if got := armOptimizeListFind(listFindFixture(), true); got != listFindFixture() {
		t.Fatalf("kill switch ignored:\n%s", got)
	}
	if got := armOptimizeListFind(listFindFixture(), false); got != listFindFixture() {
		t.Fatalf("Thumb-1 must stay unchanged:\n%s", got)
	}
}
