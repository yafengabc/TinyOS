package native32

import (
	"fmt"
	"strings"
)

// Inline-assembly subset (first step): an opaque no-operand template emitted
// verbatim into the function prologue/epilogue text.  The IR front end lowers
// a basic statement to a call to @llvm.goc.inlineasm with a pointer to an
// interned byte global; the call form makes every existing IR pass (liveness,
// block allocation, DSE, CSE, tail-call analysis) treat the site as an opaque
// side-effecting call.  The emitters look the global's bytes up and write
// them between two comment markers.  Functions containing either marker skip
// the assembly peephole passes so the user's instructions are never folded,
// reordered or renamed; a later extension can relax this once operand/clobber
// semantics are tracked.

const (
	inlineAsmBegin = "# goc32 inline-asm begin"
	inlineAsmEnd   = "# goc32 inline-asm end"
)

func funcHasInlineAsm(f *Func) bool {
	for _, blk := range f.Blocks {
		for _, in := range blk.Insts {
			if in.Op == "call" && in.Callee == "llvm.goc.inlineasm" {
				return true
			}
		}
	}
	return false
}

func inlineAsmTemplate(m *Module, v Value) (string, error) {
	if v.Kind != VGlobal || v.Name == "" {
		return "", fmt.Errorf("inline asm template operand is not a global")
	}
	if m != nil {
		for _, g := range m.Globals {
			if g.Name != v.Name {
				continue
			}
			if g.Init.Kind != VBytes {
				return "", fmt.Errorf("inline asm template %s is not a byte string", v.Name)
			}
			return string(g.Init.B), nil
		}
	}
	return "", fmt.Errorf("inline asm template global @%s not found", v.Name)
}

func writeInlineAsm(b *strings.Builder, tmpl string) {
	b.WriteString("\t" + inlineAsmBegin + "\n")
	tmpl = strings.ReplaceAll(tmpl, "\r\n", "\n")
	b.WriteString(tmpl)
	if !strings.HasSuffix(tmpl, "\n") {
		b.WriteByte('\n')
	}
	b.WriteString("\t" + inlineAsmEnd + "\n")
}

func hasInlineAsmMarker(s string) bool { return strings.Contains(s, inlineAsmBegin) }
