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

    /* APB register clock, function clock, then release reset. */
    mmio_write32(P4_SOC_CLK_CTRL3,
                 mmio_read32(P4_SOC_CLK_CTRL3) | (1u << 0));
    v = mmio_read32(P4_PERI_CLK_CTRL22);
    v &= ~0x3u;                     /* LEDC_CLK_SRC_SEL = XTAL */
    v |= (1u << 2);                 /* LEDC_CLK_EN */
    mmio_write32(P4_PERI_CLK_CTRL22, v);

    v = mmio_read32(P4_HP_RST_EN1);
    mmio_write32(P4_HP_RST_EN1, v | (1u << 29));
    mmio_write32(P4_HP_RST_EN1, v & ~(1u << 29));
}

static const ledc_hw_t hw = {
    0x500D3000u, 0x170u,         /* base, CONF offset */
    8u, 20u,                     /* channels, max resolution */
    0x1Fu, 5u,                   /* DUTY_RES mask, CLK_DIV shift */
    (1u << 24), (1u << 26),      /* TIMER_RST, TIMER_PARA_UP */
    126u,                        /* LEDC_LS_SIG_OUT_PAD_OUT0 */
    ledc_src_hz, ledc_init_hw,
};

const ledc_hw_t *plat_ledc_hw(void)
{
    return &hw;
}

#endif /* TOS_PWM */
