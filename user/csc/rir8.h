/* RIR8: 8-byte instruction records for rvm.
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
 */
#ifndef TINYOS_SCRIPT_RIR8_H
#define TINYOS_SCRIPT_RIR8_H

#include <stdint.h>

#define RIR8_MAGIC 0x38524952u   /* "RIR8" little-endian */
#define RIR8_HDR   32
#define RIR8_FUNC_PC_BYTES 2

static inline uint32_t rir8_mask(int w)
{
    return (w >= 32) ? 0xffffffffu : ((w <= 0) ? 0u : ((1u << w) - 1u));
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

#endif /* TINYOS_SCRIPT_RIR8_H */
