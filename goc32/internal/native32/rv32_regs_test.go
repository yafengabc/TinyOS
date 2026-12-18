package native32

import (
	"fmt"
	"strings"
	"testing"
)

func TestRV32UsesAllCalleeSavedRegs(t *testing.T) {
	var b strings.Builder
	b.WriteString("define i32 @f(i32 %x) {\nentry:\n")
	for i := 0; i < 10; i++ {
		fmt.Fprintf(&b, "  %%a%d = alloca i32, align 4\n", i)
	}
	for i := 0; i < 10; i++ {
		fmt.Fprintf(&b, "  store i32 %d, ptr %%a%d, align 4\n", i+1, i)
	}
	b.WriteString("  %sum = add i32 0, 0\n")
	for round := 0; round < 3; round++ {
		for i := 0; i < 10; i++ {
			fmt.Fprintf(&b, "  %%l%d_%d = load i32, ptr %%a%d, align 4\n", round, i, i)
			fmt.Fprintf(&b, "  %%s%d_%d = add i32 %%sum, %%l%d_%d\n", round, i, round, i)
			fmt.Fprintf(&b, "  %%sum = add i32 %%s%d_%d, 0\n", round, i)
		}
	}
	b.WriteString("  ret i32 %sum\n}\n")
	m, err := ParseModule(b.String())
	if err != nil {
		t.Fatal(err)
	}
	asm, err := EmitRV32(m)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(asm, "sw s9,") || !strings.Contains(asm, "lw s9,") {
		t.Fatalf("RV32 did not use the upper callee-saved registers:\n%s", asm)
	}
}
