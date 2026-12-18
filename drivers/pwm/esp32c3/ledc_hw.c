#include "platform.h"
#include "board.h"
#include "board_internal.h"
#include "ledc.h"

#ifdef TOS_PWM

#define SYSTEM_BASE        0x60026000u
#define PERIP_CLK_EN0      (SYSTEM_BASE + 0x10u)
#define PERIP_RST_EN0      (SYSTEM_BASE + 0x18u)
#define PERIP_LEDC         (1u << 11)

static uint32_t ledc_src_hz(void)
{
    return c3_apb_hz();
}

static void ledc_init_hw(void)
{
    mmio_write32(PERIP_CLK_EN0, mmio_read32(PERIP_CLK_EN0) | PERIP_LEDC);
    mmio_write32(PERIP_RST_EN0, mmio_read32(PERIP_RST_EN0) & ~PERIP_LEDC);
}

static const ledc_hw_t hw = {
    0x60019000u, 0xD0u,          /* base, CONF offset */
    6u, 14u,                     /* channels, max resolution */
    0xFu, 4u,                    /* DUTY_RES mask, CLK_DIV shift */
    (1u << 23), (1u << 25),      /* TIMER_RST, TIMER_PARA_UP */
    45u,                         /* LEDC_LS_SIG_OUT0 */
    ledc_src_hz, ledc_init_hw,
};

const ledc_hw_t *plat_ledc_hw(void)
{
    return &hw;
}

#endif /* TOS_PWM */
