int data[64];

int main(void) {
    int i;
    int j;
    unsigned crc;
    i = 0;
    while (i < 64) {
        data[i] = (i * 37 + 5) & 255;
        i++;
    }
    crc = 4294967295u;
    i = 0;
    while (i < 64) {
        crc ^= data[i];
        j = 0;
        while (j < 8) {
            if (crc & 1u) crc = (crc >> 1) ^ 3988292384u;
            else crc >>= 1;
            j++;
        }
        i++;
    }
    return ~crc;
}

