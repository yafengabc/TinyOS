#include "lib.h"

/* Sparse and wide switch statements, fallthrough/default placement, narrow
 * promoted controlling expressions and 64-bit switch values. */

static int fold(int h, unsigned int v)
{
    return (int)((unsigned int)h * 131u + v);
}

static int sparse_int(int x)
{
    switch (x) {
    case -2147483647 - 1:
        return 101;
    case -1000000:
        return 102;
    case -1:
        return 103;
    case 0:
        return 104;
        /* fall through */
    case 1:
        return 105 + (x & 1);
    case 37:
        return 107;
    case 1000000:
        return 108;
    case 2147483647:
        return 109;
    default:
        return 200 + (x & 31);
    }
}

static int narrow_switch(int x, int sel)
{
    unsigned char uc = (unsigned char)x;
    signed char sc = (signed char)x;
    unsigned short us = (unsigned short)x;
    short ss = (short)x;

    switch (sel) {
    case 0:
        switch (uc) {
        case 0: return 10;
        case 1: return 11;
        case 127: return 12;
        case 128: return 13;
        case 200: return 14;
        case 255: return 15;
        default: return 16 + uc;
        }
    case 1:
        switch (sc) {
        case -128: return 20;
        case -1: return 21;
        case 0: return 22;
        case 1: return 23;
        case 127: return 24;
        default: return 25;
        }
    case 2:
        switch (us) {
        case 0: return 30;
        case 32767: return 31;
        case 32768: return 32;
        case 65535: return 33;
        default: return 34 + (us & 7);
        }
    default:
        switch (ss) {
        case -32768: return 40;
        case -1: return 41;
        case 0: return 42;
        case 32767: return 43;
        default: return 44 + (ss & 7);
        }
    }
}

static int switch_fallthrough(int x)
{
    int r = 0;

    switch (x & 7) {
    case 0:
        r += 1;
    case 1:
        r += 2;
        break;
    case 2:
        r += 4;
        /* fall through */
    case 3:
        r += 8;
        break;
    default:
        r += 16;
        /* fall through */
    case 4:
        r += 32;
        break;
    }
    return r;
}

static int switch_u64(uint64_t x)
{
    switch (x) {
    case 0:
        return 1;
    case 1:
        return 2;
    case 0x100000000ULL:
        return 3;
    case 0x100000001ULL:
        return 4;
    case 0xffffffffULL:
        return 5;
    case 0xffffffffffffffffULL:
        return 6;
    case 0x123456789abcdef0ULL:
        return 7;
    default:
        return 8;
    }
}

int main(void)
{
    int h = 0;
    int i;
    int vals[10];

    vals[0] = -2147483647 - 1;
    vals[1] = -1000000;
    vals[2] = -1;
    vals[3] = 0;
    vals[4] = 1;
    vals[5] = 2;
    vals[6] = 37;
    vals[7] = 1000000;
    vals[8] = 2147483647;
    vals[9] = 123456;
    for (i = 0; i < 10; i++)
        h = fold(h, (unsigned int)sparse_int(vals[i]));
    printf("switch sparse %d\n", h);

    h = 0;
    for (i = 0; i < 4; i++) {
        h = fold(h, (unsigned int)narrow_switch(200, i));
        h = fold(h, (unsigned int)narrow_switch(-1, i));
        h = fold(h, (unsigned int)narrow_switch(0, i));
        h = fold(h, (unsigned int)narrow_switch(32767, i));
        h = fold(h, (unsigned int)narrow_switch(65535, i));
        h = fold(h, (unsigned int)narrow_switch(-32768, i));
        h = fold(h, (unsigned int)narrow_switch(128, i));
    }
    printf("switch narrow %d\n", h);

    h = 0;
    for (i = -10; i < 25; i++)
        h = fold(h, (unsigned int)switch_fallthrough(i));
    printf("switch fall %d\n", h);

    h = 0;
    h = fold(h, (unsigned int)switch_u64(0));
    h = fold(h, (unsigned int)switch_u64(1));
    h = fold(h, (unsigned int)switch_u64(0x100000000ULL));
    h = fold(h, (unsigned int)switch_u64(0x100000001ULL));
    h = fold(h, (unsigned int)switch_u64(0xffffffffULL));
    h = fold(h, (unsigned int)switch_u64(0xffffffffffffffffULL));
    h = fold(h, (unsigned int)switch_u64(0x123456789abcdef0ULL));
    h = fold(h, (unsigned int)switch_u64(0x1234567800000000ULL));
    h = fold(h, (unsigned int)switch_u64(2));
    printf("switch u64 %d\n", h);

    return 0;
}
