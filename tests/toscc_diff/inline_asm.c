#include "lib.h"

/* Basic (no-operand) inline assembly, accepted by both GCC/Clang and toscc.
 * "nop" is a valid instruction on RV32 and Thumb alike; the arithmetic around
 * each template checks that the opaque asm site preserves surrounding
 * state, loop behaviour and memory ordering at every optimisation level. */

static int g_counter;

static int bump(int x)
{
    g_counter += x;
    return g_counter;
}

static int asm_chain(int n)
{
    int i, h = 0;

    for (i = 0; i < n; i++) {
        __asm__ volatile("nop");
        h = h * 33 + i;
        __asm__ __volatile__("nop\n\tnop" ::: "memory");
        h ^= bump(i & 7);
    }
    return h;
}

static int asm_barrier_loop(int n)
{
    int i, sum = 0;

    for (i = 0; i < n; i++) {
        __asm__ volatile("" ::: "memory");
        sum += i * 3;
    }
    return sum;
}

int main(void)
{
    int h = asm_chain(8);

    __asm__("nop");
    printf("inline_asm %d %d %d\n", h, g_counter, asm_barrier_loop(10));
    return 0;
}
