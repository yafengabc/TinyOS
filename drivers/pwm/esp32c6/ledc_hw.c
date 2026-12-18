#include "platform.h"
#include "board.h"
#include "board_internal.h"
#include "ledc.h"

#ifdef TOS_PWM

static uint32_t ledc_src_hz(void)
{
    return 40000000u;               /* fixed XTAL */
}

static void ledc_init_hw(void)
{
    uint32_t v;

    /* PCR: APB register clock, pulse reset, release. */
    v = mmio_read32(C6_PCR_LEDC_CONF);
    v |= (1u << 0);
    mmio_write32(C6_PCR_LEDC_CONF, v);
    mmio_write32(C6_PCR_LEDC_CONF, v | (1u << 1));
    mmio_write32(C6_PCR_LEDC_CONF, v & ~(1u << 1));

    /* Function clock: XTAL (sel = 3), enabled. */
    v = mmio_read32(C6_PCR_LEDC_SCLK_CONF);
    v &= ~(3u << 20);
    v |= (3u << 20) | (1u << 22);
    mmio_write32(C6_PCR_LEDC_SCLK_CONF, v);
}

static const ledc_hw_t hw = {
    0x60007000u, 0x1F0u,         /* base, CONF offset */
    6u, 20u,                     /* channels, max resolution */
    0x1Fu, 5u,                   /* DUTY_RES mask, CLK_DIV shift */
    (1u << 24), (1u << 26),      /* TIMER_RST, TIMER_PARA_UP */
    0u,                          /* LEDC_LS_SIG_OUT0..5 */
    ledc_src_hz, ledc_init_hw,
};

const ledc_hw_t *plat_ledc_hw(void)
{
    return &hw;
}

#endif /* TOS_PWM */
