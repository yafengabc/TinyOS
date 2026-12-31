package toolchain

import (
	"fmt"
	"os"

	"toscc/internal/common"
)

// PreprocessFile runs goc32's built-in C preprocessor over one translation
// unit and returns the expanded translation unit as C source text. TinyOS
// builds use this instead of shelling out to `clang -E`; includes, macros,
// conditionals and the TinyOS target defines are handled in-process.
//
// The goc32 preprocessor always predefines either _WIN32/_WIN64 or
// __linux__; TinyOS targets are neither, so those macros are undefined before
// the source and the caller's explicit defines are injected as #define lines.
func PreprocessFile(path string, incDirs, defines []string) (string, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	src := "#undef _WIN32\n#undef _WIN64\n#undef __linux__\n#undef __linux\n" +
		common.InjectDefines(string(raw), defines)
	toks, err := common.PreprocessTarget(src, path, false, incDirs...)
	if err != nil {
		return "", fmt.Errorf("preprocess failed: %v", err)
	}
	return common.SerializeTokens(toks), nil
}
