/* A more substantial rv32c example: SHA-256 compression over eight generated
 * blocks, plus a checksummed digest. It exercises unsigned arithmetic,
 * variable shifts, nested loops, array indexing, functions and local spills.
 * Fits the current C subset (no pointers/structs/char/switch).
 */
unsigned K[64];
unsigned W[64];
unsigned H[8];

unsigned rotr(unsigned x, unsigned n) {
    return (x >> n) | (x << (32u - n));
}

void init_k(void) {
    K[0] = 0x428a2f98u;  K[1] = 0x71374491u;  K[2] = 0xb5c0fbcfu;  K[3] = 0xe9b5dba5u;
    K[4] = 0x3956c25bu;  K[5] = 0x59f111f1u;  K[6] = 0x923f82a4u;  K[7] = 0xab1c5ed5u;
    K[8] = 0xd807aa98u;  K[9] = 0x12835b01u;  K[10] = 0x243185beu; K[11] = 0x550c7dc3u;
    K[12] = 0x72be5d74u; K[13] = 0x80deb1feu; K[14] = 0x9bdc06a7u; K[15] = 0xc19bf174u;
    K[16] = 0xe49b69c1u; K[17] = 0xefbe4786u; K[18] = 0x0fc19dc6u; K[19] = 0x240ca1ccu;
    K[20] = 0x2de92c6fu; K[21] = 0x4a7484aau; K[22] = 0x5cb0a9dcu; K[23] = 0x76f988dau;
    K[24] = 0x983e5152u; K[25] = 0xa831c66du; K[26] = 0xb00327c8u; K[27] = 0xbf597fc7u;
    K[28] = 0xc6e00bf3u; K[29] = 0xd5a79147u; K[30] = 0x06ca6351u; K[31] = 0x14292967u;
    K[32] = 0x27b70a85u; K[33] = 0x2e1b2138u; K[34] = 0x4d2c6dfcu; K[35] = 0x53380d13u;
    K[36] = 0x650a7354u; K[37] = 0x766a0abbu; K[38] = 0x81c2c92eu; K[39] = 0x92722c85u;
    K[40] = 0xa2bfe8a1u; K[41] = 0xa81a664bu; K[42] = 0xc24b8b70u; K[43] = 0xc76c51a3u;
    K[44] = 0xd192e819u; K[45] = 0xd6990624u; K[46] = 0xf40e3585u; K[47] = 0x106aa070u;
    K[48] = 0x19a4c116u; K[49] = 0x1e376c08u; K[50] = 0x2748774cu; K[51] = 0x34b0bcb5u;
    K[52] = 0x391c0cb3u; K[53] = 0x4ed8aa4au; K[54] = 0x5b9cca4fu; K[55] = 0x682e6ff3u;
    K[56] = 0x748f82eeu; K[57] = 0x78a5636fu; K[58] = 0x84c87814u; K[59] = 0x8cc70208u;
    K[60] = 0x90befffau; K[61] = 0xa4506cebu; K[62] = 0xbef9a3f7u; K[63] = 0xc67178f2u;
}

void init_h(void) {
    H[0] = 0x6a09e667u;
    H[1] = 0xbb67ae85u;
    H[2] = 0x3c6ef372u;
    H[3] = 0xa54ff53au;
    H[4] = 0x510e527fu;
    H[5] = 0x9b05688cu;
    H[6] = 0x1f83d9abu;
    H[7] = 0x5be0cd19u;
}

void prepare_block(unsigned seed) {
    int i;
    i = 0;
    while (i < 16) {
        W[i] = seed * 2654435761u + i * 40503u + 0x9e3779b9u;
        i++;
    }
}

void sha_block(void) {
    int i;
    unsigned a;
    unsigned b;
    unsigned c;
    unsigned d;
    unsigned e;
    unsigned f;
    unsigned g;
    unsigned h;
    unsigned s0;
    unsigned s1;
    unsigned ch;
    unsigned maj;
    unsigned t1;
    unsigned t2;

    i = 16;
    while (i < 64) {
        s0 = rotr(W[i - 15], 7u) ^ rotr(W[i - 15], 18u) ^ (W[i - 15] >> 3u);
        s1 = rotr(W[i - 2], 17u) ^ rotr(W[i - 2], 19u) ^ (W[i - 2] >> 10u);
        W[i] = W[i - 16] + s0 + W[i - 7] + s1;
        i++;
    }

    a = H[0];
    b = H[1];
    c = H[2];
    d = H[3];
    e = H[4];
    f = H[5];
    g = H[6];
    h = H[7];

    i = 0;
    while (i < 64) {
        s1 = rotr(e, 6u) ^ rotr(e, 11u) ^ rotr(e, 25u);
        ch = (e & f) ^ ((~e) & g);
        t1 = h + s1 + ch + K[i] + W[i];
        s0 = rotr(a, 2u) ^ rotr(a, 13u) ^ rotr(a, 22u);
        maj = (a & b) ^ (a & c) ^ (b & c);
        t2 = s0 + maj;
        h = g;
        g = f;
        f = e;
        e = d + t1;
        d = c;
        c = b;
        b = a;
        a = t1 + t2;
        i++;
    }

    H[0] += a;
    H[1] += b;
    H[2] += c;
    H[3] += d;
    H[4] += e;
    H[5] += f;
    H[6] += g;
    H[7] += h;
}

int main(void) {
    int blk;
    unsigned acc;
    init_k();
    init_h();
    blk = 0;
    while (blk < 8) {
        prepare_block(blk + 1);
        sha_block();
        blk++;
    }
    acc = H[0] ^ rotr(H[1], 7u) ^ rotr(H[2], 13u) ^ H[3] ^ (H[4] >> 3u) ^ (H[5] << 5u) ^ H[6] ^ H[7];
    return acc;
}
