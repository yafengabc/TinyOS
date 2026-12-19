#include "lib.h"

/* Structs, unions, arrays, nested aggregates, aggregate assignment and
 * by-value parameter/return (small in registers, large via hidden pointer). */

struct Pair {
    int a;
    int b;
};

struct Mixed {
    char c;
    short s;
    int i;
    unsigned int u;
    char name[8];
};

struct Node {
    int value;
    struct Pair p;
    struct Node *next;
};

union Word {
    unsigned int u;
    int i;
    unsigned char bytes[4];
};

struct Big {
    int v[8];
};

static int fold(int h, unsigned int v)
{
    return (int)((unsigned int)h * 131u + v);
}

static struct Pair make_pair(int a, int b)
{
    struct Pair p;

    p.a = a;
    p.b = b;
    return p;
}

static struct Pair add_pair(struct Pair p, struct Pair q)
{
    struct Pair r;

    r.a = p.a + q.a;
    r.b = p.b + q.b;
    return r;
}

static int sum_pair(struct Pair p)
{
    return p.a * 3 + p.b;
}

static struct Big make_big(int base)
{
    struct Big b;
    int i;

    for (i = 0; i < 8; i++)
        b.v[i] = base + i * i * 3 - i;
    return b;
}

static int sum_big(struct Big b)
{
    int i, s = 0;

    for (i = 0; i < 8; i++)
        s = fold(s, (unsigned int)b.v[i]);
    return s;
}

static int sum_node_chain(struct Node *n)
{
    int s = 0;

    while (n) {
        s = fold(s, (unsigned int)(n->value + sum_pair(n->p)));
        n = n->next;
    }
    return s;
}

int main(void)
{
    struct Pair p, q, r;
    struct Big big;
    struct Mixed m;
    union Word w;
    struct Node nodes[4];
    int grid[3][4];
    int flat[4][3];
    int h = 0;
    int i, j;

    p = make_pair(11, -4);
    q = make_pair(-7, 30);
    r = add_pair(p, q);
    h = fold(h, (unsigned int)sum_pair(r));
    h = fold(h, (unsigned int)sum_pair(add_pair(r, p)));
    printf("struct pair %d %d %d\n", r.a, r.b, h);

    big = make_big(-100);
    h = sum_big(big);
    h = fold(h, (unsigned int)sum_big(make_big(9)));
    printf("struct big %d\n", h);

    m.c = (char)-70;
    m.s = (short)-12345;
    m.i = 0x12345678;
    m.u = 0xfedcba98u;
    memcpy(m.name, "abc", 4);
    m.name[4] = 'Z';
    h = fold(h, (unsigned int)m.c);
    h = fold(h, (unsigned int)m.s);
    h = fold(h, (unsigned int)m.i);
    h = fold(h, m.u);
    h = fold(h, (unsigned int)m.name[0]);
    h = fold(h, (unsigned int)m.name[4]);
    printf("struct mixed %d %d %u %d\n", m.c, m.s, m.u, h);

    w.u = 0x11223344u;
    h = fold(h, w.bytes[0]);
    h = fold(h, (unsigned int)w.bytes[1] * 3u);
    h = fold(h, (unsigned int)w.bytes[2] * 7u);
    h = fold(h, (unsigned int)w.bytes[3] * 11u);
    w.i = -1;
    h = fold(h, w.bytes[0]);
    h = fold(h, w.u);
    w.bytes[2] = 0;
    h = fold(h, w.u);
    printf("union %d %x\n", h, w.u);

    for (i = 0; i < 4; i++) {
        nodes[i].value = i * 10 - 5;
        nodes[i].p = make_pair(i + 1, i * i);
        nodes[i].next = (i < 3) ? &nodes[i + 1] : 0;
    }
    h = sum_node_chain(&nodes[0]);
    h = fold(h, (unsigned int)sum_node_chain(&nodes[2]));
    printf("struct chain %d\n", h);

    h = 0;
    for (i = 0; i < 3; i++)
        for (j = 0; j < 4; j++)
            grid[i][j] = (i + 1) * (j - 2) + i * j;
    for (i = 0; i < 4; i++)
        for (j = 0; j < 3; j++)
            flat[i][j] = grid[j][(i + j) % 4] ^ (i * 9 + j);
    for (i = 0; i < 3; i++)
        for (j = 0; j < 4; j++)
            h = fold(h, (unsigned int)grid[i][j]);
    for (i = 0; i < 4; i++)
        for (j = 0; j < 3; j++)
            h = fold(h, (unsigned int)flat[i][j]);
    printf("arrays %d\n", h);

    printf("struct sizes %d %d %d %d %d\n",
           (int)sizeof(struct Pair), (int)sizeof(struct Mixed),
           (int)sizeof(struct Node), (int)sizeof(union Word),
           (int)sizeof(struct Big));
    return 0;
}
