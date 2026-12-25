package native32

import (
	"strings"
	"testing"
)

const rv32SwitchTableIR = `define i32 @f(i32 %x) {
entry:
  switch i32 %x, label %def [ i32 0, label %c0 i32 1, label %c1 i32 2, label %c2 i32 3, label %c3 i32 4, label %c4 i32 5, label %c5 i32 6, label %c6 i32 7, label %c7 i32 8, label %c8 i32 9, label %c9 i32 10, label %c10 i32 11, label %c11 ]
c0:
  ret i32 0
c1:
  ret i32 1
c2:
  ret i32 2
c3:
  ret i32 3
c4:
  ret i32 4
c5:
  ret i32 5
c6:
  ret i32 6
c7:
  ret i32 7
c8:
  ret i32 8
c9:
  ret i32 9
c10:
  ret i32 10
c11:
  ret i32 11
def:
  ret i32 99
}
`

func TestRV32SwitchTableSizeOnly(t *testing.T) {
	m, err := parseModuleRaw(rv32SwitchTableIR)
	if err != nil {
		t.Fatal(err)
	}
	asm, err := EmitRV32Opt(m, EmitOptions{SizeLevel: 2})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(asm, "\tjalr zero, t3, 0\n") || strings.Count(asm, "\t.rvtblword ") != 12 {
		t.Fatalf("size-mode switch did not emit a 12-entry table:\n%s", asm)
	}
	m2, err := parseModuleRaw(rv32SwitchTableIR)
	if err != nil {
		t.Fatal(err)
	}
	asm2, err := EmitRV32Opt(m2, EmitOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(asm2, ".rvtblword") {
		t.Fatalf("default pipeline emitted a jump table:\n%s", asm2)
	}
}
