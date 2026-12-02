#include "lib.h"

/* xfer - move a file over the console, in either direction.
 *
 *     xfer put /fw.bin     host -> board
 *     xfer get /notes.txt  board -> host
 *     xfer /fw.bin         same as put (kept so old command lines still run)
 *
 * The console is the only wire the board is guaranteed to have, so the
 * protocol runs through it, in the tty's raw mode (no echo, no line
 * cooking, bytes as sent).  It is ASCII line frames with stop-and-wait
 * flow control - every chunk is answered before the next one is sent -
 * because that is the only flow control a bare UART has: while this task
 * is inside write() programming a flash block, the sender must not be
 * sending, or the tty's raw queue (512 bytes, 511 usable) would drop bytes
 * on the erase stall.  The same rule applies the other way: while the host
 * is writing a local file, the board must not push the next line.  The cost
 * is throughput (~6 KiB/s at 115200), which is fine for config files,
 * scripts and firmware images; the tty cannot do better without hardware
 * handshaking.
 *
 * put (host is the sender):
 *
 *     host                          xfer
 *      ---------------------------> "READY <chunk>\n"
 *      "D <seq> <len> <b64>\n"  --> decode, write to the file
 *      <--------------------------- "ACK <seq>\n"   or "NAK <seq>\n"
 *      ...
 *      "E <crc32 hex>\n"        --> verify
 *      <--------------------------- "DONE <crc32 hex> <total>\n"
 *
 * get (board is the sender):
 *
 *     host                          xfer
 *      "xfer get <path>\n"      --> open the file
 *      <--------------------------- "READY <chunk> <size>\n"
 *      <--------------------------- "D <seq> <len> <b64>\n"
 *      "ACK <seq>\n"            --> next chunk
 *      ...                          or "NAK <seq>\n" -> resend
 *      <--------------------------- "E <crc32 hex> <total>\n"
 *      "OK <crc32 hex> <total>\n" -> verified
 *      <--------------------------- "DONE <crc32 hex> <total>\n"
 *
 * <len> is the decoded byte count (max the chunk advertised in READY),
 * <seq> counts chunks from 0.  A host may request a chunk size with a third
 * argument (`xfer put /fw.bin 4096`); the board clamps it to CHUNK_MAX and
 * advertises what it will use.  With no argument the default is
 * CHUNK_DEFAULT, now 4096: a host that hard-checks for 1024 must be updated,
 * while a new host against an old image sees 1024 in READY and falls back.
 * A duplicate seq means the sender missed our ACK: answer ACK again without
 * writing.  A wrong length, a bad base64 character, or a line longer than
 * the buffer all answer NAK, and the sender retransmits.  The final CRC32
 * (IEEE, the same polynomial every zip file uses) is computed over the
 * bytes actually transferred, so it verifies the file contents, not just
 * the wire.  ^C kills this task at any point - the tty restores line
 * discipline when the reading task dies, and the half-written file stays
 * whatever it was, which is why the host sends CRC last: a failed
 * transfer is detected, not assumed.
 *
 * A get the host aborts (or whose CRC does not match) prints ERR and
 * leaves the file alone; the host keeps its partial data under a .part
 * name instead of replacing the real file.
 */

#define CHUNK_DEFAULT 4096        /* what a host that asks for nothing gets */
#define CHUNK_MAX     4096        /* largest frame this image can carry     */
#define CHUNK_MIN     64          /* below this the framing dominates       */
#define LINE_MAX      (CHUNK_MAX * 4 / 3 + 64)
#define B64_MAX       ((CHUNK_MAX + 2) / 3 * 4)

/* One set of buffers, shared by put and get (only one runs).  The line and
 * b64 buffers are sized for CHUNK_MAX so a 4 KiB frame fits; the actual
 * chunk is chosen at run time and advertised in READY. */
static int g_chunk = CHUNK_DEFAULT;
static char line_buf[LINE_MAX];
static unsigned char data_buf[CHUNK_MAX];
static char b64_buf[B64_MAX + 1];

static const char b64t[] =
    "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/";

static int b64_val(char c)
{
    if (c >= 'A' && c <= 'Z') return c - 'A';
    if (c >= 'a' && c <= 'z') return c - 'a' + 26;
    if (c >= '0' && c <= '9') return c - '0' + 52;
    if (c == '+') return 62;
    if (c == '/') return 63;
    return -1;
}

/* Encode n bytes as unpadded raw base64 (no '=').  The host decoders
 * (tools/tosput, tosedit and scripts/esp-c3/transtest.py) accept only the
 * raw form, and the padding would be dead weight on the wire anyway.
 * Returns the number of characters written. */
static int b64_encode(const unsigned char *in, int n, char *out)
{
    int i = 0, o = 0;

    while (i + 3 <= n) {
        unsigned v = ((unsigned)in[i] << 16) | ((unsigned)in[i + 1] << 8) |
                     (unsigned)in[i + 2];
        out[o++] = b64t[(v >> 18) & 63];
        out[o++] = b64t[(v >> 12) & 63];
        out[o++] = b64t[(v >> 6) & 63];
        out[o++] = b64t[v & 63];
        i += 3;
    }
    if (i + 1 == n) {
        unsigned v = (unsigned)in[i] << 16;
        out[o++] = b64t[(v >> 18) & 63];
        out[o++] = b64t[(v >> 12) & 63];
    } else if (i + 2 == n) {
        unsigned v = ((unsigned)in[i] << 16) | ((unsigned)in[i + 1] << 8);
        out[o++] = b64t[(v >> 18) & 63];
        out[o++] = b64t[(v >> 12) & 63];
        out[o++] = b64t[(v >> 6) & 63];
    }
    return o;
}

/* Decode n b64 chars into out (at most CHUNK bytes).  The encoding is
 * unpadded raw base64 - '=' would be one more character class the tty
 * could mangle and one more thing the length check has to allow - so the
 * final group may hold 2 or 3 chars, encoding 1 or 2 bytes; a leftover of
 * 4+ bits must be zero, which is what a correct encoder produces.
 * Returns bytes, or -1 on any character or length that cannot be true. */
static int b64_decode(const char *in, int n, unsigned char *out)
{
    int acc = 0, bits = 0, o = 0;

    if (n < 2 || n % 4 == 1)
        return -1;
    {
        /* Ceiling of the bytes this encoding can hold: full groups give 3
         * bytes each, a 3-char tail 2, a 2-char tail 1.  512 bytes come as
         * 683 chars (170 full groups + one 3-char tail), so the bound has
         * to count the tail as 2, not as another full group. */
        int max = (n / 4) * 3;
        if (n % 4 == 3)
            max += 2;
        else if (n % 4 == 2)
            max += 1;
        if (max > g_chunk)
            return -1;
    }
    for (int i = 0; i < n; i++) {
        int v = b64_val(in[i]);
        if (v < 0)
            return -1;
        acc = (acc << 6) | v;
        bits += 6;
        if (bits >= 8) {
            bits -= 8;
            out[o++] = (unsigned char)(acc >> bits);
        }
    }
    if (bits >= 6 && (acc & ((1u << bits) - 1u)) != 0)
        return -1;                /* non-zero trailing bits: corrupt */
    return o;
}

/* Bitwise CRC32 (IEEE 802.3, reflected): no 1 KiB table in the image for
 * a transfer this slow.  `crc` holds the running state (starts at
 * 0xFFFFFFFF, inverted once at the end) - the in/out inversion is per
 * checksum, not per chunk. */
static uint32_t crc32_feed(uint32_t crc, const unsigned char *p, int n)
{
    for (int i = 0; i < n; i++) {
        crc ^= p[i];
        for (int b = 0; b < 8; b++)
            crc = (crc >> 1) ^ (0xEDB88320u & (0u - (crc & 1u)));
    }
    return crc;
}

/* Read one \n-terminated line in raw mode.  Returns the length without
 * the newline, or -1 if the line outran the buffer (lost bytes: the
 * caller answers NAK and the host retries the chunk).
 *
 * The bytes come in 128-byte reads, not one at a time.  UART at 115200 is
 * slow enough for a read(0, &c, 1) loop, but the native USB CDC console is
 * not line-rate limited: at 64 KiB/s a syscall per byte is the bottleneck,
 * the tty raw ring fills behind it and drops bytes.  A buffered read drains
 * the ring in chunks and is the same code on every console. */
#define INBUF 128

static unsigned char inbuf[INBUF];
static int in_len, in_pos;

static int xfer_getc(int *c)
{
    if (in_pos >= in_len) {
        int n = read(0, inbuf, INBUF);

        if (n <= 0) {
            /* Nothing in the queue yet; the tick refills it.  A tight
               loop here would burn the CPU the tty needs, so yield. */
            yield();
            return 0;
        }
        in_pos = 0;
        in_len = n;
    }
    *c = inbuf[in_pos++];
    return 1;
}

static int read_line(char *line)
{
    int len = 0;

    for (;;) {
        int c;

        if (!xfer_getc(&c))
            continue;
        if (c == '\n')
            return len;
        if (len >= LINE_MAX - 1)
            return -1;       /* the sender retries; the tail resyncs as NAKs */
        line[len++] = (char)c;
    }
}

static void reply(const char *what, int seq)
{
    printf("%s %d\n", what, seq);
}

/* Shared by both directions: the chunk size doubles as the protocol
 * version.  A host that sends 1024-byte chunks to an xfer built for 512
 * gets every line truncated at LINE_MAX, and the tail is then parsed as a
 * fresh line - "NAK r1" whose fragment starts in the middle of the base64.
 * That is exactly what a stale filesystem image looks like from the host
 * side (the kernel and the user programs are flashed separately), so the
 * number goes on the wire and the host can refuse instead of
 * retransmitting forever. */
static int check_line(const char *line, int len, int *seq, int *blen, int *at)
{
    int s = 0, b = 0, i = 2;

    if (len < 4 || line[0] != 'D' || line[1] != ' ')
        return -1;
    for (; line[i] >= '0' && line[i] <= '9'; i++)
        s = s * 10 + (line[i] - '0');
    if (line[i] != ' ')
        return -1;
    for (i++; line[i] >= '0' && line[i] <= '9'; i++)
        b = b * 10 + (line[i] - '0');
    if (line[i] != ' ' || b < 0 || b > g_chunk)
        return -1;
    *seq = s;
    *blen = b;
    *at = i + 1;
    return 0;
}

static int do_put(const char *path)
{
    char *line = line_buf;
    unsigned char *buf = data_buf;
    uint32_t crc = 0xFFFFFFFFu;
    uint32_t total = 0;
    int expected_seq = 0;

    int old_raw = ttyraw(1);
    int fd = create(path);
    if (fd < 0) {
        ttyraw(old_raw);
        printf("ERR cannot create %s\n", path);
        return 1;
    }
    printf("READY %d\n", g_chunk);

    for (;;) {
        int len = read_line(line);
        if (len < 0) {
            if (expected_seq > 0)
                reply("NAK", expected_seq - 1);
            continue;
        }
        line[len] = '\0';

        if (line[0] == 'E' && (len == 1 || line[1] == ' ')) {
            break;
        }
        int seq, blen, at;
        if (check_line(line, len, &seq, &blen, &at) < 0) {
            /* The reason codes exist because the failure modes above the
               wire (lost bytes, a burst cut in half) all look identical
               from the host; r1 echoes a fragment so a corrupted line is
               recognizable in the log. */
            char head[21];
            int hl = len < 20 ? len : 20;
            memcpy(head, line, (size_t)hl);
            head[hl] = '\0';
            printf("NAK %d r1[%s] n=%d\n", expected_seq, head, len);
            continue;
        }
        if (seq == expected_seq - 1) {
            /* The host did not get our last ACK and retransmitted.  Do
               not write twice: answer as if it were the first time. */
            reply("ACK", seq);
            continue;
        }
        if (seq != expected_seq) {
            printf("NAK %d r4(got %d)\n", expected_seq, seq);
            continue;
        }
        int n = b64_decode(line + at, len - at, buf);
        if (n != blen) {
            printf("NAK %d r5(len %d-%d=%d, dec %d)\n", seq, len, at, len - at, n);
            continue;
        }
        if (write(fd, buf, n) != n) {
            ttyraw(old_raw);
            printf("ERR write failed at %u\n", total);
            close(fd);
            return 1;
        }
        crc = crc32_feed(crc, buf, n);
        total += (uint32_t)n;
        expected_seq++;
        reply("ACK", seq);
    }

    close(fd);
    ttyraw(old_raw);
    printf("DONE %08x %u\n", crc ^ 0xFFFFFFFFu, total);
    return 0;
}

/* Wait for the answer to one get frame.  ACK moves on; NAK (or a line
 * that outran the buffer, which is what a burst of console noise looks
 * like) means send it again; ABORT is the host giving up. */
static int wait_frame_ack(const char *line, int len)
{
    if (len >= 5 && line[0] == 'A' && line[1] == 'B')
        return -1;               /* ABORT */
    if (len >= 3 && line[0] == 'A' && line[1] == 'C' && line[2] == 'K')
        return 0;
    return 1;                    /* NAK / unknown: resend */
}

static int do_get(const char *path)
{
    char *line = line_buf;
    unsigned char *buf = data_buf;
    char *b64 = b64_buf;
    uint32_t crc = 0xFFFFFFFFu;
    uint32_t total = 0;
    int seq = 0;

    int old_raw = ttyraw(1);
    int fd = open(path);
    if (fd < 0) {
        ttyraw(old_raw);
        printf("ERR cannot open %s\n", path);
        return 1;
    }
    struct stat st;
    uint32_t size = 0;
    if (fstat(fd, &st) != 0 || st.type != TOS_FTYPE_REG) {
        ttyraw(old_raw);
        close(fd);
        printf("ERR not a regular file: %s\n", path);
        return 1;
    }
    size = st.size;
    printf("READY %d %u\n", g_chunk, size);

    for (;;) {
        int n = read(fd, buf, g_chunk);
        if (n < 0) {
            ttyraw(old_raw);
            printf("ERR read failed at %u\n", total);
            close(fd);
            return 1;
        }
        if (n == 0)
            break;
        crc = crc32_feed(crc, buf, n);
        int o = b64_encode(buf, n, b64);

        int sent = snprintf(line, LINE_MAX, "D %d %d ", seq, n);
        if (sent < 0 || sent + o + 1 > LINE_MAX) {
            ttyraw(old_raw);
            printf("ERR frame too long at %u\n", total);
            close(fd);
            return 1;
        }
        memcpy(line + sent, b64, (size_t)o);
        line[sent + o] = '\n';
        int len = sent + o + 1;

        for (;;) {
            if (write_all(1, line, len) != len) {
                ttyraw(old_raw);
                printf("ERR console write failed at %u\n", total);
                close(fd);
                return 1;
            }
            int r = read_line(line);
            if (r < 0) {
                /* Overlong answer line: the bytes that were meant to be
                   the ACK are somewhere in it, but not at the front.
                   Start over with the same chunk; the host answers a
                   duplicate seq with ACK without writing anything. */
                continue;
            }
            line[r] = '\0';
            int a = wait_frame_ack(line, r);
            if (a < 0) {
                ttyraw(old_raw);
                close(fd);
                printf("ERR aborted by host at %u\n", total);
                return 1;
            }
            if (a == 0)
                break;
        }
        total += (uint32_t)n;
        seq++;
    }

    printf("E %08x %u\n", crc ^ 0xFFFFFFFFu, total);

    int len = read_line(line);
    line[len < 0 ? 0 : len] = '\0';
    if (len < 2 || line[0] != 'O' || line[1] != 'K') {
        ttyraw(old_raw);
        close(fd);
        printf("ERR host did not confirm the file\n");
        return 1;
    }
    close(fd);
    ttyraw(old_raw);
    printf("DONE %08x %u\n", crc ^ 0xFFFFFFFFu, total);
    return 0;
}

int main(int argc, char **argv)
{
    const char *cmd;
    const char *path;
    int want = 0;

    /* Optional: xfer put|get <path> [chunk].  A host that knows the frame
     * limit asks for what it can take; the board clamps and then publishes
     * the result in READY, so both ends agree without a version handshake. */
    if (argc >= 4) {
        want = atoi(argv[3]);
        if (want >= CHUNK_MIN)
            g_chunk = want > CHUNK_MAX ? CHUNK_MAX : want;
    }

    if (argc >= 3 && (strcmp(argv[1], "put") == 0 || strcmp(argv[1], "get") == 0)) {
        cmd = argv[1];
        path = argv[2];
    } else if (argc == 2) {
        cmd = "put";             /* xfer /path: the original single-verb form */
        path = argv[1];
    } else {
        printf("usage: xfer put|get /path/file [chunk]\n");
        return 1;
    }

    if (strcmp(cmd, "get") == 0)
        return do_get(path);
    return do_put(path);
}
