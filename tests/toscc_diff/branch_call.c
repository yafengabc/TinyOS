#include "lib.h"

/* Comparisons against 1 on arbitrary integers, and a call result reused
 * across arithmetic and bitwise-not.  Both shapes used to be miscompiled by
 * ARM/RV32 post-RA peepholes when a temporary had to stay live. */

static int calls;
static int getda(void)
{
    calls++;
    return 32;
}

static int align_fn(int tf)
{
    int da = getda();
    int a = tf + da - 1;
    int b = da - 1;
    return a & ~b;
}

static int eq1(int x)
{
    if (x == 1)
        return 100 + x;
    return 200 + x;
}

static int ne1(int x)
{
    if (x != 1)
        return 300 + x;
    return 400 + x;
}

static int collect(int x)
{
    int r = 0;

    if (x == 1)
        r += 1;
    if (x != 1)
        r += 2;
    if (x == 0)
        r += 4;
    if (x == -1)
        r += 8;
    return r;
}

int main(void)
{
    static const int vals[8] = { -2, -1, 0, 1, 2, 3, -2147483647 - 1, 2147483647 };
    int h = 0;
    int i;

    for (i = 0; i < 8; i++) {
        int x = vals[i];
        h = h * 31 + eq1(x);
        h = h * 31 + ne1(x);
        h = h * 31 + collect(x);
    }
    for (i = 0; i < 5; i++) {
        int v = align_fn(2268 + i * 37);
        h = h * 31 + v;
    }
    h = h * 31 + calls;
    printf("branch_call %d\n", h);
    return 0;
}
