/* RIR8: the on-disk instruction format shared by csc, rvm and rcc.
 *
 * This header is the single source of truth for the format.  Everything that
 * three programs have to agree on lives here:
 *
 *   - the opcode numbers                         (enum below)
 *   - the native call ids                        (enum below)
 *   - the 32-byte container header               (rir8_make_hdr/parse_hdr)
 *   - the 8-byte record layout and its packers   (rir8_pack/unpack/...)
 *   - the fast decoder rvm runs on the hot path  (rir8_decode_fast)
 *
 * Container: 32-byte header (8-byte aligned records), then nir * 8-byte
 * records, then nfuncs * 2-byte (u16) entry PCs, string pool and arena.
 *
 * Record layout: 64 bits = opcode byte + 56 payload bits.  Bit 7 of the
 * opcode byte is the wide-escape flag.
 *   normal (bit7 = 0): four signed 12-bit fields packed as
 *     w0 = op(8) | a<<8 | b<<20,  w1 = c | d<<12
 *   wide (bit7 = 1): only for the few opcodes whose operands do not fit a
 *     signed 12-bit field; the specific bit widths are below.
 *
 * Branch targets are PC-relative to the next instruction in
 * [-2048, 2047] (one function is <= IR_MAX instructions), so branches use
 * the normal fast layout too.
 *
 * The record layout is implemented twice on purpose: rir8_unpack() is the
 * readable table-driven form rcc uses once per instruction during codegen,
 * and rir8_decode_fast() is the unrolled form rvm runs for every executed
 * instruction.  They are kept adjacent in this file so a layout change is
 * visible in one screen, and tools/rir8_selftest.c cross-checks them
 * exhaustively over the wide escapes.
 */
#ifndef TINYOS_SCRIPT_RIR8_H
#define TINYOS_SCRIPT_RIR8_H

#include <stdint.h>

/* ---- opcodes ----------------------------------------------------------
 *
 * Values are written out instead of implied by position: this enum is the
 * wire format, and an accidental reorder would silently miscompile every
 * image.  The 7-bit field caps the range at 0x7f (bit 7 is the wide flag).
 */
enum {
    R_CONST = 0,
    R_MOV = 1,
    R_ADD = 2,
    R_SUB = 3,
    R_MUL = 4,
    R_DIV = 5,
    R_LT = 6,
    R_GT = 7,
    R_EQ = 8,
    R_JZ = 9,
    R_JMP = 10,
    R_RET = 11,
    R_HALT = 12,
    R_LOADG = 13,
    R_STOREG = 14,
    R_LOADA = 15,
    R_STOREA = 16,
    R_PRINT = 17,
    R_ARG = 18,
    R_CALL = 19,
    R_LOADL = 20,
    R_STOREL = 21,
    R_INC = 22,
    R_DEC = 23,
    R_ADDI = 24,
    R_SUBI = 25,
    R_MULI = 26,
    R_JLT = 27,
    R_JGE = 28,
    R_JGT = 29,
    R_JLE = 30,
    R_JEQ = 31,
    R_JNE = 32,
    R_JLT_I = 33,
    R_JGE_I = 34,
    R_JGT_I = 35,
    R_JLE_I = 36,
    R_JEQ_I = 37,
    R_JNE_I = 38,
    R_STOREA_I = 39,
    R_NOP = 40,
    R_PRINTS = 41,
    R_PRINTN = 42,
    R_PRINTV = 43,
    R_NATIVE = 44,
    R_NATIVER = 45,
    R_LOADD = 46,
    R_STORED = 47,
    R_SHLI = 48,
    R_SHRI = 49,
    R_FMUL = 50,
    R_FDIV = 51,
    R_PRINTFIX = 52,
    R_PRINTFIXV = 53,
    R_BOUNDS = 54,
    R_PRINTFIXN = 55,
    R_MOD = 56,
    R_LOADB = 57,
    R_STOREB = 58,
    R_STRCPY = 59,
    R_STRCAT = 60,
    R_STRLEN = 61,
    R_STRCMP = 62,
    R_ATOI = 63,
    R_PRINTSTR = 64,
    R_NE = 65,
    R_LE = 66,
    R_GE = 67,
    R_NATIVEC = 68,           /* native call whose arguments come from ARG */

    /* ---- RIR8+ ALU completion (appended, never inserted) ------------------
     *
     * The original ALU was additive and signed only: no logic ops, no shift by
     * a register, no logical (zero-filling) right shift, no unsigned compare or
     * divide, and no way to print a character that already sits in a register.
     * Everything here is the same shape as ADD (`r[d] = r[a] op r[b]`) or takes
     * its constant in b, so no record grows and no new field appears: the
     * interpreter's dispatch already loads a/b/c/d before the indirect jump.
     *
     * Appending instead of inserting keeps every opcode that is already in an
     * image on its old number.  R_LAST is the new wire bound and the internal
     * decode-cache opcodes move up with RIR8_OP_FIRST_INTERNAL. */
    R_AND = 69,               /* r[d] = r[a] & r[b] */
    R_OR = 70,                /* r[d] = r[a] | r[b] */
    R_XOR = 71,               /* r[d] = r[a] ^ r[b] */
    R_NOT = 72,               /* r[d] = ~r[a] */
    R_SHL = 73,               /* r[d] = r[a] << (r[b] & 31) */
    R_SHRU = 74,              /* r[d] = (unsigned)r[a] >> (r[b] & 31) */
    R_SHR = 75,               /* r[d] = r[a] >> (r[b] & 31), arithmetic */
    R_LSRI = 76,              /* r[d] = (unsigned)r[a] >> b, constant b */
    R_LTU = 77,               /* r[d] = (unsigned)r[a] <  (unsigned)r[b] */
    R_LEU = 78,
    R_GTU = 79,
    R_GEU = 80,
    R_DIVU = 81,              /* unsigned /, 0 on divide-by-zero */
    R_MODU = 82,              /* unsigned %, 0 on divide-by-zero */
    R_PUTC = 83,              /* print the low byte of r[a] */

    /* ---- RIR8 v2: byte-addressed C memory model --------------------------
     *
     * Appended after the RIR8+ ALU block; version-1 images never contain
     * these.  All typed loads/stores address the interpreter's byte memory
     * (the same arena that v1 uses for strings) with an explicit register
     * base plus signed immediate offset.  R_ENTER allocates the current
     * call's stack frame and R_LOCAL materializes an object address in it;
     * R_RET restores the caller's stack pointer. */
    R_LD8 = 84,               /* r[d] = sign_extend8(mem[r[a] + b]) */
    R_LD8U = 85,              /* r[d] = zero_extend8(mem[r[a] + b]) */
    R_LD16 = 86,              /* r[d] = sign_extend16(mem16[r[a] + b]) */
    R_LD16U = 87,             /* r[d] = zero_extend16(mem16[r[a] + b]) */
    R_LD32 = 88,              /* r[d] = mem32_le[r[a] + b] */
    R_ST8 = 89,               /* mem[r[a] + b] = low8(r[c]) */
    R_ST16 = 90,              /* mem16_le[r[a] + b] = low16(r[c]) */
    R_ST32 = 91,              /* mem32_le[r[a] + b] = r[c] */
    R_ENTER = 92,             /* allocate a stack frame of a bytes */
    R_LOCAL = 93,             /* r[d] = current_frame_base + a */
    R_CALLR = 94,             /* call function id (r[a]-1), ret dst r[b], nargs c */
    R_MEMCPY = 95,            /* memcpy(r[a], r[b], c) */
    R_MEMSET0 = 96,           /* memset(r[a], 0, b) */
    R_MEMSET = 97,            /* memset(r[a], low8(r[b]), c) */

    R_LAST = 97               /* last opcode that may appear in an image */
};

_Static_assert(R_LAST < 0x80, "opcode leaks into the wide-escape bit");
_Static_assert(R_NATIVEC == 68 && R_LAST >= R_NATIVEC,
               "RIR8+ opcodes are appended past the original wire range");

/* rvm's decoded-cache-only opcodes start past the wire range: the fused loop
 * forms, an invalid-opcode marker and the end-of-code sentinel are never
 * encoded, they only exist inside the interpreter's decode cache. */
#define RIR8_OP_FIRST_INTERNAL (R_LAST + 1)

/* ---- native call ids --------------------------------------------------
 *
 * R_NATIVE/R_NATIVER carry one of these ids in a field.  csc emits the id,
 * rvm switches on it, and the three rcc backends emit an ecall sequence per
 * id with the numbers spelled out as `case 0..24`.  Renumbering here without
 * touching a backend would silently call the wrong syscall, so the values
 * are explicit and pinned to what the backends dispatch on.
 */
enum {
    NAT_GPIO_COUNT = 0,
    NAT_GPIO_MODE = 1,
    NAT_GPIO_WRITE = 2,
    NAT_GPIO_READ = 3,
    NAT_ADC_COUNT = 4,
    NAT_ADC_READ = 5,
    NAT_PWM_COUNT = 6,
    NAT_PWM_SET = 7,
    NAT_PWM_OFF = 8,
    NAT_SLEEP = 9,
    NAT_UPTIME = 10,
    NAT_RUN = 11,
    NAT_OPEN = 12,
    NAT_CREATE = 13,
    NAT_READ = 14,
    NAT_WRITE = 15,
    NAT_CLOSE = 16,
    NAT_UNLINK = 17,
    NAT_CAPTURE = 18,
    NAT_READDIR = 19,
    NAT_ISDIR = 20,
    NAT_YIELD = 21,
    NAT_READY = 22,
    NAT_ARGC = 23,
    NAT_ARGV = 24
};

_Static_assert(NAT_GPIO_COUNT == 0 && NAT_GPIO_MODE == 1 && NAT_GPIO_WRITE == 2 &&
               NAT_GPIO_READ == 3 && NAT_ADC_COUNT == 4 && NAT_ADC_READ == 5 &&
               NAT_PWM_COUNT == 6 && NAT_PWM_SET == 7 && NAT_PWM_OFF == 8 &&
               NAT_SLEEP == 9 && NAT_UPTIME == 10 && NAT_RUN == 11 &&
               NAT_OPEN == 12 && NAT_CREATE == 13 && NAT_READ == 14 &&
               NAT_WRITE == 15 && NAT_CLOSE == 16 && NAT_UNLINK == 17 &&
               NAT_CAPTURE == 18 && NAT_READDIR == 19 && NAT_ISDIR == 20 &&
               NAT_YIELD == 21 && NAT_READY == 22 && NAT_ARGC == 23 &&
               NAT_ARGV == 24,
               "rcc backends dispatch natives by these numbers");

/* ---- container header -------------------------------------------------
 *
 * Field offsets, little-endian:
 *   0  'R' 'I' 'R' '8'
 *   4  nir       instruction records
 *   8  gsize     global words
 *  12  entry     main entry PC
 *  16  nfunc     function entries
 *  20  strsize   string pool bytes
 *  24  dsize     arena bytes
 *  28  version   0 = pre-versioning, 1 = legacy/RIR8+ ALU,
 *                2 = byte-addressed C memory model (RIR8 v2)
 */
#define RIR8_MAGIC   0x38524952u   /* "RIR8" little-endian */
#define RIR8_HDR     32
#define RIR8_VERSION 1             /* version written by csc/legacy tools */
#define RIR8_VERSION_MAX 2         /* newest version the parser accepts */
#define RIR8_VER_OFF 28
#define RIR8_FUNC_PC_BYTES 2

typedef struct {
    int nir;
    int gsize;
    int entry;
    int nfunc;
    int strsize;
    int dsize;
    int version;
} rir8_hdr_t;

static inline void rir8_put32(uint8_t *p, uint32_t v)
{
    p[0] = (uint8_t)v;
    p[1] = (uint8_t)(v >> 8);
    p[2] = (uint8_t)(v >> 16);
    p[3] = (uint8_t)(v >> 24);
}

static inline uint32_t rir8_get32(const uint8_t *p)
{
    return (uint32_t)p[0] | ((uint32_t)p[1] << 8) |
           ((uint32_t)p[2] << 16) | ((uint32_t)p[3] << 24);
}

static inline void rir8_make_hdr(uint8_t *h, const rir8_hdr_t *x)
{
    int i;
    for (i = 0; i < RIR8_HDR; i++)
        h[i] = 0;
    rir8_put32(h, RIR8_MAGIC);
    rir8_put32(h + 4, (uint32_t)x->nir);
    rir8_put32(h + 8, (uint32_t)x->gsize);
    rir8_put32(h + 12, (uint32_t)x->entry);
    rir8_put32(h + 16, (uint32_t)x->nfunc);
    rir8_put32(h + 20, (uint32_t)x->strsize);
    rir8_put32(h + 24, (uint32_t)x->dsize);
    h[RIR8_VER_OFF] = RIR8_VERSION;
}

/* Returns 0 when the image header is structurally usable, -1 otherwise.
 * Capacity limits are per program (rvm, rcc and csc each size their own
 * tables), so they stay with the caller. */
static inline int rir8_parse_hdr(const uint8_t *h, rir8_hdr_t *x)
{
    if (rir8_get32(h) != RIR8_MAGIC)
        return -1;
    if (h[RIR8_VER_OFF] > RIR8_VERSION_MAX)
        return -1;
    x->nir = (int)rir8_get32(h + 4);
    x->gsize = (int)rir8_get32(h + 8);
    x->entry = (int)rir8_get32(h + 12);
    x->nfunc = (int)rir8_get32(h + 16);
    x->strsize = (int)rir8_get32(h + 20);
    x->dsize = (int)rir8_get32(h + 24);
    x->version = (int)h[RIR8_VER_OFF];
    if (x->nir <= 0 || x->gsize < 0 || x->nfunc <= 0 ||
        x->strsize < 0 || x->dsize < 0)
        return -1;
    return 0;
}

/* ---- record layout ---------------------------------------------------- */

static inline uint32_t rir8_mask(int w)
{
    return (w >= 32) ? 0xffffffffu : ((w <= 0) ? 0u : ((1u << w) - 1u));
}

static inline int rir8_sx(uint32_t v, int w)
{
    if (w < 32 && (v & (1u << (w - 1))))
        v |= ~rir8_mask(w);
    return (int)v;
}

static inline int rir8_has_wide(int op)
{
    switch (op) {
    case R_CONST:
    case R_ADDI: case R_SUBI: case R_MULI:
    case R_JLT_I: case R_JGE_I: case R_JGT_I:
    case R_JLE_I: case R_JEQ_I: case R_JNE_I:
    case R_LOADA: case R_STOREA: case R_STOREA_I:
    case R_BOUNDS:
    case R_LD8: case R_LD8U: case R_LD16: case R_LD16U: case R_LD32:
    case R_ST8: case R_ST16: case R_ST32:
    case R_ENTER: case R_LOCAL:
    case R_MEMCPY: case R_MEMSET0: case R_MEMSET:
        return 1;
    default:
        return 0;
    }
}

/* Wide escape field widths (only used when normal 12-bit packing overflows). */
static inline void rir8_wide_layout(int op, int *wa, int *wb, int *wc, int *wd,
                                    unsigned *signmask)
{
    *wa = *wb = *wc = *wd = 0;
    *signmask = 0;
    switch (op) {
    case R_CONST:
        *wa = 32; *wd = 5; *signmask = 1;
        break;
    case R_ADDI: case R_SUBI: case R_MULI:
        *wa = 5; *wb = 32; *wd = 5; *signmask = 2;
        break;
    case R_JLT_I: case R_JGE_I: case R_JGT_I:
    case R_JLE_I: case R_JEQ_I: case R_JNE_I:
        *wa = 5; *wb = 32; *wc = 12; *signmask = 2 | 4;
        break;
    case R_LOADA:
        *wa = 12; *wb = 5; *wc = 16; *wd = 5;
        break;
    case R_STOREA:
        *wa = 12; *wb = 5; *wc = 5; *wd = 16;
        break;
    case R_STOREA_I:
        *wa = 12; *wb = 5; *wc = 16; *wd = 16; *signmask = 4;
        break;
    case R_BOUNDS:
        *wa = 5; *wb = 16;
        break;
    case R_LD8: case R_LD8U: case R_LD16: case R_LD16U: case R_LD32:
        *wa = 5; *wb = 32; *wd = 5; *signmask = 2;
        break;
    case R_ST8: case R_ST16: case R_ST32:
        *wa = 5; *wb = 32; *wc = 5; *signmask = 2;
        break;
    case R_ENTER:
        *wa = 32; *signmask = 1;
        break;
    case R_LOCAL:
        *wa = 32; *wd = 5; *signmask = 1;
        break;
    case R_MEMCPY:
    case R_MEMSET:
        *wa = 5; *wb = 5; *wc = 32; *signmask = 4;
        break;
    case R_MEMSET0:
        *wa = 5; *wb = 32; *signmask = 2;
        break;
    default:
        break;
    }
}

static inline int rir8_fits(int v, int w, int sign)
{
    if (sign) {
        int lim;
        if (w >= 32)
            return 1;
        if (w <= 0)
            return v == 0;
        lim = (int)(1u << (w - 1));
        return v >= -lim && v <= lim - 1;
    }
    if (v < 0)
        return 0;
    if (w >= 32)
        return 1;
    if (w <= 0)
        return v == 0;
    return (uint32_t)v <= (1u << w) - 1u;
}

static inline void rir8_put_bits(uint32_t *w0, uint32_t *w1, int pos, int width,
                                 uint32_t v)
{
    uint32_t m;
    if (width <= 0)
        return;
    m = rir8_mask(width);
    v &= m;
    if (pos >= 32) {
        *w1 |= v << (pos - 32);
    } else if (pos + width <= 32) {
        *w0 |= v << pos;
    } else {
        *w0 |= v << pos;
        *w1 |= v >> (32 - pos);
    }
}

static inline uint32_t rir8_get_bits(uint32_t w0, uint32_t w1, int pos, int width)
{
    uint32_t m;
    if (width <= 0)
        return 0;
    m = rir8_mask(width);
    if (pos >= 32)
        return (w1 >> (pos - 32)) & m;
    if (pos + width <= 32)
        return (w0 >> pos) & m;
    return ((w0 >> pos) | (w1 << (32 - pos))) & m;
}

/* Returns 0 on success, -1 when an operand fits neither normal nor wide. */
static inline int rir8_pack(int op, int a, int b, int c, int d,
                            uint32_t *w0, uint32_t *w1)
{
    int fa[4], widths[4], i;
    unsigned sm;
    int pos = 8;

    fa[0] = a; fa[1] = b; fa[2] = c; fa[3] = d;
    *w0 = *w1 = 0;
    /* Fast normal layout first: all four fields signed 12-bit. */
    for (i = 0; i < 4; i++)
        if (fa[i] < -2048 || fa[i] > 2047)
            break;
    if (i == 4) {
        *w0 = (uint32_t)(op & 0x7f);
        rir8_put_bits(w0, w1, 8, 12, (uint32_t)a);
        rir8_put_bits(w0, w1, 20, 12, (uint32_t)b);
        rir8_put_bits(w0, w1, 32, 12, (uint32_t)c);
        rir8_put_bits(w0, w1, 44, 12, (uint32_t)d);
        return 0;
    }
    if (!rir8_has_wide(op))
        return -1;
    *w0 = (uint32_t)((op & 0x7f) | 0x80);
    rir8_wide_layout(op, &widths[0], &widths[1], &widths[2], &widths[3], &sm);
    for (i = 0; i < 4; i++) {
        int w = widths[i];
        int sign = (int)((sm >> i) & 1u);
        if (!rir8_fits(fa[i], w, sign))
            return -1;
        if (w > 0) {
            rir8_put_bits(w0, w1, pos, w, (uint32_t)fa[i]);
            pos += w;
        }
    }
    if (pos > 64)
        return -1;
    return 0;
}

/* Table-driven decode: walks the same widths rir8_pack() used. */
static inline void rir8_unpack(uint32_t w0, uint32_t w1,
                               int *op, int *a, int *b, int *c, int *d)
{
    int raw = (int)(w0 & 0xffu);
    int o = raw & 0x7f;
    int out[4], widths[4], i;
    unsigned sm;
    int pos = 8;

    *op = o;
    if (!(raw & 0x80)) {
        out[0] = (int)((w0 >> 8) & 0xfffu);
        if (out[0] & 0x800) out[0] |= ~0xfff;
        out[1] = (int)((w0 >> 20) & 0xfffu);
        if (out[1] & 0x800) out[1] |= ~0xfff;
        out[2] = (int)(w1 & 0xfffu);
        if (out[2] & 0x800) out[2] |= ~0xfff;
        out[3] = (int)((w1 >> 12) & 0xfffu);
        if (out[3] & 0x800) out[3] |= ~0xfff;
    } else {
        rir8_wide_layout(o, &widths[0], &widths[1], &widths[2], &widths[3], &sm);
        for (i = 0; i < 4; i++) {
            int w = widths[i];
            uint32_t v = rir8_get_bits(w0, w1, pos, w);
            if (w > 0) {
                pos += w;
                if (((sm >> i) & 1u) && w < 32 && (v & (1u << (w - 1))))
                    v |= ~rir8_mask(w);
            }
            out[i] = (int)v;
        }
    }
    *a = out[0];
    *b = out[1];
    *c = out[2];
    *d = out[3];
}

/* Unrolled decode for rvm's hot path: normal records take branch-free shifts,
 * wide records are a small switch over the escape forms (no 64-bit shifts on
 * RV32).  *op is -1 for an opcode outside the wire range, which rvm maps to
 * its R_BAD marker.
 *
 * Every `case` below restates a row of rir8_wide_layout(); the two must stay
 * in step.  tools/rir8_selftest.c proves they agree over all escape forms and
 * boundary operands, and runs as part of tools/test.py. */
static inline void rir8_decode_fast(uint32_t w0, uint32_t w1,
                                    int *op, int *a, int *b, int *c, int *d)
{
    int raw = (int)(w0 & 0xffu);

    if (!(raw & 0x80)) {
        *op = raw > R_LAST ? -1 : raw;
        *a = (int)((int32_t)(w0 << 12) >> 20);
        *b = (int)((int32_t)w0 >> 20);
        *c = (int)((int32_t)(w1 << 20) >> 20);
        *d = (int)((int32_t)(w1 << 8) >> 20);
        return;
    }
    {
        int o = raw & 0x7f;
        int va = 0, vb = 0, vc = 0, vd = 0;
        *op = o > R_LAST ? -1 : o;
        switch (o) {
        case R_CONST:
            va = (int)(int32_t)rir8_get_bits(w0, w1, 8, 32);
            vd = (int)rir8_get_bits(w0, w1, 40, 5);
            break;
        case R_ADDI: case R_SUBI: case R_MULI:
            va = (int)rir8_get_bits(w0, w1, 8, 5);
            vb = (int)(int32_t)rir8_get_bits(w0, w1, 13, 32);
            vd = (int)rir8_get_bits(w0, w1, 45, 5);
            break;
        case R_JLT_I: case R_JGE_I: case R_JGT_I:
        case R_JLE_I: case R_JEQ_I: case R_JNE_I:
            va = (int)rir8_get_bits(w0, w1, 8, 5);
            vb = (int)(int32_t)rir8_get_bits(w0, w1, 13, 32);
            vc = rir8_sx(rir8_get_bits(w0, w1, 45, 12), 12);
            break;
        case R_LOADA:
            va = (int)rir8_get_bits(w0, w1, 8, 12);
            vb = (int)rir8_get_bits(w0, w1, 20, 5);
            vc = (int)rir8_get_bits(w0, w1, 25, 16);
            vd = (int)rir8_get_bits(w0, w1, 41, 5);
            break;
        case R_STOREA:
            va = (int)rir8_get_bits(w0, w1, 8, 12);
            vb = (int)rir8_get_bits(w0, w1, 20, 5);
            vc = (int)rir8_get_bits(w0, w1, 25, 5);
            vd = (int)rir8_get_bits(w0, w1, 30, 16);
            break;
        case R_STOREA_I:
            va = (int)rir8_get_bits(w0, w1, 8, 12);
            vb = (int)rir8_get_bits(w0, w1, 20, 5);
            vc = rir8_sx(rir8_get_bits(w0, w1, 25, 16), 16);
            vd = (int)rir8_get_bits(w0, w1, 41, 16);
            break;
        case R_BOUNDS:
            va = (int)rir8_get_bits(w0, w1, 8, 5);
            vb = (int)rir8_get_bits(w0, w1, 13, 16);
            break;
        case R_LD8: case R_LD8U: case R_LD16: case R_LD16U: case R_LD32:
            va = (int)rir8_get_bits(w0, w1, 8, 5);
            vb = (int)(int32_t)rir8_get_bits(w0, w1, 13, 32);
            vd = (int)rir8_get_bits(w0, w1, 45, 5);
            break;
        case R_ST8: case R_ST16: case R_ST32:
            va = (int)rir8_get_bits(w0, w1, 8, 5);
            vb = (int)(int32_t)rir8_get_bits(w0, w1, 13, 32);
            vc = (int)rir8_get_bits(w0, w1, 45, 5);
            break;
        case R_ENTER:
            va = (int)(int32_t)rir8_get_bits(w0, w1, 8, 32);
            break;
        case R_LOCAL:
            va = (int)(int32_t)rir8_get_bits(w0, w1, 8, 32);
            vd = (int)rir8_get_bits(w0, w1, 40, 5);
            break;
        case R_MEMCPY:
        case R_MEMSET:
            va = (int)rir8_get_bits(w0, w1, 8, 5);
            vb = (int)rir8_get_bits(w0, w1, 13, 5);
            vc = (int)(int32_t)rir8_get_bits(w0, w1, 18, 32);
            break;
        case R_MEMSET0:
            va = (int)rir8_get_bits(w0, w1, 8, 5);
            vb = (int)(int32_t)rir8_get_bits(w0, w1, 13, 32);
            break;
        default:
            break;
        }
        *a = va; *b = vb; *c = vc; *d = vd;
    }
}

#endif /* TINYOS_SCRIPT_RIR8_H */