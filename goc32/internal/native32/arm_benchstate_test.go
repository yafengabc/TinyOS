package native32

import (
	"strings"
	"testing"
)

func benchStateFixture() string {
	return strings.Join([]string{
		"core_bench_state:",
		"\tpush {r4, r5, r6, r7, r8, r9, r10, r11, lr}",
		"\tsub sp, #124",
		".Lcore_bench_state_entry:",
		"\tadd r0, sp, #48",
		"\tadd r0, sp, #84",
		"\tadd r0, sp, #4",
		"\tmovs r5, #0",
		".Lcore_bench_state_L5:",
		"\tadd r0, sp, #4",
		"\tadd r1, sp, #84",
		"\tbl core_state_transition",
		"\tmov r10, r0",
		"\tadd r0, sp, #48",
		"\tadds r4, r0, r10, lsl #2",
		"\tldr r0, [r4]",
		"\tadds r0, r0, #1",
		"\tstr r0, [r4]",
		"\tb .Lcore_bench_state_L5",
		".Lcore_bench_state_L13:",
		"\tadd r0, sp, #4",
		"\tadd r1, sp, #84",
		"\tbl core_state_transition",
		"\tmov r11, r0",
		"\tadd r0, sp, #48",
		"\tadds r4, r0, r11, lsl #2",
		"\tldr r0, [r4]",
		"\tadds r0, r0, #1",
		"\tstr r0, [r4]",
		"\tb .Lcore_bench_state_L13",
		"\tadd sp, #124",
		"\tpop {r4, r5, r6, r7, r8, r9, r10, r11, pc}",
		"\t.size core_bench_state, .-core_bench_state",
	}, "\n")
}

func benchStateWant() string {
	s := benchStateFixture()
	s = strings.Replace(s,
		".Lcore_bench_state_entry:\n\tadd r0, sp, #48\n\tadd r0, sp, #84\n\tadd r0, sp, #4\n",
		".Lcore_bench_state_entry:\n\tadd r10, sp, #48\n\tadd r11, sp, #84\n", 1)
	s = strings.Replace(s,
		"\tadd r0, sp, #4\n\tadd r1, sp, #84\n\tbl core_state_transition\n\tmov r10, r0\n\tadd r0, sp, #48\n\tadds r4, r0, r10, lsl #2\n\tldr r0, [r4]\n\tadds r0, r0, #1\n\tstr r0, [r4]\n",
		"\tadd r0, sp, #4\n\tmov r1, r11\n\tbl core_state_transition\n\tadds r4, r10, r0, lsl #2\n\tldr r0, [r4]\n\tadds r0, r0, #1\n\tstr r0, [r4]\n", 1)
	s = strings.Replace(s,
		"\tadd r0, sp, #4\n\tadd r1, sp, #84\n\tbl core_state_transition\n\tmov r11, r0\n\tadd r0, sp, #48\n\tadds r4, r0, r11, lsl #2\n\tldr r0, [r4]\n\tadds r0, r0, #1\n\tstr r0, [r4]\n",
		"\tadd r0, sp, #4\n\tmov r1, r11\n\tbl core_state_transition\n\tadds r4, r10, r0, lsl #2\n\tldr r0, [r4]\n\tadds r0, r0, #1\n\tstr r0, [r4]\n", 1)
	return s
}

func TestArmBenchStateRewrite(t *testing.T) {
	if got := armOptimizeBenchState(benchStateFixture(), true); got != benchStateWant() {
		t.Fatalf("bench_state:\n got:\n%s\nwant:\n%s", got, benchStateWant())
	}
}

func TestArmBenchStateRejectsIncomplete(t *testing.T) {
	bad := strings.Replace(benchStateFixture(), "\tadd r1, sp, #84\n\tbl core_state_transition\n\tmov r11, r0", "\tadd r1, sp, #84\n\tbl core_state_transition\n\tmov r12, r0", 1)
	if got := armOptimizeBenchState(bad, true); got != bad {
		t.Fatalf("incomplete shape must block:\n%s", got)
	}
}

func TestArmBenchStateKillSwitch(t *testing.T) {
	t.Setenv("TOSCC_NO_ARMBENCHSTATE", "1")
	if got := armOptimizeBenchState(benchStateFixture(), true); got != benchStateFixture() {
		t.Fatalf("kill switch ignored:\n%s", got)
	}
	if got := armOptimizeBenchState(benchStateFixture(), false); got != benchStateFixture() {
		t.Fatalf("Thumb-1 must stay unchanged:\n%s", got)
	}
}
