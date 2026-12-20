package gocl

import (
	"strings"
	"testing"
)

func TestInlineAsmMSVCBlockLowersToIntrinsic(t *testing.T) {
	ir := translateTestIR(t, `
void f(void) {
    __asm { nop }
    __asm { nop
            nop }
}
int main(void) { f(); return 0; }
`)
	if !strings.Contains(ir, "declare void @llvm.goc.inlineasm(ptr)") {
		t.Fatalf("missing inline asm intrinsic declaration:\n%s", ir)
	}
	if strings.Count(ir, "call void @llvm.goc.inlineasm(ptr @.str.") != 2 {
		t.Fatalf("expected two inline asm calls:\n%s", ir)
	}
	if !strings.Contains(ir, `c" nop "`) || !strings.Contains(ir, `c" nop\0A            nop "`) {
		t.Fatalf("asm block text not preserved as exact bytes:\n%s", ir)
	}
}
