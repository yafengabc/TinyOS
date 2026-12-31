package compiler

import (
	"fmt"
	"strings"

	"toscc/toolchain"
)

// PreprocessFile runs the built-in C preprocessor over one source file and
// returns the expanded translation unit as C source text. Line markers are
// not emitted; the compiler's lexer consumes the token stream directly.
//
// The clang argument is retained for API compatibility and ignored: no
// external preprocessor is invoked.
func PreprocessFile(clang, path string, includeDirs, defines []string) (string, error) {
	return PreprocessFileFor(clang, path, includeDirs, defines,
		"--target=riscv32-unknown-elf", "-march=rv32im")
}

// PreprocessFileFor is PreprocessFile with explicit target flags (for example
// the ARM Thumb-2 target). Only the target family is consulted so sources see
// the same __riscv / __arm__ / __thumb__ predefines the old clang path gave
// them; assembler/linker flags are not relevant to preprocessing.
func PreprocessFileFor(_ string, path string, includeDirs, defines []string, targetArgs ...string) (string, error) {
	defs := append([]string(nil), defines...)
	target := "riscv32-unknown-elf"
	thumb := false
	for _, a := range targetArgs {
		switch {
		case strings.HasPrefix(a, "--target="):
			target = strings.TrimPrefix(a, "--target=")
		case a == "-mthumb" || a == "-mthumb-interwork":
			thumb = true
		}
	}
	add := func(name, value string) {
		for _, d := range defs {
			n := d
			if i := strings.IndexByte(n, '='); i >= 0 {
				n = n[:i]
			}
			if n == name {
				return
			}
		}
		defs = append(defs, name+"="+value)
	}
	if strings.Contains(target, "arm") || strings.Contains(target, "thumb") {
		add("__arm__", "1")
		if thumb {
			add("__thumb__", "1")
		}
	} else {
		add("__riscv", "1")
	}
	text, err := toolchain.PreprocessFile(path, includeDirs, defs)
	if err != nil {
		return "", fmt.Errorf("preprocess failed: %v", err)
	}
	return text, nil
}
