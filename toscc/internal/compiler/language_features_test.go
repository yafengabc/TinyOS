package compiler

import (
	"os/exec"
	"testing"
)

func runRV32Source(t *testing.T, src string) int32 {
	t.Helper()
	if _, err := exec.LookPath("clang"); err != nil {
		t.Skip("clang not available")
	}
	if _, err := exec.LookPath("ld.lld"); err != nil {
		t.Skip("ld.lld not available")
	}
	m, err := CompileForBackend(src)
	if err != nil {
		t.Fatalf("compile: %v", err)
	}
	asm, _, err := EmitRV32(m)
	if err != nil {
		t.Fatalf("emit: %v", err)
	}
	tc := NewToolchain()
	dir := t.TempDir()
	elfPath, err := tc.AssembleLinkRV32(asm, dir, "feat")
	if err != nil {
		t.Fatalf("assemble/link: %v\n%s", err, asm)
	}
	got, err := RunRV32ELF(elfPath)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	return got
}

func TestNestedMaskFoldingKeepsInnerMask(t *testing.T) {
	src := `
int bit7(unsigned x) {
    unsigned char b = (x >> 7) & 1;
    return b ? 1 : 0;
}
int lowbits(unsigned x) {
    unsigned char b = (x & 3) & 7;
    return b;
}
int mask2(unsigned x) {
    unsigned char b = (x & 0xff) & 0x0f;
    return b;
}
int main(void) {
    if (bit7(0x100) != 0) return 1;
    if (bit7(0x80) != 1) return 2;
    if (bit7(0x181) != 1) return 3;
    if (lowbits(4) != 0) return 4;
    if (lowbits(5) != 1) return 5;
    if (mask2(0x112) != 2) return 6;
    return 0;
}
`
	if got := runRV32Source(t, src); got != 0 {
		t.Fatalf("nested mask program = %d, want 0", got)
	}
}

func TestSelfReferentialStructInAnotherStruct(t *testing.T) {
	src := `
struct Node { int v; struct Node *next; };
struct Box { struct Node *n; };
int main(void) {
    struct Node b;
    b.v = 2;
    b.next = 0;
    struct Node a;
    a.v = 1;
    a.next = &b;
    struct Box box;
    box.n = &a;
    if (box.n->v != 1) return 1;
    if (box.n->next->v != 2) return 2;
    return box.n->v + box.n->next->v;
}
`
	if got := runRV32Source(t, src); got != 3 {
		t.Fatalf("recursive struct program = %d, want 3", got)
	}
}

func TestBoolAndAlignofFeatures(t *testing.T) {
	src := `
_Bool g1 = 5;
_Bool g0 = 0;
_Bool g2 = -1;
struct S { char c; int x; };
_Static_assert(sizeof(int) == 4, "int size");
int main(void) {
    _Bool a = 2;
    _Bool b = 0;
    _Bool c = (long long)65536 * (long long)65536;
    _Bool d = 0;
    int *p = 0;
    d = 256;
    _Bool e = &d;
    _Static_assert(sizeof(char) == 1, "char size");
    if (sizeof(_Bool) != 1) return 100;
    if (_Alignof(_Bool) != 1) return 101;
    if (_Alignof(struct S) != 4) return 102;
    if (alignof(int) != 4) return 103;
    if (sizeof(struct S) != 8) return 104;
    if (g1 != 1 || g0 != 0 || g2 != 1) return 105;
    if (a != 1 || b != 0 || c != 1 || d != 1 || e != 1) return 106;
    if (p != 0) return 107;
    return g1 + g0*2 + g2*4 + a*8 + b*16 + c*32 + d*64 + e*128 + (p != 0);
}
`
	if got := runRV32Source(t, src); got != 237 {
		t.Fatalf("bool/alignof program = %d, want 237", got)
	}
}

func TestDesignatedInitializers(t *testing.T) {
	src := `
struct P { int x; int y; };
struct Q { int a; struct P p; int tail; };
union U { int i; struct P p; };

int ga[6] = { [2] = 10, 20, [5] = 30 };
int gauto[] = { [4] = 3, [1] = 2 };
struct P gp = { .y = 7, .x = 3 };
struct Q gq = { .p.x = 4, .tail = 9, .a = 1 };
struct Q gq2 = { 1, { .y = 2 }, 3 };
int gm[2][3] = { [1][2] = 8, [0][1] = 5 };
union U gu = { .p = { .y = 9, .x = 2 } };
struct P gexp = (struct P){ .y = 11 };

int main(void) {
    int la[6] = { [2] = 10, 20, [5] = 30 };
    int lauto[] = { [4] = 3, [1] = 2 };
    struct P lp = { .y = 7, .x = 3 };
    struct Q lq = { .p.x = 4, .tail = 9, .a = 1 };
    struct Q lq2 = { 1, { .y = 2 }, 3 };
    int lm[2][3] = { [1][2] = 8, [0][1] = 5 };
    union U lu = { .p = { .y = 9, .x = 2 } };
    struct P lassign;
    lassign = (struct P){ .y = 11 };

    if (sizeof(gauto) != 20 || sizeof(lauto) != 20) return 19;
    if (gauto[1] != 2 || gauto[4] != 3 || lauto[1] != 2 || lauto[4] != 3) return 20;

    if (ga[0] || ga[1] || ga[4]) return 1;
    if (ga[2] != 10 || ga[3] != 20 || ga[5] != 30) return 2;
    if (gp.x != 3 || gp.y != 7) return 3;
    if (gq.a != 1 || gq.p.x != 4 || gq.p.y != 0 || gq.tail != 9) return 4;
    if (gq2.a != 1 || gq2.p.x != 0 || gq2.p.y != 2 || gq2.tail != 3) return 5;
    if (gm[0][0] || gm[0][2] || gm[1][0] || gm[1][1]) return 6;
    if (gm[1][2] != 8 || gm[0][1] != 5) return 7;
    if (gu.p.x != 2 || gu.p.y != 9) return 8;
    if (gexp.x != 0 || gexp.y != 11) return 9;

    if (la[0] || la[1] || la[4]) return 10;
    if (la[2] != 10 || la[3] != 20 || la[5] != 30) return 11;
    if (lp.x != 3 || lp.y != 7) return 12;
    if (lq.a != 1 || lq.p.x != 4 || lq.p.y != 0 || lq.tail != 9) return 13;
    if (lq2.a != 1 || lq2.p.x != 0 || lq2.p.y != 2 || lq2.tail != 3) return 14;
    if (lm[0][0] || lm[0][2] || lm[1][0] || lm[1][1]) return 15;
    if (lm[1][2] != 8 || lm[0][1] != 5) return 16;
    if (lu.p.x != 2 || lu.p.y != 9) return 17;
    if (lassign.x != 0 || lassign.y != 11) return 18;
    return 0;
}
`
	if got := runRV32Source(t, src); got != 0 {
		t.Fatalf("designated initializer program failed with code %d", got)
	}
}

func TestMiscSyntaxAndEscapes(t *testing.T) {
	src := `
_Static_assert(1, "ok");
_Noreturn void stop(void) { return; }
int add(int * restrict p, register int n) {
    auto int t = *p;
    return t + n;
}
int main(void) {
    int x = 4;
    char s[] = "\101\x42\0z";
    _Static_assert(sizeof(long) == 4, "long size");
    if (s[0] != 'A' || s[1] != 'B' || s[2] != 0 || s[3] != 'z' || s[4] != 0) return 1;
    if (sizeof(s) != 5) return 2;
    if (s[0] != 0101) return 3;
    return add(&x, 3);
}
`
	if got := runRV32Source(t, src); got != 7 {
		t.Fatalf("misc syntax program = %d, want 7", got)
	}
}
