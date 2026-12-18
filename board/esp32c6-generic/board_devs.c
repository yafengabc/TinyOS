/* ESP32-C6 generic devkit as data.  The carrier board is not wired with a
 * known LED/button pair yet; only the console and the flash module are
 * named. */
#include "platform.h"
#include "hwdev.h"
#include "board.h"

static const board_dev_t c6_devs[] = {
    { "uart0",  "UART0 / CH343",       TOS_DEV_UART, 0, -1, -1,
      "tx16 rx17 115200" },
    { "flash0", "8 MiB SPI flash",     TOS_DEV_FLASH, 0, -1, -1,
      "spi, boot + littlefs" },
};

const board_dev_t *plat_board_devs(int *count)
{
    if (count)
        *count = (int)(sizeof(c6_devs) / sizeof(c6_devs[0]));
    return c6_devs;
}

const char *plat_board_name(void)
{
    return "ESP32-C6 generic";
}
