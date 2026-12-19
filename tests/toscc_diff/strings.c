#include "lib.h"

/* String and memory library calls plus printf/snprintf formatting.  The
 * runtime C is compiled by the same compiler as the test, so this exercises
 * both generated code and the small libc's pointer loops. */

static int fold(int h, unsigned int v)
{
    return (int)((unsigned int)h * 131u + v);
}

static int fold_str(int h, const char *s)
{
    while (*s)
        h = fold(h, (unsigned int)(unsigned char)*s++);
    return h;
}

int main(void)
{
    char buf[64];
    char dst[32];
    char ov[32];
    const char *text = "alpha,beta,gamma,delta";
    const char *p;
    char *q;
    int h = 0;
    int i;
    int n;

    h = fold(h, (unsigned int)strlen(""));
    h = fold(h, (unsigned int)strlen("a"));
    h = fold(h, (unsigned int)strlen(text));
    h = fold(h, (unsigned int)strcmp("abc", "abc"));
    h = fold(h, (unsigned int)(strcmp("abc", "abd") < 0));
    h = fold(h, (unsigned int)(strcmp("abd", "abc") > 0));
    h = fold(h, (unsigned int)(strcmp("ab", "abc") < 0));
    h = fold(h, (unsigned int)strncmp("abcdef", "abcxyz", 3));
    h = fold(h, (unsigned int)(strncmp("abcdef", "abcxyz", 4) < 0));
    printf("strcmp %d\n", h);

    h = 0;
    memcpy(ov, "0123456789abcdef0123456789abcdef", 33);
    h = fold_str(h, ov);
    memmove(ov + 4, ov, 20);
    h = fold_str(h, ov);
    memmove(ov, ov + 8, 16);
    h = fold_str(h, ov);
    memset(ov + 16, 'X', 8);
    ov[24] = '\0';
    h = fold_str(h, ov);
    memcpy(dst, "short", 6);
    memcpy(dst + 5, "tail", 5);
    h = fold_str(h, dst);
    h = fold(h, (unsigned int)memcmp("abc", "abd", 3));
    h = fold(h, (unsigned int)(memcmp("abcd", "abce", 4) < 0));
    h = fold(h, (unsigned int)memcmp("abc", "abc", 3));
    h = fold(h, (unsigned int)memcmp("\xff", "\x01", 1));
    printf("memory %d\n", h);

    h = 0;
    strcpy(dst, "hello world");
    h = fold_str(h, dst);
    strncpy(dst, "abcdef", 3);
    dst[3] = '\0';
    h = fold_str(h, dst);
    p = strchr(text, ',');
    h = fold(h, (unsigned int)(p ? strlen(p) : 99));
    p = strrchr(text, ',');
    h = fold(h, (unsigned int)(p ? (p - text) : 99));
    h = fold(h, (unsigned int)strspn("aaabbbcc", "ab"));
    h = fold(h, (unsigned int)strcspn("aaabbbcc", "bc"));
    p = strstr(text, "gamma");
    h = fold(h, (unsigned int)(p ? (p - text) : 99));
    h = fold(h, (unsigned int)(strstr(text, "omega") == 0));
    p = "beta";
    h = fold(h, (unsigned int)(strstr(text, p) ? (strstr(text, p) - text) : 99));
    printf("strings %d\n", h);

    h = 0;
    h = fold(h, (unsigned int)atoi("0"));
    h = fold(h, (unsigned int)atoi("12345"));
    h = fold(h, (unsigned int)atoi("-9876"));
    h = fold(h, (unsigned int)atoi("+42"));
    h = fold(h, (unsigned int)atoi("  2147483xyz"));
    printf("atoi %d\n", h);

    h = 0;
    printf("fmt1 %d %5d %05d %u %x %5x %c %s %%\n",
           -12, 34, 56, 4000000000u, 0xbeefu, 0x1au, 'Q', "ok");
    n = snprintf(buf, sizeof(buf), "%d/%u/%x/%s/%c/%d/%u",
                 -2147483647 - 1, 0xffffffffu, 0x1234abcd, "wrap", 'z',
                 987654, 12345678u);
    printf("fmt2 n=%d s=%s\n", n, buf);
    n = snprintf(buf, 8, "abcdefghij%d", 42);
    printf("fmt3 n=%d s=%s\n", n, buf);
    n = snprintf(buf, 1, "xyz");
    buf[1] = 'A';
    printf("fmt4 n=%d len=%d\n", n, (int)strlen(buf));
    for (i = 0; i < 3; i++)
        snprintf(buf + i * 3, 3, "%02d", i + 4);
    buf[9] = '\0';
    printf("fmt5 %s\n", buf);
    printf("fmt6 %d\n", h);
    return 0;
}
