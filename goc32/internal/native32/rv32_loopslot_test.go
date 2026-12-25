package native32

import (
	"strings"
	"testing"
)

// A tail call back to the function symbol is not a loop head: the cached-slot
// preheader must never be inserted before the entry label.
func TestCacheLoopSlotsSkipsFunctionSymbol(t *testing.T) {
	src := []string{
		"\t.text",
		"foo:",
		"\tsw a0, 8(sp)",
		"\tlw a0, 8(sp)",
		"\tlw a1, 8(sp)",
		"\tj foo",
	}
	got := rv32CacheLoopSlots(append([]string(nil), src...))
	if strings.Join(got, "\n") != strings.Join(src, "\n") {
		t.Fatalf("function-symbol back edge rewritten:\n%s", strings.Join(got, "\n"))
	}
}
