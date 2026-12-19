#include "lib.h"

/* Multiplication by constants across the strength-reduction space: 0, 1,
 * powers of two, 2^n +/- 1, small odd/even values, negative constants and
 * large factors, plus mixed shift/add expressions. */

typedef int (*mfn)(int);

static int fold(int h, unsigned int v)
{
    return (int)((unsigned int)h * 131u + v);
}

#define MULFN(name, expr) static int name(int x) { return expr; }
MULFN(m0, x * 0)
MULFN(m1, x * 1)
MULFN(m2, x * 2)
MULFN(m3, x * 3)
MULFN(m5, x * 5)
MULFN(m7, x * 7)
MULFN(m9, x * 9)
MULFN(m10, x * 10)
MULFN(m15, x * 15)
MULFN(m17, x * 17)
MULFN(m31, x * 31)
MULFN(m33, x * 33)
MULFN(m63, x * 63)
MULFN(m65, x * 65)
MULFN(m127, x * 127)
MULFN(m129, x * 129)
MULFN(m255, x * 255)
MULFN(m256, x * 256)
MULFN(m257, x * 257)
MULFN(m1000, x * 1000)
MULFN(m65537, x * 65537)
MULFN(mm1, x * -1)
MULFN(mm3, x * -7)
MULFN(mm8, x * -16)
MULFN(mm65537, x * -65537)
MULFN(mbig, x * 1000003)

static int mix(int x)
{
    int a = x * 5 + 3;
    int b = (x << 3) - (x << 1) + x;
    int c = ((x << 4) + (x << 2) + 1) - (x << 1);
    int d = (x * 13) ^ (x * 7) ^ (x * -9);
    return a + b * 3 + c * 5 + d;
}

static unsigned int umix(unsigned int x)
{
    unsigned int a = x * 33u + 7u;
    unsigned int b = (x << 7) - x;
    unsigned int c = (x << 5) + (x << 3) + (x << 1) + 1u;
    return (a ^ b) + (c * 5u);
}

int main(void)
{
    static const mfn fns[] = {
        m0, m1, m2, m3, m5, m7, m9, m10, m15, m17, m31, m33, m63, m65,
        m127, m129, m255, m256, m257, m1000, m65537, mm1, mm3, mm8, mm65537, mbig
    };
    static const int vals[] = {
        0, 1, -1, 2, 7, -13, 12345, -123456, 0x12345678, -2147483647
    };
    int h = 0;
    int i, j;

    for (i = 0; i < (int)(sizeof(fns) / sizeof(fns[0])); i++)
        for (j = 0; j < (int)(sizeof(vals) / sizeof(vals[0])); j++)
            h = fold(h, (unsigned int)fns[i](vals[j]));
    printf("mulconst signed %d\n", h);

    h = 0;
    for (i = 0; i < (int)(sizeof(vals) / sizeof(vals[0])); i++) {
        h = fold(h, (unsigned int)mix(vals[i]));
        h = fold(h, umix((unsigned int)vals[i]));
    }
    printf("mulconst mix %d\n", h);
    return 0;
}
