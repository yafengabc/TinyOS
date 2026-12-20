package gocl

import (
	"strings"
	"testing"
)

func TestProgramPrototypesInStaticInitAndExternGlobals(t *testing.T) {
	ir := translateTestIR(t, `
struct E { const char *name; int (*fn)(int); };
int ext_fn(int);
int ext_fn2(int);
extern unsigned long long ext_u64(unsigned long long);
extern int dup_var;
int dup_var = 9;
extern int only_var;
static const struct E g_tab[] = { {"a", ext_fn}, {"b", ext_fn2} };
int use(void) { return g_tab[0].fn(1) + dup_var + only_var; }
unsigned long long use64(void) { return ext_u64(7); }
int main(void) { return use(); }
`)
	if !strings.Contains(ir, "@G_g_tab = global [2 x %E]") ||
		!strings.Contains(ir, "ptr @ext_fn") ||
		!strings.Contains(ir, "ptr @ext_fn2") {
		t.Fatalf("prototype function pointers not placed in static table:\n%s", ir)
	}
	if strings.Count(ir, "@G_dup_var =") != 1 ||
		!strings.Contains(ir, "@G_dup_var = global i32 9") ||
		strings.Contains(ir, "@G_dup_var = external") {
		t.Fatalf("extern declaration collided with definition:\n%s", ir)
	}
	if !strings.Contains(ir, "@G_only_var = external global i32") ||
		strings.Contains(ir, "@G_only_var = global i32 0") {
		t.Fatalf("extern-only global was emitted as a zero definition:\n%s", ir)
	}
	if !strings.Contains(ir, "declare i64 @ext_u64(i64)") ||
		!strings.Contains(ir, "call i64 @ext_u64(i64") {
		t.Fatalf("external prototype did not supply its 64-bit signature:\n%s", ir)
	}
}
