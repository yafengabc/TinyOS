#include "platform.h"
#include "board.h"
#include "board_internal.h"
#include "gpspi.h"

#ifdef TOS_SPI

#define SPI2_BASE          0x500D0000u
#define SPI2_CLK_GATE      (SPI2_BASE + 0xE8u)

static uint32_t gpspi_src_hz(void)
{
    return 40000000u;               /* fixed XTAL */
}

static void gpspi_init_hw(void)
{
    uint32_t v;

    /* Enable the SPI2 system and APB clocks, then release its reset. */
    mmio_write32(P4_SOC_CLK_CTRL1,
                 mmio_read32(P4_SOC_CLK_CTRL1) | (1u << 0));
    mmio_write32(P4_SOC_CLK_CTRL2,
                 mmio_read32(P4_SOC_CLK_CTRL2) | (1u << 19));
    v = mmio_read32(P4_HP_RST_EN2);
    mmio_write32(P4_HP_RST_EN2, v | (1u << 7));
    mmio_write32(P4_HP_RST_EN2, v & ~(1u << 7));

    /* GPSPI2: source XTAL, no high-speed divider, master clock on. */
    v = mmio_read32(P4_PERI_CLK_CTRL116);
    v &= ~((7u << 0) | (0xFFu << 4) | (0xFFu << 12));
    v |= (1u << 20);
    mmio_write32(P4_PERI_CLK_CTRL116, v);

    /* CLK_EN gates the register file; MST_CLK_ACTIVE powers the module.
     * The source mux is the one above, so CLK_GATE.MST_CLK_SEL stays 0. */
    mmio_write32(SPI2_CLK_GATE, (1u << 0) | (1u << 1));
}

static const gpspi_hw_t hw = {
    SPI2_BASE,
    gpspi_src_hz,
    0,                              /* little-endian words */
    gpspi_init_hw,
};

const gpspi_hw_t *plat_gpspi_hw(void)
{
    return &hw;
}

#endif /* TOS_SPI */
