#include "lib.h"

/* Block/loop/parameter/global shadowing, duplicate static-local names in
 * separate functions and sibling scopes, loop-reached static declarations,
 * unsized static-local arrays and inc/dec on narrow integers and _Bool. */

static int g_val = 100;
static int g_arr[4] = { 1, 2, 3, 4 };

static int fold(int h, unsigned int v)
{
    return (int)((unsigned int)h * 131u + v);
}

static int next_a(void)
{
    static int n = 10;
    n++;
    return n;
}

static int next_b(void)
{
    static int n = 1000;
    n += 7;
    return n;
}

static int next_arr(void)
{
    static int a[] = { 2, 4, 6, 8 };
    a[0] += 1;
    a[3] -= 2;
    return a[0] * 3 + a[3] + (int)sizeof(a);
}

static int nested_statics(int x)
{
    int r = 0;
    int i;

    {
        static int s = 5;
        s += x;
        r += s;
    }
    {
        static int s = 50;
        s -= x * 2;
        r += s;
    }
    for (i = 0; i < 3; i++) {
        static int loop_s = 1;
        loop_s = loop_s * 2 + i + x;
        r += loop_s;
    }
    return r;
}

static int shadow_param(int x)
{
    int r = x;

    r += g_arr[1];
    {
        int x = 7;
        r += x;
        {
            int x = 9;
            r += x;
            {
                int g_arr = 33;
                r += g_arr;
            }
        }
        r += x;
    }
    {
        int i;
        for (i = 0; i < 3; i++) {
            int x = i * 2 + 1;
            r += x;
        }
    }
    r += x;
    return r;
}

static int shadow_global(int g_val)
{
    int r = g_val;

    {
        int g_val = 55;
        r += g_val;
        {
            static int g_val = 77;
            g_val++;
            r += g_val;
        }
        r += g_val;
    }
    r += g_val;
    return r;
}

static int shadow_loop(int n)
{
    int i = 50;
    int s = 0;

    for (int i = 0; i < n; i++) {
        int t = i * 3 + 1;
        s += t;
        {
            int i = 4;
            s += i;
        }
        {
            int s = 100 + i;
            g_arr[0] = s;
        }
    }
    s += i;
    for (i = 0; i < n; i++) {
        int i2 = i;
        {
            int i = 7;
            s += i * i2;
        }
        s += i2;
    }
    return s + g_arr[0];
}

static int incdec_narrow(void)
{
    unsigned char uc = 255;
    unsigned short us = 65535;
    unsigned int ui = 0xffffffffu;
    uint64_t u64 = 0xffffffffffffffffULL;
    signed char sc = -2;
    short ss = -3;
    _Bool b = 0;
    int r = 0;

    r = fold(r, uc++);
    r = fold(r, uc);
    r = fold(r, --uc);
    r = fold(r, uc--);
    r = fold(r, uc);
    r = fold(r, us++);
    r = fold(r, us);
    r = fold(r, --us);
    r = fold(r, ui++);
    r = fold(r, ui);
    r = fold(r, --ui);
    r = fold(r, (unsigned int)u64++);
    r = fold(r, (unsigned int)(u64 >> 32));
    r = fold(r, (unsigned int)u64);
    r = fold(r, (unsigned int)(u64 >> 32));
    r = fold(r, (unsigned int)(int)sc++);
    r = fold(r, (unsigned int)(int)sc);
    r = fold(r, (unsigned int)(int)++sc);
    r = fold(r, (unsigned int)(int)sc--);
    r = fold(r, (unsigned int)(int)sc);
    r = fold(r, (unsigned int)(int)--sc);
    r = fold(r, (unsigned int)(int)ss++);
    r = fold(r, (unsigned int)(int)ss);
    r = fold(r, (unsigned int)(int)--ss);
    r = fold(r, (unsigned int)b++);
    r = fold(r, (unsigned int)b);
    r = fold(r, (unsigned int)b++);
    r = fold(r, (unsigned int)++b);
    r = fold(r, (unsigned int)b--);
    r = fold(r, (unsigned int)b);
    r = fold(r, (unsigned int)--b);
    r = fold(r, (unsigned int)b);
    r = fold(r, (unsigned int)b--);
    r = fold(r, (unsigned int)--b);
    r = fold(r, (unsigned int)b);
    return r;
}

int main(void)
{
    int h = 0;
    int i;

    for (i = 0; i < 5; i++) {
        h = fold(h, (unsigned int)next_a());
        h = fold(h, (unsigned int)next_b());
        h = fold(h, (unsigned int)next_arr());
    }
    printf("scope statics %d\n", h);

    h = 0;
    for (i = 0; i < 4; i++)
        h = fold(h, (unsigned int)nested_statics(i * 3 - 2));
    for (i = 0; i < 3; i++)
        h = fold(h, (unsigned int)nested_statics(i + 5));
    printf("scope loopstatic %d\n", h);

    h = 0;
    for (i = -3; i <= 4; i++) {
        h = fold(h, (unsigned int)shadow_param(i));
        h = fold(h, (unsigned int)shadow_global(i * 7));
        h = fold(h, (unsigned int)shadow_loop(i & 3 ? i & 3 : 2));
    }
    h = fold(h, (unsigned int)g_val);
    printf("scope shadow %d\n", h);

    h = 0;
    for (i = 0; i < 3; i++)
        h = fold(h, (unsigned int)incdec_narrow());
    printf("scope incdec %d\n", h);
    return 0;
}
