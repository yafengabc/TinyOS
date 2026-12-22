package native32

import (
	"strings"
	"testing"
)

func TestDropPoolDuplicates(t *testing.T) {
	src := []string{
		"\tandi s1, a4, 15",
		"\tslli a4, s1, 16",
		"\tsrli a4, a4, 16",
		"\tsw a4, 8(sp) # goc32pool",
		"\tslli a4, s1, 16",
		"\tsrli a4, a4, 16",
		"\tslli a0, a4, 4",
		"\tlw a4, 8(sp)",
		"\tor a4, a4, a0",
	}
	out := rv32DropPoolDuplicates(src)
	want := []string{
		"\tandi s1, a4, 15",
		"\tslli a4, s1, 16",
		"\tsrli a4, a4, 16",
		"\tslli a0, a4, 4",
		"\tor a4, a4, a0",
	}
	if strings.Join(out, "\n") != strings.Join(want, "\n") {
		t.Fatalf("got:\n%s", strings.Join(out, "\n"))
	}
}

// Anything that rewrites the spilled register between the duplicate and the
// reload means the reload is not redundant.
func TestDropPoolDuplicatesNeedsLiveValue(t *testing.T) {
	src := []string{
		"\tslli a4, s1, 16",
		"\tsrli a4, a4, 16",
		"\tsw a4, 8(sp) # goc32pool",
		"\tslli a4, s1, 16",
		"\tsrli a4, a4, 16",
		"\tandi a4, a4, 255",
		"\tlw a4, 8(sp)",
	}
	if out := rv32DropPoolDuplicates(src); len(out) != len(src) {
		t.Fatalf("rewrote with a clobber: %q", out)
	}
}
