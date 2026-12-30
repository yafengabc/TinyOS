/* Command-line arguments through the argc()/argv(i) builtins, for programs
 * that keep a zero-argument main(). */
int main() {
    int i;
    int longmode = 0;

    for (i = 1; i < argc(); i = i + 1) {
        printf("arg=%s\n", argv(i));
        if (strcmp(argv(i), "-l") == 0)
            longmode = 1;
    }
    printf("argc=%d\n", argc());
    if (longmode)
        printf("LONG\n");
    return 0;
}
