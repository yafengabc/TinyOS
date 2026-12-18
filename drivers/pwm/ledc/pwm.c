#include "platform.h"
#include "board.h"
#include "board_internal.h"
#include "ledc.h"

#ifdef TOS_PWM

/* Shared LEDC PWM driver for the ESP32 C3/C6/P4 ports.
 *
 * The LEDC block is the same on all three: channels are driven by timers,
 * a channel is routed to any pad through the GPIO matrix, and the timer
 * divider is 18 bits with 8 fractional bits:
 *
 *   div = source / (freq * 2^res)
 *
 * `res` is chosen as the largest value that keeps the divider >= 1.
 *
 *   pin -> channel = gpio % channels, timer = channel % 4
 *
 * Two pins on the same channel share it (the later call wins), and channels
 * on the same timer share the frequency/resolution.
 *
 * Chip specifics (base, counts, timer bit layout, clock source and reset)
 * come from the chip backend through plat_ledc_hw(); the board supplies the
 * allowed pin set (TOS_PWM_PIN_OK) and pad routing macros. */

static int g_ready;

static int pwm_pin_ok(int gpio)
{
    return TOS_PWM_PIN_OK(gpio);
}

static void pwm_init_once(void)
{
    const ledc_hw_t *hw = plat_ledc_hw();

    if (g_ready)
        return;
    hw->init_hw();
    /* LEDC_CONF.CLK_EN must be set before any other register in the block
     * responds. */
    mmio_write32(hw->base + hw->conf_off, (1u << 31));
    g_ready = 1;
}

int plat_pwm_count(void)
{
    return (int)plat_ledc_hw()->channels;
}

int plat_pwm_set(int gpio, int freq_hz, int duty_permille)
{
    const ledc_hw_t *hw = plat_ledc_hw();
    uint32_t src, div, res, duty, chan, timer, timer_conf;

    if (!pwm_pin_ok(gpio) || freq_hz <= 0 ||
        duty_permille < 0 || duty_permille > 1000)
        return -1;
    if (plat_gpio_configure(gpio, PLAT_GPIO_OUT) < 0)
        return -1;

    pwm_init_once();
    src = hw->src_hz();
    if (src == 0)
        return -1;

    for (res = hw->max_res; res > 0; res--)
        if (((uint64_t)freq_hz << res) <= (uint64_t)src)
            break;
    if (res == 0)
        return -1;                      /* frequency above source/2 */

    div = ((uint64_t)src << 8) / ((uint64_t)freq_hz << res);
    if (div < 0x100u)
        div = 0x100u;
    if (div > 0x3ffffu)
        return -1;

    chan  = (uint32_t)gpio % hw->channels;
    timer = chan % 4u;

    /* Timer: reset the counter, then latch resolution/divider with
     * PARA_UP. */
    timer_conf = (res & hw->timer_res_m) |
                 ((div & 0x3ffffu) << hw->timer_div_shift);
    mmio_write32(hw->base + 0xA0u + 8u * timer,
                 timer_conf | hw->timer_rst_mask);
    mmio_write32(hw->base + 0xA0u + 8u * timer,
                 timer_conf | hw->timer_para_up_mask);

    duty = (uint32_t)(((uint64_t)duty_permille *
                       (((uint32_t)1u << res) - 1u)) / 1000u);

    mmio_write32(hw->base + 0x04u + 0x14u * chan, 0);
    mmio_write32(hw->base + 0x08u + 0x14u * chan,
                 (duty << 4) & 0x01FFFFFFu);
    mmio_write32(hw->base + 0x0Cu + 0x14u * chan, (1u << 31));
    mmio_write32(hw->base + 0x00u + 0x14u * chan,
                 timer | (1u << 2) | (1u << 4));

    /* Route the channel's output signal to this pad.  Writing the bare
     * signal clears OEN_SEL, so the LEDC owns the pad's output enable. */
    mmio_write32(TOS_GPIO_FUNC_OUT(gpio), hw->sig_ls0 + chan);
    return 0;
}

int plat_pwm_off(int gpio)
{
    const ledc_hw_t *hw = plat_ledc_hw();
    uint32_t chan, timer;

    if (!pwm_pin_ok(gpio))
        return -1;

    chan  = (uint32_t)gpio % hw->channels;
    timer = chan % 4u;
    /* Drop sig_out_en, then hand the pad back to the GPIO peripheral. */
    mmio_write32(hw->base + 0x00u + 0x14u * chan, timer | (1u << 4));

    if (plat_gpio_configure(gpio, PLAT_GPIO_OUT) < 0)
        return -1;
    plat_gpio_write(gpio, 0);
    return 0;
}

#endif /* TOS_PWM */
