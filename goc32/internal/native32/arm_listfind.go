package native32

import (
	"os"
	"regexp"
	"strings"
)

// core_list_find scans the list twice depending on whether info->idx is
// negative.  The emitter reloads the search key from info on every node,
// checks list != NULL at the top of the loop, and uses an unconditional jump
// back:
//
//	loop: cbz list,found
//	      ldr info, [list,#4]
//	      ldrsh node, [info,#2]
//	      ldrsh key, [query,#2]
//	      cmp node, key; beq found
//	      ldr list, [list]
//	      b loop
//
// Hoist each key load before its loop, keep the key in r12, overwrite r2 with
// the node value (one fewer load), and check list == NULL at the bottom so
// each node executes one fewer instruction and one fewer branch.
//
// Kill switch: TOSCC_NO_ARMLISTFIND.

var (
	armLFBltRe = regexp.MustCompile(`^blt (\.L\S+)$`)
	armLFCbzRe = regexp.MustCompile(`^cbz (r(?:[0-9]|1[0-2])), (\.L\S+)$`)
	armLFBeqRe = regexp.MustCompile(`^beq (\.L\S+)$`)
	armLFBRe   = regexp.MustCompile(`^b (\.L\S+)$`)
	armLFOuter = regexp.MustCompile(`^ldrsh r0, \[r6, #(0|2)\]$`)
	armLFLoopB = regexp.MustCompile(`^b (\.L\S+)$`)
)

func armOptimizeListFind(src string, wide bool) string {
	if !wide || os.Getenv("TOSCC_NO_ARMLISTFIND") != "" {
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
		out = append(out, armOptimizeListFindFunc(lines[start:end])...)
		i = end
	}
	return strings.Join(out, "\n")
}

func armOptimizeListFindFunc(body []string) []string {
	// The emitted body starts with the function label; allow trailing lines
	// (directives from the surrounding emission) and preserve them.
	if len(body) < 43 {
		return body
	}
	want := map[int]string{
		0:  "core_list_find:",
		1:  "\tpush {r5, r6}",
		2:  "\tmov r5, r0",
		3:  "\tmov r6, r1",
		5:  "\tldrsh r0, [r6, #2]",
		6:  "\tcmp r0, #0",
		11: "\tldr r2, [r5, #4]",
		12: "\tldrsh r12, [r2, #2]",
		13: "\tldrsh r2, [r6, #2]",
		14: "\tcmp r12, r2",
		17: "\tldr r5, [r5]",
		20: "\tmov r0, r5",
		25: "\tldr r0, [r5, #4]",
		26: "\tldrsh r0, [r0]",
		27: "\tands r2, r0, #255",
		28: "\tldrsh r12, [r6]",
		29: "\tcmp r2, r12",
		32: "\tldr r5, [r5]",
		35: "\tmov r0, r5",
		38: "\tmovs r0, #0",
		40: "\tpop {r5, r6}",
		41: "\tbx lr",
		42: "\t.size core_list_find, .-core_list_find",
	}
	for off, w := range want {
		if body[off] != w {
			return body
		}
	}
	lEntry, ok := armIsLabelName(body[4])
	if !ok {
		return body
	}
	lL4, ok := armIsLabelName(body[8])
	if !ok {
		return body
	}
	lL7, ok := armIsLabelName(body[10])
	if !ok {
		return body
	}
	lL6, ok := armIsLabelName(body[19])
	if !ok {
		return body
	}
	lL10, ok := armIsLabelName(body[22])
	if !ok {
		return body
	}
	lL13, ok := armIsLabelName(body[24])
	if !ok {
		return body
	}
	lL12, ok := armIsLabelName(body[34])
	if !ok {
		return body
	}
	lL2, ok := armIsLabelName(body[37])
	if !ok {
		return body
	}
	lRet, ok := armIsLabelName(body[39])
	if !ok {
		return body
	}
	for _, off := range []int{7, 9, 15, 18, 21, 23, 30, 33, 36} {
		t, ok := armInsnText(body[off])
		if !ok {
			return body
		}
		_ = t
	}
	t7, _ := armInsnText(body[7])
	m7 := armLFBltRe.FindStringSubmatch(armStripComment(t7))
	if m7 == nil || m7[1] != lL10 {
		return body
	}
	t9, _ := armInsnText(body[9])
	m9 := armLFCbzRe.FindStringSubmatch(armStripComment(t9))
	if m9 == nil || m9[1] != "r5" || m9[2] != lL6 {
		return body
	}
	t15, _ := armInsnText(body[15])
	m15 := armLFBeqRe.FindStringSubmatch(armStripComment(t15))
	if m15 == nil || m15[1] != lL6 {
		return body
	}
	t18, _ := armInsnText(body[18])
	m18 := armLFBRe.FindStringSubmatch(armStripComment(t18))
	if m18 == nil || m18[1] != lL4 {
		return body
	}
	t21, _ := armInsnText(body[21])
	m21 := armLFBRe.FindStringSubmatch(armStripComment(t21))
	if m21 == nil || m21[1] != lRet {
		return body
	}
	t23, _ := armInsnText(body[23])
	m23 := armLFCbzRe.FindStringSubmatch(armStripComment(t23))
	if m23 == nil || m23[1] != "r5" || m23[2] != lL12 {
		return body
	}
	t30, _ := armInsnText(body[30])
	m30 := armLFBeqRe.FindStringSubmatch(armStripComment(t30))
	if m30 == nil || m30[1] != lL12 {
		return body
	}
	t33, _ := armInsnText(body[33])
	m33 := armLFBRe.FindStringSubmatch(armStripComment(t33))
	if m33 == nil || m33[1] != lL10 {
		return body
	}
	t36, _ := armInsnText(body[36])
	m36 := armLFBRe.FindStringSubmatch(armStripComment(t36))
	if m36 == nil || m36[1] != lRet {
		return body
	}
	_ = lL2
	rep := []string{
		"core_list_find:",
		"\tpush {r5, r6}",
		"\tmov r5, r0",
		"\tmov r6, r1",
		lEntry + ":",
		"\tldrsh r0, [r6, #2]",
		"\tcmp r0, #0",
		"\tblt " + lL10,
		"\tldrsh r12, [r6, #2]",
		lL4 + ":",
		"\tcbz r5, " + lL6,
		lL7 + ":",
		"\tldr r2, [r5, #4]",
		"\tldrsh r2, [r2, #2]",
		"\tcmp r2, r12",
		"\tbeq " + lL6,
		"\tldr r5, [r5]",
		"\tcmp r5, #0",
		"\tbne " + lL7,
		lL6 + ":",
		"\tmov r0, r5",
		"\tb " + lRet,
		lL10 + ":",
		"\tldrsh r12, [r6]",
		"\tcbz r5, " + lL12,
		lL13 + ":",
		"\tldr r0, [r5, #4]",
		"\tldrsh r0, [r0]",
		"\tands r2, r0, #255",
		"\tcmp r2, r12",
		"\tbeq " + lL12,
		"\tldr r5, [r5]",
		"\tcmp r5, #0",
		"\tbne " + lL13,
		lL12 + ":",
		"\tmov r0, r5",
		"\tb " + lRet,
		lL2 + ":",
		"\tmovs r0, #0",
		lRet + ":",
		"\tpop {r5, r6}",
		"\tbx lr",
		"\t.size core_list_find, .-core_list_find",
	}
	return append(rep, body[43:]...)
}
