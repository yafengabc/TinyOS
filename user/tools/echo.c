#include "lib.h"

int applet_echo(int argc, char **argv)
{
    int first = 1;
    int nl = 1;

    if (argc > 1 && !strcmp(argv[1], "-n")) {
        first = 2;
        nl = 0;
    }
    for (int i = first; i < argc; i++) {
        if (i > first)
            putchar(' ');
        puts(argv[i]);
    }
    if (nl)
        putchar('\n');
    return 0;
}
