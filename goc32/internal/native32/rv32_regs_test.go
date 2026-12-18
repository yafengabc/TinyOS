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
	b.WriteString("  br label %loop\nloop:\n")
	for i := 0; i < 10; i++ {
		fmt.Fprintf(&b, "  %%l%d = load i32, ptr %%a%d, align 4\n", i, i)
		fmt.Fprintf(&b, "  %%u%d = add i32 %%l%d, %%x\n", i, i)
		fmt.Fprintf(&b, "  store i32 %%u%d, ptr %%a%d, align 4\n", i, i)
	}
	fmt.Fprintf(&b, "  %%c = icmp ne i32 %%x, 0\n")
	b.WriteString("  br i1 %c, label %latch, label %done\n")
	b.WriteString("latch:\n")
	for i := 0; i < 10; i++ {
		fmt.Fprintf(&b, "  %%m%d = load i32, ptr %%a%d, align 4\n", i, i)
		fmt.Fprintf(&b, "  %%s%d = add i32 %%l%d, %%m%d\n", i, i, i)
		fmt.Fprintf(&b, "  store i32 %%s%d, ptr %%a%d, align 4\n", i, i)
	}
	b.WriteString("  br label %loop\ndone:\n  ret i32 %l0\n}\n")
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
