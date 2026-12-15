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
#include "console.h"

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

/* WS2812 (800 kHz class) timings, from the datasheet:
 *   0 code: 0.4 us high + 0.85 us low
 *   1 code: 0.8 us high + 0.45 us low
 *
 * Two bugs were fixed here, both measured on the board:
 *
 *   1. Calling plat_gpio_write() for every edge put the function prologue
 *      (ten saved registers plus the bank test) inside the pulse, stretching
 *      the 0-code high time past 0.8 us; an all-zero frame was decoded as 24
 *      one bits and the pixel stayed white.  Write the W1TS/W1TC registers
 *      directly instead.
 *   2. Waiting on the memory-mapped CLINT mtime is still too coarse: one
 *      read of 0x2000BFF8 costs ~97 core cycles (243 ns) on this part, so
 *      every edge was rounded up by up to a quarter microsecond.  Measured
 *      that way a 400 ns 0-code came out at 950 ns.  Poll mcycle (one csrr,
 *      no bus access) instead; measured pulses are then 410 ns / 880 ns with
 *      a 1.75 us bit period, inside the WS2812B window.
 *
 * The GPIO write itself retires ~97 cycles late, but it delays the rising
 * and the falling edge by the same amount, so the high and low times come
 * out equal to the waited interval.  A frame ending low already latches; a
 * full 80 us reset is emitted anyway so two back-to-back writes stay
 * deterministic.  Interrupts are off only for that ~110 us window. */
#define WS_OUT_W1TS   (0x500E0000u + 0x08u)
#define WS_OUT_W1TC   (0x500E0000u + 0x0Cu)
#define WS_OUT1_W1TS  (0x500E0000u + 0x14u)
#define WS_OUT1_W1TC  (0x500E0000u + 0x18u)

static int led_ready;
static int key_ready;
static int led_state;
static uint32_t ws_pixel;

static inline uint32_t ws_cycles(void)
{
    uint32_t v;
    asm volatile ("csrr %0, mcycle" : "=r"(v));
    return v;
}

/* ns is small (400..800 for a bit, 80000 for the latch), and the P4 clock
 * is 400 MHz, so the product stays inside 32 bits.  The loop is four
 * instructions, so the exit granularity is ~10 ns. */
static inline void ws_wait(uint32_t ns, uint32_t mhz)
{
    uint32_t start = ws_cycles();
    uint32_t cycles = ns * mhz / 1000u;
    while ((uint32_t)(ws_cycles() - start) < cycles)
        ;
}

/* One 24-bit frame on any pad.  Pads 0..31 use the low register pair and
 * 32..54 the high pair; the W1TS/W1TC pair keeps it atomic against the other
 * hart, which is why no read-modify-write is used. */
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
        ws_wait(one ? 800u : 400u, mhz);
        *clr = bit;
        ws_wait(one ? 450u : 850u, mhz);
    }
    *clr = bit;                 /* latch reset: 320 us low, safe for V5 */
    ws_wait(320000u, mhz);
    plat_irq_restore(irq);
}

/* TEMP DIAG (removed before merge): is the light an addressable pixel at
 * all, and on which pad?  Every candidate pad gets one red frame and then
 * idles low, so a WS2812 anywhere in the list latches red and stays red.
 * Pads 24..27 are the USB PHY (the GPIO driver refuses them anyway) and
 * 5..15 plus 16..23 are skipped only to keep the sweep short - re-run with a
 * wider list if 51 turns out wrong. */
static void ws_pin_sweep(void)
{
    static const uint8_t rng[][2] = { {0, 4}, {28, 34}, {36, 54} };
    int r, p, n = 0;

    for (r = 0; r < 3; r++) {
        for (p = rng[r][0]; p <= rng[r][1]; p++) {
            if (p == KEY_PIN)
                continue;
            if (plat_gpio_configure(p, PLAT_GPIO_OUT) < 0)
                continue;
            ws_send_pin(p, 0x00FF00u);      /* GRB: G=0 R=255 B=0 = red */
            n++;
        }
    }
    kprintf("ws sweep: red frame on %d pads\n", n);
}

/* TEMP DIAG (removed before merge): how late does each edge actually reach
 * the pad?  Polling IN1 right after the store measures store retire + pad
 * settling + read latency; both directions carry the same read latency, so
 * the difference between them is the asymmetry that decides the real pulse
 * width. */
#define WS_IN1_REG    (0x500E0000u + 0x40u)

static uint32_t ws_probe_edge(int hi)
{
    volatile uint32_t *in = (volatile uint32_t *)WS_IN1_REG;
    volatile uint32_t *set = (volatile uint32_t *)WS_OUT1_W1TS;
    volatile uint32_t *clr = (volatile uint32_t *)WS_OUT1_W1TC;
    uint32_t mask = 1u << (LED_PIN - 32u), a, b;

    a = ws_cycles();
    if (hi)
        *set = mask;
    else
        *clr = mask;
    while (hi ? ((*in & mask) == 0) : ((*in & mask) != 0)) {
        if ((uint32_t)(ws_cycles() - a) > 20000u)
            break;
    }
    b = ws_cycles();
    return b - a;
}

static void ws_dbg_probe(void)
{
    uint32_t rise, fall, rise2, fall2;
    uint32_t irq;

    irq = plat_irq_save();
    *(volatile uint32_t *)WS_OUT1_W1TC = 1u << (LED_PIN - 32u);
    ws_wait(2000u, 400);
    rise = ws_probe_edge(1);
    ws_wait(2000u, 400);
    fall = ws_probe_edge(0);
    ws_wait(2000u, 400);
    rise2 = ws_probe_edge(1);
    ws_wait(2000u, 400);
    fall2 = ws_probe_edge(0);
    plat_irq_restore(irq);

    kprintf("ws probe: rise=%u/%u fall=%u/%u cycles (2.5ns)\n",
            (unsigned)rise, (unsigned)rise2, (unsigned)fall, (unsigned)fall2);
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
        /* TEMP DIAG: not on the live path.  The probe holds interrupts off
         * for four polled edge measurements and prints before the console is
         * necessarily up, so it runs only when somebody is measuring the pad,
         * not on the first LED write of a boot. */
        if (0) ws_dbg_probe();
        if (0) ws_pin_sweep();      /* TEMP DIAG: off for the reset test */
    }
    ws_pixel = on ? 0xFFFFFFu : 0u;     /* white / dark, GRB order */
    ws_send_pin(LED_PIN, ws_pixel);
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
