package main

import (
	"strings"
	"testing"

	"goc/common"
	"goc/frontend"
)

func asmTokens(t *testing.T, src string) []frontend.Token {
	t.Helper()
	toks, err := common.PreprocessTarget(src, "asm_test.c", false)
	if err != nil {
		t.Fatal(err)
	}
	out, _, err := rewriteAsm(toks)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func tokenTexts(toks []frontend.Token) string {
	var b strings.Builder
	for _, t := range toks {
		switch t.Kind {
		case frontend.TIdent, frontend.TKeyword:
			b.WriteString("I:" + t.Text + " ")
		case frontend.TPunct:
			b.WriteString("P:" + t.Text + " ")
		case frontend.TStr:
			b.WriteString("S:" + string(t.Str) + " ")
		default:
			b.WriteString("?:")
			b.WriteString(t.Text)
			b.WriteString(" ")
		}
	}
	return b.String()
}

func TestRewriteAsmBasicStatement(t *testing.T) {
	toks := asmTokens(t, `void f(void){ __asm__ volatile("nop\n\tnop"); }`)
	got := tokenTexts(toks)
	if !strings.Contains(got, `I:__goc32_inline_asm P:( S:nop`+"\n\t"+`nop P:)`) {
		t.Fatalf("basic asm not lowered with exact template: %s", got)
	}
	if strings.Contains(got, "I:__asm__") {
		t.Fatalf("original asm marker survived: %s", got)
	}
}

func TestRewriteAsmClobbersAndEmptyBarrier(t *testing.T) {
	toks := asmTokens(t, `void f(void){
    __asm__ volatile("nop" ::: "memory", "cc");
    __asm__ volatile("" ::: "memory");
    __asm__ __volatile__("" : : "r"(toks) : "memory");
}`)
	got := tokenTexts(toks)
	if strings.Count(got, "I:__goc32_inline_asm") != 1 {
		t.Fatalf("expected one non-empty asm statement (empty barriers dropped): %s", got)
	}
	if !strings.Contains(got, `S:nop`) {
		t.Fatalf("clobber asm template missing: %s", got)
	}
}

func TestRewriteAsmRejectsOperands(t *testing.T) {
	for _, src := range []string{
		`void f(int x){ __asm__ __volatile__("nop" : : "r"(&x) : "memory"); }`,
		`void f(int *p){ __asm__ __volatile__("nop" : "=r"(*p)); }`,
		`void f(void){ __asm__ __volatile__("nop" ::: "r0"); }`,
	} {
		toks, err := common.PreprocessTarget(src, "asm_test.c", false)
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err := rewriteAsm(toks); err == nil {
			t.Fatalf("unsupported asm was accepted: %s", src)
		}
	}
}

func TestRewriteAsmTrapAndRegisterBinding(t *testing.T) {
	toks := asmTokens(t, `#define TOS_ILLEGAL_INSN() __asm__ volatile("udf")
void f(void){
    register int r0 __asm__("r0") = 3;
    TOS_ILLEGAL_INSN();
    (void)r0;
}`)
	got := tokenTexts(toks)
	if strings.Contains(got, "I:__asm__") || strings.Contains(got, "S:r0") {
		t.Fatalf("register binding was not dropped: %s", got)
	}
	if !strings.Contains(got, "I:__goc32_trap P:( P:)") {
		t.Fatalf("illegal-instruction asm was not lowered to trap: %s", got)
	}
}

func TestRewriteAsmFileScope(t *testing.T) {
	src := `__asm__(".globl helper\nhelper:\n  nop");
int main(void){ return 0; }`
	toks, err := common.PreprocessTarget(src, "asm_test.c", false)
	if err != nil {
		t.Fatal(err)
	}
	out, fileAsm, err := rewriteAsm(toks)
	if err != nil {
		t.Fatal(err)
	}
	if len(fileAsm) != 1 || !strings.Contains(fileAsm[0], "helper:") {
		t.Fatalf("file-scope asm = %#v", fileAsm)
	}
	if strings.Contains(tokenTexts(out), ".globl helper") {
		t.Fatalf("file-scope asm tokens not removed: %s", tokenTexts(out))
	}
}
