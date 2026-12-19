#include "lib.h"

/* File-scope data: initialised globals of several types, BSS zeroing,
 * static locals, pointer tables, enum constants and data addressing. */

enum Kind {
    K_ZERO,
    K_ONE = 3,
    K_TWO,
    K_NEG = -2,
    K_MIX = K_ONE * 10 + K_TWO
};

struct Entry {
    int key;
    int value;
    const char *name;
};

static int g_zero;
static int g_bss[8];
static int g_i = -12345;
static unsigned int g_u = 0xcafebabeu;
static short g_s = -3210;
static unsigned char g_b = 200;
static const char g_msg[] = "global-msg";
static int g_arr[6] = { 9, -8, 7, -6, 5, -4 };
static int g_mat[2][3] = { { 1, 2, 3 }, { 4, 5, 6 } };
static struct Entry g_entries[4] = {
    { 1, 100, "one" },
    { 2, 200, "two" },
    { 3, 300, "three" },
    { 4, 400, "four" }
};
static int *g_ptr = &g_arr[2];
static int *g_table[3] = { &g_arr[0], &g_arr[3], &g_arr[5] };
static const int g_const[4] = { 0x11, 0x22, 0x33, 0x44 };

static int fold(int h, unsigned int v)
{
    return (int)((unsigned int)h * 131u + v);
}

static int next_id(void)
{
    static int id = 100;
    return id++;
}

static void bump_global(void)
{
    static int depth = 0;
    g_i += 3;
    g_arr[1] -= 2;
    depth++;
    g_b += (unsigned char)depth;
}

static int enum_sum(void)
{
    return K_ZERO + K_ONE + K_TWO + K_NEG + K_MIX;
}

static int walk_entries(void)
{
    int i, s = 0;

    for (i = 0; i < 4; i++) {
        const char *p = g_entries[i].name;
        int t = g_entries[i].key * 17 + g_entries[i].value;
        while (*p)
            t += *p++;
        s = fold(s, (unsigned int)t);
    }
    return s;
}

int main(void)
{
    int h = 0;
    int i;

    h = fold(h, (unsigned int)g_zero);
    h = fold(h, (unsigned int)g_i);
    h = fold(h, g_u);
    h = fold(h, (unsigned int)g_s);
    h = fold(h, (unsigned int)g_b);
    for (i = 0; i < 8; i++)
        h = fold(h, (unsigned int)g_bss[i]);
    for (i = 0; i < 6; i++)
        h = fold(h, (unsigned int)g_arr[i]);
    for (i = 0; i < 2; i++) {
        int j;
        for (j = 0; j < 3; j++)
            h = fold(h, (unsigned int)g_mat[i][j]);
    }
    printf("globals data %d\n", h);

    h = 0;
    {
        const char *p = g_msg;
        while (*p)
            h = fold(h, (unsigned int)(unsigned char)*p++);
    }
    h = fold(h, (unsigned int)*g_ptr);
    h = fold(h, (unsigned int)*g_table[0]);
    h = fold(h, (unsigned int)*g_table[1]);
    h = fold(h, (unsigned int)*g_table[2]);
    for (i = 0; i < 4; i++)
        h = fold(h, (unsigned int)g_const[i]);
    h = fold(h, (unsigned int)walk_entries());
    h = fold(h, (unsigned int)enum_sum());
    printf("globals addr %d\n", h);

    h = 0;
    for (i = 0; i < 5; i++) {
        bump_global();
        h = fold(h, (unsigned int)g_i);
        h = fold(h, (unsigned int)g_arr[1]);
        h = fold(h, (unsigned int)g_b);
    }
    for (i = 0; i < 5; i++)
        h = fold(h, (unsigned int)next_id());
    printf("globals mutate %d\n", h);

    h = 0;
    h = fold(h, (unsigned int)sizeof(g_arr));
    h = fold(h, (unsigned int)sizeof(g_mat));
    h = fold(h, (unsigned int)sizeof(g_entries));
    h = fold(h, (unsigned int)sizeof(struct Entry));
    h = fold(h, (unsigned int)sizeof(g_msg));
    h = fold(h, (unsigned int)sizeof(enum Kind));
    h = fold(h, (unsigned int)((char *)&g_arr[5] - (char *)&g_arr[0]));
    h = fold(h, (unsigned int)((char *)&g_mat[1][0] - (char *)&g_mat[0][0]));
    printf("globals layout %d\n", h);

    return 0;
}
