#include "lib.h"

/* Function calls: many arguments (stack arguments on both ABIs), function
 * pointers, recursion, mutual recursion, saves across calls and static locals. */

struct Small {
    int a;
    int b;
};

struct Wide {
    int a;
    int b;
    int c;
};

typedef int (*binop_fn)(int, int);
typedef struct Small (*pair_fn)(int, int);

static int fold(int h, unsigned int v)
{
    return (int)((unsigned int)h * 131u + v);
}

static int sum10(int a0, int a1, int a2, int a3, int a4,
                 int a5, int a6, int a7, int a8, int a9)
{
    return a0 + 2 * a1 + 3 * a2 + 4 * a3 + 5 * a4 +
           6 * a5 + 7 * a6 + 8 * a7 + 9 * a8 + 10 * a9;
}

static int sum_mixed(char a, short b, unsigned int c, int d, char e, int f)
{
    return a * 3 + b * 5 + (int)(c & 0xffffu) + d * 7 + e * 11 + f * 13;
}

static int add(int a, int b) { return a + b; }
static int sub(int a, int b) { return a - b; }
static int mul(int a, int b) { return a * b; }
static int bitx(int a, int b) { return (a ^ b) + (a & b); }

static int apply(binop_fn fn, int a, int b)
{
    return fn(a, b);
}

static int apply2(binop_fn f, binop_fn g, int x)
{
    int t = f(x, x + 1);
    return g(t, x - 1);
}

static struct Small make_small(int a, int b)
{
    struct Small s;

    s.a = a;
    s.b = b;
    return s;
}

static struct Small add_small(struct Small x, struct Small y)
{
    return make_small(x.a + y.a, x.b + y.b);
}

static struct Wide make_wide(int x)
{
    struct Wide w;

    w.a = x;
    w.b = x * 3;
    w.c = x - 17;
    return w;
}

static int use_wide(struct Wide w, int k)
{
    return w.a * 2 + w.b * 3 + w.c * 5 + k;
}

static int fib(int n)
{
    if (n < 2)
        return n;
    return fib(n - 1) + fib(n - 2);
}

static int is_even(int n);
static int is_odd(int n);

static int is_even(int n)
{
    if (n == 0)
        return 1;
    return is_odd(n - 1);
}

static int is_odd(int n)
{
    if (n == 0)
        return 0;
    return is_even(n - 1);
}

static int gcd(int a, int b)
{
    if (b == 0)
        return a < 0 ? -a : a;
    return gcd(b, a % b);
}

static int tail_sum(int n, int acc)
{
    if (n <= 0)
        return acc;
    return tail_sum(n - 1, acc + n * 3);
}

static int counter(void)
{
    static int n = 10;
    n += 3;
    return n;
}

static int keep_across_call(int x, binop_fn fn)
{
    int a = x + 1;
    int b = x * 2;
    int c = fn(a, b);
    return a + b + c;
}

int main(void)
{
    binop_fn ops[4];
    pair_fn pf;
    struct Small s1, s2, s3;
    int h = 0;
    int i;
    struct Wide w;

    h = fold(h, (unsigned int)sum10(1, 2, 3, 4, 5, 6, 7, 8, 9, 10));
    h = fold(h, (unsigned int)sum10(-1, 20, -3, 40, -5, 60, -7, 80, -9, 100));
    h = fold(h, (unsigned int)sum10(100000, 2, 30000, 4, 5000, 6, 700, 8, 90, 10));
    h = fold(h, (unsigned int)sum_mixed((char)-5, (short)-1234, 0x12345678u,
                                        -77, (char)120, 999));
    printf("funcs args %d\n", h);

    ops[0] = add;
    ops[1] = sub;
    ops[2] = mul;
    ops[3] = bitx;
    h = 0;
    for (i = 0; i < 4; i++) {
        h = fold(h, (unsigned int)ops[i](17, 5));
        h = fold(h, (unsigned int)apply(ops[i], -23, 9));
        h = fold(h, (unsigned int)apply2(ops[i], ops[(i + 1) & 3], 31 + i));
        h = fold(h, (unsigned int)keep_across_call(i - 2, ops[i]));
    }
    printf("funcs pointers %d\n", h);

    pf = make_small;
    s1 = pf(4, 7);
    s2 = add_small(s1, make_small(-10, 20));
    s3 = add_small(s2, s2);
    h = fold(h, (unsigned int)s1.a);
    h = fold(h, (unsigned int)s1.b);
    h = fold(h, (unsigned int)s2.a);
    h = fold(h, (unsigned int)s2.b);
    h = fold(h, (unsigned int)s3.a);
    h = fold(h, (unsigned int)s3.b);
    w = make_wide(19);
    h = fold(h, (unsigned int)use_wide(w, 7));
    h = fold(h, (unsigned int)make_wide(-31).c);
    printf("funcs structs %d\n", h);

    h = 0;
    for (i = 0; i <= 18; i++)
        h = fold(h, (unsigned int)fib(i));
    for (i = 0; i <= 23; i++) {
        h = fold(h, (unsigned int)is_even(i));
        h = fold(h, (unsigned int)is_odd(i));
    }
    h = fold(h, (unsigned int)gcd(1071, 462));
    h = fold(h, (unsigned int)gcd(-48, 180));
    h = fold(h, (unsigned int)tail_sum(120, 5));
    printf("funcs recursion %d\n", h);

    h = 0;
    for (i = 0; i < 8; i++)
        h = fold(h, (unsigned int)counter());
    printf("funcs static %d\n", h);

    return 0;
}
