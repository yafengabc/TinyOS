#include "lib.h"

/* Small loops with the shapes the optimiser rewrites: fixed trip counts,
 * pointer walks, nested loops, increment-by-two, break/continue, loop-carried
 * values and arrays with potentially aliasing pointers. */

static int fold(int h, unsigned int v)
{
    return (int)((unsigned int)h * 131u + v);
}

static int fixed_loops(int seed)
{
    int a[20];
    int i, s = 0;

    for (i = 0; i < 20; i++)
        a[i] = seed + i * 3 - i * i;
    for (i = 0; i < 4; i++)
        s += a[i] + a[i + 8] * 2;
    for (i = 0; i < 8; i++)
        s ^= a[i * 2] + i * 17;
    for (i = 0; i < 16; i += 2)
        s += a[i] * 3 + a[i + 1];
    for (i = 1; i < 17; i += 3)
        s -= a[i] * 5;
    for (i = 19; i >= 0; i -= 4)
        s = fold(s, (unsigned int)a[i]);
    return s;
}

static int runtime_loop(int n)
{
    int i, s = 0;

    for (i = 0; i < n; i++) {
        if ((i & 3) == 2)
            continue;
        s += i * i + i * 7 - 1;
    }
    return s;
}

static int ptr_walk(int seed)
{
    int a[24];
    int *p;
    int *q;
    int i, s = 0;

    for (i = 0; i < 24; i++)
        a[i] = i * 5 + seed;
    for (p = a; p < a + 24; p++)
        s += *p;
    for (p = a + 23; p >= a; p -= 2)
        s = fold(s, (unsigned int)*p);
    p = a;
    q = a + 4;
    for (i = 0; i < 12; i++) {
        p[i] = p[i] + q[i] * 3;
        q[i] = q[i] - p[i];
        if ((i & 3) == 3) {
            p[i] += 1;
            continue;
        }
        s = fold(s, (unsigned int)(p[i] + q[i]));
    }
    for (i = 0; i < 24; i += 3)
        s = fold(s, (unsigned int)a[i]);
    return s;
}

static int nested_loops(int n)
{
    int i, j, s = 0;

    for (i = 0; i < n; i++) {
        for (j = 0; j < 8; j++) {
            if (j == 6)
                break;
            if ((i + j) & 1)
                continue;
            s += i * 11 + j * 13 + (i ^ j);
        }
        if (s > 1000000)
            break;
    }
    while (n > 0) {
        s += n * 2;
        n--;
        if (n == 3)
            break;
    }
    return s;
}

static int while_cond(int limit)
{
    int i = 1, s = 1;

    while (i < limit) {
        s = s * 3 + i;
        i = i * 2 + 1;
    }
    do {
        s -= 1;
        if (s < 0)
            s = -s;
    } while (s > 100000 && s < 1000000);
    return s;
}

int main(void)
{
    static const int counts[] = { 0, 1, 2, 3, 4, 5, 7, 8, 9, 15, 16, 17, 31, 64 };
    int h = 0;
    int i;

    for (i = -3; i <= 4; i++)
        h = fold(h, (unsigned int)fixed_loops(i));
    printf("loops fixed %d\n", h);

    h = 0;
    for (i = 0; i < (int)(sizeof(counts) / sizeof(counts[0])); i++)
        h = fold(h, (unsigned int)runtime_loop(counts[i]));
    printf("loops runtime %d\n", h);

    h = 0;
    for (i = 0; i < 5; i++)
        h = fold(h, (unsigned int)ptr_walk(i * 7 - 11));
    printf("loops pointers %d\n", h);

    h = 0;
    for (i = 0; i < 9; i++)
        h = fold(h, (unsigned int)nested_loops(i * 3));
    h = fold(h, (unsigned int)while_cond(5));
    h = fold(h, (unsigned int)while_cond(200));
    printf("loops nested %d\n", h);

    return 0;
}
