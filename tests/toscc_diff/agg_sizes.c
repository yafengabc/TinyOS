#include "lib.h"

/* Aggregate sizes from 1 through 16 bytes, odd sizes, unions, by-value
 * arguments/returns, mixed scalar+aggregate calls and arrays of aggregates. */

struct A1 { char v[1]; };
struct A2 { short v[1]; };
struct A3 { char v[3]; };
struct A5 { char v[5]; };
struct A7 { char v[7]; };
struct A9 { char v[9]; };
struct A12 { int v[3]; };
struct A16 { int v[4]; };
union U3 { char c[3]; unsigned int u; };
union U5 { char c[5]; unsigned int u; };
union U9 { char c[9]; unsigned long long u; };

static int fold(int h, unsigned int v)
{
    return (int)((unsigned int)h * 131u + v);
}

static struct A1 make1(int s) { struct A1 r; r.v[0] = (char)(s + 1); return r; }
static struct A2 make2(int s) { struct A2 r; r.v[0] = (short)(s * 3 + 7); return r; }
static struct A3 make3(int s)
{
    struct A3 r;
    r.v[0] = (char)(s + 1);
    r.v[1] = (char)(s * 2 + 3);
    r.v[2] = (char)(s * 5 - 4);
    return r;
}
static struct A5 make5(int s)
{
    struct A5 r;
    int i;
    for (i = 0; i < 5; i++)
        r.v[i] = (char)(s * (i + 3) - i * 7);
    return r;
}
static struct A7 make7(int s)
{
    struct A7 r;
    int i;
    for (i = 0; i < 7; i++)
        r.v[i] = (char)(s + i * 11 - 5);
    return r;
}
static struct A9 make9(int s)
{
    struct A9 r;
    int i;
    for (i = 0; i < 9; i++)
        r.v[i] = (char)(s * 7 - i * 13 + 9);
    return r;
}
static struct A12 make12(int s)
{
    struct A12 r;
    r.v[0] = s + 1;
    r.v[1] = s * 11 - 3;
    r.v[2] = s ^ 0x55aa33cc;
    return r;
}
static struct A16 make16(int s)
{
    struct A16 r;
    r.v[0] = s * 3;
    r.v[1] = s * 5 - 1;
    r.v[2] = s * 7 + 2;
    r.v[3] = s * 9 - 4;
    return r;
}

static int sum1(struct A1 a) { return (int)(unsigned char)a.v[0]; }
static int sum2(struct A2 a) { return (int)a.v[0]; }
static int sum3(struct A3 a)
{
    return (int)(unsigned char)a.v[0] + (int)(unsigned char)a.v[1] * 3 +
           (int)(unsigned char)a.v[2] * 7;
}
static int sum5(struct A5 a)
{
    int i, s = 0;
    for (i = 0; i < 5; i++)
        s = fold(s, (unsigned int)(signed char)a.v[i]);
    return s;
}
static int sum7(struct A7 a)
{
    int i, s = 0;
    for (i = 0; i < 7; i++)
        s = fold(s, (unsigned int)(unsigned char)a.v[i]);
    return s;
}
static int sum9(struct A9 a)
{
    int i, s = 0;
    for (i = 0; i < 9; i++)
        s = fold(s, (unsigned int)a.v[i] * (unsigned int)(i + 1));
    return s;
}
static int sum12(struct A12 a)
{
    return a.v[0] * 3 + a.v[1] * 5 + a.v[2] * 7;
}
static int sum16(struct A16 a)
{
    return a.v[0] + a.v[1] * 3 + a.v[2] * 11 + a.v[3] * 17;
}

static int mixed(int a, struct A3 b, int c, struct A5 d, int e,
                 struct A7 f, int g, struct A9 h, int k)
{
    int r = a + c * 2 + e * 3 + g * 4 + k * 5;
    r = fold(r, (unsigned int)sum3(b));
    r = fold(r, (unsigned int)sum5(d));
    r = fold(r, (unsigned int)sum7(f));
    r = fold(r, (unsigned int)sum9(h));
    return r;
}

static int use_union3(union U3 u, int k)
{
    return (int)(unsigned char)u.c[0] + (int)(unsigned char)u.c[1] * 3 +
           (int)(unsigned char)u.c[2] * 5 + k;
}
static int use_union5(union U5 u)
{
    return (int)(unsigned char)u.c[0] + (int)(unsigned char)u.c[4] * 11;
}
static int use_union9(union U9 u)
{
    return (int)(unsigned char)u.c[8] + (int)(unsigned char)u.c[0] * 13;
}

static union U3 make_u3(int s)
{
    union U3 u;
    u.c[0] = (char)(s + 1);
    u.c[1] = (char)(s * 2 + 3);
    u.c[2] = (char)(s * 3 + 5);
    return u;
}
static union U5 make_u5(int s)
{
    union U5 u;
    u.u = 0;
    u.c[0] = (char)(s + 7);
    u.c[4] = (char)(s * 5 - 9);
    return u;
}
static union U9 make_u9(int s)
{
    union U9 u;
    u.u = 0x0102030405060708ULL + (unsigned long long)s * 0x1111111111111111ULL;
    u.c[8] = (char)(s * 3 + 7);
    return u;
}

int main(void)
{
    int h = 0;
    int i;
    struct A1 a1;
    struct A2 a2;
    struct A3 a3;
    struct A5 a5;
    struct A7 a7;
    struct A9 a9;
    struct A12 a12;
    struct A16 a16;
    struct A3 arr3[4];
    struct A5 arr5[3];
    union U3 u3;
    union U5 u5;
    union U9 u9;

    for (i = -2; i <= 3; i++) {
        a1 = make1(i);
        h = fold(h, (unsigned int)sum1(a1));
        a2 = make2(i);
        h = fold(h, (unsigned int)sum2(a2));
        a3 = make3(i);
        h = fold(h, (unsigned int)sum3(a3));
        a5 = make5(i);
        h = fold(h, (unsigned int)sum5(a5));
        a7 = make7(i);
        h = fold(h, (unsigned int)sum7(a7));
        a9 = make9(i);
        h = fold(h, (unsigned int)sum9(a9));
        a12 = make12(i);
        h = fold(h, (unsigned int)sum12(a12));
        a16 = make16(i);
        h = fold(h, (unsigned int)sum16(a16));
        h = fold(h, (unsigned int)sum5(make5(i + 1)));
        h = fold(h, (unsigned int)sum9(make9(i - 1)));
    }
    printf("aggs basic %d\n", h);

    h = 0;
    for (i = -1; i <= 2; i++) {
        a3 = make3(i * 3);
        a5 = make5(i * 5);
        a7 = make7(i * 7);
        a9 = make9(i * 9);
        h = fold(h, (unsigned int)mixed(i, a3, i + 1, a5, i - 2, a7, i * 2, a9, i * 3));
    }
    h = fold(h, (unsigned int)mixed(1, make3(2), -2, make5(3), 4,
                                    make7(-3), 5, make9(7), -6));
    printf("aggs mixed %d\n", h);

    h = 0;
    for (i = 0; i < 4; i++) {
        arr3[i] = make3(i * 4 - 1);
        h = fold(h, (unsigned int)sum3(arr3[i]));
    }
    for (i = 0; i < 3; i++) {
        arr5[i] = make5(i - 3);
        h = fold(h, (unsigned int)sum5(arr5[i]));
    }
    {
        struct A3 t3 = arr3[1];
        struct A5 t5 = arr5[2];
        arr3[2] = t3;
        arr5[0] = t5;
        h = fold(h, (unsigned int)sum3(arr3[2]));
        h = fold(h, (unsigned int)sum5(arr5[0]));
    }
    printf("aggs arrays %d\n", h);

    h = 0;
    for (i = -2; i <= 2; i++) {
        u3 = make_u3(i);
        h = fold(h, (unsigned int)use_union3(u3, i * 7));
        u5 = make_u5(i);
        h = fold(h, (unsigned int)use_union5(u5));
        u9 = make_u9(i);
        h = fold(h, (unsigned int)use_union9(u9));
        h = fold(h, (unsigned int)use_union3(make_u3(i + 1), i));
        h = fold(h, (unsigned int)use_union9(make_u9(i - 1)));
    }
    printf("aggs unions %d\n", h);
    return 0;
}
