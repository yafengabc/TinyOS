#include "lib.h"

/* 64-bit integer arithmetic, shifts, comparisons, conversions, function
 * arguments/returns and aggregate layout.  Values avoid signed overflow,
 * INT64_MIN / -1 and shift counts >= 64; unsigned arithmetic tests wraparound. */

struct Wide64 {
    char tag;
    int64_t value;
    int64_t other;
};

static int fold(int h, unsigned int v)
{
    return (int)((unsigned int)h * 131u + v);
}

static int lo32(uint64_t v)
{
    return (int)v;
}

static int hi32(uint64_t v)
{
    return (int)(v >> 32);
}

static uint64_t mix64(uint64_t x, uint64_t y)
{
    uint64_t r = x ^ (y << 7) ^ (y >> 11);

    r += x * 0x9e3779b97f4a7c15ULL;
    r ^= r >> 29;
    r ^= r << 17;
    r -= y;
    return r;
}

static int64_t add64(int64_t a, int64_t b)
{
    return a + b;
}

static int64_t sub64(int64_t a, int64_t b)
{
    return a - b;
}

static uint64_t mul64(uint64_t a, uint64_t b)
{
    return a * b;
}

static uint64_t mixed_args(int a, int64_t b, int c, uint64_t d, int e, int64_t f)
{
    uint64_t r = (uint64_t)a * 3u + (uint64_t)b;
    r ^= (uint64_t)c * 0x10001u;
    r += d * 5u;
    r ^= (uint64_t)e << 40;
    r += (uint64_t)f;
    return r;
}

static uint64_t sum_arr(const int64_t *p, int n)
{
    uint64_t s = 0;
    int i;

    for (i = 0; i < n; i++)
        s += (uint64_t)p[i];
    return s;
}

static uint64_t struct_pass(struct Wide64 w, int k)
{
    return (uint64_t)w.tag * 1000003u + (uint64_t)w.value * 17u +
           (uint64_t)w.other + (uint64_t)k;
}

int main(void)
{
    uint64_t u, v, r;
    int64_t s, t, q;
    int64_t arr[5];
    struct Wide64 w;
    int h = 0;
    int i;

    u = 0x123456789abcdef0ULL;
    v = 0x0fedcba987654321ULL;
    printf("c64 init %d %d %d %d\n", lo32(u), hi32(u), lo32(v), hi32(v));

    r = u + v;
    printf("c64 add %d %d\n", lo32(r), hi32(r));
    r = u - v;
    printf("c64 sub %d %d\n", lo32(r), hi32(r));
    r = u * v;
    printf("c64 mul %d %d\n", lo32(r), hi32(r));
    r = u & v;
    printf("c64 and %d %d\n", lo32(r), hi32(r));
    r = u | v;
    printf("c64 or  %d %d\n", lo32(r), hi32(r));
    r = u ^ v;
    printf("c64 xor %d %d\n", lo32(r), hi32(r));
    r = ~u;
    printf("c64 not %d %d\n", lo32(r), hi32(r));

    s = -123456789012345LL;
    t = 9876543210987LL;
    q = add64(s, t);
    printf("c64 sadd %d %d\n", lo32((uint64_t)q), hi32((uint64_t)q));
    q = sub64(s, t);
    printf("c64 ssub %d %d\n", lo32((uint64_t)q), hi32((uint64_t)q));
    r = mul64((uint64_t)s, (uint64_t)u);
    printf("c64 smul %d %d\n", lo32(r), hi32(r));

    for (i = 0; i < 6; i++) {
        r = u << i;
        printf("c64 shl%d %d %d\n", i, lo32(r), hi32(r));
    }
    for (i = 0; i < 6; i++) {
        r = u >> i;
        printf("c64 shr%d %d %d\n", i, lo32(r), hi32(r));
    }
    u = 0x8000000000000000ULL;
    for (i = 0; i < 4; i++) {
        r = u >> (i * 8 + 1);
        printf("c64 ushr%d %d %d\n", i, lo32(r), hi32(r));
    }
    s = (int64_t)-0x123456789abcdefLL;
    for (i = 0; i < 4; i++) {
        q = s >> (i * 7 + 1);
        printf("c64 ashr%d %d %d\n", i, lo32((uint64_t)q), hi32((uint64_t)q));
        s = (int64_t)((uint64_t)s + 0x1111111111111111ULL);
    }

    u = 0x00000001ffffffffULL;
    v = 0x0000000200000000ULL;
    h = 0;
    h = fold(h, u < v);
    h = fold(h, u > v);
    h = fold(h, u == v);
    h = fold(h, u != v);
    h = fold(h, u <= v);
    h = fold(h, u >= v);
    s = (int64_t)0xfffffffeffffffffULL;
    t = (int64_t)0xffffffff00000000ULL;
    h = fold(h, s < t);
    h = fold(h, s > t);
    h = fold(h, s <= t);
    h = fold(h, s >= t);
    h = fold(h, s == t);
    h = fold(h, s != t);
    printf("c64 cmp %d\n", h);

    h = 0;
    u = (uint64_t)(int)-7;
    h = fold(h, lo32(u));
    h = fold(h, hi32(u));
    u = (uint64_t)(uint32_t)0xffffffffu;
    h = fold(h, lo32(u));
    h = fold(h, hi32(u));
    s = (int64_t)(uint32_t)0xffffffffu;
    h = fold(h, lo32((uint64_t)s));
    h = fold(h, hi32((uint64_t)s));
    s = (int64_t)(int)0x80000000u;
    h = fold(h, lo32((uint64_t)s));
    h = fold(h, hi32((uint64_t)s));
    q = (int64_t)0x123456789abcdef0LL;
    h = fold(h, (int)(char)q);
    h = fold(h, (int)(signed char)q);
    h = fold(h, (int)(short)q);
    h = fold(h, (int)q);
    h = fold(h, (int)(unsigned int)q);
    q = (int64_t)0xfffffffffffffff0ULL;
    h = fold(h, (int)(unsigned char)q);
    h = fold(h, (int)(unsigned short)q);
    printf("c64 cast %d\n", h);

    h = 0;
    r = mix64(0x0123456789abcdefULL, 0xfedcba9876543210ULL);
    h = fold(h, lo32(r));
    h = fold(h, hi32(r));
    r = mix64(r ^ 0x5555555555555555ULL, 3);
    h = fold(h, lo32(r));
    h = fold(h, hi32(r));
    r = mixed_args(11, -0x123456789abLL, 23, 0xabcdef0123456789ULL, 31,
                   0x1122334455667788LL);
    h = fold(h, lo32(r));
    h = fold(h, hi32(r));
    printf("c64 calls %d\n", h);

    for (i = 0; i < 5; i++)
        arr[i] = ((int64_t)i - 2) * 0x1010101010101LL + i * 17;
    r = sum_arr(arr, 5);
    printf("c64 arr %d %d\n", lo32(r), hi32(r));
    {
        int64_t *p = &arr[4];
        int64_t *q2 = &arr[1];
        printf("c64 ptr %d %d\n", (int)(p - q2), (int)sizeof(arr));
        r = (uint64_t)*(p - 2) + (uint64_t)q2[2];
        printf("c64 ptrval %d %d\n", lo32(r), hi32(r));
    }

    w.tag = (char)7;
    w.value = 0x0102030405060708LL;
    w.other = -0x0102030405060708LL;
    printf("c64 layout %d %d %d\n", (int)sizeof(struct Wide64),
           (int)((char *)&w.value - (char *)&w), (int)((char *)&w.other - (char *)&w));
    r = struct_pass(w, -9);
    printf("c64 struct %d %d\n", lo32(r), hi32(r));

    return 0;
}
