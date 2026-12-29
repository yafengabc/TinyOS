unsigned mix(unsigned x, unsigned y) {
    unsigned z;
    z = x / y + x % y;
    z = z ^ (x >> 3);
    if (x > y) z += 1000u;
    else z -= 5u;
    return z;
}

int main(void) {
    unsigned a;
    unsigned b;
    unsigned r;
    a = 4000000000u;
    b = 7u;
    r = mix(a, b);
    r = r + (a < b ? 11u : 22u);
    r = (r << 2) | (r >> 30);
    return r;
}

