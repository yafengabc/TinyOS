#include "lib.h"
#include <stdarg.h>

/* Variadic functions: fixed and variadic arguments across the register and
 * stack boundary, char/int promotions, pointers, va_list forwarding and a
 * variadic formatter built on va_arg. */

static int fold(int h, unsigned int v)
{
    return (int)((unsigned int)h * 131u + v);
}

static int sum_va(int n, va_list ap)
{
    int i;
    int s = 0;

    for (i = 0; i < n; i++)
        s = fold(s, (unsigned int)va_arg(ap, int));
    return s;
}

static int sum_ints(int n, ...)
{
    va_list ap;
    int r;

    va_start(ap, n);
    r = sum_va(n, ap);
    va_end(ap);
    return r;
}

static int sum_mixed(int n, ...)
{
    va_list ap;
    int i, r = 0;

    va_start(ap, n);
    for (i = 0; i < n; i++) {
        if ((i & 1) == 0) {
            int v = va_arg(ap, int);
            r = fold(r, (unsigned int)v);
        } else {
            const char *s = va_arg(ap, const char *);
            while (*s)
                r = fold(r, (unsigned int)(unsigned char)*s++);
        }
    }
    va_end(ap);
    return r;
}

static int pack_va(int n, ...)
{
    va_list ap;
    unsigned int r = 0x12345678u;

    va_start(ap, n);
    while (n-- > 0) {
        unsigned int a = (unsigned int)va_arg(ap, int);
        unsigned int b = (unsigned int)va_arg(ap, int);
        r = (r * 33u) ^ (a + b * 17u) ^ (r >> 7);
        r += a ^ 0x9e3779b9u;
    }
    va_end(ap);
    return (int)r;
}

int main(void)
{
    int h = 0;
    int i;

    h = fold(h, (unsigned int)sum_ints(0));
    h = fold(h, (unsigned int)sum_ints(1, 7));
    h = fold(h, (unsigned int)sum_ints(3, -11, 22, -33));
    h = fold(h, (unsigned int)sum_ints(6, 1, 2, 3, 4, 5, 6));
    h = fold(h, (unsigned int)sum_ints(8, -1, 100, -1000, 10000, -55, 66, 77, 88));
    h = fold(h, (unsigned int)sum_ints(12, 9, 8, 7, 6, 5, 4, 3, 2, 1, 0, -1, -2));
    printf("varargs ints %d\n", h);

    h = 0;
    h = fold(h, (unsigned int)sum_mixed(0));
    h = fold(h, (unsigned int)sum_mixed(1, 42));
    h = fold(h, (unsigned int)sum_mixed(2, -7, "abc"));
    h = fold(h, (unsigned int)sum_mixed(5, 12345, "hello", -99, "world!",
                                        0x7fffffff));
    h = fold(h, (unsigned int)sum_mixed(8, 1, "a", 2, "bb", 3, "ccc", 4, "dddd"));
    printf("varargs mixed %d\n", h);

    h = 0;
    for (i = 0; i < 7; i++)
        h = fold(h, (unsigned int)pack_va(
            i, 1, 2, 3, 4, 5, 6, 7, -8, 9, -10, 11, -12, 13, -14));
    printf("varargs pack %d\n", h);

    printf("varargs fmt %d/%u/%x/%c/%s/%d/%d/%d/%d\n",
           -12345, 4000000000u, 0xbeefu, 'K', "tail", 7, -8, 9, -10);
    return 0;
}
