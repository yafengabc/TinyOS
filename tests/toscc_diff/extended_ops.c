#include "lib.h"

/* Coverage for the extended front-end/back-end support exercised by the
 * userland tools: bit-fields, duplicate tentative definitions, software
 * binary32 arithmetic/comparisons, global float initialisers and 64-bit
 * division/remainder (including signed).  Everything is deterministic and
 * printed as integers/test hashes so both compilers run the same runtime. */

static int dup_tentative;
static int dup_tentative = 9;
static int dup_tentative;

struct bf {
    unsigned int a : 3;
    unsigned int b : 5;
    unsigned int c : 11;
    unsigned int d : 13;
    int s : 5;
};

static struct bf gbf;

static int fold(int h, unsigned int v)
{
    return (int)((unsigned int)h * 33u + v);
}

static int bitfield_test(void)
{
    struct bf x;
    int i, h = 0;

    gbf.a = 5;
    gbf.b = 17;
    gbf.c = 1300;
    gbf.d = 5000;
    gbf.s = -7;
    h = fold(h, gbf.a);
    h = fold(h, gbf.b);
    h = fold(h, gbf.c);
    h = fold(h, gbf.d);
    h = fold(h, (unsigned int)gbf.s);

    gbf.a += 6;                 /* 11 -> 3 in a 3-bit field */
    gbf.s += 5;                 /* -7 + 5 = -2 */
    h = fold(h, gbf.a);
    h = fold(h, (unsigned int)gbf.s);

    for (i = 0; i < 20; i++) {
        x.a = (unsigned int)(i + 1);
        x.b = (unsigned int)(i * 3 + 2);
        x.c = (unsigned int)(i * 257 + 123);
        x.d = (unsigned int)(i * 997 + 17);
        x.s = (int)(i - 10);
        h = fold(h, x.a);
        h = fold(h, x.b);
        h = fold(h, x.c);
        h = fold(h, x.d);
        h = fold(h, (unsigned int)x.s);
        x.b++;
        h = fold(h, x.b);
    }
    return h;
}

static unsigned int fbits(float x)
{
    union {
        float f;
        unsigned int u;
    } v;
    v.f = x;
    return v.u;
}

static float fadd(float a, float b) { return a + b; }
static float fsub(float a, float b) { return a - b; }
static float fmul(float a, float b) { return a * b; }
static float fdiv(float a, float b) { return a / b; }

static const float ftab[4] = {
    1.5f, -2.25f, 1.0f / 4.0f, 3.0f * 2.0f + 0.5f
};

static int float_test(void)
{
    volatile float a = 1.5f, b = -2.25f, c = 0.1f;
    float r;
    int h = 0;

    r = fadd(a, b);
    h = fold(h, fbits(r));
    r = fsub(a, b);
    h = fold(h, fbits(r));
    r = fmul(a, c);
    h = fold(h, fbits(r));
    r = fdiv(a, b);
    h = fold(h, fbits(r));
    h = fold(h, fbits(ftab[0]));
    h = fold(h, fbits(ftab[1]));
    h = fold(h, fbits(ftab[2]));
    h = fold(h, fbits(ftab[3]));
    h = fold(h, (unsigned int)(a < b));
    h = fold(h, (unsigned int)(a > b));
    h = fold(h, (unsigned int)(a <= a));
    h = fold(h, (unsigned int)(a >= b));
    h = fold(h, (unsigned int)(a == 1.5f));
    h = fold(h, (unsigned int)(a != b));
    return h;
}

static uint64_t u64_make(unsigned int hi, unsigned int lo)
{
    return ((uint64_t)hi << 32) | (uint64_t)lo;
}

static unsigned int u64_lo(uint64_t v) { return (unsigned int)v; }
static unsigned int u64_hi(uint64_t v) { return (unsigned int)(v >> 32); }

static uint64_t u64_num;
static uint64_t u64_den;

static int div64_test(void)
{
    static const unsigned int dens[5] = {
        3u, 7u, 0xffffffffu, 1u, 0x1234u
    };
    int i, h = 0;
    u64_num = u64_make(0x12345678u, 0x9abcdef0u);
    for (i = 0; i < 5; i++) {
        uint64_t d, q, r;
        u64_den = (i == 2) ? u64_make(1u, 3u) : (uint64_t)dens[i];
        d = u64_den;
        q = u64_num / d;
        r = u64_num % d;
        h = fold(h, u64_lo(q));
        h = fold(h, u64_hi(q));
        h = fold(h, u64_lo(r));
        h = fold(h, u64_hi(r));
    }

    /* Signed division and remainder with negative operands. */
    for (i = 0; i < 4; i++) {
        int64_t a = (i & 1) ? -(int64_t)u64_make(0, 1234567u + i)
                            : (int64_t)u64_make(0, 9876543u + i);
        int64_t b = (i & 2) ? -(int64_t)(37u + i) : (int64_t)(37u + i);
        int64_t q = a / b;
        int64_t r = a % b;
        h = fold(h, u64_lo((uint64_t)q));
        h = fold(h, u64_lo((uint64_t)r));
        h = fold(h, (q < 0) ? 1u : 0u);
        h = fold(h, (r < 0) ? 1u : 0u);
    }
    return h;
}

int main(void)
{
    printf("extended %d %d %d %d\n", dup_tentative, bitfield_test(),
           float_test(), div64_test());
    return 0;
}
