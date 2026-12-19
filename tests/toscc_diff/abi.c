#include "lib.h"

/* Calling-convention edge cases: aggregate parameters interleaved with
 * scalars (including sizes that do not fit the remaining argument registers),
 * hidden aggregate-return pointers shifting the argument registers, more
 * arguments than either target passes in registers, and narrow integer
 * parameters/returns. */

struct Pair {
    int a;
    int b;
};

struct Medium {
    int x;
    int y;
    char c;
};

struct Big {
    int v[8];
};

static int fold(int h, unsigned int v)
{
    return (int)((unsigned int)h * 131u + v);
}

static int mix_args(int a, struct Big b, int c, struct Medium m, int d)
{
    int i;
    int s = fold(a, (unsigned int)c);

    s = fold(s, (unsigned int)d);
    for (i = 0; i < 8; i++)
        s = fold(s, (unsigned int)b.v[i]);
    s = fold(s, (unsigned int)m.x);
    s = fold(s, (unsigned int)m.y);
    s = fold(s, (unsigned int)m.c);
    return s;
}

static int big_then_scalars(struct Big b, int a, int b2, int c, int d, int e)
{
    int h = fold(a, (unsigned int)b2);
    int i;

    h = fold(h, (unsigned int)c);
    h = fold(h, (unsigned int)d);
    h = fold(h, (unsigned int)e);
    for (i = 0; i < 8; i++)
        h = fold(h, (unsigned int)b.v[i]);
    return h;
}

static struct Medium make_medium(int x, int y, char c)
{
    struct Medium m;

    m.x = x;
    m.y = y;
    m.c = c;
    return m;
}

static struct Big build_big(int base, struct Medium m, int tail, struct Pair p)
{
    struct Big b;
    int i;

    for (i = 0; i < 8; i++)
        b.v[i] = base + i * m.x + m.y - (m.c & 7) + tail + i * p.a + p.b;
    return b;
}

static int sum_ten(int a0, int a1, int a2, int a3, int a4,
                   int a5, int a6, int a7, int a8, int a9)
{
    int h = fold(a0, (unsigned int)a1);
    h = fold(h, (unsigned int)a2);
    h = fold(h, (unsigned int)a3);
    h = fold(h, (unsigned int)a4);
    h = fold(h, (unsigned int)a5);
    h = fold(h, (unsigned int)a6);
    h = fold(h, (unsigned int)a7);
    h = fold(h, (unsigned int)a8);
    h = fold(h, (unsigned int)a9);
    return h;
}

static int narrow(int h, unsigned char uc, signed char sc,
                  short s, unsigned short us)
{
    h = fold(h, (unsigned int)uc);
    h = fold(h, (unsigned int)(unsigned char)sc);
    h = fold(h, (unsigned int)sc);
    h = fold(h, (unsigned int)(unsigned short)s);
    h = fold(h, (unsigned int)s);
    h = fold(h, (unsigned int)(unsigned short)us);
    h = fold(h, (unsigned int)us);
    return h;
}

static int sum_pair_nested(struct Pair p, int k, struct Pair q)
{
    return fold(p.a * k + q.b, (unsigned int)(p.b - q.a));
}

int main(void)
{
    struct Medium m = make_medium(3, -7, (char)200);
    struct Pair p1 = {2, -9};
    struct Pair p2 = {-1, 2};
    struct Big b1 = build_big(-11, m, 5, p1);
    struct Big b2;
    struct Pair p = {4, 6};
    struct Pair q = {-3, 8};
    int h = 0;
    int i;

    printf("medium %d %d %d\n", m.x, m.y, (int)(unsigned char)m.c);
    for (i = 0; i < 8; i++)
        printf("b%d %d\n", i, b1.v[i]);

    h = mix_args(7, b1, -13, m, 21);
    printf("mix %d\n", h);
    printf("order %d\n", big_then_scalars(b1, 1, 2, 3, 4, 5));

    b2 = build_big(h, m, 4, p);
    for (i = 0; i < 8; i++)
        printf("c%d %d\n", i, b2.v[i]);
    printf("mix2 %d\n", mix_args(-2, b2, 9, m, -5));

    h = sum_ten(1, -2, 3, -4, 5, -6, 7, -8, 9, -10);
    h = fold(fold(fold(fold(h, 11), 12), 13), 14);
    printf("ten %d\n", h);

    h = narrow(5, 250, -100, -12345, 54321);
    h = narrow(h, 0, -1, 32767, 65535);
    printf("narrow %d\n", h);

    h = sum_pair_nested(p, 3, q);
    h = fold(h, (unsigned int)sum_pair_nested(p2, -4, p));
    printf("pairs %d\n", h);
    return 0;
}
