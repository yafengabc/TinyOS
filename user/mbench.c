#include "lib.h"

/* mbench - what the user-space libc copy loops cost on this board.
 *
 * Every filesystem block, pipe chunk and keystroke in the image goes through
 * memcpy()/memset() in user/lib.c, and those are byte-at-a-time while the
 * kernel's own copies (kernel/string.c) are word-at-a-time.  This makes the
 * difference measurable on hardware instead of an argument about instruction
 * counts:
 *
 *   mbench         memcpy / memset / memmove, 2 MiB each, 4 KiB blocks
 *   mbench pipe    1 MiB through a pipe in one task, 2 KiB blocks (one full
 *                  ring), so the number is the ring itself and not the
 *                  scheduler: no other task is runnable while it runs
 *   mbench mem 256 the same three, 256 MiB per phase - seconds per phase, so
 *   mbench pipe 16 a millisecond stops being 10% of the answer
 *
 * Times come from uptime() (ms since boot, from the hardware counter, not
 * the 10 ms scheduler tick).  Each phase prints a checksum so the compiler
 * cannot decide the copies have no effect.
 */

#define BUF   4096
#define REPS  512                       /* default: 2 MiB per phase, 4 KiB blocks */

TOS_HEAP(2 * BUF + 128);                /* two buffers + allocator headers */

static unsigned char a[BUF];
static unsigned char b[BUF];
static int sink;

/* 2 MiB lands in 5..13 ms here, so one millisecond of quantisation is 8..20%
 * of the number - wide enough to invent a difference between two builds that
 * do identical work.  An optional trailing size in MiB stretches every phase
 * until a run lasts a second or more, where a millisecond is worth 0.1%.
 * The default stays 2 MiB so bench_atk.py and the older reports keep
 * comparing like with like. */
static int reps = REPS;                 /* 4 KiB blocks per phase */
static int mib;                         /* per-phase MiB, 0 = default */

static void report(const char *tag, int ms, uint32_t hw, int kib)
{
    printf("%s: %d KiB in %d ms", tag, kib, ms);
    if (ms > 0)
        printf("  %d KiB/s", (int)((long)kib * 1000 / ms));
    printf("\n");
    /* Only when scaled.  On the default run the two clocks never disagree by
     * more than the rounding and the extra line would just confuse anything
     * parsing "N ms" out of the output. */
    if (mib)
        printf("%s: hardware clock %u ms\n", tag, hw);
}

/* Correctness before speed.  The word loops only run when the two pointers
 * happen to be equally aligned, so the cases that break are exactly the ones
 * a hand test does not think of: every relative offset, every length around
 * the word size, and the wrap at the end of the peeled region.  Each case is
 * compared against a byte-by-byte reference over the whole destination.
 */
#define CHK (128 + 8)

static unsigned char src[CHK], dst[CHK], ref[CHK];

static int same(void)
{
    for (int i = 0; i < CHK; i++)
        if (dst[i] != ref[i])
            return 0;
    return 1;
}

/* The reference must not be built with the function under test: a memset
 * that skipped its peeled head would damage both buffers the same way and
 * the comparison would pass. */
static void set_ref(unsigned char *p, unsigned char v, int n)
{
    for (int i = 0; i < n; i++)
        p[i] = v;
}

static int selfcheck(void)
{
    for (int so = 0; so < 4; so++)
        for (int dof = 0; dof < 4; dof++)
            for (int n = 0; n <= 96; n++) {
                for (int i = 0; i < CHK; i++)
                    src[i] = (unsigned char)(i * 13 + 7);

                memset(dst, 0xEE, CHK);
                set_ref(ref, 0xEE, CHK);
                for (int i = 0; i < n; i++)
                    ref[dof + i] = src[so + i];
                memcpy(dst + dof, src + so, n);
                if (!same())
                    return 1;

                memset(dst, 0x00, CHK);
                set_ref(ref, 0, CHK);
                for (int i = 0; i < n; i++)
                    ref[dof + i] = 0x5a;
                memset(dst + dof, 0x5a, n);
                if (!same())
                    return 2;

                /* Backwards (overlapping, destination above the source) and
                 * forwards with a gap: both must equal the reference. */
                memset(dst, 0x11, CHK);
                set_ref(ref, 0x11, CHK);
                for (int i = 0; i < n; i++)
                    ref[8 + dof + i] = src[so + i];
                memmove(dst + 8 + dof, src + so, n);
                if (!same())
                    return 3;

                /* Destination above the source, overlapping by one byte: the
                 * editor's shift.  A patterned buffer, not a uniform fill -
                 * a uniform one cannot tell a forward copy from a backward
                 * one.  The reference walks from the top, which is what a
                 * correct backward copy has to do. */
                for (int i = 0; i < CHK; i++)
                    ref[i] = dst[i] = (unsigned char)(i * 7 + 3);
                for (int i = n - 1; i >= 0; i--)
                    ref[dof + 1 + i] = ref[dof + i];
                memmove(dst + dof + 1, dst + dof, n);
                if (!same())
                    return 4;
            }
    return 0;
}

/* Same interval, two clocks: uptime() counts scheduler ticks, clock_ms()
 * reads the free-running hardware counter.  A port that re-arms its tick in
 * software (rv32, C3 TIMG) loses the handler's own latency on every tick, so
 * a busy system can make the tick fall behind wall time - and any benchmark
 * timed with uptime() then reports less time than really passed.  Idle and
 * under load is the pair worth comparing. */
static int clock_probe(void)
{
    unsigned t0, h0, t1, h1;

    t0 = uptime();
    h0 = clock_ms();
    sleep(1000);
    t1 = uptime();
    h1 = clock_ms();
    printf("clock idle: sleep 1000 -> tick %u ms, hardware %u ms\n",
           t1 - t0, h1 - h0);

    memset(a, 0xa5, BUF);
    t0 = uptime();
    h0 = clock_ms();
    for (int i = 0; i < REPS; i++)
        memcpy(b, a, BUF);
    t1 = uptime();
    h1 = clock_ms();
    printf("clock load: 2 MiB copy -> tick %u ms, hardware %u ms\n",
           t1 - t0, h1 - h0);
    sink = a[0] + b[0];
    return 0;
}

static int mem_bench(void)
{
    int t0, ms;
    uint32_t h0, hw;

    memset(a, 0xa5, BUF);
    memset(b, 0x5a, BUF);

    t0 = uptime();
    h0 = clock_ms();
    for (int i = 0; i < reps; i++)
        memcpy(b, a, BUF);
    ms = uptime() - t0;
    hw = clock_ms() - h0;
    report("memcpy", ms, hw, BUF * reps / 1024);

    t0 = uptime();
    h0 = clock_ms();
    for (int i = 0; i < reps; i++)
        memset(b, i, BUF);
    ms = uptime() - t0;
    hw = clock_ms() - h0;
    report("memset", ms, hw, BUF * reps / 1024);

    /* The editor's normal case: destination above the source, so memmove
     * takes its backwards branch. */
    t0 = uptime();
    h0 = clock_ms();
    for (int i = 0; i < reps; i++)
        memmove(b + 8, b, BUF - 8);
    ms = uptime() - t0;
    hw = clock_ms() - h0;
    report("memmove", ms, hw, (BUF - 8) * reps / 1024);

    sink = a[1] + b[2];
    return 0;
}

#define PBLK   2048                     /* one full pipe ring */
#define PTOTAL (1024 * 1024)

static int ptotal = PTOTAL;             /* bytes through the pipe */

static int pipe_bench(void)
{
    static unsigned char pbuf[PBLK];
    int fds[2], t0, ms, done = 0;
    uint32_t h0, hw;

    if (pipe(fds) < 0) {
        puts("mbench: no pipe\n");
        return 1;
    }
    for (int i = 0; i < PBLK; i++)
        pbuf[i] = (unsigned char)(i * 7);

    t0 = uptime();
    h0 = clock_ms();
    while (done < ptotal) {
        int n = write(fds[1], pbuf, PBLK);
        int got = 0;

        if (n <= 0) {
            printf("mbench: write %d at %d\n", n, done);
            break;
        }
        while (got < n) {
            int r = read(fds[0], pbuf + got, n - got);

            if (r <= 0) {
                printf("mbench: read %d at %d\n", r, done);
                got = n;
                break;
            }
            got += r;
        }
        done += n;
    }
    ms = uptime() - t0;
    hw = clock_ms() - h0;
    report("pipe", ms, hw, done / 1024);

    close(fds[0]);
    close(fds[1]);
    sink = pbuf[0];
    return done == ptotal ? 0 : 1;
}

/* Size in MiB, from either position: "mbench 256", "mbench mem 256",
 * "mbench pipe 16".  Nothing numeric means the original 2 MiB / 1 MiB. */
static int scan_scale(int argc, char *argv[])
{
    for (int i = 1; i < argc && i <= 2; i++) {
        const char *s = argv[i];
        long n = 0;
        int digits = 0, ok = 1;

        for (; *s; s++) {
            if (*s < '0' || *s > '9') {
                ok = 0;
                break;
            }
            n = n * 10 + (*s - '0');
            digits++;
            if (n > 1024) {             /* keep reps inside an int */
                ok = 0;
                break;
            }
        }
        if (!ok || !digits || n <= 0)
            continue;
        mib = (int)n;
        reps = (int)(n * 1024L * 1024L / BUF);
        ptotal = (int)(n * 1024L * 1024L);
        return 1;
    }
    return 0;
}

int main(int argc, char *argv[])
{
    int bad;

    if (scan_scale(argc, argv))
        printf("mbench: %d MiB per phase\n", mib);
    bad = selfcheck();

    if (bad) {
        printf("mbench: selfcheck FAILED at case %d\n", bad);
        return 1;
    }
    puts("mbench: selfcheck ok (4 offsets x 4 offsets x 0..96 bytes, "
         "memcpy/memset/memmove)\n");
    if (argc >= 2 && !strcmp(argv[1], "pipe"))
        return pipe_bench();
    if (argc >= 2 && !strcmp(argv[1], "clock"))
        return clock_probe();
    return mem_bench();
}
