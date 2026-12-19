#include "lib.h"

/* Variable and constant shifts across every legal count for 32-bit and
 * 64-bit signed/unsigned integers, plus rotations and shift-combined forms. */

static int fold(int h, unsigned int v)
{
    return (int)((unsigned int)h * 131u + v);
}

static unsigned int shl32(unsigned int v, int n) { return v << n; }
static unsigned int shr32(unsigned int v, int n) { return v >> n; }
static int sar32(int v, int n) { return v >> n; }

static uint64_t shl64(uint64_t v, int n) { return v << n; }
static uint64_t shr64(uint64_t v, int n) { return v >> n; }
static int64_t sar64(int64_t v, int n) { return v >> n; }

static int fold64(int h, uint64_t v)
{
    h = fold(h, (unsigned int)v);
    h = fold(h, (unsigned int)(v >> 32));
    return h;
}

int main(void)
{
    unsigned int u32[4];
    int s32[4];
    uint64_t u64[3];
    int64_t s64[3];
    int h = 0;
    int i, j;

    u32[0] = 0x00000001u;
    u32[1] = 0x80000000u;
    u32[2] = 0xdeadbeefu;
    u32[3] = 0xffffffffu;
    s32[0] = -1;
    s32[1] = -2147483647 - 1;
    s32[2] = 123456789;
    s32[3] = -987654321;

    for (i = 0; i < 32; i++) {
        for (j = 0; j < 4; j++) {
            h = fold(h, shl32(u32[j], i));
            h = fold(h, shr32(u32[j], i));
            h = fold(h, (unsigned int)sar32(s32[j], i));
        }
    }
    printf("shift32 %d\n", h);

    u64[0] = 1ULL;
    u64[1] = 0x8000000000000000ULL;
    u64[2] = 0x0123456789abcdefULL;
    s64[0] = -1LL;
    s64[1] = -0x123456789abcdefLL;
    s64[2] = 0x7eddccbbaa998877LL;

    h = 0;
    for (i = 0; i < 64; i++) {
        for (j = 0; j < 3; j++) {
            h = fold64(h, shl64(u64[j], i));
            h = fold64(h, shr64(u64[j], i));
            h = fold64(h, (uint64_t)sar64(s64[j], i));
        }
    }
    printf("shift64 %d\n", h);

    h = 0;
    for (i = 0; i < 32; i++) {
        unsigned int x = 0x12345678u + (unsigned int)i * 0x01010101u;
        int n = (i * 7 + 3) & 31;
        unsigned int rot = (x << n) | (x >> ((32 - n) & 31));
        h = fold(h, rot);
        h = fold(h, shl32(shr32(x, n), n));
        h = fold(h, (unsigned int)(shl32(x, 5) >> 5));
    }
    for (i = 0; i < 64; i += 3) {
        uint64_t x = 0x0123456789abcdefULL + (uint64_t)i * 0x1111111111111111ULL;
        int n = (i * 11 + 5) & 63;
        uint64_t rot = (x << n) | (x >> ((64 - n) & 63));
        h = fold64(h, rot);
        h = fold64(h, shl64(shr64(x, n), n));
    }
    printf("shift comb %d\n", h);
    return 0;
}
