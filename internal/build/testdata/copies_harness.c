/* Host harness for the kernel's copy routines (kernel/string.c).
 *
 * The hand-unrolled loops are easy to get wrong at the edges, and the failure
 * mode is silent corruption rather than a crash: 3a3916c's memmove copied its
 * 16-byte block upwards, so a destination 4/8/12 bytes above the source
 * overwrote words it had not read yet.  It showed up as an M33 soak reset only
 * because something later tripped over the damaged buffer.
 *
 * This walks every alignment, every length around a word, and every overlap
 * distance from -40 to +40, comparing against a volatile byte copy (volatile
 * so the compiler cannot turn the reference into a call to the function under
 * test).  It also checks that nothing outside [dst, dst+n) was touched.
 *
 * The Go side (internal/build/hosttests_test.go) compiles this against the
 * real string.c and requires exit status 0 plus "copies ok".
 */
#include <stdio.h>
#include <stdlib.h>

#include <stddef.h>

void *memcpy(void *dst, const void *src, size_t n);
void *memset(void *dst, int c, size_t n);
void *memmove(void *dst, const void *src, size_t n);

#define ARENA 512

static unsigned char buf[ARENA], work[ARENA], ref[ARENA];

static void ref_copy(unsigned char *d, const unsigned char *s, size_t n)
{
    volatile unsigned char *vd = d;
    const volatile unsigned char *vs = s;

    for (size_t i = 0; i < n; i++)
        vd[i] = vs[i];
}

/* The reference has to be a correct memmove, or the comparison would bless
 * the same overlap bug it is meant to catch. */
static void ref_move(unsigned char *d, const unsigned char *s, size_t n)
{
    volatile unsigned char *vd = d;
    const volatile unsigned char *vs = s;

    if (d < s)
        for (size_t i = 0; i < n; i++)
            vd[i] = vs[i];
    else
        for (size_t i = n; i-- > 0;)
            vd[i] = vs[i];
}

static void fill(unsigned char *p, int seed)
{
    for (int i = 0; i < ARENA; i++)
        p[i] = (unsigned char)(i * 7 + seed);
}

static int same(const char *what, int so, int dof, int n, int gap)
{
    for (int i = 0; i < ARENA; i++) {
        if (work[i] != ref[i]) {
            printf("FAIL %s so=%d dof=%d n=%d gap=%d byte=%d got=%02x want=%02x\n",
                   what, so, dof, n, gap, i, work[i], ref[i]);
            return 1;
        }
    }
    return 0;
}

static int cases(void)
{
    /* memcpy / memset: every source and destination alignment, every length
     * around the four-word block. */
    for (int so = 0; so < 8; so++)
        for (int dof = 0; dof < 8; dof++)
            for (int n = 0; n <= 96; n++) {
                fill(buf, 3);
                fill(work, 0x11);
                fill(ref, 0x11);
                ref_copy(ref + dof, buf + so, (size_t)n);
                memcpy(work + dof, buf + so, (size_t)n);
                if (same("memcpy", so, dof, n, 0))
                    return 1;

                fill(work, 0x11);
                fill(ref, 0x11);
                for (int i = 0; i < n; i++)
                    ref[dof + i] = (unsigned char)(dof + n);
                memset(work + dof, dof + n, (size_t)n);
                if (same("memset", so, dof, n, 0))
                    return 2;
            }

    /* memmove: overlap distances -40..+40, both directions, every length.
     * gap > 0 means the destination is above the source (the editor case);
     * gap < 0 means it is below.  |gap| < 16 is the block-overlap trap. */
    for (int gap = -40; gap <= 40; gap++)
        for (int off = 0; off < 8; off++)
            for (int n = 0; n <= 96; n++) {
                int src = 128 + ((gap < 0) ? -gap : 0) + off;
                int dst = src + gap;

                if (dst < 0 || dst + n > ARENA || src + n > ARENA)
                    continue;

                fill(work, 0x22);
                ref_copy(ref, work, ARENA);   /* same starting bytes */

                ref_move(ref + dst, ref + src, (size_t)n);
                memmove(work + dst, work + src, (size_t)n);
                if (same("memmove", src, dst, n, gap))
                    return 3;
            }
    return 0;
}

int main(void)
{
    int bad = cases();

    if (bad) {
        printf("FAIL %d case(s)\n", bad);
        return 1;
    }
    printf("copies ok\n");
    return 0;
}
