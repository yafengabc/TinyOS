#include "lib.h"
#include "heap.h"

/* Write everything or report why not.
 *
 * write() on a pipe returns a short count as soon as the ring is full - it
 * is a stream, not a message queue - and a program that ignores the return
 * value silently loses the tail of whatever it printed.  `cat demo.py | wc`
 * undercounted by a different amount on every run because of this: 2788
 * bytes one time, 2660 the next, 2532 the time after (OPEN-ITEMS §24).
 * Everything here that writes more than one byte goes through this. */
int write_all(int fd, const void *buf, int len)
{
    const char *p = buf;
    int done = 0;

    while (done < len) {
        int n = write(fd, p + done, len - done);

        if (n < 0)
            return n;                   /* error, or the reader hung up */
        if (n == 0) {
            /* The stream is behind, not gone: the RP2350 console reports 0
             * while its USB ring is full so the writer can yield and let the
             * deferred pump drain it.  Spinning here would starve that pump,
             * because it only runs in Thread mode. */
            yield();
            continue;
        }
        done += n;
    }
    return done;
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
    return (int)(unsigned char)*a - (int)(unsigned char)*b;
}

int strncmp(const char *a, const char *b, size_t n)
{
    while (n && *a && *a == *b) {
        a++;
        b++;
        n--;
    }
    return n ? (int)(unsigned char)*a - (int)(unsigned char)*b : 0;
}

char *strcpy(char *dst, const char *src)
{
    char *d = dst;
    while ((*d++ = *src++))
        ;
    return dst;
}

/* The functions below are the ones include/string.h promises but used to
 * live only in kernel/string.c, which user programs do not link.  A user
 * program that included <string.h> and called memcmp() got an undefined
 * symbol at link time - the header said the function was there and the
 * linker said otherwise.  They are here so the header is true for user
 * land too.  --gc-sections drops the ones a program does not use, so this
 * costs nothing in a binary that does not call them. */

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
    for (;; s++) {
        if (*s == (char)c)
            return (char *)s;
        if (!*s)
            return NULL;
    }
}

char *strrchr(const char *s, int c)
{
    const char *last = NULL;
    for (;; s++) {
        if (*s == (char)c)
            last = s;
        if (!*s)
            break;
    }
    return (char *)last;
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

char *strstr(const char *hay, const char *needle)
{
    size_t n = strlen(needle);
    if (!n)
        return (char *)hay;
    for (; *hay; hay++) {
        if (*hay == *needle && !strncmp(hay, needle, n))
            return (char *)hay;
    }
    return NULL;
}

/* Word-at-a-time, the same shape as kernel/string.c.  Every filesystem block
 * passes through here (read() lands it in the caller's buffer, printf copies
 * it out), and a byte loop costs ~12 cycles per byte on the C3 - measured
 * with mbench: 13.7 MiB/s at 160 MHz - while a word loop costs a fraction of
 * that per byte.
 *
 * The word loop only runs while source and destination keep the same
 * alignment: peeling bytes until the destination is aligned then leaves the
 * source aligned too, so no unaligned word access is ever performed (ARMv6-M
 * faults on those, and the rv32 cores take their slow path).  Mixed
 * alignment falls back to the byte loop, which is rare here.
 *
 * The word type is size_t rather than uintptr_t: user code gets no
 * <stdint.h>, and size_t is pointer width on every target this libc is built
 * for (rv32, thumb, i386). */
void *memcpy(void *dst, const void *src, size_t n)
{
    unsigned char *d = dst;
    const unsigned char *s = src;

    if (((size_t)d & (sizeof(size_t) - 1)) ==
        ((size_t)s & (sizeof(size_t) - 1))) {
        while (n && ((size_t)d & (sizeof(size_t) - 1))) {
            *d++ = *s++;
            n--;
        }
        size_t *dw = (size_t *)d;
        const size_t *sw = (const size_t *)s;
        /* Four words per pass, spelled out: clang unrolls this for Thumb-2
         * at -O2 but not for rv32, so on rv32 the one-word loop was what the
         * board actually ran at every -O level (mbench: same time at -Os and
         * -O2).  Four independent loads also overlap in the pipeline. */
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
        while (n >= 4 * sizeof(size_t)) {
            dw[0] = sw[0];
            dw[1] = sw[1];
            dw[2] = sw[2];
            dw[3] = sw[3];
            dw += 4;
            sw += 4;
            n -= 4 * sizeof(size_t);
        }
#endif

        while (n >= sizeof(size_t)) {
            *dw++ = *sw++;
            n -= sizeof(size_t);
        }
        d = (unsigned char *)dw;
        s = (const unsigned char *)sw;
    }

    while (n--)
        *d++ = *s++;
    return dst;
}

/* Overlapping moves: the editor shifts the whole buffer left and right by a
 * few bytes when a character is typed, so `dst > src` is the normal case and
 * memcpy's direction is wrong.
 *
 * Forward is memcpy's job (no overlap can be reached going up); backwards
 * gets the same treatment from the other end, peeling until the end pointer
 * is aligned - the two ends stay equally aligned, so the word reads are
 * aligned as well. */
void *memmove(void *dst, const void *src, size_t n)
{
    unsigned char *d = dst;
    const unsigned char *s = src;

    if (d < s)
        return memcpy(dst, src, n);

    d += n;
    s += n;
    if (((size_t)d & (sizeof(size_t) - 1)) ==
        ((size_t)s & (sizeof(size_t) - 1))) {
        while (n && ((size_t)d & (sizeof(size_t) - 1))) {
            *--d = *--s;
            n--;
        }
        size_t *dw = (size_t *)d;
        const size_t *sw = (const size_t *)s;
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
        while (n >= 4 * sizeof(size_t)) {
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
            n -= 4 * sizeof(size_t);
        }
#endif

        while (n >= sizeof(size_t)) {
            *--dw = *--sw;
            n -= sizeof(size_t);
        }
        d = (unsigned char *)dw;
        s = (const unsigned char *)sw;
    }
    while (n--)
        *--d = *--s;
    return dst;
}

/* Same reasoning as memcpy(): block erases fill whole sectors with 0xFF and
 * a program zeroing a buffer does it a word at a time.  The fill value is
 * replicated byte by byte instead of multiplied by 0x01010101: that constant
 * only replicates across a four-byte word, and the comment used to claim
 * otherwise.  Every current target (rv32, thumb, i386) has a 4-byte size_t,
 * so the loop folds to the same constant, but the code no longer depends on
 * it. */
void *memset(void *dst, int c, size_t n)
{
    unsigned char *d = dst;
    unsigned char v = (unsigned char)c;

    while (n && ((size_t)d & (sizeof(size_t) - 1))) {
        *d++ = v;
        n--;
    }

    size_t w = 0;
    size_t *dw = (size_t *)d;

    for (unsigned i = 0; i < sizeof(size_t); i++)
        w = (w << 8) | (size_t)v;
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
    while (n >= 4 * sizeof(size_t)) {
        dw[0] = w;
        dw[1] = w;
        dw[2] = w;
        dw[3] = w;
        dw += 4;
        n -= 4 * sizeof(size_t);
    }
#endif

    while (n >= sizeof(size_t)) {
        *dw++ = w;
        n -= sizeof(size_t);
    }
    d = (unsigned char *)dw;

    while (n--)
        *d++ = v;
    return dst;
}

int memcmp(const void *a, const void *b, size_t n)
{
    const unsigned char *x = a;
    const unsigned char *y = b;
    while (n--) {
        if (*x != *y)
            return (int)*x - (int)*y;
        x++;
        y++;
    }
    return 0;
}

int atoi(const char *s)
{
    int v = 0, neg = 0;
    while (*s == ' ')
        s++;
    if (*s == '-') {
        neg = 1;
        s++;
    }
    while (*s >= '0' && *s <= '9')
        v = v * 10 + (*s++ - '0');
    return neg ? -v : v;
}

/* ------------------------------------------------------------------ */

static char outbuf[512];

/* The formatter behind printf().  Exported because a program that has to
 * put text in a buffer - to draw it on a panel, to send it as a file - has
 * no other way to do it: the lib deliberately carries no stdio. */
int tos_vsnprintf(char *buf, int cap, const char *fmt, __builtin_va_list ap)
{
    int n = 0;
#define PUT(ch)                     \
    do {                            \
        if (n + 1 < cap)            \
            buf[n] = (ch);          \
        n++;                        \
    } while (0)

    for (; *fmt; fmt++) {
        if (*fmt != '%') {
            PUT(*fmt);
            continue;
        }
        fmt++;
        int width = 0;
        char pad = ' ';
        if (*fmt == '0') {
            pad = '0';
            fmt++;
        }
        while (*fmt >= '0' && *fmt <= '9')
            width = width * 10 + (*fmt++ - '0');

        char tmp[16];
        if (*fmt == 'd' || *fmt == 'i') {
            int v = __builtin_va_arg(ap, int);
            unsigned int u = v < 0 ? (unsigned int)-v : (unsigned int)v;
            int k = 0;
            if (u == 0)
                tmp[k++] = '0';
            while (u) {
                tmp[k++] = (char)('0' + u % 10);
                u /= 10;
            }
            if (v < 0)
                PUT('-');
            while (width-- > k)
                PUT(pad);
            while (k--)
                PUT(tmp[k]);
        } else if (*fmt == 'u' || *fmt == 'x') {
            unsigned int v = __builtin_va_arg(ap, unsigned int);
            unsigned int base = (*fmt == 'x') ? 16 : 10;
            int k = 0;
            if (v == 0)
                tmp[k++] = '0';
            while (v) {
                unsigned int d = v % base;
                tmp[k++] = (char)(d < 10 ? '0' + d : 'a' + d - 10);
                v /= base;
            }
            while (width-- > k)
                PUT(pad);
            while (k--)
                PUT(tmp[k]);
        } else if (*fmt == 'c') {
            PUT((char)__builtin_va_arg(ap, int));
        } else if (*fmt == 's') {
            const char *s = __builtin_va_arg(ap, const char *);
            while (s && *s)
                PUT(*s++);
        } else if (*fmt == '%') {
            PUT('%');
        } else {
            PUT('%');
            PUT(*fmt);
        }
    }
#undef PUT
    if (cap)
        buf[n < cap ? n : cap - 1] = '\0';
    return n;
}

int printf(const char *fmtstr, ...)
{
    __builtin_va_list ap;
    __builtin_va_start(ap, fmtstr);
    int n = tos_vsnprintf(outbuf, sizeof(outbuf), fmtstr, ap);
    __builtin_va_end(ap);
    if (n > (int)sizeof(outbuf) - 1)
        n = sizeof(outbuf) - 1;
    write_all(1, outbuf, n);
    return n;
}

/* The same formatter, into a caller's buffer: render a screen row without
 * sending it, so a frame can be compared and written once. */
int snprintf(char *buf, int cap, const char *fmtstr, ...)
{
    __builtin_va_list ap;
    __builtin_va_start(ap, fmtstr);
    int n = tos_vsnprintf(buf, cap, fmtstr, ap);
    __builtin_va_end(ap);
    return n;
}

void puts(const char *s)
{
    write_all(1, s, (int)strlen(s));
}

void putchar(int c)
{
    char ch = (char)c;
    /* console_write_some() returns 0 when the RP2 CDC ring is full so the
     * caller can yield and let the 1 kHz pump drain it.  A raw write() here
     * throws that byte away: `ls /bin` prints its two separating spaces with
     * two putchar() calls, and both vanish when the ring fills between them
     * ("screen  sh" -> "screensh") on CDC *and* UART0, since they share this
     * console path.  write_all() retries, and the kernel's 250-tick cut-off
     * keeps a host that never reads from wedging the writer. */
    write_all(1, &ch, 1);
}

/* Print a signed decimal integer.  Builds the digits in a small stack
   buffer and writes them with one syscall, so it needs no static storage
   and costs ~70 bytes instead of printf's ~960.  Programs that only need
   plain %d output should prefer this over printf. */
int putint(int v)
{
    char t[12];
    int k = 0;
    unsigned int u = v < 0 ? (unsigned int)-v : (unsigned int)v;

    if (!u)
        t[k++] = '0';
    while (u) {
        t[k++] = (char)('0' + u % 10);
        u /= 10;
    }
    if (v < 0)
        t[k++] = '-';

    for (int i = 0, j = k - 1; i < j; i++, j--) {
        char c = t[i];
        t[i] = t[j];
        t[j] = c;
    }
    write_all(1, t, k);
    return k;
}

int getline(char *buf, int max)
{
    int n = read(0, buf, max - 1);
    if (n <= 0)
        return 0;
    buf[n] = '\0';
    while (n > 0 && (buf[n - 1] == '\n' || buf[n - 1] == '\r'))
        buf[--n] = '\0';
    return n;
}

/* The free-list allocator lives in heap.c so the host test can compile it
 * alone; malloc()/free() are the public names every program already uses. */
void *malloc(size_t n)
{
    return heap_alloc((unsigned)n);
}

void free(void *p)
{
    heap_free(p);
}

/* ---- directory streams ------------------------------------------------ */

struct DIR {
    char          path[TOS_PATH_MAX];  /* absolute: a later chdir() cannot move it */
    int           index;
    int           used;
    struct dirent ent;
};

/* A stream is a path and a cursor, so the pool costs ~150 bytes per slot and
 * no user heap: opendir() must work for a program that never called
 * malloc().  The array is in .bss and -fdata-sections/--gc-sections drops it
 * from every program that does not open a directory. */
#define DIR_STREAMS 4
static struct DIR dir_pool[DIR_STREAMS];

/* Join `dir` and `name`.  A path is at most 63 bytes and so is a name, which
 * is why readdir() can stat an entry in one 128-byte buffer. */
static int dir_join(const char *dir, const char *name, char *out, int cap)
{
    int dlen = (int)strlen(dir);
    int nlen = (int)strlen(name);
    int sep  = (dlen > 0 && dir[dlen - 1] == '/') ? 0 : 1;

    if (dlen + sep + nlen + 1 > cap)
        return -1;
    memcpy(out, dir, (size_t)dlen);
    if (sep)
        out[dlen] = '/';
    memcpy(out + dlen + sep, name, (size_t)nlen + 1);
    return 0;
}

DIR *opendir(const char *path)
{
    struct stat st;
    DIR *d = 0;

    if (!path || stat(path, &st) < 0 || st.type != TOS_FTYPE_DIR)
        return 0;
    for (int i = 0; i < DIR_STREAMS; i++)
        if (!dir_pool[i].used) {
            d = &dir_pool[i];
            break;
        }
    if (!d)
        return 0;           /* four streams already open */
    d->used  = 1;
    d->index = 0;

    /* Resolve the path now.  The kernel would resolve it on every readdir()
     * call instead, and then a chdir() between calls would move the stream. */
    if (path[0] == '/') {
        int n = (int)strlen(path);

        if (n >= (int)sizeof(d->path)) {
            d->used = 0;
            return 0;
        }
        memcpy(d->path, path, (size_t)n + 1);
    } else {
        char cwd[TOS_PATH_MAX];

        if (getcwd(cwd, sizeof(cwd)) <= 0 ||
            dir_join(cwd, path, d->path, (int)sizeof(d->path)) < 0) {
            d->used = 0;
            return 0;
        }
    }
    d->ent.d_ino = 0;
    d->ent.d_type = TOS_FTYPE_UNKNOWN;
    d->ent.d_name[0] = '\0';
    return d;
}

struct dirent *readdir(DIR *d)
{
    char full[128];
    struct stat st;
    int n;

    if (!d || !d->used)
        return 0;
    n = readdir_path(d->path, d->index, d->ent.d_name,
                     (int)sizeof(d->ent.d_name));
    if (n <= 0)
        return 0;
    d->index++;

    /* The entry name is relative to the stream's directory, not the cwd, so
     * the type comes from a stat() under that path.  A file removed between
     * the two calls keeps TOS_FTYPE_UNKNOWN rather than a wrong letter. */
    d->ent.d_type = TOS_FTYPE_UNKNOWN;
    if (dir_join(d->path, d->ent.d_name, full, (int)sizeof(full)) == 0 &&
        stat(full, &st) == 0)
        d->ent.d_type = st.type;
    return &d->ent;
}

int closedir(DIR *d)
{
    if (!d || !d->used)
        return -1;
    d->used = 0;
    return 0;
}
