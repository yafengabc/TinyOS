int a[40];

int main(void) {
    int i;
    int j;
    int key;
    int sum;
    i = 0;
    while (i < 40) {
        a[i] = (i * 37 + 11) % 101;
        i = i + 1;
    }
    i = 1;
    while (i < 40) {
        key = a[i];
        j = i - 1;
        while (j >= 0 && a[j] > key) {
            a[j + 1] = a[j];
            j = j - 1;
        }
        a[j + 1] = key;
        i = i + 1;
    }
    sum = 0;
    i = 0;
    while (i < 40) {
        sum = sum + (i + 1) * a[i];
        i = i + 1;
    }
    return sum;
}
