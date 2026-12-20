#include "lib.h"
#include <stdarg.h>

/* va_copy and independent cursor advancement, forwarding copies to helpers,
 * mixed int/pointer/int64 variadic lists and reuse after va_end. */

static int fold(int h, unsigned int v)
{
    return (int)((unsigned int)h * 131u + v);
}

static int consume_mix(int n, va_list ap)
{
    int i, r = 0;

    for (i = 0; i < n; i++) {
        if ((i % 3) == 0) {
            int v = va_arg(ap, int);
            r = fold(r, (unsigned int)v);
            r = fold(r, (unsigned int)(v * 3));
        } else if ((i % 3) == 1) {
            const char *s = va_arg(ap, const char *);
            while (*s)
                r = fold(r, (unsigned int)(unsigned char)*s++);
        } else {
            uint64_t x = va_arg(ap, uint64_t);
            r = fold(r, (unsigned int)x);
            r = fold(r, (unsigned int)(x >> 32));
        }
    }
    return r;
}

static int copy_mix(int n, ...)
{
    va_list ap, all, tail, second;
    int i, r = 0;

    va_start(ap, n);
    va_copy(all, ap);
    for (i = 0; i < n; i++) {
        if ((i % 3) == 0) {
            int v = va_arg(ap, int);
            r = fold(r, (unsigned int)v);
            r = fold(r, (unsigned int)(v * 3));
        } else if ((i % 3) == 1) {
            const char *s = va_arg(ap, const char *);
            while (*s)
                r = fold(r, (unsigned int)(unsigned char)*s++);
        } else {
            uint64_t x = va_arg(ap, uint64_t);
            r = fold(r, (unsigned int)x);
            r = fold(r, (unsigned int)(x >> 32));
        }
        if (i == 1)
            va_copy(second, ap);
    }
    va_copy(tail, ap);
    r = fold(r, (unsigned int)consume_mix(n, all));
    {
        uint64_t sv = va_arg(second, uint64_t);
        int si = va_arg(second, int);
        r = fold(r, (unsigned int)sv);
        r = fold(r, (unsigned int)(sv >> 32));
        r = fold(r, (unsigned int)si);
    }
    r = fold(r, (unsigned int)(va_arg(tail, int) & 0xffff));
    va_end(tail);
    va_end(second);
    va_end(all);
    va_end(ap);
    return r;
}

static int copy_twice(int seed, ...)
{
    va_list a, b, c;
    int r, x, y, z;

    va_start(a, seed);
    va_copy(b, a);
    x = va_arg(a, int);
    y = va_arg(b, int);
    va_copy(c, a);
    z = va_arg(c, int);
    r = fold(seed, (unsigned int)x);
    r = fold(r, (unsigned int)y);
    r = fold(r, (unsigned int)z);
    r = fold(r, (unsigned int)va_arg(a, int));
    r = fold(r, (unsigned int)va_arg(a, int));
    r = fold(r, (unsigned int)va_arg(b, int));
    r = fold(r, (unsigned int)va_arg(c, int));
    va_end(c);
    va_end(b);
    va_end(a);
    return r;
}

static int64_t vcopy64(int n, ...)
{
    va_list ap, cp;
    uint64_t s = 0x1122334455667788ULL;
    int i;

    va_start(ap, n);
    va_copy(cp, ap);
    for (i = 0; i < n; i++)
        s += (uint64_t)va_arg(ap, uint64_t) * (uint64_t)(i + 3);
    for (i = 0; i < n; i++)
        s ^= (uint64_t)va_arg(cp, uint64_t) << (i * 3 + 1);
    va_end(cp);
    va_end(ap);
    return (int64_t)s;
}

int main(void)
{
    int h = 0;
    int i;
    int64_t q;

    h = fold(h, (unsigned int)copy_mix(6, -11, "alpha", 0x123456789abcdef0ULL,
                                       -222, "beta!", 0x8000000000000000ULL, 0));
    h = fold(h, (unsigned int)copy_mix(9, 7, "xy", 0x00000001ffffffffULL,
                                       -8, "zeta", 0xfedcba9876543210ULL,
                                       99, "Q", 0xffffffffffffffffULL, 13));
    h = fold(h, (unsigned int)copy_twice(5, 10, 20, 30, 40, 50, 60));
    h = fold(h, (unsigned int)copy_twice(-3, -1, -2, -3, -4, -5, -6));
    for (i = 0; i < 5; i++) {
        q = vcopy64(4, 0x0102030405060708ULL + (uint64_t)i,
                    0xfedcba9876543210ULL - (uint64_t)i * 3,
                    (uint64_t)i << 33, 0x0101010101010101ULL * (uint64_t)(i + 1));
        h = fold(h, (unsigned int)q);
        h = fold(h, (unsigned int)((uint64_t)q >> 32));
    }
    printf("varargs copy %d\n", h);
    return 0;
}
