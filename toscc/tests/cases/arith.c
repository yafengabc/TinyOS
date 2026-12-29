int main(void) {
    int a;
    int b;
    int r;
    a = 37;
    b = 5;
    r = a + b * 3 - 7;
    r = r + a / b + a % b;
    r = r * 2 - (-a) / b;
    r = r ^ 0x5a;
    r = (r << 2) | (r >> 3);
    r += 11;
    r -= 3;
    r *= 3;
    r /= 2;
    r %= 1000;
    return r;
}
