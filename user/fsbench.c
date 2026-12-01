#include "lib.h"

/* fsbench <path> [blocks] - read a file in 4 KiB blocks and time the read.
 *
 * The tool exists for "is the filesystem read path fast enough", which the
 * existing programs cannot answer: dd regenerates and verifies a pattern
 * byte by byte, so it measures the generator more than the flash, and cat
 * puts every byte on a 115200-baud wire.  Here the bytes land in a buffer
 * and nowhere else, so the number is littlefs + the block layer + the read
 * syscall + whatever the kernel copies on the way.
 *
 *   fsbench /b4k.bin        read the whole file
 *   fsbench /b4k.bin 32     32 blocks of 4 KiB
 *
 * The checksum reads two bytes per block rather than all of them: a per-byte
 * sum would cost more than the read it is meant to keep honest.
 */
#define BUF 4096

static unsigned char buf[BUF];

int main(int argc, char *argv[])
{
    const char *path;
    int want = 0, fd, ms, blocks = 0;
    unsigned sum = 0;

    if (argc < 2) {
        puts("usage: fsbench <path> [blocks]\n");
        return 2;
    }
    path = argv[1];
    if (argc >= 3)
        want = atoi(argv[2]);

    fd = open(path);
    if (fd < 0) {
        printf("fsbench: cannot open %s\n", path);
        return 1;
    }

    ms = uptime();
    while (want == 0 || blocks < want) {
        int n = read(fd, buf, BUF);

        if (n <= 0)
            break;
        sum += buf[0] + buf[n - 1];
        blocks++;
    }
    ms = uptime() - ms;
    close(fd);

    printf("fsbench: %s %d KiB in %d ms", path, blocks * BUF / 1024, ms);
    if (ms > 0)
        printf("  %d KiB/s", blocks * (BUF / 1024) * 1000 / ms);
    printf("  (sum %u)\n", sum);
    return blocks ? 0 : 1;
}
