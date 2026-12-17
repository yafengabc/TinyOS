/* cp - copy files.
 *
 *   cp <src>... <dst>
 *
 * If <dst> is an existing directory (with or without a trailing slash), each
 * source is copied to <dst>/<basename(src)>.  A single source may also be
 * copied to a new destination path.  create() truncates dst, so copying a
 * file onto itself would destroy it; that case is refused.
 */
#include "lib.h"

static int is_dir(const char *path)
{
    struct stat st;

    return stat(path, &st) == 0 && st.type == TOS_FTYPE_DIR;
}

static int ends_slash(const char *path)
{
    size_t n = strlen(path);

    return n > 0 && path[n - 1] == '/';
}

/* out = dir + "/" + basename(src), with trailing slashes on src ignored. */
static int join_into_dir(char *out, int cap, const char *dir, const char *src)
{
    size_t end = strlen(src);
    size_t base;
    size_t dlen = strlen(dir);
    int sep;
    size_t blen;

    while (end > 0 && src[end - 1] == '/')
        end--;
    base = end;
    while (base > 0 && src[base - 1] != '/')
        base--;
    if (base == end)
        return -1;              /* no basename */
    blen = end - base;
    sep = (dlen > 0 && dir[dlen - 1] == '/') ? 0 : 1;
    if (dlen + (size_t)sep + blen + 1 > (size_t)cap)
        return -1;
    memcpy(out, dir, dlen);
    if (sep)
        out[dlen++] = '/';
    memcpy(out + dlen, src + base, blen);
    out[dlen + blen] = '\0';
    return 0;
}

static int copy_one(const char *src, const char *dst)
{
    char buf[256];
    struct stat st;
    int in, out, n, rc = 0;

    if (stat(src, &st) < 0) {
        printf("cp: %s: no such file\n", src);
        return 1;
    }
    if (st.type == TOS_FTYPE_DIR) {
        printf("cp: %s: is a directory\n", src);
        return 1;
    }
    if (!strcmp(src, dst)) {
        printf("cp: %s and %s are the same file\n", src, dst);
        return 1;
    }
    in = open(src);
    if (in < 0) {
        printf("cp: %s: no such file\n", src);
        return 1;
    }
    out = create(dst);
    if (out < 0) {
        printf("cp: %s: cannot create\n", dst);
        close(in);
        return 1;
    }
    while ((n = read(in, buf, sizeof buf)) > 0) {
        if (write_all(out, buf, n) != n) {
            printf("cp: %s: write error\n", dst);
            rc = 1;
            break;
        }
    }
    if (n < 0) {
        printf("cp: %s: read error\n", src);
        rc = 1;
    }
    close(in);
    close(out);
    return rc;
}

int applet_cp(int argc, char **argv)
{
    const char *dst;
    int dst_dir, nsrc, rc = 0;

    if (argc < 3) {
        puts("usage: cp <src>... <dst>\n");
        return 2;
    }
    dst = argv[argc - 1];
    dst_dir = is_dir(dst);
    nsrc = argc - 2;
    if (!dst_dir && ends_slash(dst)) {
        printf("cp: %s: no such directory\n", dst);
        return 1;
    }
    if (nsrc > 1 && !dst_dir) {
        printf("cp: target %s is not a directory\n", dst);
        return 1;
    }
    for (int i = 1; i <= nsrc; i++) {
        char target[TOS_PATH_MAX];
        const char *to = dst;

        if (dst_dir) {
            if (join_into_dir(target, (int)sizeof target, dst, argv[i]) < 0) {
                printf("cp: %s: target path too long\n", argv[i]);
                rc = 1;
                continue;
            }
            to = target;
        }
        if (copy_one(argv[i], to))
            rc = 1;
    }
    return rc;
}
