package build

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestToolchainSingleSource guards the post-merge layout: the toolchain
// sources live once in user/, and the old per-tool rir8.h copies are gone.
func TestToolchainSingleSource(t *testing.T) {
	root := filepath.Join("..", "..")
	for _, name := range []string{
		"user/csc/csc.c",
		"user/rvm/rvm.c",
		"user/rcc/rcc.c",
		"user/rcc/rv32.inc",
		"user/rcc/thumb2.inc",
		"user/rcc/thumb1.inc",
		"user/rir8.h",
	} {
		if _, err := os.Stat(filepath.Join(root, name)); err != nil {
			t.Errorf("canonical toolchain source missing: %s: %v", name, err)
		}
	}
	for _, dup := range []string{"user/csc/rir8.h", "user/rvm/rir8.h"} {
		if _, err := os.Stat(filepath.Join(root, dup)); err == nil {
			t.Errorf("duplicate toolchain header still present: %s", dup)
		}
	}
	if _, err := os.Stat(filepath.Join(root, "tinyos-script", "src")); err == nil {
		t.Error("tinyos-script/src duplicate source tree still present")
	}
	hdr, err := os.ReadFile(filepath.Join(root, "user", "rir8.h"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"R_AND = 69", "R_PUTC = 83", "R_LD8 = 84", "R_MEMSET = 97", "R_LAST = 97"} {
		if !strings.Contains(string(hdr), want) {
			t.Errorf("user/rir8.h missing %q", want)
		}
	}
}
