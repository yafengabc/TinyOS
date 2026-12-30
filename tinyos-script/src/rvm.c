/* rvm: run csc's RIR8 image. Format is detected by the RIR8 magic. */
#include "lib.h"
#include <string.h>

TOS_STACK(8 * 1024);

/* Decoded instruction: all five fields are 32-bit.  The dispatcher used to
 * sign-extend 16-bit c/d on every instruction, and the shorter fields saved
 * nothing on RV32.  Array lengths in LOADA/STOREA/STOREA_I are unsigned
 * 16-bit, so those sites cast via uint16_t. */
typedef struct { int op; int a, b, c, d; } RIR;
typedef struct { uint32_t w0, w1; } IR8;
#include "rir8.h"

/* Decoded-cache-only opcodes, never encoded in an image record: R_INC_JMP,
 * R_ADD_INC_JMP and R_JGE_TAIL are fused loop forms, R_JGEI_RET fuses a
 * base-case return, R_BAD marks an invalid image opcode, and R_REFILL is the
 * sentinel after the last instruction.  Keeping them in the enum lets the
 * hot switch cover every possible decoded opcode without a per-instruction
 * range check.  They start past the wire range so they can never collide with
 * an opcode rir8_decode_fast() returns. */
enum {
    R_INC_JMP = RIR8_OP_FIRST_INTERNAL,
    R_ADD_INC_JMP, R_JGEI_RET, R_JGE_TAIL, R_BAD, R_REFILL
};

#define NREG    16
#define NFRAME  44
#define NSPILL  32
#define GMAX    1024
#define SMAX    2048

/* The instruction array is paged in from the file, so a program is limited by
 * the image, not by how many instructions fit in RAM.  The packed page cache
 * lives on the declared stack instead of the data window: its
 * size is PAGE_IR packed 8-byte records per slot.  On the boards each slot is
 * one decoded chunk (128 records = 1 KiB), so 2 slots cost 2 KiB of stack
 * instead of 4 KiB; the host keeps its larger multi-page cache. */
#if defined(__riscv) || defined(__arm__)
#define PAGE_IR 128
#define NSLOT   2
#else
#define PAGE_IR 256
#define NSLOT   8
#endif
#define IRMAX   (1 << 16)      /* header sanity cap, not a RAM budget */

static uint32_t page_misses, chunk_misses;
static int16_t page_tag[NSLOT];
static IR8 *page_mem;
static IR8 *cur8;
/* Two decoded windows of 128 instructions (2 x 129 x 20B, about 5 KiB): 128
 * covers one generated function (~98 IR in hugeir), so call/return sequences
 * reuse a chunk instead of forcing re-decodes.  The extra slot holds R_REFILL;
 * map_chunk() is only entered when execution leaves the active chunk.  One
 * window lives in .bss and the other on main's stack so the Thumb-1
 * image stays inside its data window. */
#ifndef DCHUNK
#define DCHUNK 128
#endif
/* One extra slot per chunk holds the refill sentinel (see R_REFILL). */
static RIR dcache0[DCHUNK + 1];
static RIR *dcache[2];
static int dbase[2];
static int dnext;
static RIR *cur_d;
static int dcur_lo, dcur_hi;
static int rir_fd = -1;
static int nir;
static long arena_off;
static int cur_lo, cur_hi;
static int g[GMAX];
static char *strpool;

#ifndef AMAX
#if defined(__riscv) || defined(__arm__)
#define AMAX 1024
#else
#define AMAX 65536
#endif
#endif
static uint8_t arena[AMAX];
static int arena_size;
static int arena_img;
static int mem_version;
static int stack_base;
static int stack_sp;
static int arg_base;
static int arg_next;
static int prog_argc;
static char **prog_argv;

static inline int mem_addr(int base, int off, int width)
{
    int addr;
    if (base < 0 || base >= AMAX || off < -AMAX || off > AMAX)
        return -1;
    addr = base + off;
    if (addr < 0 || addr + width > AMAX)
        return -1;
    return addr;
}

static inline int mem_span(int addr, int len)
{
    return addr >= 0 && len >= 0 && len <= AMAX && addr <= AMAX - len;
}

/* Bounded string helpers: q<0 is a null string, and reads stop at the arena
 * end even when a char array was never NUL-terminated. */
static int arena_len(int off)
{
    int n = 0;

    if (off < 0 || off >= arena_size)
        return 0;
    while (off + n < arena_size && arena[off + n])
        n++;
    return n;
}

static void arena_print(int off)
{
    int n = arena_len(off);
    int i;

    for (i = 0; i < n; i++)
        putchar(arena[off + i]);
}

static int arena_cmp(int a, int b)
{
    int la = arena_len(a), lb = arena_len(b);
    int n = la < lb ? la : lb;

    for (int i = 0; i < n; i++) {
        unsigned char ca = arena[a + i], cb = arena[b + i];
        if (ca != cb)
            return ca < cb ? -1 : 1;
    }
    return la == lb ? 0 : (la < lb ? -1 : 1);
}

static int arena_atoi(int off)
{
    int n = arena_len(off), i = 0, sign = 1, v = 0;

    while (i < n && (arena[off + i] == ' ' || arena[off + i] == '\t'))
        i++;
    if (i < n && (arena[off + i] == '-' || arena[off + i] == '+')) {
        if (arena[off + i] == '-')
            sign = -1;
        i++;
    }
    while (i < n && arena[off + i] >= '0' && arena[off + i] <= '9') {
        v = v * 10 + (arena[off + i] - '0');
        i++;
    }
    return sign * v;
}

/* strlcpy/strlcat semantics on arena offsets.  cap counts bytes. */
static int arena_copy(int dst, int src, int cap)
{
    int sl = arena_len(src);
    int n, i;

    if (cap > 0 && dst >= 0 && dst < arena_size) {
        n = sl < cap - 1 ? sl : cap - 1;
        for (i = 0; i < n && dst + i < arena_size; i++)
            arena[dst + i] = arena[src + i];
        if (dst + i < arena_size)
            arena[dst + i] = 0;
    }
    return sl;
}

static int arena_cat(int dst, int src, int cap)
{
    int dl = arena_len(dst), sl = arena_len(src);
    int space, copy, i;

    if (cap > dl + 1 && dst >= 0 && dst < arena_size) {
        space = cap - 1 - dl;
        copy = sl < space ? sl : space;
        for (i = 0; i < copy && dst + dl + i < arena_size; i++)
            arena[dst + dl + i] = arena[src + i];
        if (dst + dl + i < arena_size)
            arena[dst + dl + i] = 0;
    }
    return dl + sl;
}

/* Copy one program argument into the arena tail on demand and return its
 * normal string offset; this keeps unused argv strings out of RAM and lets
 * every string helper/native path see ordinary arena offsets. */
static int arg_offset(int idx)
{
    const char *s;
    int off;

    if (idx < 0 || idx >= prog_argc)
        return -1;
    s = prog_argv[idx] ? prog_argv[idx] : "";
    if (mem_version >= 2) {
        off = arg_next;
        do {
            if (arg_next >= stack_base)
                return -1;
            arena[arg_next++] = (uint8_t)*s;
        } while (*s++);
        return off;
    }
    off = arena_size;
    do {
        if (arena_size >= AMAX)
            return -1;
        arena[arena_size++] = (uint8_t)*s;
    } while (*s++);
    return off;
}

static int fmul16(int a, int b)
{
    uint32_t ua, ub, a0, a1, b0, b1, p0, p1, p2, p3, mid, hi, r;
    int neg = (a < 0) != (b < 0);

    ua = a < 0 ? (uint32_t)0 - (uint32_t)a : (uint32_t)a;
    ub = b < 0 ? (uint32_t)0 - (uint32_t)b : (uint32_t)b;
    a0 = ua & 0xFFFFu; a1 = ua >> 16;
    b0 = ub & 0xFFFFu; b1 = ub >> 16;
    p0 = a0 * b0; p1 = a0 * b1; p2 = a1 * b0; p3 = a1 * b1;
    mid = (p0 >> 16) + (p1 & 0xFFFFu) + (p2 & 0xFFFFu);
    hi = p3 + (p1 >> 16) + (p2 >> 16) + (mid >> 16);
    r = (hi << 16) | (mid & 0xFFFFu);
    return (int)(neg ? (uint32_t)0 - r : r);
}

static int fdiv16(int a, int b)
{
    uint32_t ua, ub, q, r, frac, carry;
    int neg, i;

    if (b == 0)
        return a < 0 ? (int)0x80000000 : 0x7fffffff;
    neg = (a < 0) != (b < 0);
    ua = a < 0 ? (uint32_t)0 - (uint32_t)a : (uint32_t)a;
    ub = b < 0 ? (uint32_t)0 - (uint32_t)b : (uint32_t)b;
    q = ua / ub;
    r = ua % ub;
    if (q > 0x7FFFu)
        return neg ? (int)0x80000000 : 0x7fffffff;
    frac = 0;
    for (i = 0; i < 16; i++) {
        carry = r >> 31;
        r <<= 1;
        if (carry || r >= ub) {
            r -= ub;
            frac |= 1u << (15 - i);
        }
    }
    q = (q << 16) | frac;
    return (int)(neg ? (uint32_t)0 - q : q);
}

static void print_fix(int v, int nl)
{
    unsigned u;
    unsigned ip, dec;
    char buf[5];
    int i, n = 4;

    if (v < 0) { putchar('-'); u = (unsigned)0 - (unsigned)v; }
    else u = (unsigned)v;
    ip = u >> 16;
    dec = (unsigned)((((u & 0xffff) * 10000u) + 32768u) >> 16);
    putint((int)ip);
    putchar('.');
    for (i = 3; i >= 0; i--) { buf[i] = (char)('0' + dec % 10); dec /= 10; }
    while (n > 1 && buf[n - 1] == '0') n--;
    for (i = 0; i < n; i++) putchar(buf[i]);
    if (nl) putchar('\n');
}

static void print_fix_n(int v, int decimals)
{
    static const unsigned p10[5] = { 1u, 10u, 100u, 1000u, 10000u };
    unsigned u, ip, frac;
    int i;

    if (decimals < 0) decimals = 0;
    if (decimals > 4) decimals = 4;
    if (v < 0) { putchar('-'); u = (unsigned)0 - (unsigned)v; }
    else u = (unsigned)v;
    ip = u >> 16;
    frac = (unsigned)((((u & 0xffff) * p10[decimals]) + 32768u) >> 16);
    if (frac >= p10[decimals]) {
        frac -= p10[decimals];
        ip++;
    }
    putint((int)ip);
    if (decimals > 0) {
        putchar('.');
        for (i = decimals - 1; i >= 0; i--)
            putchar((char)('0' + (frac / p10[i]) % 10u));
    }
}

typedef struct {
    int r[NFRAME][NREG];
    int spill[NFRAME][NSPILL];
} FrameStore;

static FrameStore frames;
static uint32_t frame_ret[NFRAME];
static int frame_sp[NFRAME];
static int frame_base[NFRAME];
static int argbuf[16];
static int entry_pc;
#define FUNCMAX 512
static uint16_t func_pc[FUNCMAX];
static int nfunc;

/* Decode one packed RIR8 record into the RIR dispatch struct.  The bit layout
 * itself lives in rir8.h next to the table-driven decoder rcc uses, so the two
 * forms of the same format sit in one file; this wrapper only maps the "not a
 * wire opcode" result onto rvm's R_BAD marker. */
static inline RIR decode8fast(uint32_t w0, uint32_t w1)
{
    RIR q;

    rir8_decode_fast(w0, w1, &q.op, &q.a, &q.b, &q.c, &q.d);
    if (q.op < 0)
        q.op = R_BAD;
    return q;
}

static int map_page(int pc);

static int map_chunk(int pc)
{
    int cbase = pc & ~(DCHUNK - 1);
    int cnt = nir - cbase < DCHUNK ? nir - cbase : DCHUNK;
    int slot;

    if (dbase[0] == cbase) {
        cur_d = dcache[0];
    } else if (dbase[1] == cbase) {
        cur_d = dcache[1];
    } else {
        const IR8 *src;
        chunk_misses++;
        if ((unsigned)(cbase - cur_lo) >= (unsigned)(cur_hi - cur_lo)) {
            if (!map_page(cbase))
                return 0;
        }
        slot = dnext;
        dnext ^= 1;
        RIR *dc = dcache[slot];
        src = cur8 + (cbase - cur_lo);
        for (int j = 0; j < cnt; j++) {
            IR8 r8 = src[j];
            dc[j] = decode8fast(r8.w0, r8.w1);
        }
        for (int j = 0; j < cnt; j++) {
            RIR *q = &dc[j];
            int op = q->op;
            if (op == R_JZ || op == R_JMP ||
                (op >= R_JLT && op <= R_JNE_I)) {
                int rel = op == R_JMP ? q->a : op == R_JZ ? q->b : q->c;
                int target = j + 1 + rel;
                q->d = (unsigned)target < (unsigned)cnt
                           ? target * (int)sizeof(RIR) : -1;
            } else if (op == R_CALL || op == R_RET) {
                q->d = -1;
            }
        }
        /* Fuse hot sequences in one pass.  Interior records stay in place,
         * so branches targeting an interior instruction still execute it. */
        for (int j = 0; j + 1 < cnt; j++) {
            RIR *q = &dc[j];
            RIR *next = &dc[j + 1];
            if (q->op == R_ADD) {
                if (j + 2 < cnt && next->op == R_INC &&
                    dc[j + 2].op == R_JMP) {
                    RIR *jmp = &dc[j + 2];
                    unsigned target = jmp->d >= 0 ? (unsigned)jmp->d : 0xffffu;
                    q->c = (int)(((unsigned)next->a << 24) |
                                 ((unsigned)next->d << 16) | target);
                    q->op = R_ADD_INC_JMP;
                } else if (next->op == R_RET && next->a == q->d) {
                    q->c = q->d;
                    q->d = -2;
                    q->op = R_RET;
                }
            } else if (q->op == R_INC && next->op == R_JMP) {
                q->c = next->d;
                q->op = R_INC_JMP;
            } else if (q->op == R_ARG && next->op == R_CALL) {
                q->d = ((q->a & 0xf) << 8) | (q->b & 0xf);
                q->a = next->a;
                q->b = next->b;
                q->c = next->c;
                q->op = R_CALL;
            } else if (q->op == R_DEC && j + 2 < cnt &&
                       next->op == R_ARG &&
                       dc[j + 2].op == R_CALL) {
                RIR *arg = next;
                RIR *c = &dc[j + 2];
                q->d = (int)(0x40000000u |
                             (((unsigned)q->a & 0xf) << 16) |
                             (((unsigned)q->d & 0xf) << 12) |
                             (((unsigned)arg->a & 0xf) << 8) |
                             ((unsigned)arg->b & 0xf));
                q->a = c->a;
                q->b = c->b;
                q->c = c->c;
                q->op = R_CALL;
            } else if (q->op == R_SUBI && q->b >= -32768 &&
                       q->b <= 32767 && j + 2 < cnt &&
                       next->op == R_ARG &&
                       dc[j + 2].op == R_CALL) {
                RIR *arg = next;
                RIR *c = &dc[j + 2];
                unsigned packed = (((unsigned)q->a & 0xf) << 24) |
                                  (((unsigned)q->d & 0xf) << 28) |
                                  (((unsigned)q->b & 0xffff) << 8) |
                                  ((unsigned)c->c & 0xff);
                q->c = (int)packed;
                q->d = (int)(0x20000000u |
                             (((unsigned)arg->a & 0xf) << 8) |
                             ((unsigned)arg->b & 0xf));
                q->a = c->a;
                q->b = c->b;
                q->op = R_CALL;
            } else if (q->op == R_JGE_I && next->op == R_RET &&
                       next->a == q->a) {
                q->op = R_JGEI_RET;
            } else if (q->op == R_JGE && j + 3 < cnt &&
                       next->op == R_ADD &&
                       dc[j + 2].op == R_INC &&
                       dc[j + 3].op == R_JMP) {
                RIR *inc = &dc[j + 2];
                RIR *jmp = &dc[j + 3];
                int exit_target = q->d;
                int exit_rel = q->c;
                unsigned tail = jmp->d >= 0 ? (unsigned)jmp->d : 0xfffu;
                q->c = (int)(((unsigned)next->a & 0xf) |
                             (((unsigned)next->b & 0xf) << 4) |
                             (((unsigned)next->d & 0xf) << 8) |
                             (((unsigned)inc->a & 0xf) << 12) |
                             (((unsigned)inc->d & 0xf) << 16) |
                             (tail << 20));
                q->d = (int)(((unsigned)exit_target & 0xffff) |
                             (((unsigned)exit_rel & 0xffff) << 16));
                q->op = R_JGE_TAIL;
            }
        }
        /* Sequential execution runs off the end of the decoded chunk into
         * this sentinel; the R_REFILL case maps the next chunk.  That keeps
         * a bounds check out of every instruction fetch. */
        dc[cnt].op = R_REFILL;
        dbase[slot] = cbase;
        cur_d = dc;
    }
    dcur_lo = cbase;
    dcur_hi = cbase + cnt;
    return 1;
}

static int map_page(int pc)
{
    int pg = pc / PAGE_IR;
    int base = pg * PAGE_IR;
    int n = nir - base < PAGE_IR ? nir - base : PAGE_IR;
    int slot = pg & (NSLOT - 1);

    if (page_tag[slot] != pg) {
        page_misses++;
        if (lseek(rir_fd, 32L + (long)base * 8L, 0) < 0)
            return 0;
        cur8 = page_mem + slot * PAGE_IR;
        if (read(rir_fd, cur8, n * 8) != n * 8)
            return 0;
        page_tag[slot] = (int16_t)pg;
    } else {
        cur8 = page_mem + slot * PAGE_IR;
    }
    cur_lo = base;
    cur_hi = base + n;
    return 1;
}

/* rvm deliberately keeps a small window of globals, strings and frames so it
 * fits on a board.  An image that overflows the window is still valid RIR8
 * (csc -> rcc can build it), so name the limit instead of reporting a generic
 * load failure. */
static void limit_error(const char *what, int got, int max)
{
    puts("rvm: ");
    puts(what);
    puts(" ");
    putint(got);
    puts(" exceeds rvm limit ");
    putint(max);
    puts("; use csc -> rcc\n");
}

static int load_rir(const char *path)
{
    uint8_t hb[RIR8_HDR];
    rir8_hdr_t h;
    int m, gs, ss, as, i;
    long fsize;
    int rc = -1;

    rir_fd = open(path);
    if (rir_fd < 0)
        return -1;
    if (read(rir_fd, hb, RIR8_HDR) != RIR8_HDR)
        goto bad;
    if (rir8_parse_hdr(hb, &h) != 0) {
        puts("rvm: RIR8 image required\n");
        rc = -2;
        goto bad;
    }
    m = h.nir;
    gs = h.gsize;
    entry_pc = h.entry;
    nfunc = h.nfunc;
    ss = h.strsize;
    as = h.dsize;
    mem_version = h.version;
    if (m <= 0 || gs < 0 || nfunc <= 0 || ss < 0 || as < 0)
        goto bad;
    if (h.version >= 2) {
        /* v2: dsize = initialized data bytes, gsize = zero-init data bytes.
         * Both live in the byte arena; stack frames grow after them. */
        long bss_start = ((long)as + 3) & ~3L;
        long static_end = bss_start + (long)gs;
        long sb = (static_end + 15) & ~15L;
        long stack0 = (sb + 320 + 15) & ~15L;
        if (m > IRMAX || nfunc > FUNCMAX || ss > SMAX) {
            if (m > IRMAX)
                limit_error("instructions", m, IRMAX);
            else if (nfunc > FUNCMAX)
                limit_error("functions", nfunc, FUNCMAX);
            else
                limit_error("string pool bytes", ss, SMAX);
            rc = -2;
            goto bad;
        }
        if (as > AMAX || static_end > AMAX || stack0 > AMAX) {
            limit_error("v2 memory bytes", (int)stack0, AMAX);
            rc = -2;
            goto bad;
        }
        arg_base = (int)sb;
        arg_next = arg_base;
        stack_base = (int)stack0;
    } else {
        if (m > IRMAX || gs > GMAX || nfunc > FUNCMAX || ss > SMAX || as > AMAX) {
            if (m > IRMAX)
                limit_error("instructions", m, IRMAX);
            else if (gs > GMAX)
                limit_error("global words", gs, GMAX);
            else if (nfunc > FUNCMAX)
                limit_error("functions", nfunc, FUNCMAX);
            else if (ss > SMAX)
                limit_error("string pool bytes", ss, SMAX);
            else
                limit_error("arena bytes", as, AMAX);
            rc = -2;
            goto bad;
        }
    }
    /* The instruction array is not read here; only the tail sections are.
     * Refuse a header that claims more bytes than the file holds, so a
     * truncated image still fails at load time rather than mid-run. */
    fsize = lseek(rir_fd, 0, 2);
    if (fsize < 32L + (long)m * 8 + (long)nfunc * 2 + ss + as)
        goto bad;
    arena_off = 32L + (long)m * 8 + (long)nfunc * 2 + ss;
    if (lseek(rir_fd, 32L + (long)m * 8, 0) < 0)
        goto bad;
    for (i = 0; i < nfunc; i++) {
        uint8_t b[2];
        int v;
        if (read(rir_fd, b, 2) != 2)
            goto bad;
        v = (int)b[0] | ((int)b[1] << 8);
        func_pc[i] = (uint16_t)v;
        if (v >= m)
            goto bad;
    }
    if (ss > 0) {
        int rgot = 0;
        while (rgot < ss) {
            int n = read(rir_fd, strpool + rgot, ss - rgot);
            if (n <= 0)
                break;
            rgot += n;
        }
        if (rgot != ss)
            goto bad;
    }
    arena_img = as;
    if (as > 0) {
        int agot = 0;
        while (agot < as) {
            int n = read(rir_fd, arena + agot, as - agot);
            if (n <= 0)
                break;
            agot += n;
        }
        if (agot != as)
            goto bad;
    }
    if (mem_version >= 2) {
        for (i = as; i < stack_base; i++)
            arena[i] = 0;
        arena_size = AMAX;
        stack_sp = stack_base;
    } else {
        arena_size = as;
        for (i = 0; i < gs; i++)
            g[i] = 0;
    }
    nir = m;
    for (i = 0; i < 2; i++)
        dbase[i] = -1;
    dnext = 0;
    cur_d = dcache[0];
    dcur_lo = dcur_hi = 0;
    return m;
bad:
    close(rir_fd);
    rir_fd = -1;
    return rc;
}

/* Relative branches stay inside the current decoded chunk in the common
 * case.  The hot loop keeps only ip; pc is reconstructed when a branch leaves
 * the chunk (or on call/return/refill) instead of being incremented for every
 * instruction.  map_chunk precomputes an in-chunk target's byte offset in q.d
 * so the common branch needs no padding/range check.  Out-of-chunk targets
 * share one slow path that reconstructs pc before retarget. */
#define JUMP_DECODED(t, rel) \
    { \
        int jump_d = (t); \
        if (jump_d >= 0) { \
            ip = (RIR *)((char *)chunk + jump_d); \
            continue; \
        } \
        pc = chunk_lo + (rel) + \
             (int)(((uintptr_t)ip - (uintptr_t)chunk) / sizeof(RIR)); \
        goto retarget; \
    }

int main(int argc, char **argv)
{
    int m, pc, ret = 0, nframe = 0, rep, reps = 1, i;
    int summary = 0, quiet = 0, verbose;
    int t0, t1;
    const char *path = 0;
    int ai = 1;
    IR8 pagebuf[NSLOT][PAGE_IR];
    RIR dcache1[DCHUNK + 1];
    char strpool_buf[SMAX];

    dcache[0] = dcache0;
    dcache[1] = dcache1;
    strpool = strpool_buf;

    while (ai < argc) {
        const char *a = argv[ai];
        if (a[0] != '-' || !a[1])
            break;
        if (!strcmp(a, "--")) {
            ai++;
            break;
        }
        if (!strcmp(a, "-r")) {
            if (ai + 1 >= argc) {
                puts("usage: rvm [-r reps] [-s] [-q] image [args...]\n");
                return 2;
            }
            reps = atoi(argv[++ai]);
            if (reps < 1)
                reps = 1;
            summary = 1;
            ai++;
            continue;
        }
        if (!strcmp(a, "-s")) {
            summary = 1;
            ai++;
            continue;
        }
        if (!strcmp(a, "-q")) {
            quiet = 1;
            ai++;
            continue;
        }
        puts("usage: rvm [-r reps] [-s] [-q] image [args...]\n");
        return 2;
    }
    if (ai >= argc) {
        puts("usage: rvm [-r reps] [-s] [-q] image [args...]\n");
        return 2;
    }
    path = argv[ai++];
    /* Everything after the image path belongs to the IR program. */
    prog_argv = argv + (ai - 1);
    prog_argc = argc - (ai - 1);
    if (reps > 1)
        quiet = 1;
    verbose = !quiet;

    m = load_rir(path);
    if (m < 0) {
        if (m != -2)            /* -2 already reported a specific limit */
            puts("rvm: bad or missing image\n");
        return 1;
    }
    page_mem = &pagebuf[0][0];
    for (i = 0; i < NSLOT; i++)
        page_tag[i] = -1;
    cur_lo = cur_hi = 0;

    t0 = uptime();
    for (rep = 0; rep < reps; rep++) {
        memset(&frames, 0, sizeof frames);
        if (mem_version >= 2) {
            if (rep > 0 && arena_img > 0) {
                int agot = 0;
                if (lseek(rir_fd, arena_off, 0) < 0) {
                    puts("rvm: image read failed\n");
                    return 1;
                }
                while (agot < arena_img) {
                    int n = read(rir_fd, arena + agot, arena_img - agot);
                    if (n <= 0) {
                        puts("rvm: image read failed\n");
                        return 1;
                    }
                    agot += n;
                }
            }
            for (i = arena_img; i < stack_base; i++)
                arena[i] = 0;
            arena_size = AMAX;
            arg_next = arg_base;
            stack_sp = stack_base;
        } else {
            memset(g, 0, sizeof g);
            arena_size = arena_img;
            if (rep > 0 && arena_img > 0) {
                int agot = 0;
                if (lseek(rir_fd, arena_off, 0) < 0) {
                    puts("rvm: image read failed\n");
                    return 1;
                }
                while (agot < arena_img) {
                    int n = read(rir_fd, arena + agot, arena_img - agot);
                    if (n <= 0) {
                        puts("rvm: image read failed\n");
                        return 1;
                    }
                    agot += n;
                }
            }
        }
        nframe = 0;
        frames.r[0][0] = prog_argc;   /* main(argc, ...) */
        RIR *ip, *chunk;
        int chunk_lo, chunk_len;
        int *r = frames.r[0];
        pc = entry_pc;
        if ((unsigned)pc >= (unsigned)nir) {
            puts("rvm: pc out of range\n");
            return 1;
        }
        if (!map_chunk(pc)) {
            puts("rvm: image read failed\n");
            return 1;
        }
        chunk = cur_d;
        chunk_lo = dcur_lo;
        chunk_len = dcur_hi - dcur_lo;
        ip = chunk + (pc - chunk_lo);
        for (;;) {
            RIR q = *ip++;
            switch (q.op) {
            case R_CONST: r[q.d] = q.a; break;
            case R_MOV: r[q.d] = r[q.a]; break;
            case R_ADD: r[q.d] = r[q.a] + r[q.b]; break;
            case R_SUB: r[q.d] = r[q.a] - r[q.b]; break;
            case R_MUL: r[q.d] = r[q.a] * r[q.b]; break;
            case R_DIV: {
                /* Match the native backends: /0 -> 0, INT_MIN / -1 -> INT_MIN
                 * (the overflow trap the host C compiler raises is not a
                 * portable result).  R_MOD already guards zero above. */
                int b = r[q.b];
                if (!b)
                    r[q.d] = 0;
                else if (r[q.a] == INT32_MIN && b == -1)
                    r[q.d] = INT32_MIN;
                else
                    r[q.d] = r[q.a] / b;
                break;
            }
            case R_MOD: {
                int b = r[q.b];
                if (!b || (r[q.a] == INT32_MIN && b == -1))
                    r[q.d] = 0;
                else
                    r[q.d] = r[q.a] % b;
                break;
            }
            case R_LOADB: {
                int ix = r[q.b];
                if (q.a < 0 || q.a >= arena_size || ix < 0 ||
                    q.a + ix >= arena_size) {
                    puts("arena bounds\n");
                    return 1;
                }
                r[q.d] = (unsigned char)arena[q.a + ix];
                break;
            }
            case R_STOREB: {
                int ix = r[q.b];
                if (q.a < 0 || q.a >= arena_size || ix < 0 ||
                    q.a + ix >= arena_size) {
                    puts("arena bounds\n");
                    return 1;
                }
                arena[q.a + ix] = (unsigned char)r[q.c];
                break;
            }
            case R_STRCPY: r[q.d] = arena_copy(r[q.a], r[q.b], r[q.c]); break;
            case R_STRCAT: r[q.d] = arena_cat(r[q.a], r[q.b], r[q.c]); break;
            case R_STRLEN: r[q.d] = arena_len(r[q.a]); break;
            case R_STRCMP: r[q.d] = arena_cmp(r[q.a], r[q.b]); break;
            case R_ATOI: r[q.d] = arena_atoi(r[q.a]); break;
            case R_PRINTSTR: if (verbose) arena_print(r[q.a]); break;
            case R_LT: r[q.d] = r[q.a] < r[q.b]; break;
            case R_GT: r[q.d] = r[q.a] > r[q.b]; break;
            case R_EQ: r[q.d] = r[q.a] == r[q.b]; break;
            case R_NE: r[q.d] = r[q.a] != r[q.b]; break;
            case R_LE: r[q.d] = r[q.a] <= r[q.b]; break;
            case R_GE: r[q.d] = r[q.a] >= r[q.b]; break;
            /* RIR8+ ALU completion.  Same operand shape as the row above, so
             * the dispatch loads nothing new; the unsigned variants reinterpret
             * the same bits and the shift counts are masked so that a negative
             * or oversized register count cannot become UB. */
            case R_AND: r[q.d] = r[q.a] & r[q.b]; break;
            case R_OR: r[q.d] = r[q.a] | r[q.b]; break;
            case R_XOR: r[q.d] = r[q.a] ^ r[q.b]; break;
            case R_NOT: r[q.d] = ~r[q.a]; break;
            case R_SHL:
                r[q.d] = (int)((uint32_t)r[q.a] << (r[q.b] & 31));
                break;
            case R_SHRU:
                r[q.d] = (int)((uint32_t)r[q.a] >> (r[q.b] & 31));
                break;
            case R_SHR: r[q.d] = r[q.a] >> (r[q.b] & 31); break;
            case R_LSRI: r[q.d] = (int)((uint32_t)r[q.a] >> q.b); break;
            case R_LTU: r[q.d] = (uint32_t)r[q.a] < (uint32_t)r[q.b]; break;
            case R_LEU: r[q.d] = (uint32_t)r[q.a] <= (uint32_t)r[q.b]; break;
            case R_GTU: r[q.d] = (uint32_t)r[q.a] > (uint32_t)r[q.b]; break;
            case R_GEU: r[q.d] = (uint32_t)r[q.a] >= (uint32_t)r[q.b]; break;
            case R_DIVU: {
                uint32_t b = (uint32_t)r[q.b];
                r[q.d] = b ? (int)((uint32_t)r[q.a] / b) : 0;
                break;
            }
            case R_MODU: {
                uint32_t b = (uint32_t)r[q.b];
                r[q.d] = b ? (int)((uint32_t)r[q.a] % b) : 0;
                break;
            }
            case R_PUTC: if (verbose) putchar(r[q.a] & 0xff); break;
            /* RIR8 v2 typed byte-memory operations (little-endian, unaligned
             * safe).  Addresses are offsets into the same byte arena that
             * carries v1 strings/data; stack frames grow after the static
             * image and are bounds-checked against AMAX. */
            case R_LD8: case R_LD8U: case R_LD16: case R_LD16U: case R_LD32: {
                int width = (q.op == R_LD8 || q.op == R_LD8U) ? 1 :
                            (q.op == R_LD16 || q.op == R_LD16U) ? 2 : 4;
                int addr = mem_addr(r[q.a], q.b, width);
                unsigned v;
                if (addr < 0) { puts("memory bounds\n"); return 1; }
                v = arena[addr];
                if (width >= 2)
                    v |= (unsigned)arena[addr + 1] << 8;
                if (width == 4) {
                    v |= (unsigned)arena[addr + 2] << 16;
                    v |= (unsigned)arena[addr + 3] << 24;
                }
                if (q.op == R_LD8)
                    r[q.d] = (int)(int8_t)v;
                else if (q.op == R_LD16)
                    r[q.d] = (int)(int16_t)v;
                else
                    r[q.d] = (int)(int32_t)v;
                break;
            }
            case R_ST8: case R_ST16: case R_ST32: {
                int width = q.op == R_ST8 ? 1 : q.op == R_ST16 ? 2 : 4;
                int addr = mem_addr(r[q.a], q.b, width);
                unsigned v;
                if (addr < 0) { puts("memory bounds\n"); return 1; }
                v = (unsigned)r[q.c];
                arena[addr] = (uint8_t)v;
                if (width >= 2)
                    arena[addr + 1] = (uint8_t)(v >> 8);
                if (width == 4) {
                    arena[addr + 2] = (uint8_t)(v >> 16);
                    arena[addr + 3] = (uint8_t)(v >> 24);
                }
                break;
            }
            case R_ENTER: {
                if (q.a < 0 || stack_sp < 0 || q.a > AMAX - stack_sp) {
                    puts("stack overflow\n");
                    return 1;
                }
                frame_base[nframe] = stack_sp;
                stack_sp += q.a;
                break;
            }
            case R_LOCAL:
                r[q.d] = frame_base[nframe] + q.a;
                break;
            case R_CALLR: {
                /* Function pointer values are one-based function ids so
                 * zero remains the null pointer. */
                int fid = r[q.a] - 1;
                int nargs = q.c;
                if (fid < 0 || fid >= nfunc) { puts("rvm: bad call\n"); return 1; }
                if (nframe + 1 >= NFRAME) { puts("rvm: call depth; use rcc\n"); return 1; }
                nframe++;
                r = frames.r[nframe];
                frame_sp[nframe] = stack_sp;
                frame_base[nframe] = stack_sp;
                frame_ret[nframe] = (uint32_t)(((unsigned)chunk_lo << 12) |
                    (unsigned)((uintptr_t)ip - (uintptr_t)chunk) |
                    (((unsigned)q.b & 0xf) << 28));
                if (nargs == 1) {
                    frames.r[nframe][0] = argbuf[0];
                } else {
                    for (int k = 0; k < nargs && k < 16; k++)
                        frames.r[nframe][k] = argbuf[k];
                }
                pc = func_pc[fid];
                goto retarget;
            }
            case R_MEMCPY: {
                int dst = r[q.a], src = r[q.b], n = q.c;
                if (!mem_span(dst, n) || !mem_span(src, n)) {
                    puts("memory bounds\n");
                    return 1;
                }
                for (int k = 0; k < n; k++)
                    arena[dst + k] = arena[src + k];
                break;
            }
            case R_MEMSET0: {
                int dst = r[q.a], n = q.b;
                if (!mem_span(dst, n)) { puts("memory bounds\n"); return 1; }
                for (int k = 0; k < n; k++)
                    arena[dst + k] = 0;
                break;
            }
            case R_MEMSET: {
                int dst = r[q.a], n = q.c;
                if (!mem_span(dst, n)) { puts("memory bounds\n"); return 1; }
                for (int k = 0; k < n; k++)
                    arena[dst + k] = (uint8_t)r[q.b];
                break;
            }
            case R_JZ: if (r[q.a] == 0) JUMP_DECODED(q.d, q.b); break;
            case R_JMP: JUMP_DECODED(q.d, q.a);
            case R_RET:
                if (q.d == -2) {
                    r[q.c] = r[q.a] + r[q.b];
                    ret = r[q.c];
                } else {
                    ret = r[q.a];
                }
            do_ret:
                if (nframe == 0) goto done;
                {
                    unsigned code = frame_ret[nframe];
                    int cbase = (int)((code >> 12) & 0xffffu);
                    unsigned off = code & 0xfffu;
                    int dst = (int)(code >> 28);
                    int restore_sp = frame_sp[nframe];
                    nframe--;
                    stack_sp = restore_sp;
                    r = frames.r[nframe];
                    frames.r[nframe][dst] = ret;
                    /* Same-chunk returns resume directly from the packed
                     * chunk-offset address; cross-chunk returns reconstruct
                     * pc and go through retarget. */
                    if (cbase == chunk_lo) {
                        ip = (RIR *)((char *)chunk + off);
                        continue;
                    }
                    pc = cbase + (int)(off / sizeof(RIR));
                }
                goto retarget;
            case R_HALT: goto done;
            case R_LOADG: r[q.d] = g[q.a]; break;
            case R_STOREG: g[q.a] = r[q.b]; break;
            case R_LOADA: {
                int ix = r[q.b];
                if (ix < 0 || ix >= (int)(uint16_t)q.c) { puts("bounds\n"); return 1; }
                r[q.d] = g[q.a + ix];
                break;
            }
            case R_STOREA: {
                int ix = r[q.b];
                if (ix < 0 || ix >= (int)(uint16_t)q.d) { puts("bounds\n"); return 1; }
                g[q.a + ix] = r[q.c];
                break;
            }
            case R_PRINT: if (verbose) { putint(r[q.a]); putchar('\n'); } break;
            case R_PRINTS: if (verbose) { char *s = strpool + q.a; while (*s) putchar(*s++); } break;
            case R_PRINTN: if (verbose) { int k; for (k = 0; k < q.b; k++) putchar(strpool[q.a + k]); } break;
            case R_PRINTV: if (verbose) putint(r[q.a]); break;
            case R_ARG: argbuf[q.a] = r[q.b]; break;
            case R_CALL: {
                int nargs = q.c;
                if (q.d >= 0) {
                    unsigned ud = (unsigned)q.d;
                    if (ud & 0x40000000u) {
                        r[(ud >> 12) & 0xf] = r[(ud >> 16) & 0xf] - 1;
                        ip += 2;
                    } else if (ud & 0x20000000u) {
                        unsigned uc = (unsigned)q.c;
                        nargs = (int)(uc & 0xffu);
                        r[(uc >> 28) & 0xf] =
                            r[(uc >> 24) & 0xf] - (int)(int16_t)(uc >> 8);
                        ip += 2;
                    } else {
                        ip++;
                    }
                    argbuf[(ud >> 8) & 0xf] = r[ud & 0xf];
                }
                if (q.a < 0 || q.a >= nfunc) { puts("rvm: bad call\n"); return 1; }
                if (nframe + 1 >= NFRAME) { puts("rvm: call depth; use rcc\n"); return 1; }
                nframe++;
                r = frames.r[nframe];
                frame_sp[nframe] = stack_sp;
                frame_base[nframe] = stack_sp;
                frame_ret[nframe] = (uint32_t)(((unsigned)chunk_lo << 12) |
                    (unsigned)((uintptr_t)ip - (uintptr_t)chunk) |
                    (((unsigned)q.b & 0xf) << 28));
                if (nargs == 1) {
                    frames.r[nframe][0] = argbuf[0];
                } else {
                    for (int k = 0; k < nargs && k < 16; k++)
                        frames.r[nframe][k] = argbuf[k];
                }
                pc = func_pc[q.a];
                goto retarget;
            }
            case R_LOADL:
                if ((unsigned)q.a >= NSPILL) { puts("spill load out of range\n"); return 1; }
                r[q.d] = frames.spill[nframe][q.a];
                break;
            case R_STOREL:
                if ((unsigned)q.b >= NSPILL) { puts("spill store out of range\n"); return 1; }
                frames.spill[nframe][q.b] = r[q.a];
                break;
            case R_LOADD: r[q.d] = g[r[q.a] + q.b]; break;
            case R_STORED: g[r[q.a] + q.b] = r[q.c]; break;
            case R_SHLI: r[q.d] = r[q.a] << q.b; break;
            case R_SHRI: r[q.d] = r[q.a] >> q.b; break;
            case R_FMUL: r[q.d] = fmul16(r[q.a], r[q.b]); break;
            case R_FDIV: r[q.d] = fdiv16(r[q.a], r[q.b]); break;
            case R_PRINTFIX: if (verbose) print_fix(r[q.a], 1); break;
            case R_PRINTFIXV: if (verbose) print_fix(r[q.a], 0); break;
            case R_PRINTFIXN: if (verbose) print_fix_n(r[q.a], q.b); break;
            case R_BOUNDS:
                if (r[q.a] < 0 || r[q.a] >= q.b) { puts("bounds\n"); return 1; }
                break;
            case R_INC: r[q.d] = r[q.a] + 1; break;
            case R_INC_JMP:
                r[q.d] = r[q.a] + 1;
                if (q.c >= 0) {
                    ip = (RIR *)((char *)chunk + q.c);
                    continue;
                }
                pc = chunk_lo + ip->a + 1 +
                     (int)(((uintptr_t)ip - (uintptr_t)chunk) / sizeof(RIR));
                goto retarget;
            case R_ADD_INC_JMP: {
                unsigned packed = (unsigned)q.c;
                r[q.d] = r[q.a] + r[q.b];
                r[(packed >> 16) & 0xffu] =
                    r[(packed >> 24) & 0xffu] + 1;
                if ((packed & 0xffffu) != 0xffffu) {
                    ip = (RIR *)((char *)chunk + (packed & 0xffffu));
                    continue;
                }
                pc = chunk_lo + ip[1].a + 2 +
                     (int)(((uintptr_t)ip - (uintptr_t)chunk) / sizeof(RIR));
                goto retarget;
            }
            case R_DEC: r[q.d] = r[q.a] - 1; break;
            case R_ADDI: r[q.d] = r[q.a] + q.b; break;
            case R_SUBI: r[q.d] = r[q.a] - q.b; break;
            case R_MULI: r[q.d] = r[q.a] * q.b; break;
            case R_JLT: if (r[q.a] < r[q.b]) JUMP_DECODED(q.d, q.c); break;
            case R_JGE: if (r[q.a] >= r[q.b]) JUMP_DECODED(q.d, q.c); break;
            case R_JGT: if (r[q.a] > r[q.b]) JUMP_DECODED(q.d, q.c); break;
            case R_JLE: if (r[q.a] <= r[q.b]) JUMP_DECODED(q.d, q.c); break;
            case R_JEQ: if (r[q.a] == r[q.b]) JUMP_DECODED(q.d, q.c); break;
            case R_JNE: if (r[q.a] != r[q.b]) JUMP_DECODED(q.d, q.c); break;
            case R_JLT_I: if (r[q.a] < q.b) JUMP_DECODED(q.d, q.c); break;
            case R_JGE_I: if (r[q.a] >= q.b) JUMP_DECODED(q.d, q.c); break;
            case R_JGT_I: if (r[q.a] > q.b) JUMP_DECODED(q.d, q.c); break;
            case R_JLE_I: if (r[q.a] <= q.b) JUMP_DECODED(q.d, q.c); break;
            case R_JEQ_I: if (r[q.a] == q.b) JUMP_DECODED(q.d, q.c); break;
            case R_JNE_I: if (r[q.a] != q.b) JUMP_DECODED(q.d, q.c); break;
            case R_STOREA_I: {
                int ix = r[q.b];
                if (ix < 0 || ix >= (int)(uint16_t)q.d) { puts("bounds\n"); return 1; }
                g[q.a + ix] = q.c;
                break;
            }
            case R_NOP: break;
            case R_NATIVE: {
                int a0 = q.b >= 0 ? r[q.b] : 0;
                int a1 = q.c >= 0 ? r[q.c] : 0;
                int a2 = q.d >= 0 ? r[q.d] : 0;
                switch (q.a) {
                case NAT_GPIO_MODE: gpio_mode(a0, a1); break;
                case NAT_GPIO_WRITE: gpio_write(a0, a1); break;
                case NAT_PWM_SET: pwm_set(a0, a1, a2); break;
                case NAT_PWM_OFF: pwm_off(a0); break;
                case NAT_SLEEP: sleep(a0); break;
                }
                break;
            }
            case R_NATIVER: {
                int a0 = q.b >= 0 ? r[q.b] : 0;
                int a1 = q.c >= 0 ? r[q.c] : 0;
                int res = 0;
                switch (q.a) {
                case NAT_GPIO_COUNT: res = gpio_count(); break;
                case NAT_GPIO_READ: res = gpio_read(a0); break;
                case NAT_ADC_COUNT: res = adc_count(); break;
                case NAT_ADC_READ: res = adc_read(a0); break;
                case NAT_PWM_COUNT: res = pwm_count(); break;
                case NAT_UPTIME: res = uptime(); break;
                case NAT_RUN: {
#if defined(__riscv) || defined(__arm__)
                    int pid;
                    if (a0 < 0 || a0 >= arena_size) {
                        res = -1;
                        break;
                    }
                    pid = exec((const char *)(arena + a0), 0, 0);
                    res = pid < 0 ? pid : wait(pid);
#else
                    res = -1;      /* host build has no child processes */
#endif
                    break;
                }
                }
                r[q.d] = res;
                (void)a1;
                break;
            }
            case R_NATIVEC: {
                int res = -1;
                int a0 = argbuf[0], a1 = argbuf[1], a2 = argbuf[2];
                (void)a1;
                (void)a2;
                if (q.a == NAT_ARGC) {
                    res = prog_argc;
                } else if (q.a == NAT_ARGV) {
                    res = arg_offset(a0);
                } else {
#if defined(__riscv) || defined(__arm__)
                switch (q.a) {
                case NAT_OPEN:
                    if (a0 >= 0 && a0 < arena_size)
                        res = open((const char *)(arena + a0));
                    break;
                case NAT_CREATE:
                    if (a0 >= 0 && a0 < arena_size)
                        res = create((const char *)(arena + a0));
                    break;
                case NAT_READ:
                    if (a0 >= 0 && a1 >= 0 && a2 >= 0 && a1 + a2 <= arena_size)
                        res = read(a0, arena + a1, a2);
                    break;
                case NAT_WRITE:
                    if (a0 >= 0 && a1 >= 0 && a2 >= 0 && a1 + a2 <= arena_size)
                        res = write(a0, arena + a1, a2);
                    break;
                case NAT_CLOSE: res = close(a0); break;
                case NAT_UNLINK:
                    if (a0 >= 0 && a0 < arena_size)
                        res = unlink((const char *)(arena + a0));
                    break;
                case NAT_READDIR:
                    if (a0 >= 0 && a1 >= 0 && a2 > 0 && a1 + a2 <= arena_size)
                        res = readdir_index(a0, (char *)(arena + a1), a2);
                    break;
                case NAT_ISDIR: {
                    tos_stat_t st;
                    if (a0 >= 0 && a0 < arena_size &&
                        stat((const char *)(arena + a0), &st) == 0)
                        res = st.type == 1;      /* TOS_FTYPE_DIR */
                    break;
                }
                case NAT_YIELD:
                    yield();
                    res = 0;
                    break;
                case NAT_READY: {
                    struct pollfd pf;
                    pf.fd = a0;
                    pf.events = POLLIN;
                    pf.revents = 0;
                    res = poll(&pf, 1, 0);   /* check now; no sleep */
                    break;
                }
                case NAT_CAPTURE: {
                    /* run(path) with its stdout wired into a pipe.  The child
                     * inherits fd 1 at exec time, so the parent points fd 1 at
                     * the pipe, spawns, then restores it. */
                    int fds[2];
                    int saved, pid, n = 0;
                    if (a0 < 0 || a0 >= arena_size || a1 < 0 ||
                        a2 < 0 || a1 + a2 > arena_size)
                        break;
                    if (pipe(fds) < 0)
                        break;
                    saved = dup(1);
                    if (saved < 0) {
                        close(fds[0]);
                        close(fds[1]);
                        break;
                    }
                    dup2(fds[1], 1);
                    close(fds[1]);
                    pid = exec((const char *)(arena + a0), 0, 0);
                    dup2(saved, 1);
                    close(saved);
                    if (pid < 0) {
                        close(fds[0]);
                        res = pid;
                        break;
                    }
                    while (n < a2) {
                        int r = read(fds[0], arena + a1 + n, a2 - n);
                        if (r <= 0)
                            break;
                        n += r;
                    }
                    close(fds[0]);
                    wait(pid);
                    res = n;
                    break;
                }
                }
#else
                /* Host build: target natives are stubs, but the two the script
                 * language exposes for cooperative scheduling should behave
                 * (yield succeeds, ready reports from the host poll stub). */
                if (q.a == NAT_YIELD) {
                    res = 0;
                } else if (q.a == NAT_READY) {
                    struct pollfd pf;
                    pf.fd = a0;
                    pf.events = POLLIN;
                    pf.revents = 0;
                    res = poll(&pf, 1, 0);
                }
#endif
                }
                if (q.b >= 0) r[q.b] = res;
                break;
            }
            case R_JGEI_RET:
                if (r[q.a] >= q.b) JUMP_DECODED(q.d, q.c);
                ret = r[q.a];
                goto do_ret;
            case R_JGE_TAIL: {
                if (r[q.a] >= r[q.b]) {
                    unsigned ex = (unsigned)q.d;
                    int exit_target = (int)(int16_t)(ex & 0xffffu);
                    int exit_rel = (int)(int16_t)(ex >> 16);
                    JUMP_DECODED(exit_target, exit_rel);
                }
                {
                    unsigned packed = (unsigned)q.c;
                    r[(packed >> 8) & 0xf] =
                        r[packed & 0xf] + r[(packed >> 4) & 0xf];
                    r[(packed >> 16) & 0xf] =
                        r[(packed >> 12) & 0xf] + 1;
                    {
                        unsigned tail = packed >> 20;
                        if (tail != 0xfffu) {
                            ip = (RIR *)((char *)chunk + tail);
                            continue;
                        }
                    }
                }
                pc = chunk_lo + ip[2].a + 3 +
                     (int)(((uintptr_t)ip - (uintptr_t)chunk) / sizeof(RIR));
                goto retarget;
            }
            case R_BAD:
                puts("rvm: bad op\n"); return 1;
            case R_REFILL:
                pc = chunk_lo + (int)(((uintptr_t)ip - (uintptr_t)chunk) / sizeof(RIR)) - 1;
                if ((unsigned)pc >= (unsigned)nir) {
                    puts("rvm: pc out of range\n");
                    return 1;
                }
                if (!map_chunk(pc)) {
                    puts("rvm: image read failed\n");
                    return 1;
                }
                chunk = cur_d;
                chunk_lo = dcur_lo;
                chunk_len = dcur_hi - dcur_lo;
                ip = chunk + (pc - chunk_lo);
                break;
            default:
                __builtin_unreachable();
            }
            continue;
        retarget:
            if ((unsigned)(pc - chunk_lo) >= (unsigned)chunk_len) {
                if ((unsigned)pc >= (unsigned)nir) {
                    puts("rvm: pc out of range\n");
                    return 1;
                }
                if (!map_chunk(pc)) {
                    puts("rvm: image read failed\n");
                    return 1;
                }
                chunk = cur_d;
                chunk_lo = dcur_lo;
                chunk_len = dcur_hi - dcur_lo;
            }
            ip = chunk + (pc - chunk_lo);
        }
done:
        ;
    }
    t1 = uptime();
    if (summary) {
        puts("result=");
        putint(ret);
        puts(" ir=");
        putint(m);
        puts(" reps=");
        putint(reps);
        puts(" exec_ms=");
        putint(t1 - t0);
        puts(" page_miss=");
        putint((int)page_misses);
        puts(" chunk_miss=");
        putint((int)chunk_misses);
        puts("\n");
    }
    return 0;
}
