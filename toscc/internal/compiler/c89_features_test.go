package compiler

import "testing"

// C89 coverage for declarations, linkage, initializers and conversions that
// are not exercised by the legacy scalar benchmark cases.

const c89CoreProgram = `
int add(int a, int b) { return a + b; }
int f(int x) { return x * 2; }
int oldsum();
int oldsum(int a, int b) { return a * 10 + b; }
int forward_proto(int);
int forward_proto(int x) { return x + 4; }

extern int ex;
int ex;
int ex = 7;
static int tstatic;
static int tstatic;

int dupl_call(void) { static int x; x++; return x; }

struct S { int a[3]; struct S *self; int b; };
struct S gs = { {1, 2, 3}, &gs, 9 };
int *gp = &gs.a[2];
struct S *gsp = &gs;
int (*gfp)(int, int) = &add;
char *gstr = "hello" + 1;
int mat[2][2] = {1, 2, 3, 4};
int mat2[][2] = {5, 6, 7, 8};
int des[5] = { [2] = 5, 6, [0] = 1 };
char cs[] = {"abc"};
struct P { int x, y; };
struct Q { struct P p; int z; };
struct Q gq = {1, 2, 3};
struct B { unsigned a:3; unsigned b:5; unsigned c:8; };
struct B gb = {5, 17, 200};
struct Q gq2 = { .p.x = 1, 2, 3 };
int *arrp = (int[]){ 11, 12, 13 };
float gf = 1.5 + 2.25;
double gd = 1 / 2;
int gsizeof = sizeof(gs.a) + sizeof "ab";

int pick(int c) { return c ? 3 : 8; }
struct P pickp(int c) { struct P a = {4, 5}, b = {6, 7}; return c ? a : b; }
int gv;
void setg(int v) { gv = v; }
void setg2(void) { gv += 10; }
void fv(void) { gv = 99; }

int main(void) {
    int a[2][2] = {20, 21, 22, 23};
    struct P p = { .x = 4, 5 };
    struct Q q = { 1, 2, 3 };
    char s[] = {"xyz"};
    struct B lb = { .b = 17, .c = 200, .a = 5 };
    int enum_ret;

    if (oldsum(2, 3) != 23) return 1;
    if (forward_proto(5) != 9) return 2;
    if (ex != 7 || tstatic != 0) return 3;
    if (dupl_call() != 1 || dupl_call() != 2) return 4;
    if (gs.self != &gs || *gp != 3 || gsp->b != 9) return 5;
    if (gfp(4, 5) != 9 || gstr[1] != 'l') return 6;
    if (mat[1][0] != 3 || mat2[1][1] != 8) return 7;
    if (des[0] != 1 || des[2] != 5 || des[3] != 6) return 8;
    if (cs[2] != 'c' || sizeof(cs) != 4) return 9;
    if (gq.p.y != 2 || gq.z != 3 || gq2.p.y != 2 || gq2.z != 3) return 10;
    if (gb.a != 5 || gb.b != 17 || gb.c != 200) return 11;
    if (lb.a != 5 || lb.b != 17 || lb.c != 200) return 12;
    if (a[1][0] != 22 || a[1][1] != 23 || p.y != 5) return 13;
    if (q.p.x != 1 || q.p.y != 2 || q.z != 3 || s[1] != 'y') return 14;
    if (arrp[1] != 12 || sizeof(arrp) != 4) return 15;
    if (a[0][0] != 20) return 16;
    if ((a[0][0] = 31, a[0][0] + 4) != 35) return 17;
    if (pick(1) != 3 || pick(0) != 8) return 18;
    { struct P r = pickp(1); if (r.x != 4 || r.y != 5) return 19; }
    { struct P r = pickp(0); if (r.x != 6 || r.y != 7) return 29; }
    setg(7); if (gv != 7) return 20;
    { int gv = 5; if (gv != 5) return 21; { extern int gv; if (gv != 7) return 22; } }
    { int f(int); if (f(3) != 6) return 23; }
    { extern int add(int, int); if (add(2, 3) != 5) return 24; }
    { enum E { E0 = -2, E1, E9 = 10 }; enum E e = E1; enum_ret = e * 10 + E9; }
    if (enum_ret != 0) return 25;
    if (!0) setg2(); else fv();
    if (gv != 17) return 26;
    0 ? setg2() : setg(123);
    if (gv != 123) return 27;
    if (sizeof(gf) != 4 || sizeof(gd) != 8 || sizeof(long double) != 8) return 28;
    if (gsizeof != 12 + 3) return 30;
    return 0;
}
`

func TestC89CoreFeaturesRV32(t *testing.T) {
	if got := runRV32Source(t, c89CoreProgram); got != 0 {
		t.Fatalf("C89 core program failed with code %d", got)
	}
}

const c89FloatProgram = `
float gf = 1.5 + 2.25;
double gd = 1 / 2;
float garr[3] = {1.5, 2.5, 3.0};
struct F { int n; double d; };
struct F gfs = { .d = 1.25, .n = 3 };

float fadd(float a, double b, int c) { return a + b * c; }
double fsquare(double x) { return x * x; }
int fint(float x) { return (int)x; }
unsigned fuint(float x) { return (unsigned)x; }

int main(void) {
    float a = 1.5;
    float b = -2.25;
    double c = 2.5;
    double d;
    int i;
    unsigned u;
    float sum = 0;

    if (fint((a + b) * 4.0) != -3) return 1;
    if (fint(a / 2.0) != 0) return 2;
    if ((c == 2.5) + (c >= 2.5) * 2 + (c < 0.0) * 4 != 3) return 3;
    if (fint(fadd(1.5, 2.25, 2) * 2) != 12) return 4;
    if ((fsquare(1.5) == 2.25) != 1) return 5;
    if ((!0.0) != 1 || (!(-0.0)) != 1 || (!a) != 0) return 6;
    if ((-0.0 ? 1 : 0) != 0) return 7;
    if ((1 ? 1.5 : 2.5) * 2 != 3.0) return 8;
    i = (int)-2.9;
    u = (unsigned)300.7;
    if (i != -2 || u != 300) return 9;
    if ((unsigned char)300.7 != 44) return 10;
    if ((signed char)-2.9 != -2) return 11;
    if ((int)((1 ? 3.5 : 4.5) * 2) != 7) return 12;
    sum = 0;
    for (i = 0; i < 3; i++) sum += garr[i];
    if (sum != 7.0 || fint(sum * 2) != 14) return 13;
    if (fint(gf * 4) != 15 || fint(gd * 10) != 0) return 14;
    if ((double)7 / 2 != 3.5) return 15;
    if (gfs.n != 3 || fint(gfs.d * 4) != 5) return 16;
    d = 1.0 / 3.0;
    if (fint(d * 3000) != 1000) return 17;
    a = 4.0;
    a /= 2.0;
    a -= 0.5;
    a *= 3.0;
    if (fint(a * 10) != 45) return 18;
    if (fuint(300.7) != 300) return 19;
    return 0;
}
`

func TestC89FloatDoubleRV32(t *testing.T) {
	if got := runRV32Source(t, c89FloatProgram); got != 0 {
		t.Fatalf("C89 float program failed with code %d", got)
	}
}

func TestC89FeaturesRIR8(t *testing.T) {
	rvm := buildRIR8FullRVM(t)
	cases := []struct {
		name string
		src  string
		want int32
	}{
		{"core", c89CoreProgram, 0},
		{"ptr_addend", `struct S{int a[3];int b;}; struct S s={{1,2,3},9}; int *p=&s.a[2]; int *q=s.a+1; char *str="hello"+2; int main(void){ return *p+*q+str[0]; }`, 3 + 2 + 'l'},
		{"bitfield", `struct B{unsigned a:3;unsigned b:5;}; struct B g={.b=17,.a=5}; int main(void){ struct B l={3,9}; return g.a+g.b+l.a+l.b; }`, 34},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			runRIR8FullC(t, rvm, tc.src, tc.want)
		})
	}
}
