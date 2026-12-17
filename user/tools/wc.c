#include "lib.h"

/* wc - count lines, words and bytes.
 *
 *   wc [-lwc] [file...]
 *
 * With no file it reads fd 0 until EOF, which is what makes it useful at the
 * end of a pipeline: `cat readme.txt | wc -l`.  -l, -w and -c select lines,
 * words and bytes; with none selected all three are printed.  With arguments
 * it opens each file itself, and reports a total when there is more than one.
 */

struct counts {
    unsigned int lines;
    unsigned int words;
    unsigned int bytes;
};

static int count_fd(int fd, struct counts *c)
{
    char buf[128];
    int n;
    int in_word = 0;

    c->lines = c->words = c->bytes = 0;

    while ((n = read(fd, buf, sizeof(buf))) > 0) {
        for (int i = 0; i < n; i++) {
            char ch = buf[i];

            c->bytes++;
            if (ch == '\n')
                c->lines++;
            if (ch == ' ' || ch == '\t' || ch == '\n' || ch == '\r') {
                in_word = 0;
            } else if (!in_word) {
                in_word = 1;
                c->words++;
            }
        }
    }
    return n < 0 ? -1 : 0;
}

static void report(const char *name, const struct counts *c,
                   int show_lines, int show_words, int show_bytes)
{
    int first = 1;

    if (show_lines) {
        printf("%d", (int)c->lines);
        first = 0;
    }
    if (show_words) {
        if (!first)
            putchar(' ');
        printf("%d", (int)c->words);
        first = 0;
    }
    if (show_bytes) {
        if (!first)
            putchar(' ');
        printf("%d", (int)c->bytes);
    }
    if (name) {
        putchar(' ');
        puts(name);
    }
    putchar('\n');
}

int applet_wc(int argc, char **argv)
{
    int show_lines = 0, show_words = 0, show_bytes = 0;
    struct counts c, total;
    int i = 1, nfiles, rc = 0;

    for (; i < argc; i++) {
        const char *a = argv[i];

        if (a[0] != '-' || a[1] == '\0')
            break;
        if (!strcmp(a, "--")) {
            i++;
            break;
        }
        for (const char *o = a + 1; *o; o++) {
            switch (*o) {
            case 'l': show_lines = 1; break;
            case 'w': show_words = 1; break;
            case 'c': show_bytes = 1; break;
            default:
                printf("wc: unknown option -%c\n", *o);
                return 2;
            }
        }
    }
    if (!show_lines && !show_words && !show_bytes)
        show_lines = show_words = show_bytes = 1;

    nfiles = argc - i;
    if (nfiles == 0) {
        if (count_fd(0, &c) < 0) {
            puts("wc: read error\n");
            return 1;
        }
        report(0, &c, show_lines, show_words, show_bytes);
        return 0;
    }

    total.lines = total.words = total.bytes = 0;
    for (; i < argc; i++) {
        int fd = open(argv[i]);

        if (fd < 0) {
            printf("wc: %s: no such file\n", argv[i]);
            rc = 1;
            continue;
        }
        if (count_fd(fd, &c) < 0) {
            printf("wc: %s: read error\n", argv[i]);
            rc = 1;
        } else {
            report(argv[i], &c, show_lines, show_words, show_bytes);
            total.lines += c.lines;
            total.words += c.words;
            total.bytes += c.bytes;
        }
        close(fd);
    }

    if (nfiles > 1)
        report("total", &total, show_lines, show_words, show_bytes);
    return rc;
}
