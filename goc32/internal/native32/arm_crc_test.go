package native32

import (
	"strings"
	"testing"
)

// armCrcBitLoopSrc is the shape native32 emits for CoreMark's crcu8: the loop
// constants 0x4002 (16386) and 0x7FFF (32767) plus the eight-iteration count.
const armCrcBitLoopSrc = "\t.globl crcu8\n" +
	"\t.type crcu8,%function\n" +
	"\t.thumb_func\n" +
	"crcu8:\n" +
	"\tpush {r5, r6, r7}\n" +
	"\tmovw r1, #16386\n" +
	"\tmovw r8, #32767\n" +
	"\tcmp r7, #8\n" +
	"\tblt .Lcrcu8_L2\n" +
	"\tbx lr\n" +
	"\t.size crcu8, .-crcu8\n"

func TestArmCrcTableIdiomRewrites(t *testing.T) {
	out, ok := armCrcTableIdiom(armCrcBitLoopSrc)
	if !ok {
		t.Fatal("bit loop not recognised")
	}
	if strings.Contains(out, "16386") || strings.Contains(out, "32767") {
		t.Errorf("loop constants survived:\n%s", out)
	}
	if strings.Contains(out, "push") || strings.Contains(out, "pop") {
		t.Errorf("prologue survived:\n%s", out)
	}
	for _, want := range []string{
		"\tldr r3, =" + rv32CrcTableLabel,
		"\tldrh r2, [r3, r2, lsl #1]",
		"\tlsrs r1, r1, #8",
		"\teors r0, r2, r1",
		"\tbx lr",
		"\t.size crcu8, .-crcu8",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	// The table symbol must appear exactly once as a load, not as a definition:
	// definition is the emitter's job (rv32EmitCrcTable).
	if n := strings.Count(out, rv32CrcTableLabel+":"); n != 0 {
		t.Errorf("function text defines the table %d time(s)", n)
	}
}

func TestArmCrcTableIdiomSkipsNonLeaf(t *testing.T) {
	src := strings.Replace(armCrcBitLoopSrc, "\tcmp r7, #8\n", "\tcmp r7, #8\n\tbl crcu8\n", 1)
	if _, ok := armCrcTableIdiom(src); ok {
		t.Fatal("rewrote a function that calls out: BX LR would return to the call site")
	}
}

func TestArmCrcTableIdiomSkipsSavedLR(t *testing.T) {
	src := strings.Replace(armCrcBitLoopSrc, "\tpush {r5, r6, r7}\n", "\tpush {r5, r6, r7, lr}\n", 1)
	if _, ok := armCrcTableIdiom(src); ok {
		t.Fatal("rewrote a function whose LR lives in the pushed block")
	}
}

func TestArmCrcTableIdiomSkipsOtherFunctions(t *testing.T) {
	src := "\t.globl add\n\t.type add,%function\n\t.thumb_func\nadd:\n" +
		"\tadds r0, r0, r1\n\tbx lr\n\t.size add, .-add\n"
	out, ok := armCrcTableIdiom(src)
	if ok || out != src {
		t.Fatal("rewrote a function without the bit loop")
	}
}

func TestArmCrcTableIdiomEnvOff(t *testing.T) {
	t.Setenv("TOSCC_NO_CRCTABLE", "1")
	if _, ok := armCrcTableIdiom(armCrcBitLoopSrc); ok {
		t.Fatal("TOSCC_NO_CRCTABLE did not disable the rewrite")
	}
}
