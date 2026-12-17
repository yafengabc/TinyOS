#include "lib.h"
#include "tools/applets.h"

/* Lists one directory level: no heap, no deep chain.  4 KiB, no grow. */
TOS_STACK(4 * 1024);

/* One entry in long form: a type letter, the name (with a trailing slash for
 * directories), padded out to a fixed column, then the size, or "<dir>" /
 * "<dev>" for things that have no byte count.  printf has no %Ns, so the
 * padding is done by hand. */
static void print_entry(const char *name, struct stat *st)
{
    int isdir = (st->type == TOS_FTYPE_DIR);
    int ischr = (st->type == TOS_FTYPE_CHR);
    char kind = isdir ? 'd' : (ischr ? 'c' : '-');
    int disp  = (int)strlen(name) + (isdir ? 1 : 0);

    printf("%c  %s%s", kind, name, isdir ? "/" : "");
    for (int p = disp; p < 24; p++)
        putchar(' ');

    if (isdir)
        printf("  <dir>\n");
    else if (ischr)
        printf("  <dev>\n");
    else
        printf("  %u bytes\n", st->size);
}

/* Default form: names run together, two spaces apart, wrapped at 78 columns.
 * `column` is the current line length; a program runs once, so a static is
 * enough. */
static int column;

static void print_name(const char *name, int isdir)
{
    int len = (int)strlen(name) + (isdir ? 1 : 0);

    if (column != 0 && column + 2 + len > 78) {
        putchar('\n');
        column = 0;
    }
    if (column != 0) {
        putchar(' ');
        putchar(' ');
        column += 2;
    }
    printf("%s%s", name, isdir ? "/" : "");
    column += len;
}

/* The small commands are applets in /bin/tools; the long listing shows
 * them as aliases so `ls -l /bin` still answers "where is du".  This is
 * only printed when the listed directory really is /bin. */
static void print_applets(void)
{
    static const char *const applets[] = {
#define APPLET_NAME(n) #n,
        TOS_APPLETS(APPLET_NAME)
#undef APPLET_NAME
        NULL
    };

    for (int i = 0; applets[i]; i++)
        printf("l  %s -> tools\n", applets[i]);
}

/* List one directory after chdir()ing into it.  The caller restores the cwd. */
static int list_dir(const char *target, int long_mode)
{
    char name[TOS_PATH_MAX];
    char cwd[TOS_PATH_MAX];
    struct stat es;
    int rc = 0;

    if (chdir(target) < 0) {
        puts("ls: cannot access ");
        puts(target);
        puts("\n");
        return 1;
    }

    if (!long_mode)
        column = 0;
    for (int i = 0;; i++) {
        int n = readdir_index(i, name, sizeof(name));
        if (n <= 0)
            break;
        if (stat(name, &es) != 0)
            continue;
        if (long_mode)
            print_entry(name, &es);
        else
            print_name(name, es.type == TOS_FTYPE_DIR);
    }
    if (!long_mode && column != 0) {
        putchar('\n');
        column = 0;
    }
    if (long_mode && getcwd(cwd, sizeof cwd) > 0 && !strcmp(cwd, "/bin"))
        print_applets();
    return rc;
}

/* `ls [-l] [target...]`: no target lists the current directory.  Each target
 * is listed in argument order: a regular file prints its own name, a
 * directory prints its entries.  `-l` selects the long form and may be
 * combined with `-a` (accepted for scripts; this filesystem has no dot
 * entries to hide). */
int main(int argc, char **argv)
{
    int long_mode = 0;
    int i = 1;
    int rc = 0, printed = 0;
    char cwd[TOS_PATH_MAX];

    for (; i < argc; i++) {
        if (argv[i][0] != '-' || argv[i][1] == '\0')
            break;
        if (!strcmp(argv[i], "--")) {
            i++;
            break;
        }
        for (const char *o = argv[i] + 1; *o; o++) {
            if (*o == 'l') {
                long_mode = 1;
            } else if (*o == 'a') {
                /* accepted; no dot entries exist in this filesystem */
            } else {
                printf("ls: unknown option -%c\n", *o);
                return 1;
            }
        }
    }

    if (getcwd(cwd, sizeof cwd) <= 0)
        strcpy(cwd, "/");

    int ntargets = argc - i;
    int default_target = ntargets == 0;
    if (default_target)
        ntargets = 1;

    for (int k = 0; k < ntargets; k++) {
        const char *target = default_target ? "." : argv[i + k];
        struct stat st;

        if (stat(target, &st) != 0) {
            puts("ls: cannot access ");
            puts(target);
            puts("\n");
            rc = 1;
            continue;
        }
        if (st.type != TOS_FTYPE_DIR) {
            if (long_mode) {
                print_entry(target, &st);
            } else {
                print_name(target, 0);
                putchar('\n');
                column = 0;
            }
            printed = 1;
            continue;
        }
        if (ntargets > 1) {
            if (printed)
                putchar('\n');
            printf("%s:\n", target);
            printed = 1;
        }
        if (list_dir(target, long_mode) != 0)
            rc = 1;
        if (chdir(cwd) < 0)
            return 1;
    }
    return rc;
}
