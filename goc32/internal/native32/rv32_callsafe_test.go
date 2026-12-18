package native32

import (
	"strings"
	"testing"
)

func TestRV32CallSafeBlockAllocSavesReg(t *testing.T) {
	ir := `declare i32 @g(i32)
define i32 @f(i32 %x) {
entry:
  %t = mul i32 %x, 3
  %r = call i32 @g(i32 %x)
  %s = add i32 %t, %r
  ret i32 %s
}
`
	m, err := ParseModule(ir)
	if err != nil {
		t.Fatal(err)
	}
	asm, err := EmitRV32(m)
	if err != nil {
		t.Fatal(err)
	}
	found := ""
	for _, r := range []string{"s10", "s11"} {
		if strings.Contains(asm, "\tsw "+r+",") && strings.Contains(asm, "\tlw "+r+",") &&
			strings.Contains(asm, "\tadd "+r+",") {
			found = r
			break
		}
	}
	if found == "" {
		t.Fatalf("no call-safe register saved/restored and used across call:\n%s", asm)
	}
}
