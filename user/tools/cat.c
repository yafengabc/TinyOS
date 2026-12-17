/* cat - print files (or standard input) to stdout.
 *
 *   cat [file...]
 *
 * With no file it copies standard input, so it works at the end of a pipe.
 * Each named file is copied in order; a missing file reports an error and
 * the remaining files are still copied.
 */
#include "lib.h"

static int copy_fd(int fd)
{
    char buf[256];
    int n;

    while ((n = read(fd, buf, sizeof buf)) > 0)
        if (write_all(1, buf, n) != n)
            return -1;
    return n < 0 ? -1 : 0;
}

int applet_cat(int argc, char **argv)
{
    int rc = 0;

    if (argc < 2) {
        if (copy_fd(0) < 0) {
            puts("cat: read error\n");
            return 1;
        }
        return 0;
    }

    for (int i = 1; i < argc; i++) {
        int fd = open(argv[i]);

        if (fd < 0) {
            printf("cat: %s: no such file\n", argv[i]);
            rc = 1;
            continue;
        }
        if (copy_fd(fd) < 0) {
            printf("cat: %s: read error\n", argv[i]);
            rc = 1;
        }
        close(fd);
    }
    return rc;
}
