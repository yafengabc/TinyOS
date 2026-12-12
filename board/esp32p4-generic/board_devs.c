/* Wireless-Tag WT9932P4-TINY-1V2 as data.
 *
 * Board facts (from the vendor "WT9932P4 TINY 使用指南 V1.2" and Espressif's
 * wireless-tag-tiny board definitions):
 *
 *   RGB LED   one WS2812 pixel on GPIO51.  GRB order, 800 kHz class.
 *   BOOT      GPIO35, active low (the vendor guide calls it BOOT/IO35).
 *             Held at reset it enters the ROM download path.
 *   USB       native USB-Serial/JTAG is the console (COM port, 303A:1001);
 *             its PHY pins 24..27 are internal, not header pins.
 *   UART0     TXD=GPIO37, RXD=GPIO38.  Not used as a console in v1 - the
 *             kernel's console is pad-only USB-Serial/JTAG - so it is
 *             listed here as a fact, not wired to a driver.
 *   Flash     16 MiB on the module (boot + littlefs at 0x80000).
 *
 * This board has no plain on/off LED: the only controllable light is the
 * WS2812.  As on the C3 port, plat_led_set drives the strip (on = white,
 * off = dark) so /dev/rgb0 behaves like an ordinary LED node and the shell
 * examples work unchanged.
 */

#include "platform.h"
#include "hwdev.h"
#include "board.h"

#define LED_PIN   51              /* WS2812 data in */
#define KEY_PIN   35              /* BOOT, active low */

static const board_dev_t p4_devs[] = {
    { "rgb0",  "WS2812 RGB LED", TOS_DEV_LED, 0, LED_PIN, -1,
      "ws2812, one pixel" },
    { "key0",  "BOOT",           TOS_DEV_KEY, TOS_DEV_ACTIVE_LOW, KEY_PIN, -1,
      "low = pressed" },
    { "uart0", "UART0 header",   TOS_DEV_UART, 0, 37, 38,
      "tx37 rx38 (not the console)" },
    { "usb0",  "native USB-Serial/JTAG", TOS_DEV_USB, 0, -1, -1,
      "cdc console" },
    { "flash0", "16 MiB module", TOS_DEV_FLASH, 0, -1, -1,
      "spi, boot + littlefs" },
};

const board_dev_t *plat_board_devs(int *count)
{
    if (count)
        *count = (int)(sizeof(p4_devs) / sizeof(p4_devs[0]));
    return p4_devs;
}

const char *plat_board_name(void)
{
    return "WT9932P4-TINY-1V2";
}

/* ---- "LED": one WS2812 pixel on GPIO51 -------------------------------- */

/* WS2812 (800 kHz class) timings, from the datasheet:
 *   0 code: 0.4 us high + 0.85 us low
 *   1 code: 0.8 us high + 0.45 us low
 * The P4 kernel runs at 400 MHz (plat_cpu_hz()), so one cycle is 2.5 ns:
 *   160/340 and 320/180 cycles.  Busy-wait loops below are calibrated in
 * CPU cycles via plat_cpu_hz()/1e6 so they stay right if the clock changes.
 * The whole 24-bit frame is ~30 us, comfortably under the 50 us latch, and
 * interrupts are off only for that window so the 1 kHz tick is unaffected. */
static int led_ready;
static int key_ready;
static int led_state;
static uint32_t ws_pixel;

static void ws_delay_cycles(uint32_t cycles)
{
    /* Each iteration of this loop is two instructions (addi + bnez), and
     * with the RISC-V branch predictor both issue in one cycle on the P4. */
    while (cycles--)
        asm volatile ("nop");
}

static void ws_send(void)
{
    uint32_t mask, pin_mask = 1u << LED_PIN;
    uint32_t mhz = plat_cpu_hz() / 1000000u;
    uint32_t t0h = 400u * mhz / 1000u / 2u;   /* cycles / 2 per loop iter */
    uint32_t t0l = 850u * mhz / 1000u / 2u;
    uint32_t t1h = 800u * mhz / 1000u / 2u;
    uint32_t t1l = 450u * mhz / 1000u / 2u;

    if (mhz == 0) { mhz = 400; t0h = 80; t0l = 170; t1h = 160; t1l = 90; }

    plat_irq_disable();
    for (mask = 0x800000u; mask; mask >>= 1) {
        int one = (ws_pixel & mask) != 0;
        plat_gpio_write(LED_PIN, 1);
        ws_delay_cycles(one ? t1h : t0h);
        plat_gpio_write(LED_PIN, 0);
        ws_delay_cycles(one ? t1l : t0l);
    }
    plat_gpio_write(LED_PIN, 0);        /* leave low for the latch */
    plat_irq_enable();
    (void)pin_mask;
}

int plat_led_count(void)
{
    return 1;
}

int plat_led_set(int idx, int on)
{
    if (idx != 0)
        return -1;
    if (!led_ready) {
        if (plat_gpio_configure(LED_PIN, PLAT_GPIO_OUT) < 0)
            return -1;
        led_ready = 1;
    }
    ws_pixel = on ? 0xFFFFFFu : 0u;     /* white / dark, GRB order */
    ws_send();
    led_state = on ? 1 : 0;
    return 0;
}

int plat_led_get(int idx)
{
    if (idx != 0)
        return -1;
    return led_state;
}

/* ---- key -------------------------------------------------------------- */

int plat_key_count(void)
{
    return 1;
}

int plat_key_read(int idx)
{
    int level;

    if (idx != 0)
        return -1;
    if (!key_ready) {
        /* BOOT is strapped at reset; an internal pull-up keeps it high when
         * released, matching the active-low contract in the device table. */
        if (plat_gpio_configure(KEY_PIN, PLAT_GPIO_IN_PULLUP) < 0)
            return -1;
        key_ready = 1;
    }
    level = plat_gpio_read(KEY_PIN);
    return level == 0;                  /* active low: 1 means pressed */
}
