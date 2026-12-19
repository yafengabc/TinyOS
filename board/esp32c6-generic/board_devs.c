/* ESP32-C6 generic devkit as data.  This is the dual-Type-C carrier with a
 * CH343P UART, native USB, BOOT/RST buttons and one RGB LED; the on-board
 * devices listed here are the console, USB-Serial/JTAG, flash, ADC1, the
 * generic header buses and the RGB LED.
 *
 * The RGB LED is a single-wire WS2812 pixel on GPIO8 (confirmed on the
 * 2026-12-19 test board; the carrier has a resistor strap that can trade the
 * on-board LED against an external LED pad, and the fitted board has the
 * on-board LED). */
#include "platform.h"
#include "board_internal.h"
#include "hwdev.h"
#include "board.h"

#define LED_PIN          8              /* WS2812 data in (RGB LED) */
#define GPIO_OUT_W1TS    (C6_GPIO_BASE + 0x08u)
#define GPIO_OUT_W1TC    (C6_GPIO_BASE + 0x0Cu)

static const board_dev_t c6_devs[] = {
    { "rgb0",  "WS2812 RGB LED",   TOS_DEV_LED, 0, LED_PIN, -1,
      "ws2812, one pixel" },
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

/* ---- "LED": one WS2812 pixel on GPIO8 --------------------------------- */

/* Same WS2812 timing as the proven C3 port (160 MHz RV32, same nop-loop
 * calibration); the frame loop sits in .text.iram so cache misses cannot
 * stretch a pulse.  Colour is passed as 0xRRGGBB and converted to the
 * WS2812's GRB wire order. */
#define WS_T0H 8
#define WS_T0L 52
#define WS_T1H 22
#define WS_T1L 36
#define WS_RESET 10032

static int led_ready;
static int led_state;
static uint32_t ws_pixel;              /* GRB order */

static uint32_t rgb_to_grb(uint32_t rgb)
{
    return ((rgb & 0x00FF00u) << 8) | ((rgb & 0xFF0000u) >> 8) |
           (rgb & 0x0000FFu);
}

static void __attribute__((section(".text.iram"), noinline)) ws_send(void)
{
    uint32_t mask;
    uint32_t pin_mask = 1u << LED_PIN;
    uint32_t irq;

    irq = plat_irq_save();
    for (mask = 0x800000u; mask; mask >>= 1) {
        uint32_t high = (ws_pixel & mask) ? WS_T1H : WS_T0H;
        uint32_t low = (ws_pixel & mask) ? WS_T1L : WS_T0L;

        mmio_write32(GPIO_OUT_W1TS, pin_mask);
        for (uint32_t i = 0; i < high; i++)
            asm volatile ("nop");
        mmio_write32(GPIO_OUT_W1TC, pin_mask);
        for (uint32_t i = 0; i < low; i++)
            asm volatile ("nop");
    }
    mmio_write32(GPIO_OUT_W1TC, pin_mask);
    for (uint32_t i = 0; i < WS_RESET; i++)
        asm volatile ("nop");
    plat_irq_restore(irq);
}

static int led_ensure_ready(void)
{
    if (led_ready)
        return 0;
    if (plat_gpio_configure(LED_PIN, PLAT_GPIO_OUT) < 0)
        return -1;
    /* GPIO8 is a strapping pin with a pull-up: hold it low and let the
     * IO_MUX/output-enable settle before the first frame, as on the C3. */
    mmio_write32(GPIO_OUT_W1TC, 1u << LED_PIN);
    for (volatile uint32_t i = 0; i < 20000u; i++)
        ;
    led_ready = 1;
    return 0;
}

int plat_led_count(void)
{
    return 1;
}

int plat_led_rgb(int idx, uint32_t rgb)
{
    if (idx != 0)
        return -1;
    if (led_ensure_ready() < 0)
        return -1;
    ws_pixel = rgb_to_grb(rgb & 0xFFFFFFu);
    ws_send();
    led_state = ws_pixel != 0;
    return 0;
}

int plat_led_set(int idx, int on)
{
    return plat_led_rgb(idx, on ? 0xFFFFFFu : 0u);
}

int plat_led_get(int idx)
{
    if (idx != 0)
        return -1;
    return led_state;
}
