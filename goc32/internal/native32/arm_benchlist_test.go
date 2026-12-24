package native32

import (
	"strings"
	"testing"
)

func benchListFixture() string {
	return strings.Join([]string{
		"core_bench_list:",
		"\tpush {r4, r5, r6, r7, r8, r9, r10, r11, lr}",
		".Lcore_bench_list_L1:",
		"\tsxth r0, r9",
		"\tcmp r0, r4",
		"\tbge .Lcore_bench_list_L4",
		".Lcore_bench_list_L2:",
		"\tsxth r0, r9",
		"\tands r0, r0, #255",
		"\tbl core_list_find",
		"\tadds r0, r11, #1",
		"\tuxth r0, r0",
		"\tuxth r11, r0",
		"\tmov r2, r6",
		"\tldr r12, [r7]",
		"\tldr r0, [r12, #4]",
		"\tldrsh r1, [r0]",
		"\tubfx r12, r1, #8, #1",
		"\tadds r0, r2, r12",
		"\tuxth r0, r0",
		"\tuxth r6, r0",
		"\tb .Lcore_bench_list_L6",
		"\tadds r0, r10, #1",
		"\tuxth r0, r0",
		"\tuxth r10, r0",
		"\tldr r0, [r8, #4]",
		"\tldrsh r0, [r0]",
		"\tands r0, r0, #1",
		"\tcmp r0, #0",
		"\tbne .Lcore_bench_list_L8",
		".Lcore_bench_list_L6:",
		"\tldr r0, [sp, #28]",
		"\tldrsh r0, [r0]",
		"\tcmp r0, #0",
		"\tbge .Lcore_bench_list_L12",
		".Lcore_bench_list_L3:",
		"\tsxth r0, r9",
		"\tadds r0, r0, #1",
		"\tuxth r0, r0",
		"\tuxth r9, r0",
		"\tb .Lcore_bench_list_L1",
		".Lcore_bench_list_L4:",
		"\tmov r2, r6",
		"\tmov r0, r10",
		"\tlsls r12, r0, #2",
		"\tsubs r0, r12, r11",
		"\tadds r0, r2, r0",
		"\tuxth r0, r0",
		"\tuxth r6, r0",
		".Lcore_bench_list_L8:",
		"\tmov r2, r6",
		"\tldr r0, [r8, #4]",
		"\tldrsh r1, [r0]",
		"\tubfx r12, r1, #9, #1",
		"\tadds r0, r2, r12",
		"\tuxth r0, r0",
		"\tuxth r6, r0",
		"\tb .Lcore_bench_list_L6",
		".Lcore_bench_list_L12:",
		"\tldr r0, [sp, #32]",
		"\tldrsh r0, [r0]",
		"\tadds r0, r0, #1",
		"\tuxth r0, r0",
		"\tldr r1, [sp, #32]",
		"\tstrh r0, [r1]",
		"\tb .Lcore_bench_list_L3",
		"\t.size core_bench_list, .-core_bench_list",
	}, "\n")
}

func benchListWant() string {
	s := benchListFixture()
	pairs := [][2]string{
		{".Lcore_bench_list_L1:\n\tsxth r0, r9\n\tcmp r0, r4\n\tbge .Lcore_bench_list_L4\n.Lcore_bench_list_L2:\n\tsxth r0, r9\n\tands r0, r0, #255\n",
			".Lcore_bench_list_L1:\n\tcmp r9, r4\n\tbge .Lcore_bench_list_L4\n.Lcore_bench_list_L2:\n\tands r0, r9, #255\n"},
		{".Lcore_bench_list_L3:\n\tsxth r0, r9\n\tadds r0, r0, #1\n\tuxth r0, r0\n\tuxth r9, r0\n\tb .Lcore_bench_list_L1\n",
			".Lcore_bench_list_L3:\n\tadds r9, r9, #1\n\tsxth r9, r9\n\tb .Lcore_bench_list_L1\n"},
		{"\tadds r0, r10, #1\n\tuxth r0, r0\n\tuxth r10, r0\n", "\tadds r10, r10, #1\n"},
		{"\tadds r0, r11, #1\n\tuxth r0, r0\n\tuxth r11, r0\n", "\tadds r11, r11, #1\n"},
		{"\tmov r2, r6\n\tldr r12, [r7]\n\tldr r0, [r12, #4]\n\tldrsh r1, [r0]\n\tubfx r12, r1, #8, #1\n\tadds r0, r2, r12\n\tuxth r0, r0\n\tuxth r6, r0\n",
			"\tldr r12, [r7]\n\tldr r0, [r12, #4]\n\tldrsh r1, [r0]\n\tubfx r12, r1, #8, #1\n\tadds r6, r6, r12\n"},
		{"\tands r0, r0, #1\n\tcmp r0, #0\n\tbne .Lcore_bench_list_L8\n", "\tands r0, r0, #1\n\tbne .Lcore_bench_list_L8\n"},
		{"\tmov r2, r6\n\tldr r0, [r8, #4]\n\tldrsh r1, [r0]\n\tubfx r12, r1, #9, #1\n\tadds r0, r2, r12\n\tuxth r0, r0\n\tuxth r6, r0\n",
			"\tldr r0, [r8, #4]\n\tldrsh r1, [r0]\n\tubfx r12, r1, #9, #1\n\tadds r6, r6, r12\n"},
		{"\tldr r0, [sp, #28]\n\tldrsh r0, [r0]\n\tcmp r0, #0\n\tbge .Lcore_bench_list_L12\n", "\tldrsh r0, [sp, #38]\n\tcmp r0, #0\n\tbge .Lcore_bench_list_L12\n"},
		{"\tldr r0, [sp, #32]\n\tldrsh r0, [r0]\n\tadds r0, r0, #1\n\tuxth r0, r0\n\tldr r1, [sp, #32]\n\tstrh r0, [r1]\n",
			"\tldrsh r0, [sp, #38]\n\tadds r0, r0, #1\n\tstrh r0, [sp, #38]\n"},
		{"\tmov r2, r6\n\tmov r0, r10\n\tlsls r12, r0, #2\n\tsubs r0, r12, r11\n\tadds r0, r2, r0\n\tuxth r0, r0\n\tuxth r6, r0\n",
			"\tlsls r12, r10, #2\n\tsubs r0, r12, r11\n\tadds r0, r6, r0\n\tuxth r6, r0\n"},
	}
	for _, p := range pairs {
		s = strings.Replace(s, p[0], p[1], 1)
	}
	return s
}

func TestArmBenchListRewrite(t *testing.T) {
	if got := armOptimizeBenchList(benchListFixture(), true); got != benchListWant() {
		t.Fatalf("bench_list:\n got:\n%s\nwant:\n%s", got, benchListWant())
	}
}

func TestArmBenchListRejectsBadShape(t *testing.T) {
	bad := strings.Replace(benchListFixture(), "\tuxth r9, r0\n", "\tuxth r9, r0\n\tmov r0, #1\n", 1)
	if got := armOptimizeBenchList(bad, true); got != bad {
		t.Fatalf("bad shape must block:\n%s", got)
	}
}

func TestArmBenchListKillSwitch(t *testing.T) {
	t.Setenv("TOSCC_NO_ARMBENCHLIST", "1")
	if got := armOptimizeBenchList(benchListFixture(), true); got != benchListFixture() {
		t.Fatalf("kill switch ignored:\n%s", got)
	}
	if got := armOptimizeBenchList(benchListFixture(), false); got != benchListFixture() {
		t.Fatalf("Thumb-1 must stay unchanged:\n%s", got)
	}
}
