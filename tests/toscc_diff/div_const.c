#include "lib.h"

/* Constant division/remainder strength reduction across signed and unsigned
 * divisors of many shapes, with the dividend supplied through a function
 * pointer so front-end constant folding cannot hide the generated code. */

typedef int (*ifn)(int);
typedef unsigned int (*ufn)(unsigned int);

static int fold(int h, unsigned int v)
{
    return (int)((unsigned int)h * 131u + v);
}

static int sd2(int x) { return x / 2; }
static int sd3(int x) { return x / 3; }
static int sd5(int x) { return x / 5; }
static int sd7(int x) { return x / 7; }
static int sd10(int x) { return x / 10; }
static int sd13(int x) { return x / 13; }
static int sd37(int x) { return x / 37; }
static int sd100(int x) { return x / 100; }
static int sd256(int x) { return x / 256; }
static int sd1000(int x) { return x / 1000; }
static int sd65537(int x) { return x / 65537; }
static int sd1000003(int x) { return x / 1000003; }
static int sd1000000007(int x) { return x / 1000000007; }
static int sdm3(int x) { return x / -3; }
static int sdm7(int x) { return x / -7; }
static int sdm16(int x) { return x / -16; }

static int sr2(int x) { return x % 2; }
static int sr3(int x) { return x % 3; }
static int sr7(int x) { return x % 7; }
static int sr37(int x) { return x % 37; }
static int sr256(int x) { return x % 256; }
static int sr1000003(int x) { return x % 1000003; }
static int srm3(int x) { return x % -3; }
static int srm10(int x) { return x % -10; }

static unsigned int ud3(unsigned int x) { return x / 3u; }
static unsigned int ud7(unsigned int x) { return x / 7u; }
static unsigned int ud10(unsigned int x) { return x / 10u; }
static unsigned int ud16(unsigned int x) { return x / 16u; }
static unsigned int ud37(unsigned int x) { return x / 37u; }
static unsigned int ud255(unsigned int x) { return x / 255u; }
static unsigned int ud65537(unsigned int x) { return x / 65537u; }
static unsigned int ud1000000007u_fn(unsigned int x) { return x / 1000000007u; }

static unsigned int ur3(unsigned int x) { return x % 3u; }
static unsigned int ur7(unsigned int x) { return x % 7u; }
static unsigned int ur16(unsigned int x) { return x % 16u; }
static unsigned int ur37(unsigned int x) { return x % 37u; }
static unsigned int ur65537(unsigned int x) { return x % 65537u; }

int main(void)
{
    static ifn sdivs[] = {
        sd2, sd3, sd5, sd7, sd10, sd13, sd37, sd100, sd256, sd1000,
        sd65537, sd1000003, sd1000000007, sdm3, sdm7, sdm16
    };
    static ifn srems[] = {
        sr2, sr3, sr7, sr37, sr256, sr1000003, srm3, srm10
    };
    static ufn udivs[] = { ud3, ud7, ud10, ud16, ud37, ud255, ud65537,
                           ud1000000007u_fn };
    static ufn urems[] = { ur3, ur7, ur16, ur37, ur65537 };
    static const int sv[] = {
        -2147483647 - 1, -1000000000, -1000003, -37, -16, -1,
        0, 1, 7, 37, 1000003, 2147483647
    };
    static const unsigned int uv[] = {
        0u, 1u, 7u, 37u, 0x80000000u, 0xffffffffu, 0x12345678u, 0xdeadbeefu
    };
    int h = 0;
    int i, j;

    for (i = 0; i < (int)(sizeof(sdivs) / sizeof(sdivs[0])); i++)
        for (j = 0; j < (int)(sizeof(sv) / sizeof(sv[0])); j++)
            h = fold(h, (unsigned int)sdivs[i](sv[j]));
    printf("divconst sdiv %d\n", h);

    for (i = 0; i < (int)(sizeof(srems) / sizeof(srems[0])); i++)
        for (j = 0; j < (int)(sizeof(sv) / sizeof(sv[0])); j++)
            h = fold(h, (unsigned int)srems[i](sv[j]));
    printf("divconst srem %d\n", h);

    h = 0;
    for (i = 0; i < (int)(sizeof(udivs) / sizeof(udivs[0])); i++)
        for (j = 0; j < (int)(sizeof(uv) / sizeof(uv[0])); j++)
            h = fold(h, udivs[i](uv[j]));
    printf("divconst udiv %d\n", h);

    for (i = 0; i < (int)(sizeof(urems) / sizeof(urems[0])); i++)
        for (j = 0; j < (int)(sizeof(uv) / sizeof(uv[0])); j++)
            h = fold(h, urems[i](uv[j]));
    printf("divconst urem %d\n", h);

    return 0;
}
