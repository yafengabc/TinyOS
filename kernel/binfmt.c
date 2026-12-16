#include "binfmt.h"
#include "console.h"
#include "ramdisk.h"
#include "string.h"

/* #!script: one interpreter path and an optional single argument (the rest
 * of the line, trimmed), as on Unix.  The line must fit BINFMT_LINE_MAX;
 * a longer first line is reported as malformed instead of being silently
 * truncated. */
static int probe_script(const uint8_t *head, int len, int more,
                        struct binfmt_req *out)
{
    int end = -1;

    if (len < 2 || head[0] != '#' || head[1] != '!')
        return 0;
    for (int i = 2; i < len; i++) {
        if (head[i] == '\n' || head[i] == '\r') {
            end = i;
            break;
        }
    }
    if (end < 0) {
        if (more)
            return -1;              /* no newline in the prefix window */
        end = len;
    }

    int i = 2;
    while (i < end && (head[i] == ' ' || head[i] == '\t'))
        i++;
    int p = 0;
    while (i < end && head[i] != ' ' && head[i] != '\t') {
        if (p >= (int)sizeof(out->interp) - 1)
            return -1;
        out->interp[p++] = (char)head[i++];
    }
    if (p == 0)
        return -1;
    out->interp[p] = '\0';
    out->has_arg = 0;
    out->arg[0] = '\0';

    while (i < end && (head[i] == ' ' || head[i] == '\t'))
        i++;
    if (i < end) {
        int a = 0;
        while (i < end) {
            if (a >= (int)sizeof(out->arg) - 1)
                return -1;
            out->arg[a++] = (char)head[i++];
        }
        while (a > 0 && (out->arg[a - 1] == ' ' ||
                         out->arg[a - 1] == '\t'))
            a--;
        if (a > 0) {
            out->arg[a] = '\0';
            out->has_arg = 1;
        } else {
            out->arg[0] = '\0';
        }
    }
    return 1;
}

/* RIR8 images are interpreter artifacts, not kernel loadable images.  The
 * magic is the same one csc writes and rcc/rvm accept. */
static int probe_rir8(const uint8_t *head, int len, int more,
                      struct binfmt_req *out)
{
    (void)more;
    if (len < 4 || head[0] != 'R' || head[1] != 'I' ||
        head[2] != 'R' || head[3] != '8')
        return 0;
    memcpy(out->interp, "/bin/rvm", 9);
    out->arg[0] = '\0';
    out->has_arg = 0;
    return 1;
}

static const struct binfmt binfmts[] = {
    { "script", probe_script, "shebang #! interpreter [arg]", 1 },
    { "rir8",   probe_rir8,   "RIR8 magic -> /bin/rvm",        1 },
};

int binfmt_probe(const char *path, struct binfmt_req *out)
{
    uint8_t head[BINFMT_LINE_MAX];
    uint32_t size = 0;
    uint8_t type = 0;
    int h, n;

    if (ramdisk_stat(path, &size, &type) != 0 || type != TOS_FTYPE_REG)
        return 0;
    h = ramdisk_open(path);
    if (h < 0)
        return 0;
    n = ramdisk_read(h, head, sizeof(head));
    ramdisk_close(h);
    if (n <= 0)
        return 0;
    for (unsigned i = 0; i < sizeof(binfmts) / sizeof(binfmts[0]); i++) {
        int rc = binfmts[i].probe(head, n, size > (uint32_t)n, out);
        if (rc != 0)
            return rc;
    }
    return 0;
}

uint32_t binfmt_text(char *buf, uint32_t cap)
{
    uint32_t off;
    int n;

    if (!buf || cap < 32)
        return 0;
    n = ksnprintf(buf, cap, "binfmt ver note\n");
    if (n < 0)
        return 0;
    off = (uint32_t)n;
    for (unsigned i = 0; i < sizeof(binfmts) / sizeof(binfmts[0]); i++) {
        n = ksnprintf(buf + off, cap - off, "%s %u %s\n",
                      binfmts[i].name, (unsigned)binfmts[i].version,
                      binfmts[i].note);
        if (n < 0)
            break;
        off += (uint32_t)n;
        if (off >= cap - 1)
            break;
    }
    return off;
}
