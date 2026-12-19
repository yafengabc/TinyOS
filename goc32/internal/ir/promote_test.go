package gocl

import (
	"strings"
	"testing"

	"goc/common"
	"goc/frontend"
)

func translateTestIR(t *testing.T, src string) string {
	t.Helper()
	toks, err := common.PreprocessTarget(src, "promote_test.c", false)
	if err != nil {
		t.Fatal(err)
	}
	prog, err := frontend.Parse(toks)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range frontend.CheckUnit(prog) {
		if strings.Contains(e.Error(), "program has no main()") {
			continue
		}
		t.Fatalf("type error: %v", e)
	}
	ir, err := TranslateIR(prog, "riscv32")
	if err != nil {
		t.Fatal(err)
	}
	return ir
}

func TestUnaryAndShiftIntegerPromotions(t *testing.T) {
	ir := translateTestIR(t, `
signed char neg8(signed char c) { return -c; }
short neg16(short s) { return -s; }
unsigned char not8(unsigned char c) { return ~c; }
int sar8(signed char c) { return c >> 1; }
int shl8(unsigned char c) { return c << 12; }
int pos8(unsigned char c) { return +c; }
int main(void) { return 0; }
`)
	for _, bad := range []string{
		"sub i8 0,", "sub i16 0,",
		"xor i8", "ashr i8", "shl i8",
	} {
		if strings.Contains(ir, bad) {
			t.Fatalf("narrow operation survived promotion (%s):\n%s", bad, ir)
		}
	}
	for _, want := range []string{
		"sext i8", "sub i32 0,", "sext i16",
		"xor i32", "ashr i32", "shl i32", "zext i8",
	} {
		if !strings.Contains(ir, want) {
			t.Fatalf("expected promoted IR %q:\n%s", want, ir)
		}
	}
}
