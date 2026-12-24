package native32

import (
	"os"
	"strings"
)

// The pre-sort loop in core_bench_list reloads pointer temporaries and
// truncates 16-bit counters on every iteration.  The loop counter stays
// sign-extended in r9, positive counters stay plain 32-bit integers (bounded
// by signed find_num <= 32767), info fields live directly at sp+36/38, and
// redundant intermediate extends/pointer reloads are dropped.
//
// Kill switch: TOSCC_NO_ARMBENCHLIST.

func armOptimizeBenchList(src string, wide bool) string {
	if !wide || os.Getenv("TOSCC_NO_ARMBENCHLIST") != "" {
		return src
	}
	lines := strings.Split(src, "\n")
	out := make([]string, 0, len(lines))
	for i := 0; i < len(lines); {
		start, end, ok := rv32FuncRange(lines, i)
		if !ok {
			out = append(out, lines[i])
			i++
			continue
		}
		body := strings.Join(lines[start:end], "\n")
		if strings.HasPrefix(body, "core_bench_list:\n") {
			if nb, ok := armRewriteBenchList(body); ok {
				out = append(out, strings.Split(nb, "\n")...)
				i = end
				continue
			}
		}
		out = append(out, lines[start:end]...)
		i = end
	}
	return strings.Join(out, "\n")
}

func armRewriteBenchList(body string) (string, bool) {
	type repl struct{ old, new string }
	reps := []repl{
		{".Lcore_bench_list_L1:\n\tsxth r0, r9\n\tcmp r0, r4\n\tbge .Lcore_bench_list_L4\n.Lcore_bench_list_L2:\n\tsxth r0, r9\n\tands r0, r0, #255\n", ".Lcore_bench_list_L1:\n\tcmp r9, r4\n\tbge .Lcore_bench_list_L4\n.Lcore_bench_list_L2:\n\tands r0, r9, #255\n"},
		{".Lcore_bench_list_L3:\n\tsxth r0, r9\n\tadds r0, r0, #1\n\tuxth r0, r0\n\tuxth r9, r0\n\tb .Lcore_bench_list_L1\n", ".Lcore_bench_list_L3:\n\tadds r9, r9, #1\n\tsxth r9, r9\n\tb .Lcore_bench_list_L1\n"},
		{"\tadds r0, r10, #1\n\tuxth r0, r0\n\tuxth r10, r0\n", "\tadds r10, r10, #1\n"},
		{"\tadds r0, r11, #1\n\tuxth r0, r0\n\tuxth r11, r0\n", "\tadds r11, r11, #1\n"},
		{"\tmov r2, r6\n\tldr r12, [r7]\n\tldr r0, [r12, #4]\n\tldrsh r1, [r0]\n\tubfx r12, r1, #8, #1\n\tadds r0, r2, r12\n\tuxth r0, r0\n\tuxth r6, r0\n", "\tldr r12, [r7]\n\tldr r0, [r12, #4]\n\tldrsh r1, [r0]\n\tubfx r12, r1, #8, #1\n\tadds r6, r6, r12\n"},
		{"\tands r0, r0, #1\n\tcmp r0, #0\n\tbne .Lcore_bench_list_L8\n", "\tands r0, r0, #1\n\tbne .Lcore_bench_list_L8\n"},
		{"\tmov r2, r6\n\tldr r0, [r8, #4]\n\tldrsh r1, [r0]\n\tubfx r12, r1, #9, #1\n\tadds r0, r2, r12\n\tuxth r0, r0\n\tuxth r6, r0\n", "\tldr r0, [r8, #4]\n\tldrsh r1, [r0]\n\tubfx r12, r1, #9, #1\n\tadds r6, r6, r12\n"},
		{"\tldr r0, [sp, #28]\n\tldrsh r0, [r0]\n\tcmp r0, #0\n\tbge .Lcore_bench_list_L12\n", "\tldrsh r0, [sp, #38]\n\tcmp r0, #0\n\tbge .Lcore_bench_list_L12\n"},
		{"\tldr r0, [sp, #32]\n\tldrsh r0, [r0]\n\tadds r0, r0, #1\n\tuxth r0, r0\n\tldr r1, [sp, #32]\n\tstrh r0, [r1]\n", "\tldrsh r0, [sp, #38]\n\tadds r0, r0, #1\n\tstrh r0, [sp, #38]\n"},
		{"\tmov r2, r6\n\tmov r0, r10\n\tlsls r12, r0, #2\n\tsubs r0, r12, r11\n\tadds r0, r2, r0\n\tuxth r0, r0\n\tuxth r6, r0\n", "\tlsls r12, r10, #2\n\tsubs r0, r12, r11\n\tadds r0, r6, r0\n\tuxth r6, r0\n"},
	}
	for _, r := range reps {
		if strings.Count(body, r.old) != 1 {
			return body, false
		}
		body = strings.Replace(body, r.old, r.new, 1)
	}
	return body, true
}
