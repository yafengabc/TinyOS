#include "lib.h"
#include <stdarg.h>

/* Variadic 64-bit arguments: even-register / 8-byte alignment of the save
 * cursor, mixed int/pointer/i64 sequences, and values crossing the
 * register/stack boundary. */

static int fold(int h, unsigned int v)
{
    return (int)((unsigned int)h * 131u + v);
}

static uint64_t sum_va64(int n, va_list ap)
{
    uint64_t s = 0x123456789abcdef0ULL;
    int i;

    for (i = 0; i < n; i++) {
        int64_t v = va_arg(ap, int64_t);
        s = (s * 33ULL) ^ (uint64_t)v;
        s += (uint64_t)v << 7;
    }
    return s;
}

static uint64_t vsum64(int n, ...)
{
    va_list ap;
    uint64_t r;

    va_start(ap, n);
    r = sum_va64(n, ap);
    va_end(ap);
    return r;
}

static uint64_t vmixed(int tag, ...)
{
    va_list ap;
    uint64_t r = 0x9e3779b97f4a7c15ULL;

    va_start(ap, tag);
    r ^= (uint64_t)va_arg(ap, int);
    r += (uint64_t)va_arg(ap, uint64_t);
    {
        int *mp = va_arg(ap, void *);
        r ^= (uint64_t)(uint32_t)*mp;
    }
    r += (uint64_t)va_arg(ap, int64_t);
    r ^= (uint64_t)va_arg(ap, unsigned int) << 32;
    r += (uint64_t)va_arg(ap, int64_t);
    r ^= (uint64_t)va_arg(ap, uint64_t);
    va_end(ap);
    return r;
}

static uint64_t vsecond(int tag, ...)
{
    va_list ap;
    uint64_t r;

    va_start(ap, tag);
    r = (uint64_t)va_arg(ap, int);
    r += (uint64_t)va_arg(ap, uint64_t) * 3ULL;
    r ^= (uint64_t)va_arg(ap, int);
    r += (uint64_t)va_arg(ap, int64_t) * 5ULL;
    va_end(ap);
    return r;
}

int main(void)
{
    uint64_t r;
    int h = 0;
    int marker = 0x13572468;

    r = vsum64(1, (int64_t)7);
    printf("va64 one %d %d\n", (int)r, (int)(r >> 32));
    r = vsum64(2, (int64_t)-1234567890123LL, (int64_t)0x1122334455667788LL);
    printf("va64 two %d %d\n", (int)r, (int)(r >> 32));
    r = vsum64(6, (int64_t)1, (int64_t)-2, (int64_t)0x100000000LL,
               (int64_t)-0x100000001LL, (int64_t)0x7fffffffffffffffLL,
               (int64_t)-0x7fffffffffffffffLL - 1);
    printf("va64 six %d %d\n", (int)r, (int)(r >> 32));

    r = vmixed(3, -17, 0x0123456789abcdefULL, &marker,
               -0x102030405060708LL, 0xdeadbeefu, 42LL, 0xfedcba9876543210ULL);
    printf("va64 mixed %d %d\n", (int)r, (int)(r >> 32));
    r = vsecond(4, 11, 0x123456789ULL, -22, -0x777777777LL);
    printf("va64 second %d %d\n", (int)r, (int)(r >> 32));

    h = fold(h, (int)r);
    h = fold(h, (int)(r >> 32));
    printf("va64 ok %d\n", h);
    return 0;
}
