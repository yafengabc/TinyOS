package compiler

import (
	"bytes"
	"fmt"
	"os/exec"
	"strings"
)

// PreprocessFile runs an external C preprocessor (clang -E) and returns the
// preprocessed source. Line markers are preserved (and later skipped by the
// lexer), so diagnostics keep pointing at the original source lines. rv32c's
// own front end handles only the post-preprocessing C language.
func PreprocessFile(clang, path string, includeDirs, defines []string) (string, error) {
	return PreprocessFileFor(clang, path, includeDirs, defines,
		"--target=riscv32-unknown-elf", "-march=rv32im")
}

// PreprocessFileFor is PreprocessFile with explicit target flags (for example
// the ARM Thumb-2 target). Target flags must not include -E or -nostdinc.
func PreprocessFileFor(clang, path string, includeDirs, defines []string, targetArgs ...string) (string, error) {
	if clang == "" {
		clang = "clang"
	}
	args := []string{"-E", "-trigraphs", "-nostdinc"}
	args = append(args, targetArgs...)
	for _, inc := range includeDirs {
		args = append(args, "-I", inc)
	}
	for _, d := range defines {
		args = append(args, "-D", d)
	}
	args = append(args, path)
	cmd := exec.Command(clang, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("preprocess failed: %v\n%s", err, strings.TrimSpace(stderr.String()))
	}
	// Only stdout is the preprocessed translation unit. Warnings belong on
	// stderr; mixing them into the source (as CombinedOutput did) breaks the
	// lexer whenever clang warns about a tolerated source quirk.
	return stdout.String(), nil
}
