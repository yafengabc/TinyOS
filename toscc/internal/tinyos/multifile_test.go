package tinyos

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// TestTinyOSMultiFileBuild checks that a directory of C files is compiled as
// separate translation units/objects and linked together, and that those
// objects can also be passed back to Build directly for an object-only link.
func TestTinyOSMultiFileBuild(t *testing.T) {
	root := requireTinyOSBuildTools(t)
	srcDir := filepath.Join(t.TempDir(), "multi")
	if err := os.MkdirAll(srcDir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, filepath.Join(srcDir, "helper.h"), `
#ifndef HELPER_H
#define HELPER_H
extern int shared_value;
int add_shared(int x);
#endif
`)
	writeTestFile(t, filepath.Join(srcDir, "helper.c"), `
#include "helper.h"
int shared_value = 3;
int add_shared(int x) { return x + shared_value; }
`)
	writeTestFile(t, filepath.Join(srcDir, "main.c"), `
#include "helper.h"
int main(int argc, char **argv) {
    (void)argv;
    if (argc != 1) return 10;
    if (add_shared(4) != 7) return 11;
    shared_value = 5;
    if (add_shared(4) != 9) return 12;
    return 0;
}
`)

	work := t.TempDir()
	res, err := Build(Options{
		TOSRoot:      root,
		Source:       srcDir,
		Output:       filepath.Join(t.TempDir(), "multi.tos"),
		WorkDir:      work,
		StackDefault: 4096,
	})
	if err != nil {
		t.Fatalf("Build directory: %v", err)
	}
	if res.RawSize == 0 || res.CompSize == 0 {
		t.Fatalf("empty build result: %+v", res)
	}
	for _, name := range []string{"userprog_0_helper.s", "userprog_1_main.s"} {
		data, err := os.ReadFile(filepath.Join(work, name))
		if err != nil {
			t.Fatalf("missing per-TU assembly %s: %v", name, err)
		}
		if len(data) == 0 {
			t.Fatalf("empty per-TU assembly %s", name)
		}
	}
	mainAsm, _ := os.ReadFile(filepath.Join(work, "userprog_1_main.s"))
	if !strings.Contains(string(mainAsm), "call add_shared") {
		t.Fatalf("main TU did not call cross-TU helper:\n%s", mainAsm)
	}
	helperObj := filepath.Join(work, "userprog_0_helper.o")
	mainObj := filepath.Join(work, "userprog_1_main.o")
	if st, err := os.Stat(helperObj); err != nil || st.Size() == 0 {
		t.Fatalf("helper object missing: %v", err)
	}
	if st, err := os.Stat(mainObj); err != nil || st.Size() == 0 {
		t.Fatalf("main object missing: %v", err)
	}

	// Linking already-built objects directly must work as well.
	objRes, err := Build(Options{
		TOSRoot:      root,
		Sources:      []string{helperObj, mainObj},
		Output:       filepath.Join(t.TempDir(), "multi-obj.tos"),
		WorkDir:      t.TempDir(),
		StackDefault: 4096,
	})
	if err != nil {
		t.Fatalf("Build object list: %v", err)
	}
	if objRes.RawSize != res.RawSize {
		t.Fatalf("object-only link raw=%d, source link raw=%d", objRes.RawSize, res.RawSize)
	}
}

func TestExpandUserInputsOrderingAndObjects(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"b.c", "a.c", "ignored.h", "sub.o"} {
		writeTestFile(t, filepath.Join(dir, name), "")
	}
	obj := filepath.Join(dir, "extra.o")
	writeTestFile(t, obj, "")
	sources, objects, err := expandUserInputs([]string{dir, obj})
	if err != nil {
		t.Fatal(err)
	}
	if len(sources) != 2 || filepath.Base(sources[0]) != "a.c" || filepath.Base(sources[1]) != "b.c" {
		t.Fatalf("sources = %v, want sorted a.c,b.c", sources)
	}
	if len(objects) != 1 || objects[0] != obj {
		t.Fatalf("objects = %v, want [%s]", objects, obj)
	}
}

func TestTinyOSMultiFileCoremarkBuild(t *testing.T) {
	root := requireTinyOSBuildTools(t)
	work := t.TempDir()
	res, err := Build(Options{
		TOSRoot:      root,
		Source:       filepath.Join(root, "user", "coremark"),
		Output:       filepath.Join(t.TempDir(), "coremark.tos"),
		WorkDir:      work,
		StackDefault: 4096,
		Target:       "rp2350rv-generic",
	})
	if err != nil {
		t.Fatalf("Build coremark: %v", err)
	}
	if res.RawSize == 0 || res.RawSize > 11000 || res.Span > 16384 {
		t.Fatalf("coremark size out of budget: raw=%d payload=%d span=%d",
			res.RawSize, res.CompSize, res.Span)
	}
	entries, err := os.ReadDir(work)
	if err != nil {
		t.Fatal(err)
	}
	tuAsm := 0
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), "userprog_") && strings.HasSuffix(e.Name(), ".s") {
			tuAsm++
		}
	}
	if tuAsm != 7 {
		t.Fatalf("coremark compiled %d user TUs, want 7", tuAsm)
	}
}
