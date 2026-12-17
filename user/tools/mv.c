/* mv - rename/move files and directories.
 *
 *   mv <src>... <dst>
 *
 * If <dst> is an existing directory, each source is moved to
 * <dst>/<basename(src)>; otherwise a single source is renamed to <dst>.  The
 * kernel rename syscall updates littlefs directory entries, so a directory
 * can be renamed as a whole.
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
        return -1;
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

int applet_mv(int argc, char **argv)
{
    const char *dst;
    int dst_dir, nsrc, rc = 0;

    if (argc < 3) {
        puts("usage: mv <src>... <dst>\n");
        return 2;
    }
    dst = argv[argc - 1];
    dst_dir = is_dir(dst);
    nsrc = argc - 2;
    if (!dst_dir && ends_slash(dst)) {
        printf("mv: %s: no such directory\n", dst);
        return 1;
    }
    if (nsrc > 1 && !dst_dir) {
        printf("mv: target %s is not a directory\n", dst);
        return 1;
    }
    for (int i = 1; i <= nsrc; i++) {
        char target[TOS_PATH_MAX];
        const char *to = dst;

        if (dst_dir) {
            if (join_into_dir(target, (int)sizeof target, dst, argv[i]) < 0) {
                printf("mv: %s: target path too long\n", argv[i]);
                rc = 1;
                continue;
            }
            to = target;
        }
        if (!strcmp(argv[i], to)) {
            printf("mv: %s and %s are the same file\n", argv[i], to);
            rc = 1;
            continue;
        }
        if (rename(argv[i], to) < 0) {
            printf("mv: %s: cannot move to %s\n", argv[i], to);
            rc = 1;
        }
    }
    return rc;
}
