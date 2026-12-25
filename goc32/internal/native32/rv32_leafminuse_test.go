package native32

import (
	"strings"
	"testing"
)

const leafTwoUseIR = `define i32 @f(i32 %x) {
entry:
  %a = alloca i32, align 4
  store i32 %x, ptr %a, align 4
  br label %next
next:
  %v = load i32, ptr %a, align 4
  ret i32 %v
}
`

func TestRV32LeafSingleUseLocalSizeOnly(t *testing.T) {
	m, err := parseModuleRaw(leafTwoUseIR)
	if err != nil {
		t.Fatal(err)
	}
	size, err := EmitRV32Opt(m, EmitOptions{SizeLevel: 2})
	if err != nil {
		t.Fatal(err)
	}
	m2, err := parseModuleRaw(leafTwoUseIR)
	if err != nil {
		t.Fatal(err)
	}
	def, err := EmitRV32Opt(m2, EmitOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(size, "sw a0, 0(sp)") {
		t.Fatalf("size pipeline kept frame-slot local:\n%s", size)
	}
	if !strings.Contains(def, "sw a0, 0(sp)") {
		t.Fatalf("default pipeline changed local allocation:\n%s", def)
	}
}
