#include "lib.h"
#include <stdbool.h>
#include <stddef.h>

/* Expressions and declarations: boolean conversions, sizeof without
 * evaluation, designated initialisers, pointer conditionals, comma and side
 * effects, integer promotions and object layout. */

struct Shape {
    char tag;
    short s;
    int vals[3];
    char *name;
};

static int side_count;

static int bump(int v)
{
    side_count += v;
    return side_count;
}

static int fold(int h, unsigned int v)
{
    return (int)((unsigned int)h * 131u + v);
}

struct Shape g_shape = {
    .tag = 9,
    .s = -1234,
    .vals = { [0] = 5, [2] = -7 },
    .name = "shape"
};

static int g_desig[8] = { [2] = 7, [5] = -3, [7] = 11 };

static int pick_ptr(int sel, int *a, int *b)
{
    int *p = sel ? a : b;
    return *p;
}

static int void_ptr(void *p, int idx)
{
    char *c = (char *)p;
    return (int)c[idx];
}

int main(void)
{
    int h = 0;
    int i;
    int a = 5, b = 7, c;
    int arr[6];
    int *p;
    struct Shape loc = { .s = 42, .vals = { [1] = 8 }, .name = "loc" };
    bool bt = true, bf = false;
    _Bool bx;
    size_t sz;

    bt = 123;
    bf = (bool)0;
    bx = (_Bool)-5;
    h = fold(h, (unsigned int)(bt == 1));
    h = fold(h, (unsigned int)(bf == 0));
    h = fold(h, (unsigned int)(bx == 1));
    bx = 0;
    h = fold(h, (unsigned int)(!bx));
    h = fold(h, (unsigned int)((bool)(a - 5)));
    h = fold(h, (unsigned int)((bool)(a - 4)));
    h = fold(h, (unsigned int)(bt + bt * 2));
    printf("misc bool %d\n", h);

    h = 0;
    h = fold(h, (unsigned int)sizeof(char));
    h = fold(h, (unsigned int)sizeof(short));
    h = fold(h, (unsigned int)sizeof(int));
    h = fold(h, (unsigned int)sizeof(int *));
    h = fold(h, (unsigned int)sizeof(struct Shape));
    h = fold(h, (unsigned int)sizeof(g_desig));
    h = fold(h, (unsigned int)sizeof arr);
    h = fold(h, (unsigned int)sizeof(int[5]));
    sz = sizeof(a++);
    h = fold(h, (unsigned int)sz);
    h = fold(h, (unsigned int)a);
    printf("misc sizeof %d\n", h);

    h = 0;
    h = fold(h, (unsigned int)(int)g_shape.tag);
    h = fold(h, (unsigned int)(int)g_shape.s);
    h = fold(h, (unsigned int)g_shape.vals[0]);
    h = fold(h, (unsigned int)g_shape.vals[1]);
    h = fold(h, (unsigned int)g_shape.vals[2]);
    {
        const char *gp = g_shape.name;
        while (*gp)
            h = fold(h, (unsigned int)(unsigned char)*gp++);
    }
    for (i = 0; i < 8; i++) {
        h = fold(h, (unsigned int)g_desig[i]);
        h = fold(h, (unsigned int)loc.vals[i < 3 ? i : 0]);
    }
    h = fold(h, (unsigned int)loc.tag);
    h = fold(h, (unsigned int)loc.s);
    h = fold(h, (unsigned int)loc.vals[0]);
    h = fold(h, (unsigned int)loc.vals[1]);
    h = fold(h, (unsigned int)loc.vals[2]);
    h = fold(h, (unsigned int)((char *)&loc.vals[1] - (char *)&loc));
    h = fold(h, (unsigned int)(unsigned char)*loc.name);
    printf("misc desig %d\n", h);

    h = 0;
    for (i = 0; i < 6; i++)
        arr[i] = i * i - 3 * i + 2;
    p = &arr[0];
    h = fold(h, (unsigned int)pick_ptr(1, p, &arr[5]));
    h = fold(h, (unsigned int)pick_ptr(0, p, &arr[5]));
    h = fold(h, (unsigned int)void_ptr(arr, 3));
    h = fold(h, (unsigned int)*(1 ? p + 2 : p + 4));
    h = fold(h, (unsigned int)*(0 ? p + 2 : p + 4));
    c = (b = 3, a = b + 2, a * b);
    h = fold(h, (unsigned int)c);
    h = fold(h, (unsigned int)a);
    h = fold(h, (unsigned int)b);
    side_count = 0;
    a = bump(2) + bump(3) * 4 + (bump(5), bump(1));
    h = fold(h, (unsigned int)a);
    h = fold(h, (unsigned int)side_count);
    side_count = 0;
    b = (a++ > 0) ? bump(7) : bump(100);
    h = fold(h, (unsigned int)b);
    h = fold(h, (unsigned int)a);
    h = fold(h, (unsigned int)side_count);
    printf("misc ops %d\n", h);

    h = 0;
    {
        signed char sc = -2;
        unsigned char uc = 250;
        short ss = -300;
        unsigned short us = 65000;
        unsigned int ui = 0xfffffff0u;
        h = fold(h, (unsigned int)(sc * uc));
        h = fold(h, (unsigned int)(ss + us));
        h = fold(h, (unsigned int)((unsigned int)(sc + uc) >> 3));
        h = fold(h, (unsigned int)(ui / 13u));
        h = fold(h, (unsigned int)(ui >> 28));
        h = fold(h, (unsigned int)(~uc));
        h = fold(h, (unsigned int)(-ss));
        h = fold(h, (unsigned int)((int)us - 70000));
        h = fold(h, (unsigned int)(int)(char)300);
        h = fold(h, (unsigned int)(int)(signed char)200);
    }
    printf("misc narrow %d\n", h);

    return 0;
}
