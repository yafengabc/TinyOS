/* ESP32-C6 generic devkit as data.  This is the dual-Type-C carrier with a
 * CH343P UART, native USB, BOOT/RST buttons and one RGB LED; the on-board
 * devices listed here are the console, USB-Serial/JTAG, flash, ADC1, the
 * generic header buses and the RGB LED.
 *
 * The RGB LED is a single-wire WS2812 pixel on GPIO8 (confirmed on the
 * 2026-12-19 test board; the carrier has a resistor strap that can trade the
 * on-board LED against an external LED pad, and the fitted board has the
 * on-board LED).
 *
 * Default status animation: a slow blue/cyan breath while idle, replaced
 * by a ~5 Hz red flash while the console is transferring bytes on UART0 or
 * USJ (either direction) and for 200 ms after the last byte.  A manual
 * colour write through /dev/rgb0 (or the `rgb` command) takes over until
 * `rgb auto` or the next reset. */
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

static volatile int led_ready;
static volatile int led_state;

/* Status animation state.  `led_activity` is set from console TX/RX hooks
 * (any context) and consumed by the 1 kHz tick.  Auto mode is skipped while
 * a manual colour is held. */
#define LED_ACTIVITY_TICKS  200u      /* hold red 200 ms after last byte */
#define LED_FRAME_DIV       33u       /* refresh at ~30.3 Hz */
#define LED_BLINK_MS        99u       /* red flash half-period ~5 Hz */
#define LED_BREATH_MS       3000u     /* full breath cycle */

static volatile uint32_t led_activity;
static volatile int led_manual;
static uint32_t led_active_ticks;
static uint32_t led_frame_div;
static uint32_t led_ms;
static uint32_t led_last_auto = ~0u;

static uint32_t rgb_to_grb(uint32_t rgb)
{
    return ((rgb & 0x00FF00u) << 8) | ((rgb & 0xFF0000u) >> 8) |
           (rgb & 0x0000FFu);
}

static void __attribute__((section(".text.iram"), noinline))
ws_send(uint32_t pixel)
{
    uint32_t mask;
    uint32_t pin_mask = 1u << LED_PIN;
    uint32_t irq;

    irq = plat_irq_save();
    for (mask = 0x800000u; mask; mask >>= 1) {
        uint32_t high = (pixel & mask) ? WS_T1H : WS_T0H;
        uint32_t low = (pixel & mask) ? WS_T1L : WS_T0L;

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

static void led_show(uint32_t rgb)
{
    rgb &= 0xFFFFFFu;
    ws_send(rgb_to_grb(rgb));
    led_state = rgb != 0u;
}

int plat_led_rgb(int idx, uint32_t rgb)
{
    if (idx != 0)
        return -1;
    if (led_ensure_ready() < 0)
        return -1;
    led_manual = 1;
    led_last_auto = ~0u;
    led_show(rgb);
    return 0;
}

int plat_led_set(int idx, int on)
{
    return plat_led_rgb(idx, on ? 0xFFFFFFu : 0u);
}

/* Resume the idle breathing / serial-activity red-flash animation. */
int plat_led_auto(int idx)
{
    if (idx != 0)
        return -1;
    led_manual = 0;
    led_activity = 0;
    led_active_ticks = 0;
    led_frame_div = 0;
    led_ms = 0;
    led_last_auto = ~0u;
    return 0;
}

int plat_led_get(int idx)
{
    if (idx != 0)
        return -1;
    return led_state;
}

/* Called from console TX/RX paths; cheap enough for interrupt context. */
void c6_led_activity(void)
{
    led_activity = 1u;
}

/* Called once per 1 kHz scheduler tick from plat_timer_tick().  Produces a
 * new WS2812 frame only every LED_FRAME_DIV ticks and only when the target
 * colour changed, so the ~350 us frame is rare (about 1% duty during breath
 * and idle; the red half of the flash is static and sends no frame). */
void c6_led_tick(void)
{
    uint32_t rgb;

    if (led_manual)
        return;

    if (led_activity) {
        led_activity = 0;
        led_active_ticks = LED_ACTIVITY_TICKS;
    } else if (led_active_ticks) {
        led_active_ticks--;
    }

    if (++led_frame_div < LED_FRAME_DIV)
        return;
    led_frame_div = 0;
    led_ms += LED_FRAME_DIV;

    if (led_active_ticks) {
        /* Red on/off, ~5 Hz.  The off half is RGB 0 (dark). */
        rgb = ((led_ms / LED_BLINK_MS) & 1u) ? 0xFF0000u : 0u;
    } else {
        /* Blue/cyan breath: 3 s cycle with an integer smoothstep so it
         * starts and stops gently instead of as a triangle. */
        uint32_t p = led_ms % LED_BREATH_MS;
        uint32_t half = LED_BREATH_MS / 2u;
        uint32_t tri = (p < half) ? p : (LED_BREATH_MS - p);
        uint32_t x = (tri * 255u) / half;
        uint32_t level = (x * x * (765u - 2u * x)) / (255u * 255u);

        rgb = ((level / 2u) << 8) | level;       /* 0x00GGBB */
    }

    if (rgb == led_last_auto)
        return;
    if (led_ensure_ready() < 0)
        return;
    led_last_auto = rgb;
    led_show(rgb);
}
