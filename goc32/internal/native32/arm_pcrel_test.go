package native32

import (
	"strings"
	"testing"
)

func TestARMGlobalAddressPCRELSizeOnly(t *testing.T) {
	src := `@G = global i32 0
define ptr @f() {
entry:
  ret ptr @G
}
`
	m, err := parseModuleRaw(src)
	if err != nil {
		t.Fatal(err)
	}
	size, err := EmitARMOpt(m, "cortex-m33", EmitOptions{SizeLevel: 2})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(size, "ldrpc ") {
		t.Fatalf("size pipeline did not use PC-relative symbol load:\n%s", size)
	}
	m2, err := parseModuleRaw(src)
	if err != nil {
		t.Fatal(err)
	}
	def, err := EmitARMOpt(m2, "cortex-m33", EmitOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(def, "ldrpc ") {
		t.Fatalf("default pipeline changed symbol load codegen:\n%s", def)
	}
}
