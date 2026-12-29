int spill(int n) {
    int a0 = n + 1;
    int a1 = n + 2;
    int a2 = n + 3;
    int a3 = n + 4;
    int a4 = n + 5;
    int a5 = n + 6;
    int a6 = n + 7;
    int a7 = n + 8;
    int a8 = n + 9;
    int a9 = n + 10;
    int a10 = n + 11;
    int a11 = n + 12;
    int a12 = n + 13;
    int a13 = n + 14;
    int a14 = n + 15;
    int a15 = n + 16;
    int a16 = n + 17;
    int a17 = n + 18;
    int s;
    s = a0 * 3 + a1 * 5 + a2 * 7 + a3 * 11;
    s = s + a4 * 13 + a5 * 17 + a6 * 19 + a7 * 23;
    s = s + a8 * 29 + a9 * 31 + a10 * 37 + a11 * 41;
    s = s + a12 * 43 + a13 * 47 + a14 * 53 + a15 * 59;
    s = s + a16 * 61 + a17 * 67;
    return s;
}

int main(void) {
    int t;
    int i;
    t = 0;
    for (i = 0; i < 11; i++) t += spill(i) & 4095;
    return t;
}
