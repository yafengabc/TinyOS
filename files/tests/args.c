/* Command-line arguments through the standard main(argc, argv) form:
 * argv[1..] must arrive as string values (usable with strcmp/printf/natives). */
int main(int argc, char **argv) {
    int i;
    int longmode = 0;

    for (i = 1; i < argc; i = i + 1) {
        printf("arg=%s\n", argv[i]);
        if (strcmp(argv[i], "-l") == 0)
            longmode = 1;
    }
    printf("argc=%d\n", argc);
    if (longmode)
        printf("LONG\n");
    return 0;
}
