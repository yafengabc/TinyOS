package build

import (
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// TestProtothreads compiles the real user/pt.h on the host and checks that two
// stackless coroutines interleave and finish.  The same header is what toscc
// and clang compile for the boards; this catches macro breakage before a
// flash.
func TestProtothreads(t *testing.T) {
	root, err := FindRoot()
	if err != nil {
		t.Skip("not in the source tree")
	}
	cc, err := hostCC()
	if err != nil {
		t.Skip(err)
	}

	dir := t.TempDir()
	copyFile(t, filepath.Join(root, "user", "pt.h"),
		filepath.Join(dir, "pt.h"))
	copyFile(t, filepath.Join(root, "internal", "build", "testdata", "pt_harness.c"),
		filepath.Join(dir, "harness.c"))

	exe := filepath.Join(dir, "harness")
	if runtime.GOOS == "windows" {
		exe += ".exe"
	}
	build := exec.Command(cc[0], append(cc[1:], "-std=c99", "-Wall", "-Wextra",
		"-I", dir, filepath.Join(dir, "harness.c"), "-o", exe)...)
	build.Dir = dir
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("compiling the protothread harness failed: %v\n%s", err, out)
	}

	cmd := exec.Command(exe)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("protothreads broke: %v\n%s", err, out)
	}
	if !strings.Contains(string(out), "pt: ok") {
		t.Fatalf("protothread harness did not report success:\n%s", out)
	}
	t.Logf("%s", strings.TrimSpace(string(out)))
}
