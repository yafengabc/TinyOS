#include "lib.h"

/* File-scope and function-local static initialisers: nested aggregates,
 * strings, pointers into arrays/struct members, function-pointer tables and
 * zero-filled tails. */

struct Item {
    int id;
    const char *name;
    int vals[3];
};

static int ga[4] = { 1, 2, 3, 4 };
static int gm[2][3] = { { 10, 20, 30 }, { 40, 50, 60 } };
static struct Item g_items[3] = {
    { 1, "alpha", { -1, -2, -3 } },
    { 2, "beta", { 4, 5, 6 } },
    { 3, "gamma", { 7, 8, 9 } }
};
static int *gp0 = &ga[1];
static int *gp1 = &gm[1][2];
static int *gp2 = &g_items[2].vals[1];
static struct Item *gip = &g_items[1];
static int **gpp = &gp0;
static int gzero[5];
static int gpartial[6] = { 11, 22, 33 };

static int add1(int x) { return x + 1; }
static int mul3(int x) { return x * 3; }
static int neg(int x) { return -x; }

typedef int (*op_fn)(int);
static op_fn g_ops[3] = { add1, mul3, neg };

static int fold(int h, unsigned int v)
{
    return (int)((unsigned int)h * 131u + v);
}

static int static_locals(int seed)
{
    static int hist[5] = { 2, 4, 6, 8, 10 };
    static struct Item loc = { 9, "local", { 1, 2, 3 } };
    static int acc;
    int i;

    for (i = 0; i < 5; i++)
        hist[i] += seed + i;
    loc.vals[2] += seed;
    acc += loc.vals[2];
    return hist[seed & 3] + loc.id + loc.name[seed & 3] + acc;
}

int main(void)
{
    int h = 0;
    int i;

    for (i = 0; i < 4; i++)
        h = fold(h, (unsigned int)ga[i]);
    for (i = 0; i < 2; i++) {
        int j;
        for (j = 0; j < 3; j++)
            h = fold(h, (unsigned int)gm[i][j]);
    }
    for (i = 0; i < 3; i++) {
        const char *p = g_items[i].name;
        h = fold(h, (unsigned int)g_items[i].id);
        while (*p)
            h = fold(h, (unsigned int)(unsigned char)*p++);
        h = fold(h, (unsigned int)g_items[i].vals[0]);
        h = fold(h, (unsigned int)g_items[i].vals[1]);
        h = fold(h, (unsigned int)g_items[i].vals[2]);
    }
    printf("static init %d\n", h);

    h = 0;
    h = fold(h, (unsigned int)*gp0);
    h = fold(h, (unsigned int)*gp1);
    h = fold(h, (unsigned int)*gp2);
    h = fold(h, (unsigned int)gip->id);
    h = fold(h, (unsigned int)gip->vals[1]);
    h = fold(h, (unsigned int)**gpp);
    h = fold(h, (unsigned int)(int)(gp1 - &gm[0][0]));
    h = fold(h, (unsigned int)(int)(gp2 - g_items[2].vals));
    for (i = 0; i < 5; i++)
        h = fold(h, (unsigned int)gzero[i]);
    for (i = 0; i < 6; i++)
        h = fold(h, (unsigned int)gpartial[i]);
    printf("static ptrs %d\n", h);

    h = 0;
    for (i = 0; i < 3; i++)
        h = fold(h, (unsigned int)g_ops[i](10 + i * 7));
    for (i = 0; i < 5; i++)
        h = fold(h, (unsigned int)static_locals(i));
    for (i = 0; i < 4; i++)
        h = fold(h, (unsigned int)static_locals(i + 2));
    printf("static funcs %d\n", h);

    return 0;
}
