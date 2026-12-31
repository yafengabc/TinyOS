package common

import (
	"strings"
	"testing"
)

func TestPreprocessTokenPasteKeepsSeparatorAndDefinesVersion(t *testing.T) {
	src := `#define DECL(n) int applet_##n(int x);
DECL(cat)
const char *v = __VERSION__;
`
	toks, err := PreprocessTarget(src, "paste_test.c", false)
	if err != nil {
		t.Fatal(err)
	}
	out := SerializeTokens(toks)
	if strings.Contains(out, "intapplet_cat") || !strings.Contains(out, "int applet_cat(") {
		t.Fatalf("token paste lost the preceding space:\n%s", out)
	}
	if !strings.Contains(out, `"toscc"`) {
		t.Fatalf("__VERSION__ did not expand to a string literal:\n%s", out)
	}
}

func TestPreprocessPreservesNumericLiteralSuffixes(t *testing.T) {
	src := `unsigned long long a = 1ULL;
float b = 1.5f;
long double c = 2.0L;
unsigned d = 0xFFFFFFFFu;
`
	toks, err := PreprocessTarget(src, "numeric_test.c", false)
	if err != nil {
		t.Fatal(err)
	}
	out := SerializeTokens(toks)
	for _, want := range []string{"1ull", "1.5f", "2.0l", "0xFFFFFFFFu"} {
		if !strings.Contains(out, want) {
			t.Fatalf("preprocessed output lost %q:\n%s", want, out)
		}
	}
}
