package compiler

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPreprocessFileUsesBuiltinPreprocessor(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "t.c")
	src := `#include "h.h"
unsigned long long x = BIG;
float f = 1.5f;
`
	if err := os.WriteFile(filepath.Join(dir, "h.h"), []byte("#define BIG 1ULL\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := PreprocessFile("clang-does-not-exist", path, nil, nil)
	if err != nil {
		t.Fatalf("PreprocessFile: %v", err)
	}
	for _, want := range []string{"1ull", "1.5f"} {
		if !strings.Contains(out, want) {
			t.Fatalf("preprocessed output missing %q:\n%s", want, out)
		}
	}
}
