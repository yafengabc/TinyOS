package compiler

import (
	"strings"
	"testing"
)

// TestO2HoistsLoopConstants checks that -O2 materializes large non-trivial
// constants used in a loop once at entry instead of once per iteration, and
// that the hoisted code still computes the right value.
func TestO2HoistsLoopConstants(t *testing.T) {
	src := `
unsigned mix(int n) {
    unsigned x = 1;
    for (int i = 0; i < n; i++) x = x * 1103515245u + 12345u;
    return x;
}
int main(void) { return (int)(mix(5) & 255u); }
`
	for _, speed := range []bool{false, true} {
		elf, asm := buildFullCELFSpeed(t, src, speed)
		res, out, err := RunRV32ELFArgs(elf, []string{"prog"})
		if err != nil || res != 50 {
			t.Fatalf("speed=%v res=%d out=%q err=%v\n%s", speed, res, out, err, asm)
		}
		if !speed {
			continue
		}
		fn := asmFunctionText(asm, "main")
		if fn == "" {
			t.Fatalf("missing main in O2 asm:\n%s", asm)
		}
		constLine, branchLine := -1, -1
		for i, line := range strings.Split(fn, "\n") {
			trim := strings.TrimSpace(line)
			if constLine < 0 && strings.Contains(trim, "1103515245") {
				constLine = i
			}
			if branchLine < 0 {
				f := strings.Fields(trim)
				if len(f) > 0 {
					switch f[0] {
					case "beq", "bne", "blt", "bge", "bltu", "bgeu":
						branchLine = i
					}
				}
			}
		}
		if constLine < 0 || branchLine < 0 || constLine > branchLine {
			t.Fatalf("O2 did not hoist loop constant before first branch (const=%d branch=%d):\n%s", constLine, branchLine, fn)
		}
	}
}
