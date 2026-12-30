/* 600 global words: over the old 512-word rvm window, now inside the
 * 1024-word window. */
int a[300];
int b[300];

int main() {
    a[0] = 1;
    b[0] = 2;
    print(a[0] + b[0]);
    return 0;
}
