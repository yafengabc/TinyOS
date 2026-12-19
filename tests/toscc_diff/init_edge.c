#include "lib.h"

/* Aggregate initialisation edges: mixed designated/positional elements,
 * nested braces, unions, char arrays, and compound literals. */

struct Pair {
    int a;
    int b;
};

struct Nest {
    struct Pair p[2];
    char s[4];
    int tail;
};

union U {
    unsigned int u;
    signed char b[4];
};

static struct Nest g_nest = {
    .p = { [1] = { .a = 7, .b = -3 } },
    .s = { 'a', 'b', 'c' },
    .tail = 99
};
static int g_arr[6] = { [1] = 4, [2] = 5, [4] = 9 };
static union U g_u = { .u = 0x81828384u };
static struct Pair g_pairs[3] = { [2] = { 7, 8 }, [0] = { 1, 2 } };

static int fold(int h, unsigned int v)
{
    return (int)((unsigned int)h * 131u + v);
}

static struct Pair make_pair_lit(int x)
{
    return (struct Pair){ x * 3, x - 7 };
}

int main(void)
{
    int h = 0;
    int i;
    struct Nest ln = {
        .p = { [1] = { .a = 11, .b = -5 } },
        .s = { 'x', 'y' },
        .tail = -42
    };
    int la[6] = { [2] = 10, [3] = 20, [5] = 30 };
    union U lu = { .u = 0x10203040u };
    struct Pair lp = { .b = 5 };
    struct Pair *cp = &(struct Pair){ 17, 19 };

    h = fold(h, (unsigned int)g_nest.p[0].a);
    h = fold(h, (unsigned int)g_nest.p[0].b);
    h = fold(h, (unsigned int)g_nest.p[1].a);
    h = fold(h, (unsigned int)g_nest.p[1].b);
    h = fold(h, (unsigned int)g_nest.s[0]);
    h = fold(h, (unsigned int)g_nest.s[1]);
    h = fold(h, (unsigned int)g_nest.s[2]);
    h = fold(h, (unsigned int)g_nest.s[3]);
    h = fold(h, (unsigned int)g_nest.tail);
    for (i = 0; i < 6; i++)
        h = fold(h, (unsigned int)g_arr[i]);
    h = fold(h, g_u.u);
    for (i = 0; i < 4; i++)
        h = fold(h, (unsigned int)(unsigned char)g_u.b[i]);
    for (i = 0; i < 3; i++) {
        h = fold(h, (unsigned int)g_pairs[i].a);
        h = fold(h, (unsigned int)g_pairs[i].b);
    }
    printf("init global %d\n", h);

    h = 0;
    h = fold(h, (unsigned int)ln.p[0].a);
    h = fold(h, (unsigned int)ln.p[0].b);
    h = fold(h, (unsigned int)ln.p[1].a);
    h = fold(h, (unsigned int)ln.p[1].b);
    h = fold(h, (unsigned int)ln.s[0]);
    h = fold(h, (unsigned int)ln.s[1]);
    h = fold(h, (unsigned int)ln.s[2]);
    h = fold(h, (unsigned int)ln.s[3]);
    h = fold(h, (unsigned int)ln.tail);
    for (i = 0; i < 6; i++)
        h = fold(h, (unsigned int)la[i]);
    h = fold(h, lu.u);
    for (i = 0; i < 4; i++)
        h = fold(h, (unsigned int)(unsigned char)lu.b[i]);
    h = fold(h, (unsigned int)lp.a);
    h = fold(h, (unsigned int)lp.b);
    {
        struct Pair p2 = make_pair_lit(-6);
        h = fold(h, (unsigned int)p2.a);
        h = fold(h, (unsigned int)p2.b);
        h = fold(h, (unsigned int)make_pair_lit(9).a);
        h = fold(h, (unsigned int)make_pair_lit(9).b);
    }
    h = fold(h, (unsigned int)cp->a);
    h = fold(h, (unsigned int)cp->b);
    {
        int *ip = (int[]){ 3, 1, 4, 1, 5 };
        for (i = 0; i < 5; i++)
            h = fold(h, (unsigned int)ip[i]);
    }
    printf("init local %d\n", h);
    return 0;
}
