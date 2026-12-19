#include "lib.h"

/* Usual arithmetic conversions, mixed-width signed/unsigned comparisons,
 * conditional operator result types/values, compound assignments, integer
 * promotions and _Bool conversion for 32-bit and 64-bit operands. */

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

static const unsigned int g_promo_const =
    (unsigned int)((unsigned char)0x80 << 8) +
    (unsigned int)(int)(-((signed char)-128)) +
    (unsigned int)((short)-1 >> 1);

static int cmp32(int a, unsigned int b)
{
    int r = 0;
    r |= (a < b) ? 1 : 0;
    r |= (a <= b) ? 2 : 0;
    r |= (a > b) ? 4 : 0;
    r |= (a >= b) ? 8 : 0;
    r |= (a == b) ? 16 : 0;
    r |= (a != b) ? 32 : 0;
    return r;
}

static int cmp64_su(int64_t a, uint64_t b)
{
    int r = 0;
    r |= (a < b) ? 1 : 0;
    r |= (a <= b) ? 2 : 0;
    r |= (a > b) ? 4 : 0;
    r |= (a >= b) ? 8 : 0;
    r |= (a == b) ? 16 : 0;
    r |= (a != b) ? 32 : 0;
    return r;
}

static int cmp64_s32(int64_t a, unsigned int b)
{
    int r = 0;
    r |= (a < (int64_t)b) ? 1 : 0;
    r |= (a <= (int64_t)b) ? 2 : 0;
    r |= (a > (int64_t)b) ? 4 : 0;
    r |= (a >= (int64_t)b) ? 8 : 0;
    return r;
}

static int cmp64_s32_nat(int64_t a, unsigned int b)
{
    int r = 0;
    r |= (a < b) ? 1 : 0;
    r |= (a <= b) ? 2 : 0;
    r |= (a > b) ? 4 : 0;
    r |= (a >= b) ? 8 : 0;
    return r;
}

static int cmp64_us(int64_t a, unsigned int b)
{
    /* uint64_t vs int64_t: both convert to uint64_t. */
    uint64_t ua = (uint64_t)a;
    int r = 0;
    r |= (ua < b) ? 1 : 0;
    r |= (ua <= b) ? 2 : 0;
    r |= (ua > b) ? 4 : 0;
    r |= (ua >= b) ? 8 : 0;
    return r;
}

static int cmp_ternary(int c, int a, int b)
{
    int r = 0;
    /* u32 vs i32: result is unsigned int. */
    unsigned int v1 = c ? (unsigned int)a : (unsigned int)b;
    /* i64 vs u32: result is int64_t. */
    int64_t v2 = c ? (int64_t)a : (unsigned int)b;
    /* u64 vs i32: result is uint64_t. */
    uint64_t v3 = c ? (uint64_t)(unsigned int)a : (uint64_t)(int)b;
    r = fold(r, v1);
    r = fold64(r, (uint64_t)v2);
    r = fold64(r, v3);
    return r;
}

static uint32_t sel_u32(int c, int neg)
{
    return c ? (unsigned int)neg : (unsigned int)7;
}

static int64_t sel_s64(int c, unsigned int hi)
{
    return c ? (int64_t)-1 : (uint32_t)hi;
}

static uint64_t sel_u64(int c, int neg)
{
    return c ? (uint64_t)0x123456789abcdef0ULL : (int)neg;
}

static int64_t sel_s64_tern(int c, int64_t neg)
{
    return c ? neg : 5;
}

static int bools(int64_t s, uint64_t u, unsigned int x)
{
    int r = 0;
    r |= (s != 0) ? 1 : 0;
    r |= (s) ? 2 : 0;
    r |= (u) ? 4 : 0;
    r |= (x) ? 8 : 0;
    r |= (!s) ? 16 : 0;
    r |= (!u) ? 32 : 0;
    r |= (!x) ? 64 : 0;
    r |= ((_Bool)s) ? 128 : 0;
    r |= ((_Bool)u) ? 256 : 0;
    r |= ((_Bool)x) ? 512 : 0;
    r |= ((_Bool)(s + u)) ? 1024 : 0;
    return r;
}

int main(void)
{
    int h = 0;
    int i, j;
    int iv[8];
    unsigned int uv[8];
    int64_t sv[6];
    uint64_t ulv[6];

    iv[0] = -2147483647 - 1;
    iv[1] = -2147483647;
    iv[2] = -1;
    iv[3] = 0;
    iv[4] = 1;
    iv[5] = 100;
    iv[6] = 2147483647;
    iv[7] = -100;
    uv[0] = 0u;
    uv[1] = 1u;
    uv[2] = 2u;
    uv[3] = 99u;
    uv[4] = 100u;
    uv[5] = 0x7fffffffu;
    uv[6] = 0x80000000u;
    uv[7] = 0xffffffffu;

    h = 0;
    for (i = 0; i < 8; i++)
        for (j = 0; j < 8; j++)
            h = fold(h, (unsigned int)cmp32(iv[i], uv[j]));
    printf("promo cmp32 %d\n", h);

    /* Narrower-than-int pairs promote to int (signed), not to unsigned. */
    h = 0;
    {
        signed char sc[4] = { -128, -1, 0, 127 };
        unsigned char uc[4] = { 0, 1, 200, 255 };
        short ss[4] = { -32768, -1, 0, 32767 };
        unsigned short us[4] = { 0, 1, 32768, 65535 };
        for (i = 0; i < 4; i++) {
            for (j = 0; j < 4; j++) {
                h = fold(h, (unsigned int)(sc[i] < uc[j]));
                h = fold(h, (unsigned int)(uc[i] < sc[j]));
                h = fold(h, (unsigned int)(ss[i] < us[j]));
                h = fold(h, (unsigned int)(us[i] < ss[j]));
                h = fold(h, (unsigned int)((int)sc[i] - (int)uc[j]));
                h = fold(h, (unsigned int)((int)us[i] - (int)ss[j]));
                h = fold(h, (unsigned int)~uc[i]);
                h = fold(h, (unsigned int)~uc[j]);
                h = fold(h, (unsigned int)(-sc[i]));
                h = fold(h, (unsigned int)(-us[i]));
            }
        }
    }
    printf("promo narrow %d\n", h);

    sv[0] = (int64_t)-1;
    sv[1] = (int64_t)-0x100000000LL;
    sv[2] = (int64_t)0x7fffffff;
    sv[3] = (int64_t)0x80000000LL;
    sv[4] = (int64_t)0x100000000LL;
    sv[5] = (int64_t)-0x123456789abcLL;
    ulv[0] = 0ULL;
    ulv[1] = 1ULL;
    ulv[2] = 0x7fffffffULL;
    ulv[3] = 0x80000000ULL;
    ulv[4] = 0xffffffffULL;
    ulv[5] = 0xffffffffffffffffULL;

    h = 0;
    for (i = 0; i < 6; i++)
        for (j = 0; j < 6; j++)
            h = fold(h, (unsigned int)cmp64_su(sv[i], ulv[j]));
    printf("promo cmp64 su %d\n", h);

    h = 0;
    for (i = 0; i < 6; i++) {
        for (j = 0; j < 8; j++) {
            h = fold(h, (unsigned int)cmp64_s32(sv[i], uv[j]));
            h = fold(h, (unsigned int)cmp64_s32_nat(sv[i], uv[j]));
            h = fold(h, (unsigned int)cmp64_us(sv[i], uv[j]));
        }
    }
    printf("promo cmp64 mixed %d\n", h);

    h = 0;
    for (i = 0; i < 2; i++) {
        for (j = 0; j < 6; j++) {
            h = fold(h, (unsigned int)cmp_ternary(i, iv[j], (int)uv[j]));
            h = fold64(h, sel_u32(i, iv[j]));
            h = fold64(h, (uint64_t)sel_s64(i, uv[j + 2]));
            h = fold64(h, sel_u64(i, iv[j]));
            h = fold64(h, (uint64_t)sel_s64_tern(i, sv[j]));
            h = fold(h, (unsigned int)(i ? (int64_t)sv[j] : (uint32_t)uv[j]));
        }
    }
    printf("promo ternary %d\n", h);

    h = 0;
    for (i = 0; i < 6; i++)
        for (j = 0; j < 2; j++)
            h = fold(h, (unsigned int)bools(sv[i], ulv[i], j ? uv[i + 2] : 0u));
    printf("promo bool %d\n", h);

    h = 0;
    {
        unsigned char uc = 250;
        unsigned short us = 65000;
        unsigned int u = 0xfffffff0u;
        int s = -70000;
        long long llv = -900000000000LL;
        unsigned long long ullv = 0x8000000000000000ULL;

        uc += 10;
        h = fold(h, (unsigned int)uc);
        uc -= 20;
        h = fold(h, (unsigned int)uc);
        uc *= 3;
        h = fold(h, (unsigned int)uc);
        us += 1000;
        h = fold(h, (unsigned int)us);
        us -= 100;
        h = fold(h, (unsigned int)us);
        us *= 2;
        h = fold(h, (unsigned int)us);
        u += 0x20u;
        h = fold(h, u);
        u -= 0x40u;
        h = fold(h, u);
        u >>= 4;
        h = fold(h, u);
        u <<= 3;
        h = fold(h, u);
        s += (int)(uc ^ us);
        h = fold(h, (unsigned int)s);
        s -= (int)(u & 0xffu);
        h = fold(h, (unsigned int)s);
        s ^= (int)u;
        h = fold(h, (unsigned int)s);
        s |= 0x100;
        h = fold(h, (unsigned int)s);
        llv += (unsigned int)us;
        h = fold64(h, (uint64_t)llv);
        llv ^= (int64_t)ullv;
        h = fold64(h, (uint64_t)llv);
        ullv += (unsigned int)s;
        h = fold64(h, ullv);
        ullv >>= 9;
        h = fold64(h, ullv);

        {
            signed char sc1 = -1;
            signed char sc2 = -128;
            short sh1 = -1;
            unsigned char uc2 = 0x12;
            int v;
            sc1 >>= 1;
            h = fold(h, (unsigned int)(int)sc1);
            sc2 >>= 3;
            h = fold(h, (unsigned int)(int)sc2);
            sh1 >>= 2;
            h = fold(h, (unsigned int)(int)sh1);
            uc2 <<= 4;
            h = fold(h, (unsigned int)uc2);
            v = (unsigned char)0x12 << 8;
            h = fold(h, (unsigned int)v);
            v = (signed char)-128 >> 2;
            h = fold(h, (unsigned int)v);
            v = (unsigned short)0x8000 >> 2;
            h = fold(h, (unsigned int)v);
            v = +sc2;
            h = fold(h, (unsigned int)v);
            h = fold(h, (unsigned int)sizeof(+uc2));
            h = fold(h, (unsigned int)sizeof(uc2 << 1));
        }
    }
    printf("promo compound %d\n", h);

    h = 0;
    h = fold(h, g_promo_const);
    h = fold(h, (unsigned int)((unsigned char)0x80 << 8));
    h = fold(h, (unsigned int)(int)(-((signed char)-128)));
    h = fold(h, (unsigned int)((short)-1 >> 1));
    printf("promo const %d\n", h);

    h = 0;
    {
        int a = -5;
        unsigned int b = 3u;
        int c = 7;
        unsigned char uc = 0xff;
        unsigned short us = 0x8000;
        short ss = -32768;

        h = fold(h, (unsigned int)(a < b));
        h = fold(h, (unsigned int)(b < a));
        h = fold(h, (unsigned int)(a == (int)-5));
        h = fold(h, (unsigned int)((unsigned int)a == 0xfffffffbu));
        h = fold(h, (unsigned int)(uc + 1));
        h = fold(h, (unsigned int)(us >> 1));
        h = fold(h, (unsigned int)(ss >> 1));
        h = fold(h, (unsigned int)((unsigned int)uc << 24));
        h = fold(h, (unsigned int)((unsigned int)ss >> 24));
        h = fold(h, (unsigned int)(~uc));
        h = fold(h, (unsigned int)(-uc));
        h = fold(h, (unsigned int)(!uc));
        h = fold(h, (unsigned int)(!ss));
        h = fold(h, (unsigned int)(c ? -1 : 0u));
        h = fold(h, (unsigned int)(c ? -1u : 0));
        h = fold(h, (unsigned int)(c ? (signed char)-1 : (unsigned char)255));
        h = fold(h, (unsigned int)(c ? (short)-1 : (unsigned short)65535));
        h = fold(h, (unsigned int)sizeof(c ? -1 : 0u));
        h = fold(h, (unsigned int)sizeof(c ? (int64_t)1 : (unsigned int)2));
        h = fold(h, (unsigned int)sizeof(c ? (char)1 : (short)2));
        h = fold(h, (unsigned int)sizeof(c ? (uint64_t)1 : (int64_t)2));
    }
    printf("promo misc %d\n", h);

    return 0;
}
