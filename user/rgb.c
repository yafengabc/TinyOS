#include "lib.h"

/* rgb - set the board's RGB LED through /dev/rgb0.
 *
 *   rgb                      usage
 *   rgb <RRGGBB>             six hex digits, e.g. FF4000
 *   rgb red|green|blue|white|yellow|cyan|magenta|orange
 *   rgb on|off
 *   rgb auto                 resume the board's status animation
 *
 * The kernel's LED device accepts the same 6-digit hex string through
 * write(), so `echo ff0000 > /dev/rgb0` works without this program.  A board
 * with only a plain on/off LED has no /dev/rgb0 and reports that here.
 * Boards with a status animation (ESP32-C6 at present) accept `auto` too.
 */

static int is_hex6(const char *s)
{
    int i;

    if (strlen(s) != 6)
        return 0;
    for (i = 0; i < 6; i++) {
        char c = s[i];

        if (!((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') ||
              (c >= 'A' && c <= 'F')))
            return 0;
    }
    return 1;
}

static void usage(void)
{
    puts("usage: rgb <RRGGBB> | red|green|blue|white|yellow|cyan|magenta|orange"
         " | on|off|auto\n");
}

int main(int argc, char *argv[])
{
    const char *hex;
    int fd, n;

    fd = open("/dev/rgb0");
    if (fd < 0) {
        puts("rgb: this board has no /dev/rgb0 (RGB LED)\n");
        return 1;
    }
    if (argc < 2) {
        close(fd);
        usage();
        return 0;
    }
    if (argc > 2) {
        close(fd);
        usage();
        return 2;
    }

    hex = argv[1];
    if (!strcmp(hex, "off") || !strcmp(hex, "black"))
        hex = "000000";
    else if (!strcmp(hex, "on") || !strcmp(hex, "white"))
        hex = "FFFFFF";
    else if (!strcmp(hex, "red"))
        hex = "FF0000";
    else if (!strcmp(hex, "green"))
        hex = "00FF00";
    else if (!strcmp(hex, "blue"))
        hex = "0000FF";
    else if (!strcmp(hex, "yellow"))
        hex = "FFFF00";
    else if (!strcmp(hex, "cyan"))
        hex = "00FFFF";
    else if (!strcmp(hex, "magenta"))
        hex = "FF00FF";
    else if (!strcmp(hex, "orange"))
        hex = "FF8000";
    else if (!strcmp(hex, "auto"))
        hex = "auto";
    else if (!is_hex6(hex)) {
        close(fd);
        usage();
        return 2;
    }

    n = write(fd, hex, (int)strlen(hex));
    close(fd);
    if (n < 0) {
        puts("rgb: /dev/rgb0 rejected the colour\n");
        return 1;
    }
    return 0;
}
