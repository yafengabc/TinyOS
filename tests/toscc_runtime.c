#include "lib.h"

/* Runtime regression fixture for toscc output.
 *
 * The compiler tests check encodings, IR and assembly; this program is built
 * by toscc in several optimization modes and then actually executed under
 * TinyOS in QEMU (scripts/toscc-regress.py).  It deliberately keeps a mix
 * of recursion, loops, switch, pointer/array access and division/remainder
 * across function calls so a bad compressed instruction, branch relaxation
 * or register-allocation rewrite cannot pass as a merely "smaller .tos". */

static int g_state = 3;

static int fib(int n)
{
    if (n < 2)
        return n;
    return fib(n - 1) + fib(n - 2);
}

static int loops(int n)
{
    int i;
    int s = 0;

    for (i = 0; i < n; i++)
        s += i * 3;
    return s;
}

static int switchy(int x)
{
    switch (x & 3) {
    case 0:  return 11;
    case 1:  return 22;
    case 2:  return 33;
    default: return 44;
    }
}

static int arrsum(void)
{
    int a[8];
    int i;
    int s = 0;

    for (i = 0; i < 8; i++)
        a[i] = i * i + 1;
    for (i = 0; i < 8; i++)
        s += a[i];
    return s;
}

static int divs(int x)
{
    return x / 37 + x % 37;
}

int main(int argc, char *argv[])
{
    int sw = switchy(0) + switchy(1) + switchy(2) + switchy(3);

    g_state += 7;
    if (fib(10) != 55 || loops(100) != 14850 || sw != 110 ||
        arrsum() != 148 || divs(9999) != 279 || g_state != 10) {
        puts("TOSCC-BAD\n");
        return 1;
    }

    printf("TOSCC-OK %s 55 14850 110 148 279 10\n",
           argc > 1 ? argv[1] : "-");
    return 0;
}
