#include "lib.h"

/* 64-bit file-scope/static data, initializers, pointers, loops and unary,
 * compound, comparison and control-flow forms.  No 64-bit division/remainder
 * (unsupported by the tree's native32 back end) and no signed overflow. */

struct Rec64 {
    char tag;
    int64_t value;
    uint64_t bits[2];
    short tail;
};

static int64_t g_signed[5] = {
    -1LL, -0x123456789abcLL, 0LL, 0x123456789LL, 0x7fffffffffffffffLL
};
static uint64_t g_unsigned[] = {
    0ULL, 1ULL, 0x80000000ULL, 0xffffffffULL,
    0x123456789abcdef0ULL, 0xffffffffffffffffULL
};
static struct Rec64 g_recs[3] = {
    { 'a', -0x0102030405060708LL, { 0x1122334455667788ULL, 0x99aabbccddeeff00ULL }, -7 },
    { 'b', 0x00000000deadbeefLL, { 0xffffffffULL, 0x100000000ULL }, 12345 },
    { .tag = 'c', .value = -0x4000000000000000LL, .bits = { [1] = 0x8000000000000000ULL }, .tail = -32768 }
};
static int64_t g_zero64[6];
static int64_t *g_right = &g_signed[4];
static uint64_t *g_mid = &g_unsigned[2];
static struct Rec64 *g_gr = &g_recs[1];
static int64_t g_diff = 0x100000000LL - 0x0ffffffffLL;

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

static void print64(int tag, uint64_t v)
{
    printf("%d %u %u\n", tag, (unsigned int)v, (unsigned int)(v >> 32));
}

static uint64_t load_entry(int idx)
{
    int k = idx < 0 ? -idx : idx;
    struct Rec64 r = g_recs[k % 3];
    return (uint64_t)r.value ^ r.bits[0] ^ (r.bits[1] >> 17) ^
           (uint64_t)(unsigned short)r.tail ^ (uint64_t)(unsigned char)r.tag;
}

static int64_t pick64(int sel, int64_t a, uint64_t b)
{
    int64_t r;

    switch (sel) {
    case 0:
        r = a;
        break;
    case 1:
        r = (int64_t)b;
        break;
    case 2:
        r = a ^ (int64_t)(b >> 32);
        break;
    case 3:
        r = (int64_t)((uint64_t)a + (b >> 7));
        break;
    case 4:
        r = -a;
        break;
    case 5:
        r = ~(int64_t)b;
        break;
    default:
        r = (sel & 1) ? (int64_t)b : a;
        break;
    }
    return r;
}

static uint64_t loop64(int n)
{
    uint64_t acc = 0x0102030405060708ULL;
    int64_t s = -1000000007LL;
    int i;

    for (i = 0; i < n; i++) {
        uint64_t x = (uint64_t)(i + 1) * 0x1111111111111111ULL;
        acc += x ^ (x >> 29);
        acc = (acc << 7) | (acc >> 57);
        if ((i & 3) == 1)
            acc ^= 0x8000000000000000ULL;
        s += (int64_t)(x >> 40) * (i - 3) - i * 1000003LL;
        if ((s & 1) != 0)
            s -= 0x100000001LL;
    }
    return acc ^ (uint64_t)s;
}

static uint64_t local_static64(int seed)
{
    static uint64_t hist[4] = {
        0x0101010101010101ULL, 0x2020202020202020ULL,
        0xffffffff00000000ULL, 0x00000000ffffffffULL
    };
    static struct Rec64 rec = {
        's', -0x123456789LL, { 0xaaaaaaaaaaaaaaaaULL, 0x5555555555555555ULL }, -99
    };
    static int64_t acc;
    int i;

    for (i = 0; i < 4; i++)
        hist[i] = (hist[i] << 3) ^ (uint64_t)seed ^ (uint64_t)(i * 0x101010101010101ULL);
    rec.value -= (int64_t)hist[seed & 3];
    rec.bits[0] += rec.bits[1];
    acc ^= (int64_t)(hist[(seed + 1) & 3] + (uint64_t)rec.value);
    return hist[seed & 3] ^ (uint64_t)rec.value ^ rec.bits[0] ^
           rec.bits[1] ^ (uint64_t)acc ^ (uint64_t)(unsigned short)rec.tail;
}

int main(void)
{
    uint64_t u, v;
    int64_t s, t;
    int h = 0;
    int i;

    h = 0;
    for (i = 0; i < 5; i++)
        h = fold64(h, (uint64_t)g_signed[i]);
    for (i = 0; i < (int)(sizeof(g_unsigned) / sizeof(g_unsigned[0])); i++)
        h = fold64(h, g_unsigned[i]);
    for (i = 0; i < 6; i++)
        h = fold64(h, (uint64_t)g_zero64[i]);
    h = fold64(h, (uint64_t)*g_right);
    h = fold64(h, *g_mid);
    h = fold64(h, (uint64_t)g_gr->value);
    h = fold64(h, g_gr->bits[1]);
    h = fold64(h, (uint64_t)(int)(unsigned char)g_gr->tag);
    h = fold64(h, (uint64_t)(int)g_gr->tail);
    h = fold64(h, (uint64_t)g_diff);
    h = fold(h, (unsigned int)sizeof(g_recs));
    h = fold(h, (unsigned int)sizeof(struct Rec64));
    h = fold(h, (unsigned int)((char *)&g_recs[1] - (char *)&g_recs[0]));
    h = fold(h, (unsigned int)((char *)&g_recs[0].bits - (char *)&g_recs[0]));
    h = fold(h, (unsigned int)((char *)&g_recs[0].tail - (char *)&g_recs[0]));
    h = fold(h, (unsigned int)(g_right - g_signed));
    printf("data64 globals %d\n", h);

    h = 0;
    for (i = 0; i < 4; i++) {
        h = fold64(h, load_entry(i - 1));
        h = fold64(h, (uint64_t)pick64(i, -0x123456789aLL, g_unsigned[i + 1]));
        h = fold64(h, (uint64_t)pick64(i + 3, -0x7777777777LL, g_unsigned[i]));
    }
    for (i = 1; i <= 6; i++)
        h = fold64(h, loop64(i * 5));
    printf("data64 flow %d\n", h);

    h = 0;
    for (i = 0; i < 5; i++)
        h = fold64(h, local_static64(i));
    for (i = 3; i >= 0; i--)
        h = fold64(h, local_static64(i));
    printf("data64 static %d\n", h);

    h = 0;
    {
        int64_t x = -0x123456789abcdefLL;
        uint64_t y = 0x0fedcba987654321ULL;
        uint64_t z = 0x8000000000000000ULL;

        print64(1, (uint64_t)(-x));
        print64(2, (uint64_t)(~x));
        print64(3, (uint64_t)x++);
        print64(4, (uint64_t)x);
        print64(5, (uint64_t)--x);
        print64(6, y++);
        print64(7, ++y);
        print64(8, y--);
        print64(9, z--);
        x += 0x100000001LL;
        x -= 0x200000002LL;
        x ^= 0x55555555aaaaaaaALL;
        x |= (int64_t)(y & 0xffff0000ffff0000ULL);
        x &= ~0x0000ffff0000ffffLL;
        x >>= 9;
        x = (int64_t)((uint64_t)x << 3);
        y += z;
        y -= 0x1111111111111111ULL;
        y ^= 0xf0f0f0f0f0f0f0f0ULL;
        y >>= 13;
        y <<= 5;
        y &= 0x7fffffffffffffffULL;
        y |= 0x8000000000000000ULL;
        print64(10, (uint64_t)x);
        print64(11, y);
        print64(12, (uint64_t)(int64_t)(x < y));
        print64(13, (uint64_t)(int64_t)(x > (int64_t)y));
        print64(14, (uint64_t)(int64_t)(x == -x));
        print64(15, (uint64_t)(int64_t)(!x));
        print64(16, (uint64_t)(int64_t)(!y));
        print64(17, (uint64_t)(int64_t)((_Bool)x));
        print64(18, (uint64_t)(int64_t)((_Bool)y));
        h = fold64(h, (uint64_t)x);
        h = fold64(h, y);
        h = fold64(h, (uint64_t)(-x));
        h = fold64(h, ~y);
    }
    printf("data64 ops %d\n", h);
    return 0;
}
