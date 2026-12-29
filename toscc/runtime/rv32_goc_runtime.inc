/* Optional freestanding C89 library pieces used by the goc c89 cases.
 * Included by rv32_runtime.c; all state is static and uses only 32-bit
 * arithmetic so it does not need compiler-rt/libgcc helpers. */

/* ---- string.h extras ---- */

size_t __rv_strlen(const char *s) { return strlen(s); }
int __rv_strcmp(const char *a, const char *b) { return strcmp(a, b); }
int __rv_atoi(const char *s) { return atoi(s); }

char *strcpy(char *dst, const char *src)
{
    char *d = dst;
    while ((*d++ = *src++) != 0)
        ;
    return dst;
}

char *strcat(char *dst, const char *src)
{
    char *d = dst;
    while (*d)
        d++;
    while ((*d++ = *src++) != 0)
        ;
    return dst;
}

char *strncat(char *dst, const char *src, size_t n)
{
    char *d = dst;
    while (*d)
        d++;
    while (n-- > 0 && *src)
        *d++ = *src++;
    *d = 0;
    return dst;
}

int strncmp(const char *a, const char *b, size_t n)
{
    while (n-- > 0) {
        unsigned char ca = (unsigned char)*a++;
        unsigned char cb = (unsigned char)*b++;
        if (ca != cb)
            return (int)ca - (int)cb;
        if (ca == 0)
            return 0;
    }
    return 0;
}

char *strrchr(const char *s, int c)
{
    char ch = (char)c;
    const char *last = 0;
    for (;;) {
        if (*s == ch)
            last = s;
        if (*s == 0)
            break;
        s++;
    }
    return (char *)last;
}

char *strstr(const char *haystack, const char *needle)
{
    size_t n = strlen(needle);
    if (n == 0)
        return (char *)haystack;
    while (*haystack) {
        if (strncmp(haystack, needle, n) == 0)
            return (char *)haystack;
        haystack++;
    }
    return 0;
}

size_t strspn(const char *s, const char *accept)
{
    size_t n = 0;
    while (s[n]) {
        const char *a = accept;
        int found = 0;
        while (*a) {
            if (*a == s[n]) {
                found = 1;
                break;
            }
            a++;
        }
        if (!found)
            break;
        n++;
    }
    return n;
}

size_t strcspn(const char *s, const char *reject)
{
    size_t n = 0;
    while (s[n]) {
        const char *r = reject;
        int found = 0;
        while (*r) {
            if (*r == s[n]) {
                found = 1;
                break;
            }
            r++;
        }
        if (found)
            break;
        n++;
    }
    return n;
}

char *strpbrk(const char *s, const char *accept)
{
    while (*s) {
        const char *a = accept;
        while (*a) {
            if (*a == *s)
                return (char *)s;
            a++;
        }
        s++;
    }
    return 0;
}

char *strtok(char *s, const char *delim)
{
    static char *next;
    char *start;
    if (s)
        next = s;
    if (!next)
        return 0;
    while (*next && strchr(delim, *next))
        next++;
    if (!*next) {
        next = 0;
        return 0;
    }
    start = next;
    while (*next && !strchr(delim, *next))
        next++;
    if (*next)
        *next++ = 0;
    else
        next = 0;
    return start;
}

int memcmp(const void *a, const void *b, size_t n)
{
    const unsigned char *pa = (const unsigned char *)a;
    const unsigned char *pb = (const unsigned char *)b;
    while (n-- > 0) {
        if (*pa != *pb)
            return (int)*pa - (int)*pb;
        pa++;
        pb++;
    }
    return 0;
}

void *memchr(const void *s, int c, size_t n)
{
    const unsigned char *p = (const unsigned char *)s;
    unsigned char ch = (unsigned char)c;
    while (n-- > 0) {
        if (*p == ch)
            return (void *)p;
        p++;
    }
    return 0;
}

/* ---- ctype.h ---- */

int isalpha(int c) { return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z'); }
int isdigit(int c) { return c >= '0' && c <= '9'; }
int isalnum(int c) { return isalpha(c) || isdigit(c); }
int iscntrl(int c) { return (c >= 0 && c < 32) || c == 127; }
int isgraph(int c) { return c > 32 && c < 127; }
int islower(int c) { return c >= 'a' && c <= 'z'; }
int isprint(int c) { return c >= 32 && c < 127; }
int ispunct(int c) { return isgraph(c) && !isalnum(c); }
int isspace(int c) { return c == ' ' || c == '\t' || c == '\n' || c == '\v' || c == '\f' || c == '\r'; }
int isupper(int c) { return c >= 'A' && c <= 'Z'; }
int isxdigit(int c) { return isdigit(c) || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F'); }
int tolower(int c) { return isupper(c) ? c + 32 : c; }
int toupper(int c) { return islower(c) ? c - 32 : c; }

/* ---- stdlib.h ---- */

#define RV_HEAP_SIZE 16384
static unsigned char rv_heap[RV_HEAP_SIZE];
static unsigned int rv_heap_pos;

void *malloc(size_t n)
{
    unsigned int p = (rv_heap_pos + 7u) & ~7u;
    unsigned int need = (unsigned int)n + 8u;
    if (n > RV_HEAP_SIZE || p + need > RV_HEAP_SIZE)
        return 0;
    *(unsigned int *)(rv_heap + p) = (unsigned int)n;
    rv_heap_pos = p + ((need + 7u) & ~7u);
    return rv_heap + p + 8;
}

void free(void *ptr) { (void)ptr; }

void *realloc(void *ptr, size_t n)
{
    unsigned int old;
    void *np;
    unsigned int i;
    if (!ptr)
        return malloc(n);
    if (n == 0)
        return 0;
    old = *(unsigned int *)((unsigned char *)ptr - 8);
    np = malloc(n);
    if (!np)
        return 0;
    for (i = 0; i < old && i < (unsigned int)n; i++)
        ((unsigned char *)np)[i] = ((unsigned char *)ptr)[i];
    return np;
}

void *calloc(size_t count, size_t size)
{
    size_t total = count * size;
    void *p = malloc(total);
    if (p)
        memset(p, 0, total);
    return p;
}

long strtol(const char *s, char **endp, int base)
{
    unsigned int acc = 0;
    int neg = 0, any = 0;
    while (*s == ' ' || *s == '\t' || *s == '\n' || *s == '\r' || *s == '\v' || *s == '\f')
        s++;
    if (*s == '-') {
        neg = 1;
        s++;
    } else if (*s == '+') {
        s++;
    }
    if (base == 0) {
        if (s[0] == '0' && (s[1] == 'x' || s[1] == 'X')) {
            base = 16;
            s += 2;
        } else if (s[0] == '0') {
            base = 8;
        } else {
            base = 10;
        }
    } else if (base == 16 && s[0] == '0' && (s[1] == 'x' || s[1] == 'X')) {
        s += 2;
    }
    for (;;) {
        int c = (unsigned char)*s;
        int d;
        if (c >= '0' && c <= '9')
            d = c - '0';
        else if (c >= 'a' && c <= 'f')
            d = c - 'a' + 10;
        else if (c >= 'A' && c <= 'F')
            d = c - 'A' + 10;
        else
            break;
        if (d >= base)
            break;
        acc = acc * (unsigned int)base + (unsigned int)d;
        any = 1;
        s++;
    }
    if (endp)
        *endp = (char *)(any ? s : s);
    return (long)(neg ? 0u - acc : acc);
}

unsigned long strtoul(const char *s, char **endp, int base)
{
    return (unsigned long)strtol(s, endp, base);
}

long atol(const char *s) { return strtol(s, 0, 10); }

int abs(int x) { return x < 0 ? -x : x; }
long labs(long x) { return x < 0 ? -x : x; }

typedef struct { int quot; int rem; } rv_div_t;
typedef struct { long quot; long rem; } rv_ldiv_t;

/* rv32c passes the hidden aggregate-result pointer as the first ABI argument. */
void __rv_div(rv_div_t *out, int a, int b)
{
    out->quot = a / b;
    out->rem = a % b;
}

void __rv_ldiv(rv_ldiv_t *out, long a, long b)
{
    out->quot = a / b;
    out->rem = a % b;
}

static unsigned int rv_rng = 1;
void srand(unsigned int seed) { rv_rng = seed; }
int rand(void)
{
    rv_rng = rv_rng * 1103515245u + 12345u;
    return (int)((rv_rng >> 16) & 0x7fffu);
}

static void rv_swap_bytes(unsigned char *a, unsigned char *b, size_t n)
{
    while (n-- > 0) {
        unsigned char t = *a;
        *a++ = *b;
        *b++ = t;
    }
}

void qsort(void *base, size_t nmemb, size_t size, int (*cmp)(const void *, const void *))
{
    unsigned char *p = (unsigned char *)base;
    size_t i, j;
    if (size == 0)
        return;
    for (i = 1; i < nmemb; i++) {
        j = i;
        while (j > 0 && cmp(p + (j - 1) * size, p + j * size) > 0) {
            rv_swap_bytes(p + (j - 1) * size, p + j * size, size);
            j--;
        }
    }
}

void *bsearch(const void *key, const void *base, size_t nmemb, size_t size,
              int (*cmp)(const void *, const void *))
{
    const unsigned char *p = (const unsigned char *)base;
    size_t lo = 0, hi = nmemb;
    while (lo < hi) {
        size_t mid = lo + (hi - lo) / 2;
        int c = cmp(key, p + mid * size);
        if (c == 0)
            return (void *)(p + mid * size);
        if (c < 0)
            hi = mid;
        else
            lo = mid + 1;
    }
    return 0;
}

static void (*rv_atexit_fns[32])(void);
static int rv_atexit_n;
static int rv_atexit_running;

int atexit(void (*fn)(void))
{
    if (rv_atexit_n >= 32)
        return -1;
    rv_atexit_fns[rv_atexit_n++] = fn;
    return 0;
}

void __rv_atexit_run(void)
{
    if (rv_atexit_running)
        return;
    rv_atexit_running = 1;
    while (rv_atexit_n > 0) {
        rv_atexit_n--;
        rv_atexit_fns[rv_atexit_n]();
    }
}

void abort(void) { exit(134); }

/* ---- stdio.h helpers ---- */

struct __rv_FILE {
    int fd;
    int eof;
    int err;
    int used;
};
typedef struct __rv_FILE FILE;
static struct __rv_FILE rv_files[8];

FILE *fopen(const char *path, const char *mode)
{
    int i, fd;
    if (mode[0] == 'w')
        fd = create(path);
    else
        fd = open(path);
    if (fd < 0)
        return 0;
    for (i = 0; i < 8; i++) {
        if (!rv_files[i].used) {
            rv_files[i].used = 1;
            rv_files[i].fd = fd;
            rv_files[i].eof = 0;
            rv_files[i].err = 0;
            return &rv_files[i];
        }
    }
    close(fd);
    return 0;
}

int fclose(FILE *f)
{
    if (!f || !f->used)
        return -1;
    close(f->fd);
    f->used = 0;
    return 0;
}

int fputc(int c, FILE *f)
{
    char ch = (char)c;
    if (!f || !f->used)
        return -1;
    if (write(f->fd, &ch, 1) != 1) {
        f->err = 1;
        return -1;
    }
    return (unsigned char)ch;
}

int fgetc(FILE *f)
{
    unsigned char ch;
    int n;
    if (!f || !f->used)
        return -1;
    n = read(f->fd, &ch, 1);
    if (n <= 0) {
        f->eof = 1;
        return -1;
    }
    return (int)ch;
}

long ftell(FILE *f)
{
    if (!f || !f->used)
        return -1;
    return lseek(f->fd, 0, 1);
}

int fseek(FILE *f, long off, int whence)
{
    if (!f || !f->used)
        return -1;
    if (lseek(f->fd, off, whence) < 0)
        return -1;
    f->eof = 0;
    return 0;
}

int remove(const char *path) { return unlink(path); }
int fflush(FILE *f) { (void)f; return 0; }
int getchar(void) { return -1; }

int __rv_puts(const char *s)
{
    puts(s);
    putchar('\n');
    return 0;
}

/* ---- printf family ---- */

struct rv_out {
    char *buf;
    int cap;
    int pos;
    int fd;
    char tmp[64];
    int tn;
};

static void rv_flush(struct rv_out *o)
{
    if (o->fd >= 0 && o->tn > 0) {
        write(o->fd, o->tmp, o->tn);
        o->tn = 0;
    }
}

static void rv_outc(struct rv_out *o, int c)
{
    if (o->buf) {
        if (o->pos + 1 < o->cap)
            o->buf[o->pos] = (char)c;
    } else if (o->fd >= 0) {
        o->tmp[o->tn++] = (char)c;
        if (o->tn == (int)sizeof(o->tmp))
            rv_flush(o);
    }
    o->pos++;
}

static void rv_pad(struct rv_out *o, int n, int c)
{
    while (n-- > 0)
        rv_outc(o, c);
}

static int rv_utoa_base(char *buf, unsigned int v, int base, int upper)
{
    const char *digits = upper ? "0123456789ABCDEF" : "0123456789abcdef";
    char rev[16];
    int n = 0, i;
    if (v == 0) {
        buf[0] = '0';
        buf[1] = 0;
        return 1;
    }
    while (v) {
        rev[n++] = digits[v % (unsigned int)base];
        v /= (unsigned int)base;
    }
    for (i = 0; i < n; i++)
        buf[i] = rev[n - 1 - i];
    buf[n] = 0;
    return n;
}

/* Base-65536 big integer for exact binary32 -> decimal conversion. */
#define RV_LIMBS 11
static void rv_big_zero(unsigned short *w)
{
    int i;
    for (i = 0; i < RV_LIMBS; i++)
        w[i] = 0;
}
static void rv_big_set(unsigned short *w, unsigned int v)
{
    rv_big_zero(w);
    w[0] = (unsigned short)(v & 0xffffu);
    w[1] = (unsigned short)(v >> 16);
}
static void rv_big_mul_small(unsigned short *w, unsigned int m)
{
    unsigned int carry = 0;
    int i;
    for (i = 0; i < RV_LIMBS; i++) {
        unsigned int t = (unsigned int)w[i] * m + carry;
        w[i] = (unsigned short)(t & 0xffffu);
        carry = t >> 16;
    }
}
static void rv_big_shl1(unsigned short *w)
{
    unsigned int carry = 0;
    int i;
    for (i = 0; i < RV_LIMBS; i++) {
        unsigned int t = ((unsigned int)w[i] << 1) | carry;
        w[i] = (unsigned short)(t & 0xffffu);
        carry = t >> 16;
    }
}

static int rv_big_to_dec(unsigned short *w, char *out)
{
    unsigned short t[RV_LIMBS];
    char rev[128];
    int i, n = 0, any = 1;
    for (i = 0; i < RV_LIMBS; i++)
        t[i] = w[i];
    while (any) {
        unsigned int rem = 0;
        any = 0;
        for (i = RV_LIMBS - 1; i >= 0; i--) {
            unsigned int cur = (rem << 16) | (unsigned int)t[i];
            t[i] = (unsigned short)(cur / 10u);
            rem = cur % 10u;
            if (t[i])
                any = 1;
        }
        rev[n++] = (char)('0' + rem);
    }
    if (n == 0)
        rev[n++] = '0';
    for (i = 0; i < n; i++)
        out[i] = rev[n - 1 - i];
    out[n] = 0;
    return n;
}

/* Extract one fractional decimal digit from numerator w / 2^s, updating w. */
static int rv_frac_digit(unsigned short *w, int s)
{
    int si = s >> 4;
    int bi = s & 15;
    unsigned int q;
    int i;
    rv_big_mul_small(w, 10);
    q = (si < RV_LIMBS) ? ((unsigned int)w[si] >> bi) : 0;
    if (bi != 0 && si + 1 < RV_LIMBS)
        q |= (unsigned int)w[si + 1] << (16 - bi);
    q &= 15u;
    if (si < RV_LIMBS) {
        if (bi == 0) {
            for (i = si; i < RV_LIMBS; i++)
                w[i] = 0;
        } else {
            w[si] &= (unsigned short)((1u << bi) - 1u);
            for (i = si + 1; i < RV_LIMBS; i++)
                w[i] = 0;
        }
    }
    return (int)q;
}

static int rv_small_utoa(char *out, unsigned int v)
{
    char rev[16];
    int n = 0, i;
    if (v == 0) {
        out[0] = '0';
        out[1] = 0;
        return 1;
    }
    while (v) {
        rev[n++] = (char)('0' + (v % 10u));
        v /= 10u;
    }
    for (i = 0; i < n; i++)
        out[i] = rev[n - 1 - i];
    out[n] = 0;
    return n;
}

static void rv_emit_field(struct rv_out *o, const char *s, int len,
                          int width, int left, int zero, char sign)
{
    int total = len + (sign ? 1 : 0);
    int pad = width > total ? width - total : 0;
    if (pad > 0 && !left && !zero)
        rv_pad(o, pad, ' ');
    if (sign)
        rv_outc(o, sign);
    if (pad > 0 && !left && zero)
        rv_pad(o, pad, '0');
    while (len-- > 0)
        rv_outc(o, *s++);
    if (pad > 0 && left)
        rv_pad(o, pad, ' ');
}

static void rv_fmt_float(struct rv_out *o, unsigned int bits, int prec, int conv,
                         int width, int left, int zero, int plus, int space)
{
    unsigned int exp = (bits >> 23) & 0xffu;
    unsigned int frac = bits & 0x7fffffu;
    unsigned int m;
    int e2;
    int s = 0;
    char istr[64];
    char fdig[88];
    char digits[160];
    int intlen = 0, flen = 0;
    char num[160];
    int nlen = 0;
    char sign = 0;
    int neg = (int)(bits >> 31);
    int i, j;

    if (exp == 255u) {
        const char *t = frac ? "nan" : "inf";
        int tl = 3;
        sign = neg ? '-' : (plus ? '+' : (space ? ' ' : 0));
        rv_emit_field(o, t, tl, width, left, 0, sign);
        return;
    }
    if (prec < 0)
        prec = 6;
    if (prec > 9)
        prec = 9;
    if (neg)
        sign = '-';
    else if (plus)
        sign = '+';
    else if (space)
        sign = ' ';

    if (exp == 0) {
        m = frac;
        e2 = -149;
        if (frac == 0) {
            istr[0] = '0'; istr[1] = 0; intlen = 1;
            for (i = 0; i < 88; i++) fdig[i] = '0';
            flen = 88;
            goto have_digits;
        }
    } else {
        m = frac | 0x800000u;
        e2 = (int)exp - 150;
    }

    /* value = m * 2^e2 */
    if (e2 >= 0) {
        unsigned short w[RV_LIMBS];
        rv_big_set(w, m);
        for (i = 0; i < e2; i++)
            rv_big_shl1(w);
        intlen = rv_big_to_dec(w, istr);
        for (i = 0; i < 88; i++) fdig[i] = '0';
        flen = 88;
    } else {
        int sf = -e2;
        unsigned int ipart, rem;
        unsigned short w[RV_LIMBS];
        if (sf < 24) {
            ipart = m >> sf;
            rem = m & ((1u << sf) - 1u);
        } else {
            ipart = 0;
            rem = m;
        }
        intlen = rv_small_utoa(istr, ipart);
        rv_big_set(w, rem);
        for (i = 0; i < 88; i++)
            fdig[i] = (char)('0' + rv_frac_digit(w, sf));
        flen = 88;
    }

have_digits:
    /* Build a compact decimal string: integer digits + fractional digits. */
    for (i = 0; i < intlen && nlen < (int)sizeof(num) - 1; i++)
        num[nlen++] = istr[i];
    for (i = 0; i < flen && nlen < (int)sizeof(num) - 1; i++)
        num[nlen++] = fdig[i];
    num[nlen] = 0;
    digits[0] = 0;

    if (conv == 'f' || conv == 'F') {
        /* Round at the precision position using the next digit. */
        int roundup = 0;
        if (intlen + prec < nlen)
            roundup = num[intlen + prec] >= '5';
        if (roundup) {
            int k = intlen + prec - 1;
            while (k >= 0) {
                if (num[k] < '9') {
                    num[k]++;
                    break;
                }
                num[k] = '0';
                k--;
            }
            if (k < 0) {
                for (i = nlen; i >= 0; i--)
                    num[i + 1] = num[i];
                num[0] = '1';
                intlen++;
                nlen++;
            }
        }
        {
            char tmp[160];
            int tl = 0;
            for (i = 0; i < intlen; i++)
                tmp[tl++] = num[i];
            if (prec > 0) {
                tmp[tl++] = '.';
                for (i = 0; i < prec; i++)
                    tmp[tl++] = num[intlen + i];
            }
            tmp[tl] = 0;
            rv_emit_field(o, tmp, tl, width, left, zero, sign);
        }
        return;
    }

    /* %e, %E, %g, %G */
    {
        int p = prec;
        int isg = (conv == 'g' || conv == 'G');
        int upper = (conv == 'E' || conv == 'G');
        int idx = -1;
        int e10;
        char sd[16];
        char out[160];
        int ol = 0;
        int need, guard;
        if (isg) {
            if (p == 0)
                p = 1;
        }
        /* find first nonzero digit in num */
        for (i = 0; i < nlen; i++) {
            if (num[i] != '0') {
                idx = i;
                break;
            }
        }
        if (idx < 0) {
            /* zero */
            if (isg) {
                char z[4];
                z[0] = '0'; z[1] = 0;
                rv_emit_field(o, z, 1, width, left, 0, sign);
            } else {
                int ol2 = 0;
                out[ol2++] = '0';
                if (p > 0) {
                    out[ol2++] = '.';
                    for (i = 0; i < p; i++) out[ol2++] = '0';
                }
                out[ol2++] = upper ? 'E' : 'e';
                out[ol2++] = '+';
                out[ol2++] = '0';
                out[ol2++] = '0';
                out[ol2] = 0;
                rv_emit_field(o, out, ol2, width, left, zero, sign);
            }
            return;
        }
        e10 = intlen - 1 - idx;
        need = isg ? p : p + 1;
        for (i = 0; i < need; i++) {
            int k = idx + i;
            sd[i] = (k < nlen) ? num[k] : '0';
        }
        guard = (idx + need < nlen) ? (num[idx + need] >= '5') : 0;
        if (guard) {
            i = need - 1;
            while (i >= 0) {
                if (sd[i] < '9') {
                    sd[i]++;
                    break;
                }
                sd[i] = '0';
                i--;
            }
            if (i < 0) {
                sd[0] = '1';
                for (i = 1; i < need; i++) sd[i] = '0';
                e10++;
            }
        }
        /* Determine style */
        {
            int use_e = !isg || (e10 < -4 || e10 >= p);
            if (isg && use_e)
                p = p - 1; /* e-style has p digits after decimal for g */
            if (use_e) {
                out[ol++] = sd[0];
                if (p > 0) {
                    out[ol++] = '.';
                    for (i = 1; i <= p; i++)
                        out[ol++] = sd[i];
                }
                out[ol++] = upper ? 'E' : 'e';
                out[ol++] = e10 < 0 ? '-' : '+';
                {
                    int ae = e10 < 0 ? -e10 : e10;
                    if (ae >= 100) {
                        out[ol++] = (char)('0' + (ae / 100) % 10);
                        out[ol++] = (char)('0' + (ae / 10) % 10);
                        out[ol++] = (char)('0' + ae % 10);
                    } else {
                        out[ol++] = (char)('0' + ae / 10);
                        out[ol++] = (char)('0' + ae % 10);
                    }
                }
                if (isg) {
                    int end = 0;
                    int exp_pos;
                    while (out[end] != (upper ? 'E' : 'e')) end++;
                    exp_pos = end;
                    while (end > 0 && out[end - 1] == '0') end--;
                    if (end > 0 && out[end - 1] == '.') end--;
                    /* remove mantissa trailing zeros before exponent */
                    for (i = 0; i < ol - exp_pos; i++)
                        out[end + i] = out[exp_pos + i];
                    ol = end + (ol - exp_pos);
                }
                out[ol] = 0;
                rv_emit_field(o, out, ol, width, left, zero, sign);
            } else {
                int dec = p - 1 - e10; /* digits after decimal */
                if (dec < 0) dec = 0;
                if (e10 >= 0) {
                    for (i = 0; i <= e10 && i < need; i++)
                        out[ol++] = sd[i];
                    for (i = i; i <= e10; i++)
                        out[ol++] = '0';
                    if (dec > 0) {
                        out[ol++] = '.';
                        for (i = 0; i < dec; i++) {
                            int k = e10 + 1 + i;
                            out[ol++] = (k < need) ? sd[k] : '0';
                        }
                    }
                } else {
                    out[ol++] = '0';
                    out[ol++] = '.';
                    for (i = 0; i < -e10 - 1; i++)
                        out[ol++] = '0';
                    for (i = 0; i < need; i++)
                        out[ol++] = sd[i];
                }
                if (isg) {
                    int end = ol;
                    while (end > 0 && out[end - 1] == '0') end--;
                    if (end > 0 && out[end - 1] == '.') end--;
                    ol = end;
                }
                out[ol] = 0;
                rv_emit_field(o, out, ol, width, left, zero, sign);
            }
        }
    }
}

static int rv_vfmt(struct rv_out *o, const char *fmt, const int *args, int nargs)
{
    int ai = 0;
    const char *p = fmt;
    while (*p) {
        int left = 0, zero = 0, plus = 0, space = 0;
        int width = 0, prec = -1;
        char conv;
        if (*p != '%') {
            rv_outc(o, *p++);
            continue;
        }
        p++;
        for (;;) {
            if (*p == '-') { left = 1; p++; }
            else if (*p == '0') { zero = 1; p++; }
            else if (*p == '+') { plus = 1; p++; }
            else if (*p == ' ') { space = 1; p++; }
            else if (*p == '#') { p++; }
            else break;
        }
        if (*p >= '0' && *p <= '9') {
            while (*p >= '0' && *p <= '9') {
                width = width * 10 + (*p - '0');
                p++;
            }
        }
        if (*p == '.') {
            p++;
            prec = 0;
            while (*p >= '0' && *p <= '9') {
                prec = prec * 10 + (*p - '0');
                p++;
            }
        }
        while (*p == 'l' || *p == 'h' || *p == 'z' || *p == 't' || *p == 'j')
            p++;
        conv = *p;
        if (!conv)
            break;
        p++;
        if (conv == '%') {
            rv_outc(o, '%');
            continue;
        }
        if (conv == 'c') {
            int v = ai < nargs ? args[ai++] : 0;
            char ch = (char)v;
            rv_emit_field(o, &ch, 1, width, left, 0, 0);
            continue;
        }
        if (conv == 's') {
            const char *s = (const char *)(ai < nargs ? (unsigned int)args[ai++] : 0);
            int len = s ? (int)strlen(s) : 6;
            if (!s)
                s = "(null)";
            if (prec >= 0 && prec < len)
                len = prec;
            rv_emit_field(o, s, len, width, left, 0, 0);
            continue;
        }
        if (conv == 'd' || conv == 'i') {
            int v = ai < nargs ? args[ai++] : 0;
            unsigned int uv;
            char neg = 0;
            char buf[16];
            int len;
            if (v < 0) {
                neg = 1;
                uv = 0u - (unsigned int)v;
                if (v == (int)0x80000000) uv = 0x80000000u;
            } else
                uv = (unsigned int)v;
            len = rv_utoa_base(buf, uv, 10, 0);
            if (prec > len) {
                int padz = prec - len;
                char tmp[32];
                int k;
                for (k = 0; k < padz; k++) tmp[k] = '0';
                for (k = 0; k < len; k++) tmp[padz + k] = buf[k];
                for (k = 0; k < padz + len; k++) buf[k] = tmp[k];
                len = padz + len;
                (void)neg;
            }
            rv_emit_field(o, buf, len, width, left, zero && prec < 0,
                          neg ? '-' : (plus ? '+' : (space ? ' ' : 0)));
            continue;
        }
        if (conv == 'u' || conv == 'x' || conv == 'X' || conv == 'o') {
            unsigned int uv = (unsigned int)(ai < nargs ? args[ai++] : 0);
            char buf[16];
            int len = rv_utoa_base(buf, uv, conv == 'o' ? 8 : (conv == 'u' ? 10 : 16),
                                   conv == 'X');
            if (prec > len) {
                char tmp[32];
                int k;
                int padz = prec - len;
                for (k = 0; k < padz; k++) tmp[k] = '0';
                for (k = 0; k < len; k++) tmp[padz + k] = buf[k];
                for (k = 0; k < padz + len; k++) buf[k] = tmp[k];
                len = padz + len;
            }
            rv_emit_field(o, buf, len, width, left, zero && prec < 0, 0);
            continue;
        }
        if (conv == 'f' || conv == 'F' || conv == 'e' || conv == 'E' ||
            conv == 'g' || conv == 'G') {
            unsigned int bits = (unsigned int)(ai < nargs ? args[ai++] : 0);
            rv_fmt_float(o, bits, prec, conv, width, left, zero, plus, space);
            continue;
        }
        rv_outc(o, '%');
        if (conv) rv_outc(o, conv);
    }
    return o->pos;
}

int __rv_printf(const char *fmt, int a1, int a2, int a3, int a4, int a5, int a6, int a7,
                int a8, int a9)
{
    int args[9];
    struct rv_out o;
    args[0] = a1; args[1] = a2; args[2] = a3; args[3] = a4;
    args[4] = a5; args[5] = a6; args[6] = a7;
    args[7] = a8; args[8] = a9;
    o.buf = 0; o.cap = 0; o.pos = 0; o.fd = 1; o.tn = 0;
    rv_vfmt(&o, fmt, args, 9);
    rv_flush(&o);
    return o.pos;
}

int __rv_sprintf(char *buf, const char *fmt, int a1, int a2, int a3, int a4, int a5, int a6)
{
    int args[6];
    struct rv_out o;
    args[0] = a1; args[1] = a2; args[2] = a3; args[3] = a4; args[4] = a5; args[5] = a6;
    o.buf = buf; o.cap = 0x7fffffff; o.pos = 0; o.fd = -1; o.tn = 0;
    rv_vfmt(&o, fmt, args, 6);
    buf[o.pos] = 0;
    return o.pos;
}

int __rv_sscanf(const char *str, const char *fmt, int a1, int a2, int a3, int a4, int a5, int a6)
{
    int args[6];
    const char *s = str;
    const char *p = fmt;
    int ai = 0, count = 0;
    args[0] = a1; args[1] = a2; args[2] = a3; args[3] = a4; args[4] = a5; args[5] = a6;
    while (*p) {
        if (*p == ' ' || *p == '\t' || *p == '\n') {
            while (*s == ' ' || *s == '\t' || *s == '\n' || *s == '\r' || *s == '\v' || *s == '\f')
                s++;
            p++;
            continue;
        }
        if (*p != '%') {
            if (*s != *p)
                break;
            s++;
            p++;
            continue;
        }
        p++;
        if (*p == '%') {
            if (*s != '%') break;
            s++; p++;
            continue;
        }
        while (*p == 'l' || *p == 'h') p++;
        if (*p == 'd' || *p == 'i' || *p == 'u') {
            int neg = 0;
            unsigned int v = 0;
            int any = 0;
            while (*s == ' ' || *s == '\t' || *s == '\n' || *s == '\r' || *s == '\v' || *s == '\f')
                s++;
            if (*s == '-') { neg = 1; s++; }
            else if (*s == '+') s++;
            while (*s >= '0' && *s <= '9') {
                v = v * 10u + (unsigned int)(*s - '0');
                any = 1;
                s++;
            }
            if (!any)
                break;
            if (ai < 6) {
                int *dst = (int *)(unsigned int)args[ai++];
                *dst = (int)(neg ? 0u - v : v);
                count++;
            }
            p++;
            continue;
        }
        break;
    }
    return count;
}

/* silence unused-function diagnostics if a program includes only part of
 * this file; the linker also discards unused sections. */
static void rv_unused_keep(void)
{
    (void)rv_unused_keep;
}
