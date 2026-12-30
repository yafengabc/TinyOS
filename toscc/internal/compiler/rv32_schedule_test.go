package compiler

import (
	"strings"
	"testing"
)

// TestRV32SinkPostfixIncrementForPhiCoalescing covers the late pre-allocation
// ALU sinking pass: the postfix pointer increments in a byte-copy loop are
// moved past the load/store so the old pointer and incremented value can share
// a register, removing the per-iteration moves and back-edge jump.
func TestRV32SinkPostfixIncrementForPhiCoalescing(t *testing.T) {
	const loopSrc = `
char *copy_loop(char *dst, const char *src) {
    char *d = dst;
    while ((*d++ = *src++))
        ;
    return dst;
}
`
	const src = loopSrc + `
int main(void) {
    char a[8], b[8];
    b[0] = 'h'; b[1] = 'i'; b[2] = 0;
    if (copy_loop(a, b) != a) return 1;
    if (a[0] != 'h' || a[1] != 'i' || a[2] != 0) return 2;
    return 0;
}
`
	for _, speed := range []bool{false, true} {
		m, err := CompileForBackendTargetOptionsSpeed(loopSrc, "rv32", true, speed)
		if err != nil {
			t.Fatalf("speed=%v compile: %v", speed, err)
		}
		asm, _, err := EmitRV32Opts(m, RV32Options{Compressed: true, Speed: speed})
		if err != nil {
			t.Fatalf("speed=%v emit: %v", speed, err)
		}
		body := asmFunctionText(asm, "copy_loop")
		if body == "" {
			t.Fatalf("speed=%v copy_loop missing from asm:\n%s", speed, asm)
		}
		if strings.Contains(body, "\tj ") {
			t.Fatalf("speed=%v loop still has a back-edge jump:\n%s", speed, body)
		}
		if n := strings.Count(body, "\tmv "); n > 1 {
			t.Fatalf("speed=%v loop still has %d moves, want at most the entry copy:\n%s", speed, n, body)
		}

		elf, asm := buildFullCELFSpeed(t, src, speed)
		res, out, err := RunRV32ELFArgs(elf, []string{"prog"})
		if err != nil || res != 0 {
			t.Fatalf("speed=%v runtime res=%d out=%q err=%v\n%s", speed, res, out, err, asm)
		}
	}
}
