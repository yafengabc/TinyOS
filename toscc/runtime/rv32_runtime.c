/* Minimal freestanding RV32 runtime for programs compiled by rv32c's full-C
 * backend and executed by the built-in emulator. Syscall numbers are private
 * to this runtime/emulator pair. */

typedef unsigned int size_t;

void __rv_atexit_run(void);

static int sc3(int n, int a, int b, int c)
{
    register int a0 __asm__("a0") = a;
    register int a1 __asm__("a1") = b;
    register int a2 __asm__("a2") = c;
    register int a7 __asm__("a7") = n;
    __asm__ volatile("ecall" : "+r"(a0) : "r"(a1), "r"(a2), "r"(a7) : "memory");
    return a0;
}

static int sc2(int n, int a, int b) { return sc3(n, a, b, 0); }
static int sc1(int n, int a) { return sc3(n, a, 0, 0); }

size_t strlen(const char *s)
{
    size_t n = 0;
    while (s[n])
        n++;
    return n;
}

static size_t rt_strlen(const char *s) { return strlen(s); }

void *memset(void *dst, int v, size_t n)
{
    unsigned char *p = (unsigned char *)dst;
    while (n--)
        *p++ = (unsigned char)v;
    return dst;
}

void *memcpy(void *dst, const void *src, size_t n)
{
    unsigned char *d = (unsigned char *)dst;
    const unsigned char *s = (const unsigned char *)src;
    while (n--)
        *d++ = *s++;
    return dst;
}

void *memmove(void *dst, const void *src, size_t n)
{
    unsigned char *d = (unsigned char *)dst;
    const unsigned char *s = (const unsigned char *)src;
    if (d < s) {
        while (n--)
            *d++ = *s++;
    } else if (d > s) {
        d += n;
        s += n;
        while (n--)
            *--d = *--s;
    }
    return dst;
}

int strcmp(const char *a, const char *b)
{
    while (*a && (unsigned char)*a == (unsigned char)*b) {
        a++;
        b++;
    }
    return (int)(unsigned char)*a - (int)(unsigned char)*b;
}

char *strchr(const char *s, int c)
{
    char ch = (char)c;
    for (;;) {
        if (*s == ch)
            return (char *)s;
        if (*s == 0)
            return 0;
        s++;
    }
}

char *strncpy(char *dst, const char *src, size_t n)
{
    size_t i = 0;
    while (i < n && src[i]) {
        dst[i] = src[i];
        i++;
    }
    while (i < n) {
        dst[i] = 0;
        i++;
    }
    return dst;
}

int atoi(const char *s)
{
    int sign = 1;
    int v = 0;
    while (*s == ' ' || *s == '\t' || *s == '\n' || *s == '\r')
        s++;
    if (*s == '-') {
        sign = -1;
        s++;
    } else if (*s == '+') {
        s++;
    }
    while (*s >= '0' && *s <= '9') {
        v = v * 10 + (*s - '0');
        s++;
    }
    return sign * v;
}

int puts(const char *s)
{
    int n = (int)rt_strlen(s);
    if (n > 0)
        sc3(1028, 1, (int)s, n);
    return 0;
}

int putchar(int c)
{
    char ch = (char)c;
    sc3(1028, 1, (int)&ch, 1);
    return (unsigned char)ch;
}

int putint(int v)
{
    char buf[16];
    int i = 0;
    unsigned int u;
    if (v < 0) {
        putchar('-');
        u = 0u - (unsigned int)v;
    } else {
        u = (unsigned int)v;
    }
    do {
        buf[i++] = (char)('0' + u % 10u);
        u /= 10u;
    } while (u);
    while (i > 0)
        putchar(buf[--i]);
    return 0;
}

void exit(int code)
{
    __rv_atexit_run();
    sc1(93, code);
    for (;;)
        ;
}

int open(const char *path) { return sc1(1024, (int)path); }
int create(const char *path) { return sc1(1025, (int)path); }
int read(int fd, void *buf, int len) { return sc3(1027, fd, (int)buf, len); }
int write(int fd, const void *buf, int len) { return sc3(1028, fd, (int)buf, len); }
int write_all(int fd, const void *buf, int len)
{
    int done = 0;
    while (done < len) {
        int n = write(fd, (const char *)buf + done, len - done);
        if (n <= 0)
            return -1;
        done += n;
    }
    return done;
}
int close(int fd) { return sc1(1026, fd); }
long lseek(int fd, long off, int whence) { return (long)sc3(1029, fd, (int)off, whence); }
int unlink(const char *path) { return sc1(1030, (int)path); }
int stat(const char *path, void *st) { return sc2(1031, (int)path, (int)st); }

int readdir_index(int idx, char *buf, int len)
{
    (void)idx; (void)buf; (void)len;
    return -1;
}

int exec(const char *path, char *const argv[], int argc)
{
    (void)path; (void)argv; (void)argc;
    return -1;
}

int wait(int pid) { (void)pid; return -1; }
int pipe(int fds[2]) { (void)fds; return -1; }
int dup(int fd) { (void)fd; return -1; }
int dup2(int oldfd, int newfd) { (void)oldfd; (void)newfd; return -1; }
int yield(void) { return 0; }
int uptime(void) { return sc1(1038, 0); }
void sleep(int ms) { sc1(1039, ms); }
int poll(void *p, int n, int timeout) { (void)p; (void)n; (void)timeout; return 0; }

static int gpio_val[64];
int gpio_count(void) { return 8; }
int gpio_mode(int pin, int mode) { (void)pin; (void)mode; return 0; }
int gpio_write(int pin, int value)
{
    if (pin >= 0 && pin < 64)
        gpio_val[pin] = value ? 1 : 0;
    return 0;
}
int gpio_read(int pin) { return (pin >= 0 && pin < 64) ? gpio_val[pin] : 0; }
int adc_count(void) { return 1; }
int adc_read(int chan) { (void)chan; return 2048; }
int pwm_count(void) { return 4; }
int pwm_set(int gpio, int hz, int duty) { (void)gpio; (void)hz; (void)duty; return 0; }
int pwm_off(int gpio) { (void)gpio; return 0; }

/* ---- rv32c csc-compatibility runtime helpers ---- */

int __rv_fmul16(int a, int b)
{
    unsigned int ua, ub, a0, a1, b0, b1, p0, p1, p2, p3, mid, hi, r;
    int neg = (a < 0) != (b < 0);
    ua = a < 0 ? 0u - (unsigned int)a : (unsigned int)a;
    ub = b < 0 ? 0u - (unsigned int)b : (unsigned int)b;
    a0 = ua & 0xFFFFu; a1 = ua >> 16;
    b0 = ub & 0xFFFFu; b1 = ub >> 16;
    p0 = a0 * b0; p1 = a0 * b1; p2 = a1 * b0; p3 = a1 * b1;
    mid = (p0 >> 16) + (p1 & 0xFFFFu) + (p2 & 0xFFFFu);
    hi = p3 + (p1 >> 16) + (p2 >> 16) + (mid >> 16);
    r = (hi << 16) | (mid & 0xFFFFu);
    return neg ? (int)(0u - r) : (int)r;
}

int __rv_fdiv16(int a, int b)
{
    unsigned int ua, ub, q, r, frac, carry;
    int neg, i;
    if (b == 0)
        return a < 0 ? (int)0x80000000 : 0x7fffffff;
    neg = (a < 0) != (b < 0);
    ua = a < 0 ? 0u - (unsigned int)a : (unsigned int)a;
    ub = b < 0 ? 0u - (unsigned int)b : (unsigned int)b;
    q = ua / ub;
    r = ua % ub;
    if (q > 0x7fffu)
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
    return neg ? (int)(0u - q) : (int)q;
}

int __rv_strlcpy(char *dst, const char *src, int cap)
{
    int sl = (int)strlen(src);
    int n, i;
    if (cap > 0) {
        n = sl < cap - 1 ? sl : cap - 1;
        for (i = 0; i < n; i++)
            dst[i] = src[i];
        dst[i] = 0;
    }
    return sl;
}

int __rv_strlcat(char *dst, const char *src, int cap)
{
    int dl = (int)strlen(dst);
    int sl = (int)strlen(src);
    int space, n, i;
    if (cap > dl + 1) {
        space = cap - 1 - dl;
        n = sl < space ? sl : space;
        for (i = 0; i < n; i++)
            dst[dl + i] = src[i];
        dst[dl + i] = 0;
    }
    return dl + sl;
}

void __rv_print_fix(int v)
{
    unsigned int u, ip, dec;
    char buf[5];
    int i, n = 4;
    if (v < 0) { putchar('-'); u = 0u - (unsigned int)v; }
    else u = (unsigned int)v;
    ip = u >> 16;
    dec = (((u & 0xffffu) * 10000u) + 32768u) >> 16;
    putint((int)ip);
    putchar('.');
    for (i = 3; i >= 0; i--) { buf[i] = (char)('0' + dec % 10u); dec /= 10u; }
    while (n > 1 && buf[n - 1] == '0') n--;
    for (i = 0; i < n; i++) putchar(buf[i]);
}

void __rv_print_fix_nl(int v)
{
    __rv_print_fix(v);
    putchar('\n');
}

void __rv_print_fix_n(int v, int decimals)
{
    static const unsigned int p10[5] = { 1u, 10u, 100u, 1000u, 10000u };
    unsigned int u, ip, frac;
    int i;
    if (decimals < 0) decimals = 0;
    if (decimals > 4) decimals = 4;
    if (v < 0) { putchar('-'); u = 0u - (unsigned int)v; }
    else u = (unsigned int)v;
    ip = u >> 16;
    frac = (((u & 0xffffu) * p10[decimals]) + 32768u) >> 16;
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

int __rv_csc_nat_0(void) { return gpio_count(); }
int __rv_csc_nat_1(int a, int b) { gpio_mode(a, b); return 0; }
int __rv_csc_nat_2(int a, int b) { gpio_write(a, b); return 0; }
int __rv_csc_nat_3(int a) { return gpio_read(a); }
int __rv_csc_nat_4(void) { return adc_count(); }
int __rv_csc_nat_5(int a) { return adc_read(a); }
int __rv_csc_nat_6(void) { return pwm_count(); }
int __rv_csc_nat_7(int a, int b, int c) { pwm_set(a, b, c); return 0; }
int __rv_csc_nat_8(int a) { pwm_off(a); return 0; }
int __rv_csc_nat_9(int a) { sleep(a); return 0; }
int __rv_csc_nat_10(void) { return uptime(); }
int __rv_csc_nat_11(int a) { (void)a; return -1; }
int __rv_csc_nat_12(int a) { return open((const char *)a); }
int __rv_csc_nat_13(int a) { return create((const char *)a); }
int __rv_csc_nat_14(int a, int b, int c) { return read(a, (void *)b, c); }
int __rv_csc_nat_15(int a, int b, int c) { return write(a, (const void *)b, c); }
int __rv_csc_nat_16(int a) { return close(a); }
int __rv_csc_nat_17(int a) { return unlink((const char *)a); }
int __rv_csc_nat_18(int a, int b, int c) { (void)a; (void)b; (void)c; return -1; }
int __rv_csc_nat_19(int a, int b, int c) { return readdir_index(a, (char *)b, c); }
int __rv_csc_nat_20(int a) { (void)a; return -1; }
int __rv_csc_nat_21(void) { return yield(); }
int __rv_csc_nat_22(int a) { (void)a; return 0; }
int __rv_csc_nat_23(void) { return 0; }
int __rv_csc_nat_24(int a) { (void)a; return (int)""; }

static int __rv_bf_to_fix(unsigned int u)
{
    int sign = (int)(u >> 31);
    int e = (int)((u >> 23) & 0xffu);
    unsigned int m = u & 0x7fffffu;
    int shift;
    unsigned int q;
    if (e == 0xff)
        return sign ? (int)0x80000000 : 0x7fffffff;
    if (e == 0)
        return 0;
    m |= 0x800000u;
    shift = e - 134;
    if (shift >= 8)
        return sign ? (int)0x80000000 : 0x7fffffff;
    if (shift >= 0) {
        if (m > (0x7fffffffu >> shift))
            return sign ? (int)0x80000000 : 0x7fffffff;
        q = m << shift;
    } else {
        int s = -shift;
        if (s >= 32)
            q = 0;
        else {
            unsigned int half = s > 0 ? (1u << (s - 1)) : 0u;
            q = (m + half) >> s;
        }
    }
    if (q > 0x7fffffffu)
        q = 0x7fffffffu;
    if (sign) {
        if (q >= 0x80000000u)
            return (int)0x80000000;
        return -(int)q;
    }
    return (int)q;
}

void __rv_print_bf(int v) { __rv_print_fix(__rv_bf_to_fix((unsigned int)v)); }
void __rv_print_bf_nl(int v) { __rv_print_fix_nl(__rv_bf_to_fix((unsigned int)v)); }
void __rv_print_bf_n(int v, int decimals) { __rv_print_fix_n(__rv_bf_to_fix((unsigned int)v), decimals); }

#include "rv32_goc_runtime.inc"
