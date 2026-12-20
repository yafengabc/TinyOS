#include "lib.h"

/* Tail calls and recursion: register and stack arguments, argument swaps,
 * 64-bit tail recursion, mutual recursion, indirect calls in return position
 * and a recursive aggregate-returning call (sret cannot be a tail call). */

struct Pair {
    int a;
    int b;
};

static int fold(int h, unsigned int v)
{
    return (int)((unsigned int)h * 131u + v);
}

static int fold64(int h, uint64_t v)
{
    h = fold(h, (unsigned int)v);
    h = fold(h, (unsigned int)(v >> 32));
    return h;
}

static int tail4(int a, int b, int c, int n)
{
    if (n <= 0)
        return a * 3 + b * 5 + c * 7;
    return tail4(b + 1, c ^ a, a - n, n - 1);
}

static int tail8(int a, int b, int c, int d, int e, int f, int g, int n)
{
    if (n <= 0)
        return a + b * 2 + c * 3 + d * 4 + e * 5 + f * 6 + g * 7;
    return tail8(b, c, d, e, f, g, a ^ n, n - 1);
}

static uint64_t tail64(uint64_t acc, int64_t delta, int n)
{
    if (n <= 0)
        return acc;
    return tail64((acc << 9) ^ (acc >> 23) ^ (uint64_t)delta,
                  delta + 0x100000001LL, n - 1);
}

static int tail_ptr(const int *p, int *out, int n)
{
    if (n <= 0)
        return *p + out[0];
    out[0] += *p;
    return tail_ptr(p + 1, out, n - 1);
}

static int is_odd_tail(int n);
static int is_even_tail(int n)
{
    if (n == 0)
        return 1;
    return is_odd_tail(n - 1);
}
static int is_odd_tail(int n)
{
    if (n == 0)
        return 0;
    return is_even_tail(n - 1);
}

static int apply_tail(int (*fn)(int, int), int a, int b)
{
    return fn(a, b);
}

static int add(int a, int b) { return a + b + 1; }
static int mixop(int a, int b) { return (a ^ b) - a / 3; }

static struct Pair tail_pair(int n, int a, int b)
{
    struct Pair p;
    if (n <= 0) {
        p.a = a;
        p.b = b;
        return p;
    }
    p = tail_pair(n - 1, b, a + b + n);
    p.a ^= n & 7;
    return p;
}

static int switch_tail(int sel, int n, int acc)
{
    switch (sel & 3) {
    case 0:
        if (n <= 0)
            return acc;
        return tail4(acc, n, sel, n);
    case 1:
        return tail4(n, acc, sel, n);
    case 2:
        return switch_tail(3, n - 1, acc + n * 3);
    default:
        if (n <= 1)
            return acc ^ 0x55aa;
        return switch_tail(0, n - 2, acc - n);
    }
}

int main(void)
{
    int h = 0;
    int i;
    int arr[8];
    int out;
    uint64_t u;

    for (i = 0; i < 8; i++)
        arr[i] = i * 7 - 11;

    for (i = 0; i <= 12; i++)
        h = fold(h, (unsigned int)tail4(i - 5, i * 3, -i, i));
    printf("tail regs %d\n", h);

    h = 0;
    for (i = 0; i <= 9; i++)
        h = fold(h, (unsigned int)tail8(i, -i, i * 2, 7 - i, i ^ 5, 3 * i - 1, -2 * i, i + 2));
    h = fold(h, (unsigned int)tail8(1, 2, 3, 4, 5, 6, 7, 11));
    printf("tail stack %d\n", h);

    h = 0;
    for (i = 3; i <= 11; i++) {
        u = tail64(0x0123456789abcdefULL, -0x123456789LL, i);
        h = fold64(h, u);
    }
    printf("tail u64 %d\n", h);

    h = 0;
    for (i = 0; i < 5; i++) {
        out = i * 13 - 4;
        h = fold(h, (unsigned int)tail_ptr(arr + i, &out, 6 - i));
        h = fold(h, (unsigned int)out);
    }
    printf("tail ptr %d\n", h);

    h = 0;
    for (i = 0; i <= 20; i++) {
        h = fold(h, (unsigned int)is_even_tail(i));
        h = fold(h, (unsigned int)is_odd_tail(i));
    }
    printf("tail mutual %d\n", h);

    h = 0;
    for (i = 0; i < 4; i++)
        h = fold(h, (unsigned int)apply_tail((i & 1) ? mixop : add, i * 9 - 4, 21 - i));
    printf("tail indirect %d\n", h);

    h = 0;
    for (i = 0; i <= 8; i++) {
        struct Pair p = tail_pair(i, i - 3, i * 2 + 1);
        h = fold(h, (unsigned int)p.a);
        h = fold(h, (unsigned int)p.b);
    }
    printf("tail pair %d\n", h);

    h = 0;
    for (i = 0; i < 8; i++) {
        h = fold(h, (unsigned int)switch_tail(i, 9 + i, i * 17));
        h = fold(h, (unsigned int)switch_tail(i + 2, 6, -i));
    }
    printf("tail switch %d\n", h);
    return 0;
}
