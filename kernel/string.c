#include "string.h"

/* Word-at-a-time copy.  This is not micro-optimisation for its own sake:
 * every filesystem block passes through memcpy() three times (littlefs cache
 * -> bounce buffer -> caller), and a listing of the boot filesystem copies
 * ~0.9 MB through it.  Byte-wise that is roughly six instructions per byte,
 * which turned a 0.2 s boot into half a minute on rv32 and would be far worse
 * on a 12 MHz RP2040.
 *
 * The word loop only runs while the two pointers keep the same alignment:
 * then peeling bytes until the destination is aligned leaves the source
 * aligned too, so no unaligned word access is ever performed.  (ARMv6-M and
 * some rv32 cores either fault or take a trap on those.)  Mixed alignment
 * falls back to the byte loop - it is rare here, and a shift-copy would cost
 * more code than it saves. */
void *memcpy(void *dst, const void *src, size_t n)
{
    uint8_t *d = dst;
    const uint8_t *s = src;

    if (((uintptr_t)d & (sizeof(uintptr_t) - 1)) ==
        ((uintptr_t)s & (sizeof(uintptr_t) - 1))) {
        while (n && ((uintptr_t)d & (sizeof(uintptr_t) - 1))) {
            *d++ = *s++;
            n--;
        }
        uintptr_t *dw = (uintptr_t *)d;
        const uintptr_t *sw = (const uintptr_t *)s;
        /* Four words per pass, written out rather than left to the
         * optimiser: clang unrolls this at -O2 for Thumb-2 but not for
         * rv32, so on rv32 -Os and -O2 produced the same one-word loop and
         * the kernel -O2 run showed no copy gain there at all.  Four
         * independent loads also give the pipeline something to overlap. */
        /* Four words per pass, written out rather than left to the optimiser:
         * clang unrolls this for Thumb-2 at -O2 but not for rv32, so rv32 got
         * the same one-word loop at -Os and -O2.  Four independent loads also
         * give the pipeline something to overlap.
         *
         * This used to be held back on ARM while the M33 soak was dying of
         * a resets-within-2-10-cycles bug that looked like the copy block
         * (HardFault pc in .bss, INVSTATE).  The real cause was not the copy:
         * plat_prepare_user_frame() stamped the frame's kern_sp with the
         * PREPARING core's kernel stack top, so a task resumed on the other
         * core ran on its neighbour's 16 KiB block, and the two cores
         * overwrote each other's frames (OPEN-ITEMS section 36.1, fixed in
         * arm_frame_priv()).  With that fixed the unrolled block is back on
         * ARM.  M0+ was measured last (RP2040, issue #98): 64 MiB per phase,
         * 3 runs, 836->670 ms memcpy, 519->361 ms memset, 291->260 ms pipe,
         * memmove flat (1211->1221 ms - it takes the backwards path, which
         * this block does not cover), and piperace 4 32 x300 clean on both
         * builds, so M0+ uses it too.  i386 keeps its own simple loop. */
#if !defined(__i386__)
        while (n >= 4 * sizeof(uintptr_t)) {
            dw[0] = sw[0];
            dw[1] = sw[1];
            dw[2] = sw[2];
            dw[3] = sw[3];
            dw += 4;
            sw += 4;
            n -= 4 * sizeof(uintptr_t);
        }
#endif

        while (n >= sizeof(uintptr_t)) {
            *dw++ = *sw++;
            n -= sizeof(uintptr_t);
        }
        d = (uint8_t *)dw;
        s = (const uint8_t *)sw;
    }

    while (n--)
        *d++ = *s++;
    return dst;
}

/* Forward is memcpy's job (no overlap can be reached going up).  Backwards
 * gets the same word treatment from the other end: peel until the end pointer
 * is aligned, copy whole words downwards, then the tail.  This used to be a
 * byte loop in both directions, so every editor buffer shift and every
 * overlapping move ran at one byte per iteration. */
void *memmove(void *dst, const void *src, size_t n)
{
    uint8_t *d = dst;
    const uint8_t *s = src;

    if (d < s)
        return memcpy(dst, src, n);

    d += n;
    s += n;
    if (((uintptr_t)d & (sizeof(uintptr_t) - 1)) ==
        ((uintptr_t)s & (sizeof(uintptr_t) - 1))) {
        while (n && ((uintptr_t)d & (sizeof(uintptr_t) - 1))) {
            *--d = *--s;
            n--;
        }
        uintptr_t *dw = (uintptr_t *)d;
        const uintptr_t *sw = (const uintptr_t *)s;
        /* Four words per pass, written out rather than left to the optimiser:
         * clang unrolls this for Thumb-2 at -O2 but not for rv32, so rv32 got
         * the same one-word loop at -Os and -O2.  Four independent loads also
         * give the pipeline something to overlap.
         *
         * This used to be held back on ARM while the M33 soak was dying of
         * a resets-within-2-10-cycles bug that looked like the copy block
         * (HardFault pc in .bss, INVSTATE).  The real cause was not the copy:
         * plat_prepare_user_frame() stamped the frame's kern_sp with the
         * PREPARING core's kernel stack top, so a task resumed on the other
         * core ran on its neighbour's 16 KiB block, and the two cores
         * overwrote each other's frames (OPEN-ITEMS section 36.1, fixed in
         * arm_frame_priv()).  With that fixed the unrolled block is back on
         * ARM.  M0+ was measured last (RP2040, issue #98): 64 MiB per phase,
         * 3 runs, 836->670 ms memcpy, 519->361 ms memset, 291->260 ms pipe,
         * memmove flat (1211->1221 ms - it takes the backwards path, which
         * this block does not cover), and piperace 4 32 x300 clean on both
         * builds, so M0+ uses it too.  i386 keeps its own simple loop. */
#if !defined(__i386__)
        while (n >= 4 * sizeof(uintptr_t)) {
            dw -= 4;
            sw -= 4;
            /* Descending inside the block: with dst only 4/8/12 bytes above
             * src, storing word 0 first overwrites sw[1..3] before they are
             * read.  The single-word loop below descends for the same reason;
             * the block has to match it. */
            dw[3] = sw[3];
            dw[2] = sw[2];
            dw[1] = sw[1];
            dw[0] = sw[0];
            n -= 4 * sizeof(uintptr_t);
        }
#endif

        while (n >= sizeof(uintptr_t)) {
            *--dw = *--sw;
            n -= sizeof(uintptr_t);
        }
        d = (uint8_t *)dw;
        s = (const uint8_t *)sw;
    }
    while (n--)
        *--d = *--s;
    return dst;
}

/* Same reasoning as memcpy(): block erases fill whole sectors with 0xFF and
 * littlefs zeroes 4 KiB buffers, so the word loop pays for itself at once.
 * The fill value is replicated byte by byte, not with 0x01010101: that
 * constant only works for a four-byte word.  Four words per pass for the same
 * reason as memcpy - the rv32 backend does not unroll it for us. */
void *memset(void *dst, int c, size_t n)
{
    uint8_t *d = dst;
    uint8_t v = (uint8_t)c;

    while (n && ((uintptr_t)d & (sizeof(uintptr_t) - 1))) {
        *d++ = v;
        n--;
    }

    uintptr_t w = 0;
    uintptr_t *dw = (uintptr_t *)d;

    for (unsigned i = 0; i < sizeof(uintptr_t); i++)
        w = (w << 8) | (uintptr_t)v;

        /* Four words per pass, written out rather than left to the optimiser:
         * clang unrolls this for Thumb-2 at -O2 but not for rv32, so rv32 got
         * the same one-word loop at -Os and -O2.  Four independent loads also
         * give the pipeline something to overlap.
         *
         * This used to be held back on ARM while the M33 soak was dying of
         * a resets-within-2-10-cycles bug that looked like the copy block
         * (HardFault pc in .bss, INVSTATE).  The real cause was not the copy:
         * plat_prepare_user_frame() stamped the frame's kern_sp with the
         * PREPARING core's kernel stack top, so a task resumed on the other
         * core ran on its neighbour's 16 KiB block, and the two cores
         * overwrote each other's frames (OPEN-ITEMS section 36.1, fixed in
         * arm_frame_priv()).  With that fixed the unrolled block is back on
         * ARM.  M0+ was measured last (RP2040, issue #98): 64 MiB per phase,
         * 3 runs, 836->670 ms memcpy, 519->361 ms memset, 291->260 ms pipe,
         * memmove flat (1211->1221 ms - it takes the backwards path, which
         * this block does not cover), and piperace 4 32 x300 clean on both
         * builds, so M0+ uses it too.  i386 keeps its own simple loop. */
#if !defined(__i386__)
    while (n >= 4 * sizeof(uintptr_t)) {
        dw[0] = w;
        dw[1] = w;
        dw[2] = w;
        dw[3] = w;
        dw += 4;
        n -= 4 * sizeof(uintptr_t);
    }
#endif

    while (n >= sizeof(uintptr_t)) {
        *dw++ = w;
        n -= sizeof(uintptr_t);
    }
    d = (uint8_t *)dw;

    while (n--)
        *d++ = v;
    return dst;
}

int memcmp(const void *a, const void *b, size_t n)
{
    const uint8_t *x = a, *y = b;
    while (n--) {
        if (*x != *y)
            return (int)*x - (int)*y;
        x++;
        y++;
    }
    return 0;
}

size_t strlen(const char *s)
{
    size_t n = 0;
    while (s[n])
        n++;
    return n;
}

int strcmp(const char *a, const char *b)
{
    while (*a && *a == *b) {
        a++;
        b++;
    }
    return (int)(uint8_t)*a - (int)(uint8_t)*b;
}

int strncmp(const char *a, const char *b, size_t n)
{
    while (n && *a && *a == *b) {
        a++;
        b++;
        n--;
    }
    if (!n)
        return 0;
    return (int)(uint8_t)*a - (int)(uint8_t)*b;
}

char *strcpy(char *dst, const char *src)
{
    char *d = dst;
    while ((*d++ = *src++))
        ;
    return dst;
}

char *strncpy(char *dst, const char *src, size_t n)
{
    char *d = dst;
    while (n && *src) {
        *d++ = *src++;
        n--;
    }
    while (n--)
        *d++ = 0;
    return dst;
}

char *strchr(const char *s, int c)
{
    while (*s) {
        if (*s == (char)c)
            return (char *)s;
        s++;
    }
    return NULL;
}

size_t strspn(const char *s, const char *accept)
{
    size_t n = 0;
    while (s[n] && strchr(accept, s[n]))
        n++;
    return n;
}

size_t strcspn(const char *s, const char *reject)
{
    size_t n = 0;
    while (s[n] && !strchr(reject, s[n]))
        n++;
    return n;
}

int atoi(const char *s)
{
    int v = 0;
    int neg = 0;
    while (*s == ' ')
        s++;
    if (*s == '-') {
        neg = 1;
        s++;
    }
    while (*s >= '0' && *s <= '9') {
        v = v * 10 + (*s - '0');
        s++;
    }
    return neg ? -v : v;
}
