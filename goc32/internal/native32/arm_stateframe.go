package native32

import (
	"os"
	"strings"
)

// core_state_transition is a call-free leaf after ee_isdigit is inlined, but
// the emitter spills the input pointer to [sp,#16] and keeps a 24-byte frame:
//
//	push {r5,r6,r7,r8}
//	sub  sp,#24
//	str  r0,[sp,#16]
//	mov  r7,r1
//	entry: ldr r0,[sp,#16]; ldr r8,[r0]; movs r5,#0
//	...
//	exit:  ldr r1,[sp,#16]; str r8,[r1]; mov r0,r5
//	ret:   add sp,#24; pop {r5,r6,r7,r8}; bx lr
//
// r2 is completely unused.  Keep the input pointer in r2 and drop the frame
// and all four frame instructions.  Guards: no call/blx, no other r2 use, no
// other sp reference, exact prologue/epilogue shape, and the two labels stay
// in place.  The push/pop of four registers still leaves the stack 8-byte
// aligned.
//
// Kill switch: TOSCC_NO_ARMSTATEFRAME.

func armOptimizeStateFrame(src string, wide bool) string {
	if !wide || os.Getenv("TOSCC_NO_ARMSTATEFRAME") != "" {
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
		out = append(out, armOptimizeStateFrameFunc(lines[start:end])...)
		i = end
	}
	return strings.Join(out, "\n")
}

func armOptimizeStateFrameFunc(body []string) []string {
	if len(body) < 15 {
		return body
	}
	if _, ok := armIsLabelName(body[0]); !ok {
		return body
	}
	want := map[int]string{
		1: "\tpush {r5, r6, r7, r8}",
		2: "\tsub sp, #24",
		3: "\tstr r0, [sp, #16]",
		4: "\tmov r7, r1",
		6: "\tldr r0, [sp, #16]",
		7: "\tldr r8, [r0]",
		8: "\tmovs r5, #0",
	}
	for off, w := range want {
		if body[off] != w {
			return body
		}
	}
	lEntry, ok := armIsLabelName(body[5])
	if !ok {
		return body
	}
	// Calls would clobber r2; other r2 uses would conflict with the pointer.
	for _, line := range body {
		t, ok := armInsnText(line)
		if !ok {
			continue
		}
		t = armStripComment(t)
		f := strings.Fields(t)
		if len(f) > 0 && (f[0] == "bl" || f[0] == "blx") {
			return body
		}
		if armRegMentioned([]string{line}, "r2") {
			return body
		}
	}
	// Find the exit epilogue.
	k := -1
	for j := 9; j+7 < len(body); j++ {
		if body[j] != "\tldr r1, [sp, #16]" {
			continue
		}
		if body[j+1] != "\tstr r8, [r1]" || body[j+2] != "\tmov r0, r5" ||
			body[j+4] != "\tadd sp, #24" || body[j+5] != "\tpop {r5, r6, r7, r8}" ||
			body[j+6] != "\tbx lr" {
			continue
		}
		if _, ok := armIsLabelName(body[j-1]); !ok {
			continue
		}
		if _, ok := armIsLabelName(body[j+3]); !ok {
			continue
		}
		k = j
		break
	}
	if k < 0 {
		return body
	}
	lExit, _ := armIsLabelName(body[k-1])
	lRet, _ := armIsLabelName(body[k+3])
	allowedSP := map[int]bool{2: true, 3: true, 6: true, k: true, k + 4: true}
	for j, line := range body {
		t, ok := armInsnText(line)
		if !ok {
			continue
		}
		if armTokenIndex(armStripComment(t), "sp") >= 0 && !allowedSP[j] {
			return body
		}
	}
	out := make([]string, 0, len(body)-4)
	out = append(out, body[:1]...)
	out = append(out,
		"\tpush {r5, r6, r7, r8}",
		"\tmov r2, r0",
		"\tmov r7, r1",
		lEntry+":",
		"\tldr r8, [r2]",
		"\tmovs r5, #0",
	)
	out = append(out, body[9:k-1]...)
	out = append(out,
		lExit+":",
		"\tstr r8, [r2]",
		"\tmov r0, r5",
		lRet+":",
		"\tpop {r5, r6, r7, r8}",
		"\tbx lr",
	)
	out = append(out, body[k+7:]...)
	return out
}
