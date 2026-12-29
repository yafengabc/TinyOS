package compiler

import (
	"strings"
	"testing"
)

func asmFunctionText(asm, name string) string {
	start := strings.Index(asm, "\n"+name+":\n")
	if start < 0 {
		return ""
	}
	rest := asm[start:]
	end := strings.Index(rest, ".size "+name+",")
	if end < 0 {
		return rest
	}
	return rest[:end]
}

// TestTinyOSSharedStaticBaseO2 checks that -O2 lets static non-address-taken
// helpers inherit the translation unit's tp/gp base from their caller, while
// main/exported/address-taken entries still install and save/restore it.
func TestTinyOSSharedStaticBaseO2(t *testing.T) {
	src := `
int g;
static int helper(int x) {
    int s = g;
    s = s + x;
    if (x & 1) s = s + 3;
    g = s;
    return s;
}
static int cb(int x) {
    return g + x;
}
int (*volatile fpcb)(int) = cb;
int main(int argc, char **argv) {
    (void)argv;
    int a = argc;
    return helper(a) + helper(a + 1) + helper(a + 2);
}
`
	m, err := CompileForBackendTargetOptionsSpeed(src, "rv32", false, true)
	if err != nil {
		t.Fatalf("compile: %v", err)
	}
	asm, _, err := EmitRV32Opts(m, RV32Options{Compressed: false, TinyOSPIE: true, Speed: true})
	if err != nil {
		t.Fatalf("emit: %v", err)
	}
	mainFn := asmFunctionText(asm, "main")
	helper := asmFunctionText(asm, "helper")
	cb := asmFunctionText(asm, "cb")
	if mainFn == "" || helper == "" || cb == "" {
		t.Fatalf("missing function in asm:\n%s", asm)
	}
	base := "tp"
	if strings.Contains(mainFn, "auipc gp,") {
		base = "gp"
	}
	if !strings.Contains(mainFn, "auipc "+base+",") || !strings.Contains(mainFn, "sw "+base+",") {
		t.Fatalf("main entry lost TinyOSPIE %s setup:\n%s", base, mainFn)
	}
	if !strings.Contains(helper, base) {
		t.Fatalf("static helper does not use inherited %s base:\n%s", base, helper)
	}
	if strings.Contains(helper, "auipc "+base+",") || strings.Contains(helper, "sw "+base+",") {
		t.Fatalf("static helper still installs/saves %s base under -O2:\n%s", base, helper)
	}
	if !strings.Contains(cb, "auipc "+base+",") || !strings.Contains(cb, "sw "+base+",") {
		t.Fatalf("address-taken static callback lost TinyOSPIE %s setup:\n%s", base, cb)
	}
}
