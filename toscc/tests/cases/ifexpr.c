int g;

int bump(int v) {
    g = g + 1;
    return v;
}

int main(void) {
    int s;
    s = 0;
    g = 0;
    if (1 && 2) s = 1;
    if (0 && bump(1)) s = s + 100;
    if (0 || bump(3)) s = s + 8;
    if (1 || bump(4)) s = s + 16;
    s = s + (g == 4 ? 3 : 9);
    s = s + (s < 50 ? 7 : 11);
    if (!g) s = 999;
    if (g != 4) s = 888;
    s = s + (1 ? (0 ? 5 : 6) : 7);
    return s;
}
