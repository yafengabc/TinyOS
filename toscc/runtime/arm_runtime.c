/* Minimal freestanding ARMv7-M runtime for programs compiled by rv32c's
 * Thumb-2 backend and run under QEMU mps2-an385 with semihosting. */

typedef unsigned int size_t;
typedef unsigned int u32;
typedef int s32;

static int sh_call(int op, int arg)
{
    register int r0 __asm__("r0") = op;
    register int r1 __asm__("r1") = arg;
    __asm__ volatile("bkpt #0xAB" : "+r"(r0) : "r"(r1) : "memory");
    return r0;
}

static void sh_writec(char c)
{
    register int r0 __asm__("r0") = 3; /* SYS_WRITEC */
    register const char *r1 __asm__("r1") = &c;
    __asm__ volatile("bkpt #0xAB" : "+r"(r0) : "r"(r1) : "memory");
}

static void sh_exit(int code)
{
    register int r0 __asm__("r0") = 0x18; /* SYS_EXIT */
    register int r1 __asm__("r1") = 0x20026; /* ADP_Stopped_ApplicationExit */
    (void)code;
    __asm__ volatile("bkpt #0xAB" : "+r"(r0) : "r"(r1) : "memory");
    for (;;)
        ;
}

size_t strlen(const char *s)
{
    size_t n = 0;
    while (s[n])
        n++;
    return n;
}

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
    int sign = 1, v = 0;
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

int putchar(int c)
{
    sh_writec((char)c);
    return (unsigned char)c;
}

int puts(const char *s)
{
    const char *p = s;
    while (*p)
        sh_writec(*p++);
    return 0;
}

int putint(int v)
{
    static const u32 pows[10] = {
        1000000000u, 100000000u, 10000000u, 1000000u, 100000u,
        10000u, 1000u, 100u, 10u, 1u
    };
    u32 u;
    int i, started = 0;
    if (v < 0) {
        sh_writec('-');
        u = 0u - (u32)v;
    } else {
        u = (u32)v;
    }
    for (i = 0; i < 10; i++) {
        int d = 0;
        u32 p = pows[i];
        while (u >= p) {
            u -= p;
            d++;
        }
        if (d || started || i == 9) {
            sh_writec((char)('0' + d));
            started = 1;
        }
    }
    return 0;
}

/* ---- semihosting low-level fd layer ---- */

/* Semihosting file handles can be small (including 1), while fd 1/2 are the
 * console in the C library layer. Map guest file descriptors >= 3 to
 * semihosting handles so they never collide with stdout/stderr. */
#define MAX_SH_FDS 16
static int sh_fd_handle[MAX_SH_FDS];
static int sh_fd_used[MAX_SH_FDS];
static long sh_fd_pos[MAX_SH_FDS];

static int sh_wrap_handle(int h)
{
    int i;
    if (h < 0)
        return -1;
    for (i = 0; i < MAX_SH_FDS; i++) {
        if (!sh_fd_used[i]) {
            sh_fd_used[i] = 1;
            sh_fd_handle[i] = h;
            sh_fd_pos[i] = 0;
            return 3 + i;
        }
    }
    sh_call(0x02, h);
    return -1;
}

static int sh_unwrap_fd(int fd)
{
    int i = fd - 3;
    if (i < 0 || i >= MAX_SH_FDS || !sh_fd_used[i])
        return -1;
    return sh_fd_handle[i];
}

int open(const char *path)
{
    u32 blk[3];
    blk[0] = (u32)path;
    blk[1] = 0; /* "r" */
    blk[2] = (u32)strlen(path);
    return sh_wrap_handle(sh_call(0x01, (int)blk));
}

int create(const char *path)
{
    u32 blk[3];
    blk[0] = (u32)path;
    blk[1] = 4; /* "w" */
    blk[2] = (u32)strlen(path);
    return sh_wrap_handle(sh_call(0x01, (int)blk));
}

int close(int fd)
{
    int h = sh_unwrap_fd(fd);
    int r;
    if (h < 0)
        return -1;
    r = sh_call(0x02, h);
    sh_fd_used[fd - 3] = 0;
    return r;
}

int read(int fd, void *buf, int len)
{
    u32 blk[3];
    int ret, h;
    if (!buf || len < 0)
        return -1;
    h = sh_unwrap_fd(fd);
    if (h < 0)
        return -1;
    blk[0] = (u32)h;
    blk[1] = (u32)buf;
    blk[2] = (u32)len;
    ret = sh_call(0x06, (int)blk);
    if (ret < 0)
        return -1;
    ret = len - ret;
    if (ret > 0)
        sh_fd_pos[fd - 3] += ret;
    return ret;
}

int write(int fd, const void *buf, int len)
{
    u32 blk[3];
    int ret, h;
    if (!buf || len < 0)
        return -1;
    if (fd == 1 || fd == 2) {
        const char *p = (const char *)buf;
        int i;
        for (i = 0; i < len; i++)
            sh_writec(p[i]);
        return len;
    }
    h = sh_unwrap_fd(fd);
    if (h < 0)
        return -1;
    blk[0] = (u32)h;
    blk[1] = (u32)buf;
    blk[2] = (u32)len;
    ret = sh_call(0x05, (int)blk);
    if (ret < 0)
        return -1;
    ret = len - ret;
    if (ret > 0)
        sh_fd_pos[fd - 3] += ret;
    return ret;
}

long lseek(int fd, long off, int whence)
{
    u32 blk[2];
    long pos = off;
    int h = sh_unwrap_fd(fd);
    if (h < 0)
        return -1;
    if (whence == 1)
        pos = sh_fd_pos[fd - 3] + off;
    else if (whence == 2)
        pos = (long)sh_call(0x0C, h) + off; /* SYS_FLEN */
    if (pos < 0)
        return -1;
    blk[0] = (u32)h;
    blk[1] = (u32)pos;
    if (sh_call(0x0A, (int)blk) < 0) /* SYS_SEEK */
        return -1;
    sh_fd_pos[fd - 3] = pos;
    return pos;
}

int unlink(const char *path)
{
    u32 blk[2];
    blk[0] = (u32)path;
    blk[1] = (u32)strlen(path);
    return sh_call(0x0E, (int)blk);
}

int stat(const char *path, void *st) { (void)path; (void)st; return -1; }
int readdir_index(int idx, char *buf, int len) { (void)idx; (void)buf; (void)len; return -1; }
int exec(const char *path, char *const argv[], int argc) { (void)path; (void)argv; (void)argc; return -1; }
int wait(int pid) { (void)pid; return -1; }
int pipe(int fds[2]) { (void)fds; return -1; }
int dup(int fd) { (void)fd; return -1; }
int dup2(int oldfd, int newfd) { (void)oldfd; (void)newfd; return -1; }
int yield(void) { return 0; }
int uptime(void) { return 0; }
void sleep(int ms) { (void)ms; }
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

/* Software division helpers used by the Thumb-2 backend (Cortex-M3 has no
 * hardware divide). */
static u32 udiv32(u32 n, u32 d)
{
    u32 q = 0, r = 0;
    int i;
    if (d == 0)
        return 0xffffffffu;
    for (i = 31; i >= 0; i--) {
        u32 bit = (n >> i) & 1u;
        if (r & 0x80000000u)
            r = ((r << 1) | bit) - d;
        else {
            u32 nr = (r << 1) | bit;
            if (nr >= d)
                r = nr - d;
            else {
                r = nr;
                continue;
            }
        }
        q |= 1u << i;
    }
    return q;
}

u32 __arm_udiv(u32 a, u32 b) { return udiv32(a, b); }
u32 __arm_umod(u32 a, u32 b)
{
    if (b == 0)
        return a;
    return a - udiv32(a, b) * b;
}

s32 __arm_sdiv(s32 a, s32 b)
{
    u32 ua, ub, q;
    int neg;
    if (b == 0)
        return -1;
    neg = (a < 0) != (b < 0);
    ua = a < 0 ? 0u - (u32)a : (u32)a;
    ub = b < 0 ? 0u - (u32)b : (u32)b;
    q = udiv32(ua, ub);
    return neg ? (s32)(0u - q) : (s32)q;
}

s32 __arm_smod(s32 a, s32 b)
{
    if (b == 0)
        return a;
    return a - __arm_sdiv(a, b) * b;
}

/* ARM EABI helpers used by clang-compiled runtime/libc code on Thumb-1
 * (Cortex-M0+ has no hardware divide and no unaligned word access). The
 * idivmod/uidivmod helpers return quotient in r0 and remainder in r1 via the
 * AAPCS 64-bit integer return convention. */
s32 __aeabi_idiv(s32 a, s32 b) { return __arm_sdiv(a, b); }
u32 __aeabi_uidiv(u32 a, u32 b) { return __arm_udiv(a, b); }
long long __aeabi_idivmod(s32 a, s32 b)
{
    u32 q = (u32)__arm_sdiv(a, b);
    u32 r = (u32)__arm_smod(a, b);
    return (long long)(((unsigned long long)r << 32) | (unsigned long long)q);
}
unsigned long long __aeabi_uidivmod(u32 a, u32 b)
{
    u32 q = __arm_udiv(a, b);
    u32 r = __arm_umod(a, b);
    return ((unsigned long long)r << 32) | (unsigned long long)q;
}

long long __aeabi_lmul(long long a, long long b)
{
    u32 al = (u32)(unsigned long long)a;
    u32 ah = (u32)((unsigned long long)a >> 32);
    u32 bl = (u32)(unsigned long long)b;
    u32 bh = (u32)((unsigned long long)b >> 32);
    u32 a0 = al & 0xffffu, a1 = al >> 16;
    u32 b0 = bl & 0xffffu, b1 = bl >> 16;
    u32 p00 = a0 * b0, p01 = a0 * b1, p10 = a1 * b0, p11 = a1 * b1;
    u32 mid = (p00 >> 16) + (p01 & 0xffffu) + (p10 & 0xffffu);
    u32 lo = (mid << 16) | (p00 & 0xffffu);
    u32 hi = p11 + (p01 >> 16) + (p10 >> 16) + (mid >> 16);
    hi += ah * bl + al * bh;
    return (long long)(((unsigned long long)hi << 32) | (unsigned long long)lo);
}

u32 __aeabi_uread4(const void *p)
{
    const unsigned char *b = (const unsigned char *)p;
    return (u32)b[0] | ((u32)b[1] << 8) | ((u32)b[2] << 16) | ((u32)b[3] << 24);
}
u32 __aeabi_uwrite4(u32 v, void *p)
{
    unsigned char *b = (unsigned char *)p;
    b[0] = (unsigned char)v;
    b[1] = (unsigned char)(v >> 8);
    b[2] = (unsigned char)(v >> 16);
    b[3] = (unsigned char)(v >> 24);
    return v;
}

void __rv_atexit_run(void);

void exit(int code)
{
    __rv_atexit_run();
    sh_exit(code);
    for (;;)
        ;
}

#include "rv32_goc_runtime.inc"

extern int main(int argc, char **argv);

void __arm_start(void)
{
    int r = main(1, 0);
    __rv_atexit_run();
    puts("\nresult=");
    putint(r);
    putchar('\n');
    sh_exit(r);
}
