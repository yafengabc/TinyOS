#include "lib.h"

/* String literals, escapes, adjacent concatenation and character arrays in
 * static, automatic and nested initialisers. */

static int fold(int h, unsigned int v)
{
    return (int)((unsigned int)h * 131u + v);
}

static const char g_joined[] = "abcdef" "ghij" "klmnop";
static const char g_escaped[] = "a\tb\nc\\d\"e\x41\102\0hidden";
static char g_rows[3][6] = { "one", "two", "four" };
static const char *g_words[] = { "alpha", "beta", "gamma", "delta" };
static char g_exact[4] = "wxyz";

static int fold_bytes(int h, const char *p, int n)
{
    int i;

    for (i = 0; i < n; i++)
        h = fold(h, (unsigned int)(unsigned char)p[i]);
    return h;
}

int main(void)
{
    int h = 0;
    int i;
    char local[16] = "hi\tthere";
    char copy[24];
    char *p;
    const char *q;

    h = fold(h, (unsigned int)sizeof(g_joined));
    h = fold_bytes(h, g_joined, (int)sizeof(g_joined));
    h = fold(h, (unsigned int)sizeof("xy" "z" "1234"));
    h = fold_bytes(h, "xy" "z" "1234", 8);
    printf("text join %d\n", h);

    h = 0;
    h = fold(h, (unsigned int)sizeof(g_escaped));
    h = fold_bytes(h, g_escaped, 10);
    h = fold(h, (unsigned int)(unsigned char)'\n');
    h = fold(h, (unsigned int)(unsigned char)'\t');
    h = fold(h, (unsigned int)(unsigned char)'\\');
    h = fold(h, (unsigned int)(unsigned char)'\'');
    h = fold(h, (unsigned int)(unsigned char)'\0');
    h = fold(h, (unsigned int)(unsigned char)'\x7f');
    h = fold(h, (unsigned int)(unsigned char)'\177');
    h = fold(h, (unsigned int)(unsigned char)'\xff');
    printf("text escape %d\n", h);

    h = 0;
    for (i = 0; i < 3; i++)
        h = fold_bytes(h, g_rows[i], 6);
    for (i = 0; i < 4; i++) {
        const char *w = g_words[i];
        int len = 0;
        while (*w) {
            len++;
            h = fold(h, (unsigned int)(unsigned char)*w++);
        }
        h = fold(h, (unsigned int)len);
    }
    h = fold_bytes(h, g_exact, 4);
    h = fold(h, (unsigned int)sizeof(g_exact));
    for (i = 0; i < 3; i++)
        h = fold_bytes(h, g_rows[i], 6);
    printf("text tables %d\n", h);

    h = 0;
    h = fold_bytes(h, local, (int)sizeof(local));
    for (i = 0; i < 16; i++)
        copy[i] = (char)(i * 9 + 3);
    copy[16] = '\0';
    p = copy;
    q = copy + 5;
    while (*p) {
        *p = (char)(*p + *q);
        p++;
        if (*q)
            q++;
        h = fold(h, (unsigned int)(unsigned char)*p);
    }
    h = fold(h, (unsigned int)(p - copy));
    h = fold(h, (unsigned int)(q - copy));
    printf("text local %d\n", h);
    return 0;
}
