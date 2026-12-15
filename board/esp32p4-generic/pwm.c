#include "platform.h"
#include "board.h"
#include "board_internal.h"

#ifdef TOS_PWM

/* PWM on the ESP32-P4 LEDC block.
 *
 * The P4 has one low-speed LEDC group: 8 channels, 4 timers, 20-bit duty
 * resolution (soc_caps.h).  The register layout matches the C3 for channels
 * and timers but the block lives at 0x500D3000 and its global configuration
 * register is at +0x170 instead of +0xd0.  A channel is routed to any pad
 * through the GPIO matrix (LEDC_LS_SIG_OUT_PAD_OUT0 = 126).
 *
 *   pin -> channel = gpio % 8, timer = channel % 4
 *
 * Two pins on the same channel share the channel (the later call wins), and
 * channels on the same timer share the frequency/resolution.  The timer
 * clock is the fixed 40 MHz XTAL (HP_SYS_CLKRST.PERI_CLK_CTRL22.LEDC_CLK_SRC_SEL
 * = 0), so the divider does not depend on the CPU or APB rate:
 *
 *   div = 40 MHz / (freq * 2^res), 8 fractional bits, res <= 20.
 *
 * `div` fits 18 bits (0x100..0x3ffff) for the usual LED/servo range and the
 * frequency is rejected when it would not. */

#define LEDC_BASE          0x500D3000u
#define LEDC_CH_CONF0(n)   (LEDC_BASE + 0x00u + 0x14u * (uint32_t)(n))
#define LEDC_CH_HPOINT(n)  (LEDC_BASE + 0x04u + 0x14u * (uint32_t)(n))
#define LEDC_CH_DUTY(n)    (LEDC_BASE + 0x08u + 0x14u * (uint32_t)(n))
#define LEDC_CH_CONF1(n)   (LEDC_BASE + 0x0Cu + 0x14u * (uint32_t)(n))
#define LEDC_TIMER_CONF(t) (LEDC_BASE + 0xA0u + 8u * (uint32_t)(t))
#define LEDC_CONF          (LEDC_BASE + 0x170u)

#define CONF0_TIMER_SEL_M  0x3u
#define CONF0_SIG_OUT_EN   (1u << 2)
#define CONF0_PARA_UP      (1u << 4)
#define CONF1_DUTY_START   (1u << 31)

#define TIMER_DUTY_RES_M   0x1Fu
#define TIMER_CLK_DIV_SH   5u
#define TIMER_CLK_DIV_M    (0x3FFFFu << TIMER_CLK_DIV_SH)
#define TIMER_RST          (1u << 24)
#define TIMER_PARA_UP      (1u << 26)

#define LEDC_CONF_CLK_EN   (1u << 31)

#define LEDC_SRC_HZ        40000000u       /* fixed XTAL */
#define LEDC_MAX_RES       20u
#define LEDC_CHANNELS      8u
#define LEDC_TIMERS        4u
#define SIG_LEDC_LS0       126u            /* LEDC_LS_SIG_OUT_PAD_OUT0_IDX */

static int g_ready;

/* Header pins (and the FPC I2C/test pads), minus the USB PHY pads 24..27
 * and the UART0 console pads 37/38. */
static int pwm_pin_ok(int gpio)
{
    if (gpio < 0 || gpio >= 55)
        return 0;
    if (gpio >= 24 && gpio <= 27)
        return 0;
    return gpio != 37 && gpio != 38;
}

static void ledc_init(void)
{
    uint32_t v;

    if (g_ready)
        return;

    /* APB register clock, function clock, then release reset. */
    mmio_write32(P4_SOC_CLK_CTRL3,
                 mmio_read32(P4_SOC_CLK_CTRL3) | (1u << 0));
    v = mmio_read32(P4_PERI_CLK_CTRL22);
    v &= ~0x3u;                         /* LEDC_CLK_SRC_SEL = XTAL */
    v |= (1u << 2);                     /* LEDC_CLK_EN */
    mmio_write32(P4_PERI_CLK_CTRL22, v);

    v = mmio_read32(P4_HP_RST_EN1);
    mmio_write32(P4_HP_RST_EN1, v | (1u << 29));
    mmio_write32(P4_HP_RST_EN1, v & ~(1u << 29));

    mmio_write32(LEDC_CONF, LEDC_CONF_CLK_EN);
    g_ready = 1;
}

int plat_pwm_count(void)
{
    return (int)LEDC_CHANNELS;
}

int plat_pwm_set(int gpio, int freq_hz, int duty_permille)
{
    uint32_t div, res, duty, chan, timer, conf;

    if (!pwm_pin_ok(gpio) || freq_hz <= 0 ||
        duty_permille < 0 || duty_permille > 1000)
        return -1;
    if (plat_gpio_configure(gpio, PLAT_GPIO_OUT) < 0)
        return -1;

    ledc_init();

    for (res = LEDC_MAX_RES; res > 0; res--)
        if (((uint64_t)freq_hz << res) <= LEDC_SRC_HZ)
            break;
    if (res == 0)
        return -1;                      /* frequency above LEDC_SRC_HZ/2 */

    div = ((uint64_t)LEDC_SRC_HZ << 8) / ((uint64_t)freq_hz << res);
    if (div < 0x100u)
        div = 0x100u;
    if (div > 0x3FFFFu)
        return -1;

    chan  = (uint32_t)gpio % LEDC_CHANNELS;
    timer = chan % LEDC_TIMERS;

    /* Timer: reset the counter, latch resolution/divider, then update. */
    mmio_write32(LEDC_TIMER_CONF(timer),
                 (res & TIMER_DUTY_RES_M) |
                 ((div & 0x3FFFFu) << TIMER_CLK_DIV_SH) | TIMER_RST);
    mmio_write32(LEDC_TIMER_CONF(timer),
                 (res & TIMER_DUTY_RES_M) |
                 ((div & 0x3FFFFu) << TIMER_CLK_DIV_SH) | TIMER_PARA_UP);

    duty = (uint32_t)(((uint64_t)duty_permille *
                       (((uint32_t)1u << res) - 1u)) / 1000u);

    mmio_write32(LEDC_CH_HPOINT(chan), 0);
    mmio_write32(LEDC_CH_DUTY(chan), (duty << 4) & 0x01FFFFFFu);
    mmio_write32(LEDC_CH_CONF1(chan), CONF1_DUTY_START);
    conf = (timer & CONF0_TIMER_SEL_M) | CONF0_SIG_OUT_EN | CONF0_PARA_UP;
    mmio_write32(LEDC_CH_CONF0(chan), conf);

    /* Route the channel output to the pad.  Writing the signal clears
     * OEN_SEL (bit 10), so the LEDC owns the pad's output enable. */
    mmio_write32(P4_GPIO_FUNC_OUT(gpio), SIG_LEDC_LS0 + chan);
    return 0;
}

int plat_pwm_off(int gpio)
{
    uint32_t chan, timer;

    if (!pwm_pin_ok(gpio))
        return -1;

    chan  = (uint32_t)gpio % LEDC_CHANNELS;
    timer = chan % LEDC_TIMERS;
    mmio_write32(LEDC_CH_CONF0(chan),
                 (timer & CONF0_TIMER_SEL_M) | CONF0_PARA_UP);

    if (plat_gpio_configure(gpio, PLAT_GPIO_OUT) < 0)
        return -1;
    plat_gpio_write(gpio, 0);
    return 0;
}

#endif /* TOS_PWM */
