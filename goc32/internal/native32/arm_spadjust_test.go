package native32

import (
	"strings"
	"testing"
)

func TestArmAdjustSPLargeFrameSizeOnly(t *testing.T) {
	e := &arm{wide: true, sizeLevel: 2, b: &strings.Builder{}}
	e.adjustSP(-7060)
	got := e.b.String()
	if !strings.Contains(got, "\tmovw r12, #7060\n\tsub sp, sp, r12\n") {
		t.Fatalf("large prologue adjust not collapsed:\n%s", got)
	}
	if strings.Contains(got, "sub sp, #508") {
		t.Fatalf("large prologue kept chunked adjust:\n%s", got)
	}

	e2 := &arm{wide: true, sizeLevel: 2, b: &strings.Builder{}}
	e2.adjustSP(7060)
	got = e2.b.String()
	if !strings.Contains(got, "\tmovw r12, #7060\n\tadd sp, r12\n") {
		t.Fatalf("large epilogue adjust not collapsed:\n%s", got)
	}

	e3 := &arm{wide: true, b: &strings.Builder{}}
	e3.adjustSP(-7060)
	if !strings.Contains(e3.b.String(), "\tsub sp, #508\n") {
		t.Fatalf("default pipeline changed large adjust:\n%s", e3.b.String())
	}

	e4 := &arm{wide: false, sizeLevel: 2, b: &strings.Builder{}}
	e4.adjustSP(-7060)
	if !strings.Contains(e4.b.String(), "\tsub sp, #508\n") {
		t.Fatalf("v6m changed large adjust:\n%s", e4.b.String())
	}

	e5 := &arm{wide: true, sizeLevel: 2, b: &strings.Builder{}}
	e5.adjustSP(-1024)
	if strings.Contains(e5.b.String(), "movw") {
		t.Fatalf("small frame used movw adjust:\n%s", e5.b.String())
	}
}
