#include "lib.h"

/* Bitwise logic, variable shifts, rotations, comparisons and small bit
 * algorithms.  Every shift amount is in 0..31 and all shifts with a
 * negative operand are done through unsigned types. */

static int fold(int h, int v)
{
    return (int)((unsigned int)h * 65599u + (unsigned int)v);
}

static unsigned int rotl(unsigned int x, int n)
{
    return (x << n) | (x >> ((32 - n) & 31));
}

static unsigned int rotr(unsigned int x, int n)
{
    return (x >> n) | (x << ((32 - n) & 31));
}

static int popcount(unsigned int x)
{
    int n = 0;

    while (x) {
        n += (int)(x & 1u);
        x >>= 1;
    }
    return n;
}

static unsigned int reverse_bits(unsigned int x)
{
    unsigned int r = 0;
    int i;

    for (i = 0; i < 32; i++) {
        r = (r << 1) | (x & 1u);
        x >>= 1;
    }
    return r;
}

static unsigned int swap16(unsigned int x)
{
    return ((x & 0x00ff00ffu) << 8) | ((x >> 8) & 0x00ff00ffu);
}

static int signed_cmp_chain(int a, int b, int c)
{
    int r = 0;

    r = (a < b) + 2 * (a <= b) + 4 * (a > b) + 8 * (a >= b);
    r += 16 * (b == c) + 32 * (b != c);
    if (a < b && b < c)
        r |= 64;
    if (a < b || b < c)
        r |= 128;
    return r;
}

int main(void)
{
    unsigned int vals[8];
    int shifts[7];
    int h = 0;
    int i, j;
    unsigned int x, y;

    vals[0] = 0x00000000u;
    vals[1] = 0x00000001u;
    vals[2] = 0x80000000u;
    vals[3] = 0xffffffffu;
    vals[4] = 0x12345678u;
    vals[5] = 0xdeadbeefu;
    vals[6] = 0x00ff00ffu;
    vals[7] = 0xaaaaaaaau;
    shifts[0] = 0;
    shifts[1] = 1;
    shifts[2] = 5;
    shifts[3] = 15;
    shifts[4] = 16;
    shifts[5] = 24;
    shifts[6] = 31;

    h = 0;
    for (i = 0; i < 8; i++) {
        x = vals[i];
        h = fold(h, (int)(x & 0x0f0f0f0fu));
        h = fold(h, (int)(x | 0x80000001u));
        h = fold(h, (int)(x ^ 0x5a5a5a5au));
        h = fold(h, (int)(~x));
        for (j = 0; j < 7; j++) {
            y = x << shifts[j];
            h = fold(h, (int)y);
            y = x >> shifts[j];
            h = fold(h, (int)y);
        }
    }
    printf("bits logic %d\n", h);

    h = 0;
    for (i = 0; i < 8; i++) {
        for (j = 1; j < 7; j++) {
            h = fold(h, (int)rotl(vals[i], shifts[j]));
            h = fold(h, (int)rotr(vals[i], shifts[j]));
        }
        h = fold(h, popcount(vals[i]));
        h = fold(h, (int)reverse_bits(vals[i]) ^ (int)swap16(vals[i]));
    }
    printf("bits alg %d\n", h);

    h = 0;
    for (i = 0; i < 8; i++) {
        for (j = 0; j < 8; j++) {
            if (vals[i] < vals[j])  h = fold(h, 1);
            if (vals[i] <= vals[j]) h = fold(h, 2);
            if (vals[i] > vals[j])  h = fold(h, 3);
            if (vals[i] >= vals[j]) h = fold(h, 4);
            if (vals[i] == vals[j]) h = fold(h, 5);
            if (vals[i] != vals[j]) h = fold(h, 6);
        }
    }
    printf("bits unsigned-cmp %d\n", h);

    h = 0;
    h = fold(h, signed_cmp_chain(-7, 0, 0));
    h = fold(h, signed_cmp_chain(-7, -3, 5));
    h = fold(h, signed_cmp_chain(4, 4, -1));
    h = fold(h, signed_cmp_chain(-2147483647 - 1, -1, 0));
    h = fold(h, signed_cmp_chain(2147483647, 0, 2147483647));
    {
        int a = -100, b = 100;
        unsigned int ua = (unsigned int)a, ub = (unsigned int)b;
        h = fold(h, a < 0);
        h = fold(h, ua > ub);
        h = fold(h, (a >> 1) < 0);   /* -100 >> 1: implementation-defined but same insn */
        h = fold(h, (int)(ua >> 31));
        h = fold(h, (int)((unsigned int)(a ^ b) >> 1));
    }
    printf("bits signed-cmp %d\n", h);

    /* Boolean and conditional operators on bit patterns. */
    h = 0;
    x = 0x0f0f0f0fu;
    y = 0x00ff00ffu;
    h = fold(h, (x && y) + (x || y) * 2 + (!x) * 4 + (!y) * 8);
    h = fold(h, (x & y) ? 11 : 22);
    h = fold(h, (x | y) ? 33 : 44);
    h = fold(h, (x ^ x) ? 55 : 66);
    h = fold(h, (int)(x > y ? x - y : y - x));
    h = fold(h, (int)((x & 0x80000000u) == 0u));
    printf("bits bool %d\n", h);

    printf("bits ok %d\n", h);
    return 0;
}
