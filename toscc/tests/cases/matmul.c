int A[64];
int B[64];
int C[64];

int main(void) {
    int i;
    int j;
    int k;
    int s;
    i = 0;
    while (i < 64) {
        A[i] = i * 7 + 3;
        B[i] = i * 5 + 11;
        C[i] = 0;
        i = i + 1;
    }
    i = 0;
    while (i < 8) {
        j = 0;
        while (j < 8) {
            s = 0;
            k = 0;
            while (k < 8) {
                s += A[i * 8 + k] * B[k * 8 + j];
                k++;
            }
            C[i * 8 + j] = s;
            j++;
        }
        i++;
    }
    s = 0;
    i = 0;
    while (i < 64) {
        s += C[i] * (i + 1);
        i++;
    }
    return s;
}
