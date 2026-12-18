package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"goc/common"
	"goc/frontend"
	"goc32/internal/as"
	"goc32/internal/obj"
)

func TestResolveRVC(t *testing.T) {
	cases := []struct {
		name    string
		target  string
		rvcSet  bool
		rvc     bool
		want    bool
		wantErr bool
	}{
		{"rv32 default", "rv32", false, false, true, false},
		{"esp32c3 default", "esp32c3", false, false, true, false},
		{"rv32nc default", "rv32nc", false, false, false, false},
		{"rv32 -no-rvc", "rv32", true, false, false, false},
		{"esp32c3 -no-rvc", "esp32c3", true, false, false, false},
		{"rv32nc -rvc", "rv32nc", true, true, true, false},
		{"arm default", "arm", false, false, false, false},
		{"arm -rvc", "arm", true, true, false, true},
		{"arm -no-rvc", "arm", true, false, false, true},
	}
	for _, c := range cases {
		got, err := resolveRVC(targets[c.target], options{rvcSet: c.rvcSet, rvc: c.rvc})
		if (err != nil) != c.wantErr {
			t.Errorf("%s: err = %v, wantErr %v", c.name, err, c.wantErr)
		}
		if got != c.want {
			t.Errorf("%s: rvc = %v, want %v", c.name, got, c.want)
		}
	}
}

func TestBuildAsmRVC(t *testing.T) {
	p := filepath.Join(t.TempDir(), "t.S")
	src := []byte("    .text\n    .globl _start\n_start:\n    addi sp, sp, -16\n    ret\n")
	if err := os.WriteFile(p, src, 0o644); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		rvc  bool
		want int
	}{{true, 4}, {false, 8}} {
		var objs []*obj.Object
		if err := buildAsm(p, as.RV32, c.rvc, options{}, nil, &objs); err != nil {
			t.Fatalf("rvc=%v: %v", c.rvc, err)
		}
		var data []byte
		for _, s := range objs[0].Secs {
			if s.Flags&obj.SHF_EXECINSTR != 0 {
				data = s.Data
			}
		}
		if len(data) != c.want {
			t.Errorf("rvc=%v: text size = %d, want %d (%x)", c.rvc, len(data), c.want, data)
		}
	}
}

func TestNextStack(t *testing.T) {
	cases := map[int]int{
		100:   4096,
		4096:  4096,
		4097:  8192,
		8720:  16384, // 8208-byte frame + margin
		17000: 32768,
		32768: 32768,
	}
	for in, want := range cases {
		if got := nextStack(in); got != want {
			t.Fatalf("nextStack(%d) = %d, want %d", in, got, want)
		}
	}
}

func TestCheckStackFit(t *testing.T) {
	// 8 KiB local, no TOS_STACK: the error must suggest the size, not just
	// reject the array.
	err := checkStackFit("main", 8208, 0, 4096)
	if err == nil {
		t.Fatal("8 KiB frame accepted with the 4 KiB default")
	}
	for _, want := range []string{`"main"`, "8208", "add TOS_STACK(16384)"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("error %q does not mention %q", err, want)
		}
	}

	// Same frame, a 16 KiB declaration: fine.
	if err := checkStackFit("main", 8208, 16384, 4096); err != nil {
		t.Fatalf("8 KiB frame refused under TOS_STACK(16384): %v", err)
	}

	// Declaration too small: say "raise it", not "add".
	err = checkStackFit("main", 8208, 4096, 4096)
	if err == nil || !strings.Contains(err.Error(), "raise it to TOS_STACK(16384)") {
		t.Fatalf("small declaration not reported as a raise: %v", err)
	}

	// An ordinary program near the margin still passes.
	if err := checkStackFit("main", 3584, 0, 4096); err != nil {
		t.Fatalf("3.5 KiB frame refused with the 4 KiB default: %v", err)
	}

	// A deep chain is the kernel's business, not this check: only the
	// largest single frame is compared.
	if err := checkStackFit("main", 1024, 0, 4096); err != nil {
		t.Fatalf("1 KiB frame refused: %v", err)
	}
}

// checkSource parses and type-checks one translation unit, the way compileOne
// does before the back end runs.
func checkSource(t *testing.T, src string) []string {
	t.Helper()
	toks, err := common.PreprocessTarget(src, "sample.c", false)
	if err != nil {
		t.Fatal(err)
	}
	prog, err := frontend.Parse(toks)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range frontend.CheckUnit(prog) {
		out = append(out, e.Error())
	}
	return out
}

// A VLA's frame is only known at run time, so the frame check cannot see it.
// The front end refuses the declaration instead of letting a big one cross
// the guard hole silently.
func TestVariableLengthArrayRejected(t *testing.T) {
	errs := checkSource(t, "int main(void) { int n = 4; char b[n]; b[0] = 1; return b[0]; }\n")
	for _, e := range errs {
		if strings.Contains(e, "variable-length array") &&
			strings.Contains(e, "not supported") {
			return
		}
	}
	t.Fatalf("VLA accepted, errors: %v", errs)
}

func TestFixedArrayAccepted(t *testing.T) {
	errs := checkSource(t, "int main(void) { char b[16]; b[0] = 1; return b[0]; }\n")
	for _, e := range errs {
		if strings.Contains(e, "variable-length") {
			t.Fatalf("fixed array reported as a VLA: %v", errs)
		}
	}
}
