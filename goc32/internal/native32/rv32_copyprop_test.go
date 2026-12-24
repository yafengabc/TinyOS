package native32

import (
	"strings"
	"testing"
)

// A pointer that already lives in a register is copied before each memory
// operation.  When every read of the copy happens inside one block and the
// register is a block-local temporary, all of them can name the original.
func TestFoldMultiUseCopiesRenamesEveryRead(t *testing.T) {
	out := peepholeRV32(funcText(
		"\tmv a5, a7\n" +
			"\tlbu a4, 0(a5)\n" +
			"\txor a4, a4, s7\n" +
			"\tsb a4, 0(a5)\n" +
			"\tret\n"))
	if strings.Contains(out, "mv a5, a7") {
		t.Fatalf("multi-use copy survived:\n%s", out)
	}
	if strings.Contains(out, "0(a5)") {
		t.Fatalf("read not renamed:\n%s", out)
	}
	if !strings.Contains(out, "lbu a4, 0(a7)") || !strings.Contains(out, "sb a4, 0(a7)") {
		t.Fatalf("reads not retargeted at the source register:\n%s", out)
	}
}

// a0 carries the return value across ret; the copy into it must stay even
// when its explicit readers have all been rewritten.
func TestFoldMultiUseCopiesKeepsReturnValueCopy(t *testing.T) {
	out := peepholeRV32(funcText(
		"\tmv a0, a7\n" +
			"\tlbu a4, 0(a0)\n" +
			"\txor a4, a4, s7\n" +
			"\tsb a4, 0(a0)\n" +
			"\tret\n"))
	if !strings.Contains(out, "mv a0, a7") {
		t.Fatalf("dropped the return-value copy:\n%s", out)
	}
}

// The copy stays when the source is rewritten before the second read.
func TestFoldMultiUseCopiesKeepsCopyWhenSourceWritten(t *testing.T) {
	out := peepholeRV32(funcText(
		"\tmv a0, a7\n" +
			"\tlbu a4, 0(a0)\n" +
			"\tmv a7, s1\n" +
			"\tsb a4, 0(a0)\n" +
			"\tret\n"))
	if !strings.Contains(out, "sb a4, 0(a0)") {
		t.Fatalf("read renamed although the source changed:\n%s", out)
	}
}

// A callee-saved destination may be live past the block, so the copy stays.
func TestFoldMultiUseCopiesKeepsCalleeSavedCopy(t *testing.T) {
	out := peepholeRV32(funcText(
		"\tmv s2, s7\n" +
			"\tlbu a4, 0(s2)\n" +
			"\txor a4, a4, s7\n" +
			"\tsb a4, 0(s2)\n" +
			"\tret\n"))
	if !strings.Contains(out, "sb a4, 0(s2)") {
		t.Fatalf("copy of a callee-saved value was renamed:\n%s", out)
	}
}
