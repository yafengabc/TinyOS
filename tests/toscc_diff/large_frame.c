#include "lib.h"

TOS_STACK(16 * 1024);

/* Large stack frames: local arrays and structs whose sp-relative slots sit
 * beyond the short immediate range on both targets, including calls while
 * such values are live. */

struct BigLocal {
    int head;
    int vals[300];
    char tag[64];
    int tail;
};

static int side_large(int x, char *p)
{
    return x * 3 + (int)(unsigned char)p[0] + (int)(unsigned char)p[1];
}

static int big_frame(int seed)
{
    int a[420];
    char b[280];
    struct BigLocal bl;
    int *p = &a[17];
    int i;
    int h = seed;

    for (i = 0; i < 420; i++)
        a[i] = (i * 37 + seed * 11) ^ (i >> 2);
    for (i = 0; i < 280; i++)
        b[i] = (char)(i * 13 + seed);
    bl.head = seed * 7 - 3;
    for (i = 0; i < 300; i++)
        bl.vals[i] = (i - 100) * 5 + seed;
    for (i = 0; i < 64; i++)
        bl.tag[i] = (char)(i ^ seed);
    bl.tail = -seed * 9;

    p[3] += side_large(seed, &b[5]);
    for (i = 0; i < 420; i += 7)
        h = (int)((unsigned int)h * 131u + (unsigned int)a[i]);
    for (i = 0; i < 280; i += 11)
        h = (int)((unsigned int)h * 131u + (unsigned int)(unsigned char)b[i]);
    for (i = 0; i < 300; i += 13)
        h = (int)((unsigned int)h * 131u + (unsigned int)bl.vals[i]);
    for (i = 0; i < 64; i += 5)
        h = (int)((unsigned int)h * 131u + (unsigned int)(unsigned char)bl.tag[i]);
    h = (int)((unsigned int)h * 131u + (unsigned int)bl.head);
    h = (int)((unsigned int)h * 131u + (unsigned int)bl.tail);
    h = (int)((unsigned int)h * 131u + (unsigned int)p[3]);
    h = (int)((unsigned int)h * 131u + (unsigned int)(int)(p - a));
    return h;
}

int main(void)
{
    int h = 0;
    int i;

    for (i = 0; i < 5; i++)
        h = (int)((unsigned int)h * 131u + (unsigned int)big_frame(i - 2));
    printf("large %d\n", h);
    return 0;
}
