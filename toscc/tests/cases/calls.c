int g;

int sum8(int a, int b, int c, int d, int e, int f, int h, int i);

int gcd(int a, int b) {
    while (b) {
        int t;
        t = a % b;
        a = b;
        b = t;
    }
    return a;
}

int sum8(int a, int b, int c, int d, int e, int f, int h, int i) {
    return a + b + c + d + e + f + h + i;
}

void addg(int v) {
    g += v;
}

int main(void) {
    g = 5;
    addg(7);
    addg(g);
    return sum8(1, 2, 3, 4, 5, 6, 7, 8) * 10 + gcd(1071, 462) + g;
}
