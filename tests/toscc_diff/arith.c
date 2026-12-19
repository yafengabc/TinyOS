#include "lib.h"

/* Signed/unsigned integer arithmetic, conversions and compound assignments.
 * All undefined cases are avoided: no signed overflow, no INT_MIN / -1, no
 * shift count >= 32.  Values are derived through function parameters so the
 * optimiser cannot simply print a constant from the source. */

static int id(int x)      { return x; }
static unsigned int uid(unsigned int x) { return x; }

static int checksum(int h, int v)
{
    return (int)((unsigned int)h * 33u + (unsigned int)v);
}

static int mix_signed(int a, int b)
{
    int r = a;

    r += b;
    r -= a >> 1;          /* a is non-negative at every call below */
    r ^= b * 3;
    r += (a / 7) + (a % 7);
    return r;
}

static unsigned int mix_unsigned(unsigned int a, unsigned int b)
{
    unsigned int r = a;

    r = r * 1664525u + b + 1013904223u;
    r ^= r >> 7;
    r += (r << 3);
    return r;
}

int main(void)
{
    int h = 0;
    int x;
    int d;
    unsigned int u;
    int svals[7];
    int dvals[12];
    int i, j;

    /* Constant-folded and parameter-driven scalar arithmetic. */
    x = id(-2147483647);
    h = checksum(h, x / 2);
    h = checksum(h, x % 2);
    h = checksum(h, x / 3);
    h = checksum(h, x % 3);
    h = checksum(h, x / 7);
    h = checksum(h, x % 7);
    h = checksum(h, x / -7);
    h = checksum(h, x % -7);
    h = checksum(h, (-2147483647 - 1) / 2);
    h = checksum(h, (-2147483647 - 1) % 2);
    h = checksum(h, (-2147483647 - 1) / -2);
    h = checksum(h, (-2147483647 - 1) % -2);
    printf("arith intmin %d\n", h);

    /* Sweep signed division and remainder across signs and divisors. */
    svals[0] = -100000;
    svals[1] = -99991;
    svals[2] = -32768;
    svals[3] = -1;
    svals[4] = 0;
    svals[5] = 7;
    svals[6] = 100000;
    dvals[0] = 1;
    dvals[1] = 2;
    dvals[2] = 3;
    dvals[3] = 7;
    dvals[4] = 10;
    dvals[5] = 37;
    dvals[6] = -1;
    dvals[7] = -3;
    dvals[8] = -7;
    dvals[9] = -37;
    dvals[10] = 255;
    dvals[11] = 1000003;
    h = 0;
    for (i = 0; i < 7; i++) {
        for (j = 0; j < 12; j++) {
            x = svals[i];
            d = dvals[j];
            h = checksum(h, x / d);
            h = checksum(h, x % d);
        }
    }
    printf("arith signed-div %d\n", h);

    /* Unsigned division/remainder incl. values above INT_MAX. */
    h = 0;
    u = 0xdeadbeefu;
    for (j = 0; j < 12; j++) {
        d = dvals[j];
        if (d == 0)
            continue;
        if (d < 0)
            d = -d;
        h = checksum(h, (int)(u / (unsigned int)d));
        h = checksum(h, (int)(u % (unsigned int)d));
        u = u * 1103515245u + 12345u;
    }
    h = checksum(h, (int)(0xffffffffu / 3u));
    h = checksum(h, (int)(0xffffffffu % 7u));
    h = checksum(h, (int)(2147483648u / 10u));
    h = checksum(h, (int)(2147483648u % 10u));
    printf("arith unsigned-div %d\n", h);

    /* Wrapping unsigned multiply/add/sub and ordinary signed multiply. */
    h = 0;
    u = uid(0x80000001u);
    u = u * 2654435761u + 0x9e3779b9u;
    h = checksum(h, (int)u);
    u = uid(0xfffffff0u);
    u = u + 0x20u;
    u = u - 0x40u;
    h = checksum(h, (int)u);
    x = id(-123456);
    h = checksum(h, x * 37);
    h = checksum(h, x * -37);
    h = checksum(h, id(12345) * id(6789));
    printf("arith mul-wrap %d\n", h);

    /* Narrow types promote to int; explicit casts truncate/sign-extend. */
    {
        signed char sc = (signed char)0x80;
        unsigned char uc = (unsigned char)0x80;
        short ss = (short)0x8000;
        unsigned short us = (unsigned short)0x8000;

        h = 0;
        h = checksum(h, sc);
        h = checksum(h, uc);
        h = checksum(h, ss);
        h = checksum(h, us);
        h = checksum(h, sc + 1);
        h = checksum(h, uc + 1);
        h = checksum(h, (int)(signed char)0x7f + 1);
        h = checksum(h, (int)(unsigned char)-1);
        h = checksum(h, (int)(short)0xffff);
        h = checksum(h, (int)(unsigned short)-1);
        h = checksum(h, (int)(signed char)(0x180 + 7));
        h = checksum(h, (int)(unsigned char)(0x180 + 7));
        printf("arith narrow %d\n", h);
    }

    /* Compound assignments and pre/post increment/decrement. */
    h = 0;
    x = 100;
    x += 23;  h = checksum(h, x);
    x -= 7;   h = checksum(h, x);
    x *= 3;   h = checksum(h, x);
    x /= 5;   h = checksum(h, x);
    x %= 11;  h = checksum(h, x);
    x <<= 4;  h = checksum(h, x);
    x >>= 2;  h = checksum(h, x);
    x |= 0x55; h = checksum(h, x);
    x &= 0x7e; h = checksum(h, x);
    x ^= 0x2a; h = checksum(h, x);
    h = checksum(h, x++);
    h = checksum(h, x++);
    h = checksum(h, ++x);
    h = checksum(h, x--);
    h = checksum(h, --x);
    u = 1u;
    u <<= 31;
    h = checksum(h, (int)(u >> 31));
    h = checksum(h, (int)(u >> 1));
    printf("arith compound %d\n", h);

    /* Signed/unary/comparison operators through a non-trivial helper. */
    h = 0;
    h = checksum(h, mix_signed(123456, 77));
    h = checksum(h, mix_signed(0, -9));
    h = checksum(h, mix_signed(99991, -12345));
    h = checksum(h, (int)mix_unsigned(0x12345678u, 0x9abcdef0u));
    h = checksum(h, (int)mix_unsigned(0xffffffffu, 1u));
    h = checksum(h, -id(7));
    h = checksum(h, +id(-7));
    h = checksum(h, ~id(0));
    h = checksum(h, !id(0));
    h = checksum(h, !id(5));
    h = checksum(h, id(3) < id(4));
    h = checksum(h, id(-3) < id(4));
    h = checksum(h, uid(0xffffffffu) > uid(1u));
    h = checksum(h, id(0) == id(0));
    h = checksum(h, id(0) != id(1));
    printf("arith mix %d\n", h);

    printf("arith ok %d %d\n", h, x);
    return 0;
}
