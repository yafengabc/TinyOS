int main(void) {
    int i;
    int s;
    s = 0;
    for (i = 0; i < 20; i = i + 1) {
        if (i == 5) continue;
        if (i == 17) break;
        s = s + i * i;
    }
    i = 0;
    while (i < 5) {
        s = s + i;
        i = i + 1;
    }
    i = 0;
    do {
        s = s + 1;
        i = i + 1;
    } while (i < 3);
    return s;
}
