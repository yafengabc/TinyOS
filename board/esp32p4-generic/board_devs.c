/* Wireless-Tag WT9932P4-TINY-1V2 as data.
 *
 * Board facts (from the vendor "WT9932P4 TINY 使用指南 V1.2" and Espressif's
 * wireless-tag-tiny board definitions):
 *
 *   RGB LED   one WS2812 pixel on GPIO51.  GRB order, 800 kHz class.
 *   BOOT      GPIO35, active low (the vendor guide calls it BOOT/IO35).
 *             The vendor guide says holding it through reset selects the
 *             ROM download path.  On this board that was never observed:
 *             two BOOT+RST presses and one BOOT-at-power-on all booted
 *             flash instead (2026-12-13).  Treat the strap as unverified
 *             and use the JTAG force-download recipe in
 *             docs/OPEN-ITEMS.md 45.2 - it needs no button at all.
 *   USB       native USB-Serial/JTAG is the console (COM port, 303A:1001);
 *             its PHY pins 24..27 are internal, not header pins.
 *   UART0     TXD=GPIO37, RXD=GPIO38.  This is the console on the board's
 *             CH343 bridge (COM19); also listed as the uart0 device.
 *   I2C       SDA=GPIO7, SCL=GPIO8, shared by the MIPI DSI and CSI FPC
 *             connectors (per the user guide's FPC pinout).
 *   SPI2      SCK=GPIO30, MOSI=GPIO29, MISO=GPIO31, all on the J7 header;
 *             CS is a plain GPIO supplied by the caller.
 *   ADC       ADC1 channels 0..7 on GPIO16..GPIO23 (J7 header, left/right
 *             banks).  ADC2 (GPIO49..54) is not offered: GPIO51 is the
 *             WS2812 data pad.
 *   PWM       LEDC has 8 channels/4 timers, routable to any header GPIO
 *             except the USB PHY pads (24..27) and the UART0 console (37/38).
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
      "tx37 rx38 console" },
    { "usb0",  "native USB-Serial/JTAG", TOS_DEV_USB, 0, -1, -1,
      "cdc console" },
    { "adc0",  "GPIO16 / ADC1_0", TOS_DEV_ADC, 0, 16, 0, "12 bit, 3.9 V" },
    { "adc1",  "GPIO17 / ADC1_1", TOS_DEV_ADC, 0, 17, 1, "12 bit, 3.9 V" },
    { "adc2",  "GPIO18 / ADC1_2", TOS_DEV_ADC, 0, 18, 2, "12 bit, 3.9 V" },
    { "adc3",  "GPIO19 / ADC1_3", TOS_DEV_ADC, 0, 19, 3, "12 bit, 3.9 V" },
    { "adc4",  "GPIO20 / ADC1_4", TOS_DEV_ADC, 0, 20, 4, "12 bit, 3.9 V" },
    { "adc5",  "GPIO21 / ADC1_5", TOS_DEV_ADC, 0, 21, 5, "12 bit, 3.9 V" },
    { "adc6",  "GPIO22 / ADC1_6", TOS_DEV_ADC, 0, 22, 6, "12 bit, 3.9 V" },
    { "adc7",  "GPIO23 / ADC1_7", TOS_DEV_ADC, 0, 23, 7, "12 bit, 3.9 V" },
    { "spi0",  "SPI2 header",    TOS_DEV_SPI, 0, 30, 0, "sck30 mosi29 miso31" },
    { "i2c0",  "I2C (DSI/CSI FPC)", TOS_DEV_I2C, 0, 7, 0, "sda7 scl8" },
    { "pwm0",  "8 LEDC channels", TOS_DEV_PWM, 0, -1, 0,
      "gp0..54 except 24..27,37,38" },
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

/* XL-5050RGBC-WS2812B (the 5050 pixel on GPIO51), from its datasheet:
 *   0 code high 0.20..0.35 us (the note allows up to 0.41)
 *   1 code high 0.65..1.00 us
 *   low level may be longer than the old 800 kHz nominal (up to 35 us
 *   without a reset); reset low >= 100 us (datasheet says 80 us min).
 *
 * The trap here is the GPIO write itself: a store to W1TS/W1TC stalls the
 * CPU for ~85 cycles (~270 ns at 320 MHz) and the pad changes when that
 * store completes.  The old code waited 400 ns for a 0 bit after the W1TS
 * store, so the real 0-code high time was ~270 + 400 + overhead = ~700 ns,
 * which the LED decodes as a 1: an all-zero frame became 24 ones and the
 * pixel sat white.  Measured on the board 2026-12-15 with back-to-back
 * W1TS/W1TC writes: two stores take 178 cycles (~2 x 85 + overhead).
 *
 * So the high time is store latency plus whatever wait is added between
 * W1TS and W1TC:
 *   - 0 bit: write W1TC immediately after W1TS -> ~270 ns high.
 *   - 1 bit: wait ~470 ns in between -> ~750 ns high.
 * Low times are waited after the W1TC store completes: ~2.0 us (0) and
 * ~1.5 us (1).  The 320 us low at the end is the latch/reset.
 *
 * Waiting on memory-mapped CLINT mtime was also too coarse (one read costs
 * ~97 core cycles on this part); polling mcycle with csrr has no bus access.
 * Interrupts are saved/restored for the ~100 us frame so two frames cannot
 * interleave. */
#define WS_OUT_W1TS   (0x500E0000u + 0x08u)
#define WS_OUT_W1TC   (0x500E0000u + 0x0Cu)
#define WS_OUT1_W1TS  (0x500E0000u + 0x14u)
#define WS_OUT1_W1TC  (0x500E0000u + 0x18u)

static int led_ready;
static int key_ready;
static int led_state;

static inline uint32_t ws_cycles(void)
{
    uint32_t v;
    asm volatile ("csrr %0, mcycle" : "=r"(v));
    return v;
}

/* ns is small (470..320000) and mhz is ~320, so the product stays inside
 * 32 bits.  The loop polls mcycle with csrr (no bus access). */
static inline void ws_wait(uint32_t ns, uint32_t mhz)
{
    uint32_t start = ws_cycles();
    uint32_t cycles = ns * mhz / 1000u;
    while ((uint32_t)(ws_cycles() - start) < cycles)
        ;
}

/* One 24-bit frame on any pad.  Pads 0..31 use the low register pair and
 * 32..54 the high pair; the W1TS/W1TC pair keeps it atomic against the other
 * hart, which is why no read-modify-write is used.  The bit loop calls
 * plat_cpu_hz() once; the wait is in mcycle counts so a CPU clock change
 * keeps the pulse widths. */
static void ws_send_pin(int pin, uint32_t pixel)
{
    volatile uint32_t *set, *clr;
    uint32_t bit, mask, mhz = plat_cpu_hz() / 1000000u;
    uint32_t irq;

    if (pin >= 32) {
        set = (volatile uint32_t *)WS_OUT1_W1TS;
        clr = (volatile uint32_t *)WS_OUT1_W1TC;
        bit = 1u << (pin - 32);
    } else {
        set = (volatile uint32_t *)WS_OUT_W1TS;
        clr = (volatile uint32_t *)WS_OUT_W1TC;
        bit = 1u << pin;
    }
    if (mhz == 0)
        mhz = 400;

    /* Save/restore rather than disable/enable: plat_led_set() is reachable
     * from a critical section (the shell's device command runs under one) and
     * from the panic path, and an unconditional enable there turns a masked
     * interrupt into a trap where the caller expected none.  On this part that
     * is not theoretical - a USJ line left enabled by the ROM fires the moment
     * mstatus.MIE comes back. */
    irq = plat_irq_save();
    *clr = bit;
    for (mask = 0x800000u; mask; mask >>= 1) {
        int one = (pixel & mask) != 0;

        *set = bit;
        /* The W1TS store already gives the 0-code its ~270 ns high time:
         * add nothing before clearing.  A 1-code waits ~470 ns more. */
        if (one)
            ws_wait(470u, mhz);
        *clr = bit;
        ws_wait(one ? 1200u : 1700u, mhz);
    }
    *clr = bit;                 /* latch reset: 320 us low */
    ws_wait(320000u, mhz);
    plat_irq_restore(irq);
}

int plat_led_count(void)
{
    return 1;
}

int plat_led_rgb(int idx, uint32_t rgb)
{
    if (idx != 0)
        return -1;
    if (!led_ready) {
        if (plat_gpio_configure(LED_PIN, PLAT_GPIO_OUT) < 0)
            return -1;
        led_ready = 1;
    }
    rgb &= 0xFFFFFFu;
    ws_send_pin(LED_PIN,
                ((rgb & 0x00FF00u) << 8) | ((rgb & 0xFF0000u) >> 8) |
                (rgb & 0x0000FFu));
    led_state = rgb != 0;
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
