/* ESP32-C6 generic devkit as data.  The carrier board is not wired with a
 * known LED/button pair yet; the on-board peripherals this port drives are
 * the console, USB-Serial/JTAG, flash, ADC1 and the generic header buses. */
#include "platform.h"
#include "hwdev.h"
#include "board.h"

static const board_dev_t c6_devs[] = {
    { "adc0",  "GPIO0 / ADC1_0",   TOS_DEV_ADC, 0, 0, 0, "12 bit, 3.3 V" },
    { "adc1",  "GPIO1 / ADC1_1",   TOS_DEV_ADC, 0, 1, 1, "12 bit, 3.3 V" },
    { "adc2",  "GPIO2 / ADC1_2",   TOS_DEV_ADC, 0, 2, 2, "12 bit, 3.3 V" },
    { "adc3",  "GPIO3 / ADC1_3",   TOS_DEV_ADC, 0, 3, 3, "12 bit, 3.3 V" },
    { "adc4",  "GPIO4 / ADC1_4",   TOS_DEV_ADC, 0, 4, 4, "12 bit, 3.3 V" },
    { "adc5",  "GPIO5 / ADC1_5",   TOS_DEV_ADC, 0, 5, 5, "12 bit, 3.3 V" },
    { "adc6",  "GPIO6 / ADC1_6",   TOS_DEV_ADC, 0, 6, 6, "12 bit, 3.3 V" },

    { "spi0",  "SPI2 header",      TOS_DEV_SPI, 0, 4, 0, "sck4 mosi5 miso2" },
    { "i2c0",  "I2C0 header",      TOS_DEV_I2C, 0, 6, 0, "sda6 scl7" },
    { "pwm0",  "6 LEDC channels",  TOS_DEV_PWM, 0, -1, 0,
      "gp0..23 except 12,13,16,17" },

    { "uart0",  "UART0 / CH343",       TOS_DEV_UART, 0, -1, -1,
      "tx16 rx17 115200" },
    { "usb0",   "native USB-Serial/JTAG", TOS_DEV_USB, 0, -1, -1,
      "cdc console" },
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
