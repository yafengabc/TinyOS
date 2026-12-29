package compiler

import (
	"strings"
	"testing"
)

func TestOutlineHelpersHaveOwnSections(t *testing.T) {
	// Repeated straight-line blocks must move to a dedicated .text.rvout
	// section so --gc-sections can drop an unused helper without keeping the
	// function section it happens to follow.
	var code strings.Builder
	for i := 0; i < 4; i++ {
		code.WriteString("\t.section .text.fn")
		code.WriteByte(byte('0' + i))
		code.WriteString(",\"ax\",@progbits\n")
		code.WriteString("\t.type fn")
		code.WriteByte(byte('0' + i))
		code.WriteString(", @function\nfn")
		code.WriteByte(byte('0' + i))
		code.WriteString(":\n")
		code.WriteString("\tli a0, 1\n\tli a1, 2\n\tli a2, 3\n")
		code.WriteString("\tadd a0, a0, a1\n\tsub a1, a1, a2\n\txor a2, a2, a0\n")
		code.WriteString("\tret\n")
	}
	out := outlineRepeatedStraightLine(code.String())
	if !strings.Contains(out, ".section .text.rvout.seq") {
		t.Fatalf("outlined helper missing dedicated section:\n%s", out)
	}
	if !strings.Contains(out, "\tjr t3\n") || !strings.Contains(out, "\tjal t3, .Loutseq") {
		t.Fatalf("expected jal t3 / jr t3 outline pair:\n%s", out)
	}

	// Prologue/epilogue helpers follow the same rule.
	pro := strings.Repeat("\tsw s0, 4(sp)\n", 5)
	var seq strings.Builder
	for i := 0; i < 2; i++ {
		seq.WriteString("\t.section .text.p")
		seq.WriteByte(byte('0' + i))
		seq.WriteString(",\"ax\",@progbits\np")
		seq.WriteByte(byte('0' + i))
		seq.WriteString(":\n# __RV_PRO_BEGIN\n")
		seq.WriteString(pro)
		seq.WriteString("# __RV_PRO_END\n\tret\n")
	}
	out = outlineFunctionSequences(seq.String())
	if !strings.Contains(out, ".section .text.rvout.pro") {
		t.Fatalf("outlined prologue helper missing dedicated section:\n%s", out)
	}
}
