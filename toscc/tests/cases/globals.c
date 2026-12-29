int gi;
int ga[16];

int bump(void) {
    gi++;
    return gi;
}

int main(void) {
    int i;
    int s;
    gi = 3;
    ga[5] = 9;
    ga[5] += 4;
    s = ga[5] * 2;
    s += bump();
    s += bump() * 3;
    i = 0;
    do {
        ga[i] = i * i + gi;
        i++;
    } while (i < 16);
    i = 0;
    while (i < 16) {
        s += ga[i];
        i += 2;
    }
    gi <<= 2;
    gi >>= 1;
    gi |= 5;
    gi &= 31;
    gi ^= 9;
    return s + gi;
}
