#include "lib.h"
#include <string.h>

/* memcpy/memset/memmove across aligned, differently aligned and unaligned
 * offsets at sizes well past the block/word loops in user/lib.c. */
static unsigned char a[4300], b[4300], c[4300];
static unsigned int h;
static void mix(unsigned char v) { h = h * 16777619u ^ v; }

int main(void)
{
    static const int sizes[2] = { 4093, 4096 };
    unsigned int sum = 0;
    int k, n, so, dof, i;

    for (i = 0; i < 4300; i++)
        a[i] = (unsigned char)(i * 37 + 11);
    for (k = 0; k < 2; k++) {
        n = sizes[k];
        for (so = 0; so < 2; so++)
            for (dof = 0; dof < 2; dof++) {
                memset(b, 0xEE, sizeof b);
                memcpy(b + dof, a + so, (size_t)n);
                h = 2166136261u;
                for (i = 0; i < 64; i++) mix(b[i]);
                for (i = n - 32; i < n + 8; i++) mix(b[dof + i]);
                sum = sum * 31u + h;

                memset(c, 0x5A, sizeof c);
                memset(c + dof, 0x33, (size_t)n);
                h = 2166136261u;
                for (i = 0; i < 40; i++) mix(c[i]);
                for (i = n - 24; i < n + 8; i++) mix(c[dof + i]);
                sum = sum * 31u + h;

                memmove(b + dof, b + 2 + dof, (size_t)n);
                h = 2166136261u;
                for (i = 0; i < 32; i++) mix(b[i]);
                for (i = n - 32; i < n + 4; i++) mix(b[dof + i]);
                sum = sum * 31u + h;
            }
    }
    printf("copy %u\n", sum);
    return 0;
}
