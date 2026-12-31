#include "types.h"

/* 64-bit shift helpers.  On 32-bit targets the compiler lowers a variable
 * 64-bit shift to these calls; they work directly on the two 32-bit halves so
 * compiling them does not itself depend on a 64-bit shift helper. */
typedef union {
    uint64_t u;
    uint32_t w[2];              /* w[0] = low half (little endian) */
    int32_t  i[2];
} tos_dword_t;

uint64_t __lshrdi3(uint64_t v, int n)
{
    tos_dword_t d;

    d.u = v;
    if (n <= 0)
        return v;
    if (n >= 64)
        return 0;
    if (n >= 32) {
        d.w[0] = d.w[1] >> (n - 32);
        d.w[1] = 0;
    } else {
        d.w[0] = (d.w[0] >> n) | (d.w[1] << (32 - n));
        d.w[1] >>= n;
    }
    return d.u;
}

uint64_t __ashldi3(uint64_t v, int n)
{
    tos_dword_t d;

    d.u = v;
    if (n <= 0)
        return v;
    if (n >= 64)
        return 0;
    if (n >= 32) {
        d.w[1] = d.w[0] << (n - 32);
        d.w[0] = 0;
    } else {
        d.w[1] = (d.w[1] << n) | (d.w[0] >> (32 - n));
        d.w[0] <<= n;
    }
    return d.u;
}

uint64_t __ashrdi3(uint64_t v, int n)
{
    tos_dword_t d;

    d.u = v;
    if (n <= 0)
        return v;
    if (n >= 64)
        return (uint64_t)(d.i[1] < 0 ? -1 : 0);
    if (n >= 32) {
        d.i[0] = d.i[1] >> (n - 32);
        d.i[1] = d.i[1] < 0 ? -1 : 0;
    } else {
        d.i[0] = (int32_t)((d.w[0] >> n) | (d.w[1] << (32 - n)));
        d.i[1] >>= n;
    }
    return d.u;
}

/* 64-bit division helpers used by toscc's native32 lowering. They are built
 * from 32-bit-friendly 64-bit add/sub/shift/compare only (no 64-bit division
 * or multiply), so compiling them does not reference itself. */
static uint64_t tos_udivmod64(uint64_t n, uint64_t d, uint64_t *rem)
{
    uint64_t q = 0, r = 0;
    int i;

    if (d == 0) {
        if (rem)
            *rem = 0;
        return 0;
    }
    for (i = 63; i >= 0; i--) {
        r = (r << 1) | ((n >> i) & 1ULL);
        if (r >= d) {
            r -= d;
            q |= 1ULL << i;
        }
    }
    if (rem)
        *rem = r;
    return q;
}

uint64_t __goc32_udiv64(uint64_t n, uint64_t d)
{
    return tos_udivmod64(n, d, 0);
}

uint64_t __goc32_urem64(uint64_t n, uint64_t d)
{
    uint64_t r = 0;
    (void)tos_udivmod64(n, d, &r);
    return r;
}

uint64_t __goc32_sdiv64(int64_t a, int64_t b)
{
    uint64_t ua = a < 0 ? (uint64_t)0 - (uint64_t)a : (uint64_t)a;
    uint64_t ub = b < 0 ? (uint64_t)0 - (uint64_t)b : (uint64_t)b;
    uint64_t q = tos_udivmod64(ua, ub, 0);
    if ((a < 0) != (b < 0))
        q = (uint64_t)0 - q;
    return q;
}

uint64_t __goc32_srem64(int64_t a, int64_t b)
{
    uint64_t ua = a < 0 ? (uint64_t)0 - (uint64_t)a : (uint64_t)a;
    uint64_t ub = b < 0 ? (uint64_t)0 - (uint64_t)b : (uint64_t)b;
    uint64_t r = 0;
    (void)tos_udivmod64(ua, ub, &r);
    if (a < 0)
        r = (uint64_t)0 - r;
    return r;
}

/* libgcc / compiler-rt names clang emits for 64-bit division on RV32 and
 * Cortex-M (signed and unsigned). */
uint64_t __udivdi3(uint64_t n, uint64_t d) { return tos_udivmod64(n, d, 0); }
uint64_t __umoddi3(uint64_t n, uint64_t d)
{
    uint64_t r = 0;
    (void)tos_udivmod64(n, d, &r);
    return r;
}
int64_t __divdi3(int64_t a, int64_t b) { return (int64_t)__goc32_sdiv64(a, b); }
int64_t __moddi3(int64_t a, int64_t b) { return (int64_t)__goc32_srem64(a, b); }

void tos_aeabi_udivmod64(uint32_t nlo, uint32_t nhi, uint32_t dlo,
                         uint32_t dhi, uint32_t *out)
{
    uint64_t n = ((uint64_t)nhi << 32) | nlo;
    uint64_t d = ((uint64_t)dhi << 32) | dlo;
    uint64_t r = 0;
    uint64_t q = tos_udivmod64(n, d, &r);
    out[0] = (uint32_t)q;
    out[1] = (uint32_t)(q >> 32);
    out[2] = (uint32_t)r;
    out[3] = (uint32_t)(r >> 32);
}

void tos_aeabi_sdivmod64(uint32_t nlo, uint32_t nhi, uint32_t dlo,
                         uint32_t dhi, uint32_t *out)
{
    uint64_t n = ((uint64_t)nhi << 32) | nlo;
    uint64_t d = ((uint64_t)dhi << 32) | dlo;
    int64_t sn = (int64_t)n, sd = (int64_t)d;
    int negq = (sn < 0) != (sd < 0);
    uint64_t un = sn < 0 ? (uint64_t)0 - n : n;
    uint64_t ud = sd < 0 ? (uint64_t)0 - d : d;
    uint64_t r = 0;
    uint64_t q = tos_udivmod64(un, ud, &r);
    if (negq)
        q = (uint64_t)0 - q;
    if (sn < 0)
        r = (uint64_t)0 - r;
    out[0] = (uint32_t)q;
    out[1] = (uint32_t)(q >> 32);
    out[2] = (uint32_t)r;
    out[3] = (uint32_t)(r >> 32);
}

#if defined(__arm__)

/* ARM EABI aliases for the same shifts. */
uint64_t __aeabi_llsl(uint64_t v, int n) { return __ashldi3(v, n); }
uint64_t __aeabi_llsr(uint64_t v, int n) { return __lshrdi3(v, n); }
int64_t __aeabi_lasr(int64_t v, int n) { return (int64_t)__ashrdi3((uint64_t)v, n); }

/* ARM EABI division helpers for user programs.
 *
 * The Cortex-M0+ (RP2040) has no hardware divide, so every / and % that the
 * compiler cannot fold into a shift becomes a call to __aeabi_uidiv and
 * friends.  The Cortex-M3 (qemu-mps2) has UDIV/SDIV, so nothing references
 * this file there and --gc-sections drops it.  User programs link only
 * crt0 + lib + syscall, so unlike the kernel they cannot borrow
 * kernel/libgcc.c; the helpers here are self-contained.
 *
 * The divmod entry points return the quotient and the remainder in separate
 * registers (r0 and r1), which a C function cannot express - AAPCS would
 * hand a two-int struct back through a hidden pointer.  Like the kernel,
 * the shims marshal registers by hand and call a plain C helper. */

static uint32_t tos_udiv32(uint32_t n, uint32_t d)
{
    uint32_t q = 0, r = 0;
    int i;

    if (d == 0)
        return 0;
    for (i = 31; i >= 0; i--) {
        r = (r << 1) | ((n >> i) & 1u);
        if (r >= d) {
            r -= d;
            q |= (1u << i);
        }
    }
    return q;
}

uint32_t __aeabi_uidiv(uint32_t n, uint32_t d)
{
    return tos_udiv32(n, d);
}

int __aeabi_idiv(int n, int d)
{
    int neg = (n < 0) != (d < 0);
    uint32_t un = (uint32_t)(n < 0 ? -n : n);
    uint32_t ud = (uint32_t)(d < 0 ? -d : d);
    uint32_t q = tos_udiv32(un, ud);
    return neg ? -(int)q : (int)q;
}

/* toscc's Thumb back end calls these four names for division/remainder. */
uint32_t __arm_udiv(uint32_t n, uint32_t d) { return tos_udiv32(n, d); }
uint32_t __arm_umod(uint32_t n, uint32_t d)
{
    uint32_t q = tos_udiv32(n, d);
    return n - q * d;
}
int __arm_sdiv(int n, int d) { return __aeabi_idiv(n, d); }
int __arm_smod(int n, int d)
{
    int q = __aeabi_idiv(n, d);
    return n - q * d;
}

__asm__(
    "    .syntax unified\n"
    "    .thumb\n"
    "    .text\n"
    /* Same ARMv6-M-only subset as kernel/libgcc.c: no .cpu directive (the
     * build's -mcpu decides), movs/muls instead of three-register MUL. */

    /* r0 = n, r1 = d  ->  r0 = n/d, r1 = n%d */
    "    .p2align 1\n"
    "    .globl  __aeabi_uidivmod\n"
    "    .type   __aeabi_uidivmod, %function\n"
    "    .thumb_func\n"
    "__aeabi_uidivmod:\n"
    "    push    {r4, r5, lr}\n"
    "    mov     r4, r0\n"           /* n                               */
    "    mov     r5, r1\n"           /* d                               */
    "    bl      __aeabi_uidiv\n"
    "    mov     r2, r0\n"           /* q                               */
    "    movs    r3, r2\n"
    "    muls    r3, r5\n"           /* q*d                             */
    "    subs    r1, r4, r3\n"       /* n - q*d                         */
    "    mov     r0, r2\n"
    "    pop     {r4, r5, pc}\n"
    "    .size   __aeabi_uidivmod, . - __aeabi_uidivmod\n"

    /* r0 = n, r1 = d  ->  r0 = n/d, r1 = n%d (signed) */
    "    .p2align 1\n"
    "    .globl  __aeabi_idivmod\n"
    "    .type   __aeabi_idivmod, %function\n"
    "    .thumb_func\n"
    "__aeabi_idivmod:\n"
    "    push    {r4, r5, lr}\n"
    "    mov     r4, r0\n"
    "    mov     r5, r1\n"
    "    bl      __aeabi_idiv\n"
    "    mov     r2, r0\n"           /* q                               */
    "    movs    r3, r2\n"
    "    muls    r3, r5\n"           /* q*d                             */
    "    subs    r1, r4, r3\n"       /* n - q*d                         */
    "    mov     r0, r2\n"
    "    pop     {r4, r5, pc}\n"
    "    .size   __aeabi_idivmod, . - __aeabi_idivmod\n"

    /* r0:r1 = n, r2:r3 = d -> r0:r1 = q, r2:r3 = r */
    "    .p2align 1\n"
    "    .globl  __aeabi_uldivmod\n"
    "    .type   __aeabi_uldivmod, %function\n"
    "    .thumb_func\n"
    "__aeabi_uldivmod:\n"
    "    push    {r4, lr}\n"
    "    sub     sp, #16\n"
    "    mov     r4, sp\n"
    "    sub     sp, #8\n"
    "    str     r4, [sp]\n"
    "    bl      tos_aeabi_udivmod64\n"
    "    add     sp, #8\n"
    "    ldr     r0, [r4, #0]\n"
    "    ldr     r1, [r4, #4]\n"
    "    ldr     r2, [r4, #8]\n"
    "    ldr     r3, [r4, #12]\n"
    "    add     sp, #16\n"
    "    pop     {r4, pc}\n"
    "    .size   __aeabi_uldivmod, . - __aeabi_uldivmod\n"

    "    .p2align 1\n"
    "    .globl  __aeabi_ldivmod\n"
    "    .type   __aeabi_ldivmod, %function\n"
    "    .thumb_func\n"
    "__aeabi_ldivmod:\n"
    "    push    {r4, lr}\n"
    "    sub     sp, #16\n"
    "    mov     r4, sp\n"
    "    sub     sp, #8\n"
    "    str     r4, [sp]\n"
    "    bl      tos_aeabi_sdivmod64\n"
    "    add     sp, #8\n"
    "    ldr     r0, [r4, #0]\n"
    "    ldr     r1, [r4, #4]\n"
    "    ldr     r2, [r4, #8]\n"
    "    ldr     r3, [r4, #12]\n"
    "    add     sp, #16\n"
    "    pop     {r4, pc}\n"
    "    .size   __aeabi_ldivmod, . - __aeabi_ldivmod\n");

/* Cortex-M0+ has no UMULL either: clang lowers every 64-bit multiply to a
 * call to __aeabi_lmul, and the compiler side (csc's FNV-1a identifier
 * hash) hits it as soon as the toolchain is built for ARMv6-M.  Splitting
 * the operands into 16-bit halves keeps the body on plain 32-bit MULS -
 * writing `(uint64_t)a * b` here would just call this function again. */
static uint64_t tos_mul32x32(uint32_t a, uint32_t b)
{
    uint32_t al = a & 0xffffu, ah = a >> 16;
    uint32_t bl = b & 0xffffu, bh = b >> 16;
    uint32_t ll = al * bl;
    uint32_t lh = al * bh;
    uint32_t hl = ah * bl;
    uint32_t hh = ah * bh;
    uint32_t mid = (ll >> 16) + (lh & 0xffffu) + (hl & 0xffffu);
    uint64_t hi = (uint64_t)hh + (lh >> 16) + (hl >> 16) + (mid >> 16);
    uint32_t lo = (mid << 16) | (ll & 0xffffu);

    return (hi << 32) | lo;
}

/* long long * long long -> low 64 bits; signedness is irrelevant for the
 * low half, so one entry point serves both __aeabi_lmul spellings. */
uint64_t __aeabi_lmul(uint64_t a, uint64_t b)
{
    uint64_t r = tos_mul32x32((uint32_t)a, (uint32_t)b);

    r += tos_mul32x32((uint32_t)(a >> 32), (uint32_t)b) << 32;
    r += tos_mul32x32((uint32_t)a, (uint32_t)(b >> 32)) << 32;
    return r;
}

/* Cortex-M0+ has no CLZ, and clang lowers the normalisation loops in the
 * soft-float and fixed-point libraries to a call.  Binary search, five
 * steps, no table. */
uint32_t __clzsi2(uint32_t x)
{
    uint32_t n = 0;

    if (x == 0)
        return 32;
    if (!(x & 0xFFFF0000u)) { n += 16; x <<= 16; }
    if (!(x & 0xFF000000u)) { n += 8;  x <<= 8;  }
    if (!(x & 0xF0000000u)) { n += 4;  x <<= 4;  }
    if (!(x & 0xC0000000u)) { n += 2;  x <<= 2;  }
    if (!(x & 0x80000000u)) { n += 1; }
    return n;
}

/* Clang emits these at -Oz for aggregate zeroing, aligned copies and packed
 * reads, even with -fno-builtin.  lib.c supplies the byte loops. */
void *memcpy(void *dst, const void *src, size_t n);
void *memset(void *dst, int c, size_t n);
void *memmove(void *dst, const void *src, size_t n);

void *__aeabi_memcpy(void *dst, const void *src, size_t n)
{
    return memcpy(dst, src, n);
}

void *__aeabi_memcpy4(void *dst, const void *src, size_t n)
{
    return memcpy(dst, src, n);
}

void *__aeabi_memcpy8(void *dst, const void *src, size_t n)
{
    return memcpy(dst, src, n);
}

void *__aeabi_memmove(void *dst, const void *src, size_t n)
{
    return memmove(dst, src, n);
}

void *__aeabi_memmove4(void *dst, const void *src, size_t n)
{
    return memmove(dst, src, n);
}

void *__aeabi_memmove8(void *dst, const void *src, size_t n)
{
    return memmove(dst, src, n);
}

void *__aeabi_memclr(void *dst, size_t n)  { return memset(dst, 0, n); }
void *__aeabi_memclr4(void *dst, size_t n) { return memset(dst, 0, n); }
void *__aeabi_memclr8(void *dst, size_t n) { return memset(dst, 0, n); }
void *__aeabi_memset(void *dst, size_t n, int c)  { return memset(dst, c, n); }
void *__aeabi_memset4(void *dst, size_t n, int c) { return memset(dst, c, n); }
void *__aeabi_memset8(void *dst, size_t n, int c) { return memset(dst, c, n); }

/* Cortex-M0+ has no unaligned access; volatile byte loads keep LLVM from
 * merging them back into one word access. */
uint32_t __aeabi_uread4(const void *addr)
{
    const volatile uint8_t *p = addr;

    return (uint32_t)p[0] | ((uint32_t)p[1] << 8) |
           ((uint32_t)p[2] << 16) | ((uint32_t)p[3] << 24);
}

uint32_t __aeabi_uwrite4(uint32_t v, void *addr)
{
    volatile uint8_t *p = addr;

    p[0] = (uint8_t)v;
    p[1] = (uint8_t)(v >> 8);
    p[2] = (uint8_t)(v >> 16);
    p[3] = (uint8_t)(v >> 24);
    return v;
}

uint64_t __aeabi_uread8(const void *addr)
{
    const volatile uint8_t *p = addr;
    uint64_t v = 0;

    for (int i = 7; i >= 0; i--)
        v = (v << 8) | p[i];
    return v;
}

uint64_t __aeabi_uwrite8(uint64_t v, void *addr)
{
    volatile uint8_t *p = addr;
    uint64_t r = v;

    for (int i = 0; i < 8; i++) {
        p[i] = (uint8_t)v;
        v >>= 8;
    }
    return r;
}

#endif /* __arm__ */
