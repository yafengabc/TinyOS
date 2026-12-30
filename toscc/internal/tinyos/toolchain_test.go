package tinyos

import (
	"os"
	"path/filepath"
	"testing"
)

func TestTinyOSBuildDoesNotInvokeExternalTools(t *testing.T) {
	root, err := filepath.Abs(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "user", "hello.c")); err != nil {
		t.Skip("TinyOS source tree not available")
	}
	// Empty PATH and deliberately bogus tool names: the build must not touch
	// clang, ld.lld or any other external process.
	t.Setenv("PATH", "")
	res, err := Build(Options{
		TOSRoot: root,
		Source:  filepath.Join(root, "user", "hello.c"),
		Output:  filepath.Join(t.TempDir(), "hello.tos"),
		WorkDir: t.TempDir(),
		Clang:   "clang-does-not-exist",
		LLD:     "ld.lld-does-not-exist",
	})
	if err != nil {
		t.Fatalf("Build without external tools: %v", err)
	}
	if res.RawSize == 0 || res.CompSize == 0 || res.Span == 0 {
		t.Fatalf("empty build result: %+v", res)
	}
	if st, err := os.Stat(res.TOSPath); err != nil || st.Size() == 0 {
		t.Fatalf("missing output %s: %v", res.TOSPath, err)
	}
}
