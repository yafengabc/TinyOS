package native32

import (
	"reflect"
	"strings"
	"testing"
)

func TestArmPoolDSELargeFrameScratch(t *testing.T) {
	// r4 holds a large-frame address outside the pool; the dead pool store can
	// still be removed.
	src := strings.Join([]string{
		"f:",
		"\tstr r0, [sp, #16]",
		"\tmovw r4, #8192",
		"\tadd r4, sp",
		"\tstr r1, [r4]",
		"\tbx lr",
	}, "\n")
	got := armPoolDSESize(src, 16, 20)
	if strings.Contains(got, "[sp, #16]") {
		t.Fatalf("dead pool store kept with known outside-pool r4:\n%s", got)
	}
	if !strings.Contains(got, "\tstr r1, [r4]") {
		t.Fatalf("lost r4 store:\n%s", got)
	}
}

func TestArmPoolDSELargeFrameImmediateAdd(t *testing.T) {
	src := strings.Join([]string{
		"f:",
		"\tstr r0, [sp, #16]",
		"\tadd r5, sp, #8192",
		"\tstr r1, [r5]",
		"\tbx lr",
	}, "\n")
	got := armPoolDSESize(src, 16, 20)
	if strings.Contains(got, "[sp, #16]") {
		t.Fatalf("dead pool store kept with outside-pool add:\n%s", got)
	}
}

func TestArmPoolDSEBailsOnUnknownR4(t *testing.T) {
	src := strings.Join([]string{
		"f:",
		"\tmov r4, r0",
		"\tstr r1, [r4]",
		"\tstr r0, [sp, #16]",
		"\tbx lr",
	}, "\n")
	if got := armPoolDSESize(src, 16, 20); got != src {
		t.Fatalf("unknown r4 access must keep source:\n%s", got)
	}
}

func TestArmPoolDSEBailsOnR4IntoPool(t *testing.T) {
	src := strings.Join([]string{
		"f:",
		"\tmovw r4, #16",
		"\tadd r4, sp",
		"\tstr r1, [r4]",
		"\tstr r0, [sp, #16]",
		"\tbx lr",
	}, "\n")
	if got := armPoolDSESize(src, 16, 20); got != src {
		t.Fatalf("r4 pointing into pool must keep source:\n%s", got)
	}
}

func TestArmDropDeadAlu(t *testing.T) {
	in := []string{
		"f:",
		"\tadd r0, r1, #4",
		"\tmov r0, r2",
		"\tstr r0, [sp, #4]",
		"\tret",
	}
	want := []string{
		"f:",
		"\tmov r0, r2",
		"\tstr r0, [sp, #4]",
		"\tret",
	}
	if got := strings.Split(armDropDeadAlu(strings.Join(in, "\n")), "\n"); !reflect.DeepEqual(got, want) {
		t.Fatalf("armDropDeadAlu:\n got %q\nwant %q", got, want)
	}
}

func TestArmDropDeadAluKeepsLive(t *testing.T) {
	src := strings.Join([]string{
		"f:",
		"\tadd r0, r1, #4",
		"\tstr r0, [sp, #4]",
		"\tret",
	}, "\n")
	if got := armDropDeadAlu(src); got != src {
		t.Fatalf("dropped live ALU:\n%s", got)
	}
}

func TestArmDropDeadAluKeepsMovwBeforeMovt(t *testing.T) {
	src := strings.Join([]string{
		"f:",
		"\tmovw r0, #1",
		"\tmovt r0, #2",
		"\tret",
	}, "\n")
	if got := armDropDeadAlu(src); got != src {
		t.Fatalf("dropped movw feeding movt:\n%s", got)
	}
}

func TestArmDropDeadAluKeepsBeforePushList(t *testing.T) {
	src := strings.Join([]string{
		"f:",
		"\tadd r4, r0, #1",
		"\tpush {r4, lr}",
		"\tret",
	}, "\n")
	if got := armDropDeadAlu(src); got != src {
		t.Fatalf("dropped ALU read by push list:\n%s", got)
	}
}

func TestArmDropDeadAluStopsAtBranch(t *testing.T) {
	src := strings.Join([]string{
		"f:",
		"\tadd r0, r0, #1",
		"\tbeq .L1",
		"\tmov r0, r2",
		".L1:",
		"\tret",
	}, "\n")
	if got := armDropDeadAlu(src); got != src {
		t.Fatalf("dropped ALU across branch:\n%s", got)
	}
}
