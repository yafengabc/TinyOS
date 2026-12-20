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
	if !strings.Contains(out, `"goc32"`) {
		t.Fatalf("__VERSION__ did not expand to a string literal:\n%s", out)
	}
}
