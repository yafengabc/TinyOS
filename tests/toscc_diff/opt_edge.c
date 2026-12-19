#include "lib.h"

/* Optimiser correctness edges: constant folding, division magic numbers,
 * algebraic identities, value numbering/CSE, loop-invariant hoisting,
 * aliasing stores, and side effects inside expressions. */

static int g_counter = 3;
static int g_arr[8] = { 5, -2, 9, 4, -7, 11, 0, 6 };

static int fold(int h, unsigned int v)
{
    return (int)((unsigned int)h * 131u + v);
}

static int add_to_global(int v)
{
    g_counter += v;
    return g_counter;
}

static int noinline_like(int x)
{
    g_counter = g_counter * 3 + x;
    return g_counter;
}

int main(void)
{
    int h = 0;
    int x, y, z;
    int i, j;
    int *p;
    int *q;
    int vals[9];
    int divisors[8];

    /* Algebraic identities and constant conditions. */
    x = 12345;
    h = fold(h, (unsigned int)(x + 0));
    h = fold(h, (unsigned int)(x - 0));
    h = fold(h, (unsigned int)(x * 1));
    h = fold(h, (unsigned int)(x * 0));
    h = fold(h, (unsigned int)(x ^ 0));
    h = fold(h, (unsigned int)(x & 0xffffffffu));
    h = fold(h, (unsigned int)(x | 0));
    h = fold(h, (unsigned int)(x ^ x));
    h = fold(h, (unsigned int)(x & x));
    h = fold(h, (unsigned int)(x | x));
    h = fold(h, (unsigned int)((x << 1) >> 1));
    h = fold(h, (unsigned int)(1 ? x : 77));
    h = fold(h, (unsigned int)(0 ? 77 : x));
    h = fold(h, (unsigned int)(1 && x));
    h = fold(h, (unsigned int)(0 || x));
    printf("edge fold %d\n", h);

    /* Division/remainder by negative and large constants. */
    vals[0] = -2147483647;
    vals[1] = -1000003;
    vals[2] = -65537;
    vals[3] = -999;
    vals[4] = -1;
    vals[5] = 0;
    vals[6] = 1;
    vals[7] = 999;
    vals[8] = 2147483647;
    divisors[0] = -2147483647;
    divisors[1] = -1000003;
    divisors[2] = 37;
    divisors[3] = -37;
    divisors[4] = 65537;
    divisors[5] = 10;
    divisors[6] = -7;
    divisors[7] = 3;
    h = 0;
    for (i = 0; i < 9; i++) {
        for (j = 0; j < 8; j++) {
            x = vals[i];
            h = fold(h, (unsigned int)(x / divisors[j]));
            h = fold(h, (unsigned int)(x % divisors[j]));
        }
        h = fold(h, (unsigned int)((unsigned int)vals[i] / 37u));
        h = fold(h, (unsigned int)((unsigned int)vals[i] % 37u));
    }
    printf("edge div %d\n", h);

    /* Repeat identical expressions and repeated loads; intervening calls
     * must stop CSE from reusing a value that the call could change. */
    h = 0;
    x = 17;
    y = 29;
    z = (x * 13 + y * 7) + (x * 13 + y * 7);
    h = fold(h, (unsigned int)z);
    p = &g_arr[0];
    h = fold(h, (unsigned int)(p[2] + p[2] + p[4]));
    h = fold(h, (unsigned int)add_to_global(5));
    h = fold(h, (unsigned int)(p[2] + p[2] + p[4]));
    h = fold(h, (unsigned int)noinline_like(2));
    h = fold(h, (unsigned int)(p[2] + p[2] + p[4]));
    h = fold(h, (unsigned int)noinline_like(2));
    printf("edge cse %d\n", h);

    /* Loop-invariant loads and addresses around writes to unrelated cells.
     * Arrays are indexed so the optimiser cannot turn every read into a
     * constant, and one offset is updated on every iteration. */
    h = 0;
    {
        int sum = 0;
        int k = 3;
        int kk = 5;

        for (i = 0; i < 2000; i++) {
            int idx = (i + k) & 7;
            sum += g_arr[idx] * k + g_arr[kk] * kk;
            if ((i & 31) == 0)
                g_arr[6] += 1;
        }
        h = fold(h, (unsigned int)sum);
        h = fold(h, (unsigned int)g_arr[6]);
    }
    printf("edge loop %d\n", h);

    /* Pointers that may alias: both writes must be visible in order. */
    h = 0;
    {
        int a[6] = { 1, 2, 3, 4, 5, 6 };
        p = a;
        q = a;
        for (i = 0; i < 5; i++) {
            p[i] = p[i] * 2 + q[i + 1];
            q[i + 1] = q[i + 1] - i;
        }
        for (i = 0; i < 6; i++)
            h = fold(h, (unsigned int)a[i]);
        p = &a[2];
        q = &a[2];
        *p += 9;
        h = fold(h, (unsigned int)*q);
        *q *= 2;
        h = fold(h, (unsigned int)*p);
    }
    printf("edge alias %d\n", h);

    /* Side effects and pure folding mixed in one expression. */
    h = 0;
    g_counter = 10;
    {
        int t1 = g_counter++;
        int t2 = ++g_counter;
        g_counter += 3;
        x = t1 + t2 * 2 + g_counter;
    }
    h = fold(h, (unsigned int)x);
    h = fold(h, (unsigned int)g_counter);
    y = (g_counter = 4, g_counter + 5);
    h = fold(h, (unsigned int)y);
    z = (x > 0) ? (g_counter = 7, x + 1) : (g_counter = 9, x - 1);
    h = fold(h, (unsigned int)z);
    h = fold(h, (unsigned int)g_counter);
    printf("edge side %d\n", h);

    return 0;
}
