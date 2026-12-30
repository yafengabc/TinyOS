int main() {
    int n = 100;
    int s = 0;
    int t = 0;
    int i;
    int j;

    for (i = 0; i < n; i = i + 1)
        s = (s + i) % 7;
    for (i = 0; i < 10; i = i + 1) {
        for (j = 0; j < n; j = j + 1)
            t = (t + j) % 7;
    }
    printf("loopbound=%d\n", s);
    printf("nested=%d\n", t);
    s = 0;
    i = 0;
    while (i < n) {
        s = (s + i) % 7;
        i = i + 1;
    }
    printf("whilebound=%d\n", s);
    return 0;
}
